// Package scholarships implements the Scholarship Finder surface
// (Section 73, ADR-073).
// // Ref: japaconnect-engineering/sections/73-scholarship-finder.md
// //	japaconnect-engineering/adr/ADR-073-scholarship-finder.md
package scholarships

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// ErrGuideNotFound indicates the target guide is not a published scholarship
// (or does not exist), so it cannot be saved to a user's tracker.
var ErrGuideNotFound = errors.New("scholarships: guide not found or not a published scholarship")

// Status constants for saved scholarship tracker.
const (
	StatusSaved       = "saved"
	StatusResearching = "researching"
	StatusApplied     = "applied"
	StatusAccepted    = "accepted"
	StatusRejected    = "rejected"
	StatusWithdrawn   = "withdrawn"
)

// Task name constants. The deadline-reminder worker dispatches
// notifications in-process via notifications.Service.CreateNotification
// (§35, ADR-073 §3) rather than enqueuing a separate task — there is no
// `notification:send` task in the asynq catalog (Rule 7).
const (
	TaskCheckDeadlines = "scholarship:check_deadlines"
	TaskAwardPoints    = "wallet:award_points"
)

// TaskEnqueuer enqueues Asynq tasks fire-and-forget (Rule 8).
type TaskEnqueuer interface {
	Enqueue(taskType string, payload []byte, opts ...interface{}) error
}

// ScholarshipFilters holds the finder query parameters.
type ScholarshipFilters struct {
	Country         string
	EligibleCountry string
	FundingType     string
	Level           string
	MinAmount       float64
	MaxAmount       float64
	Renewable       *bool
	DeadlineFrom    string
	DeadlineTo      string
	IncludeExpired  bool
	Q               string
	Sort            string
	Page            int
	Limit           int
	// MatchIDs, when non-nil, restricts results to engine-matched
	// projection ids (set by FindScholarships after a searcher round-trip).
	// An empty non-nil slice means the engine matched nothing — the query
	// then returns zero rows rather than falling back to unfiltered ILIKE.
	MatchIDs []pgtype.UUID
}

// ScholarshipResult is a single scholarship in the finder results. The
// flat top-level fields (Institution, Country, LevelOfStudy, AwardAmountUSD,
// ApplicationDeadline, ApplicationURL, IsRenewable, Eligibility,
// HowToApply, ContactEmail, Description) are projected from the
// custom_field_values map so the tools/main app contracts receive a stable
// flat shape. The raw FieldValues map is also returned for the main app
// which renders arbitrary fields.
// // Ref: japaconnect-engineering/sections/73-scholarship-finder.md.
// SourceAttribution is a lightweight source snapshot attached to scholarship,
// job, and remittance results so the UI can link back to /sources/[slug].
type SourceAttribution struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Slug       string `json:"slug"`
	LogoURL    string `json:"logo_url"`
	SourceURL  string `json:"source_url"`
	TrustLevel int16  `json:"trust_level"`
}

type ScholarshipResult struct {
	GuideID             string            `json:"guide_id"`
	ID                  string            `json:"id"`
	IntelRecordID       string            `json:"intel_record_id"`
	Title               string            `json:"title"`
	Slug                string            `json:"slug"`
	GuideSlug           string            `json:"guide_slug,omitempty"`
	Summary             string            `json:"summary"`
	Description         string            `json:"description"`
	Institution         string            `json:"institution"`
	Country             string            `json:"country"`
	EligibleCountries   []string          `json:"eligible_countries,omitempty"`
	CountrySpaceID      string            `json:"country_space_id"`
	FieldsOfStudy       []string          `json:"fields_of_study"`
	LevelOfStudy        string            `json:"level_of_study"`
	AwardAmountUSD      *float64          `json:"award_amount_usd"`
	IsRenewable         *bool             `json:"is_renewable"`
	ApplicationDeadline string            `json:"application_deadline"`
	ApplicationURL      string            `json:"application_url"`
	Eligibility         string            `json:"eligibility"`
	HowToApply          string            `json:"how_to_apply"`
	ContactEmail        string            `json:"contact_email"`
	FieldValues         map[string]string `json:"field_values"`
	Source              SourceAttribution `json:"source"`
}

// SavedScholarshipResponse is the saved-tracker row shape returned by
// GET /scholarships/saved. The nested `Scholarship` object matches the
// flat ScholarshipResult shape so the tools app can read
// `item.scholarship.id`, `item.scholarship.title`, etc.
type SavedScholarshipResponse struct {
	ID               string            `json:"id"`
	Scholarship      ScholarshipResult `json:"scholarship"`
	Status           string            `json:"status"`
	Notes            string            `json:"notes"`
	RemindBeforeDays int32             `json:"remind_before_days"`
	LastRemindedAt   string            `json:"last_reminded_at"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
}

// AdminDeadlineItem is a single row in the admin upcoming-deadlines report,
// shaped for the admin panel's DeadlineItem contract.
type AdminDeadlineItem struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Deadline      string `json:"deadline"`
	DaysUntil     *int   `json:"days_until"`
	Status        string `json:"status"`
	GuideID       string `json:"guide_id"`
	ScholarshipID string `json:"scholarship_id"`
	UserID        string `json:"user_id"`
	Username      string `json:"username"`
}

// AdminStats is the aggregate stats payload for the admin panel.
type AdminStats struct {
	TotalScholarships int64                                       `json:"total_scholarships"`
	UpcomingDeadlines int64                                       `json:"upcoming_deadlines"`
	RemindersSent     int64                                       `json:"reminders_sent"`
	UniqueUsers       int64                                       `json:"unique_users"`
	Distribution      []gen.AdminScholarshipStatusDistributionRow `json:"distribution"`
}

// projectScholarshipFields fills in any flat top-level fields on a
// ScholarshipResult that were not already populated from the structured
// scholarships table columns. The keys match the scholarship custom-field
// group seeded per §06/ADR-073. Structured columns take precedence so a
// guide-synced projection (which writes provider_institution, level_of_study,
// country, etc. into the scholarships table) is not overwritten by the raw
// comma-separated field_values string.
func projectScholarshipFields(r *ScholarshipResult) {
	if r.FieldValues == nil {
		return
	}

	get := func(key string) string {
		if v, ok := r.FieldValues[key]; ok {
			return v
		}

		return ""
	}

	if r.Institution == "" {
		r.Institution = get("provider_institution")
	}

	if r.Country == "" {
		r.Country = get("countries_eligible")
	}

	if r.LevelOfStudy == "" {
		r.LevelOfStudy = get("level_of_study")
	}

	if r.ApplicationDeadline == "" {
		r.ApplicationDeadline = get("application_deadline")
	}

	if r.ApplicationURL == "" {
		r.ApplicationURL = get("application_link")
	}

	if r.Eligibility == "" {
		r.Eligibility = get("eligibility_criteria")
	}

	if r.HowToApply == "" {
		r.HowToApply = get("how_to_apply")
	}

	if r.ContactEmail == "" {
		r.ContactEmail = get("contact_email")
	}

	if r.Description == "" {
		r.Description = get("description")
	}

	if r.AwardAmountUSD == nil {
		if v := get("award_amount_usd"); v != "" {
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				r.AwardAmountUSD = &f
			}
		}
	}

	if r.IsRenewable == nil {
		if v := get("is_renewable"); v != "" {
			if b, err := strconv.ParseBool(v); err == nil {
				r.IsRenewable = &b
			}
		}
	}
}

// renewableFromFunding extracts the is_renewable value from the funding
// jsonb blob. It accepts string "true"/"false" or boolean values.
func renewableFromFunding(funding []byte) (bool, bool) {
	if len(funding) == 0 || string(funding) == "{}" {
		return false, false
	}

	var f map[string]interface{}
	if err := json.Unmarshal(funding, &f); err != nil {
		return false, false
	}

	v, ok := f["is_renewable"]
	if !ok {
		return false, false
	}

	switch n := v.(type) {
	case bool:
		return n, true
	case string:
		b, err := strconv.ParseBool(n)
		if err != nil {
			return false, false
		}

		return b, true
	}

	return false, false
}

// mergeContentFieldValues flattens a contents.field_values JSONB blob
// (values may be plain strings, numbers, booleans, or {"value": "..."}
// objects) into the destination map. This lets backfilled scholarship
// guides keep their original custom-field values (eligibility, how_to_apply,
// contact_email, award_amount_usd, is_renewable) alongside the structured
// scholarships table.
func mergeContentFieldValues(dst map[string]string, fieldValues []byte) {
	if len(fieldValues) == 0 || string(fieldValues) == "{}" {
		return
	}

	var m map[string]interface{}
	if err := json.Unmarshal(fieldValues, &m); err != nil {
		return
	}

	for k, v := range m {
		if v == nil {
			continue
		}

		switch t := v.(type) {
		case string:
			if s := strings.TrimSpace(t); s != "" {
				dst[k] = s
			}
		case float64:
			dst[k] = strconv.FormatFloat(t, 'f', -1, 64)
		case int:
			dst[k] = strconv.Itoa(t)
		case int64:
			dst[k] = strconv.FormatInt(t, 10)
		case bool:
			dst[k] = strconv.FormatBool(t)
		case map[string]interface{}:
			if s, ok := t["value"].(string); ok && strings.TrimSpace(s) != "" {
				dst[k] = strings.TrimSpace(s)
			}
		case []interface{}:
			if s := joinInterfaceArray(t, ", "); s != "" {
				dst[k] = s
			}
		}
	}
}

// populateScholarshipResult fills the flat top-level fields and the
// field_values map on a ScholarshipResult from the `scholarships` table
// columns (ADR-112). The field_values keys match the legacy
// custom_field_values keys (countries_eligible, level_of_study,
// application_deadline, application_link, provider_institution,
// award_amount_usd, description) so the main app's `field()` helper and
// the existing card badges continue to render without a frontend contract
// change.
func populateScholarshipResult(
	r *ScholarshipResult,
	country string,
	degreeLevel *string,
	deadline pgtype.Date,
	applicationURL, university *string,
	eligibleCountries []string,
	funding []byte,
	description *string,
	fieldValues []byte,
) {
	fv := map[string]string{}
	r.Country = country
	r.EligibleCountries = eligibleCountries

	if country != "" {
		fv["countries_eligible"] = country
	}

	if degreeLevel != nil && *degreeLevel != "" {
		r.LevelOfStudy = *degreeLevel
		fv["level_of_study"] = *degreeLevel
	}

	if deadline.Valid {
		ds := deadline.Time.Format("2006-01-02")
		r.ApplicationDeadline = ds
		fv["application_deadline"] = ds
	}

	if applicationURL != nil && *applicationURL != "" {
		r.ApplicationURL = *applicationURL
		fv["application_link"] = *applicationURL
	}

	if university != nil && *university != "" {
		r.Institution = *university
		fv["provider_institution"] = *university
	}

	if description != nil && *description != "" {
		r.Description = *description
		fv["description"] = *description
	}

	if len(eligibleCountries) > 0 {
		fv["eligible_countries"] = strings.Join(eligibleCountries, ", ")
	}
	// Title fallback: some guides have an empty title column. Prefer the
	// contents slug as a last resort so the UI never renders a blank card.
	if r.Title == "" {
		if r.Slug != "" {
			r.Title = strings.ReplaceAll(r.Slug, "-", " ")
		} else {
			r.Title = "Untitled Scholarship"
		}
	}

	// Award amount: best-effort extraction from the funding jsonb
	// `award_amount_usd` field. Backfilled rows have empty funding.
	if amt, ok := awardAmountFromFunding(funding); ok {
		r.AwardAmountUSD = &amt
		fv["award_amount_usd"] = strconv.FormatFloat(amt, 'f', -1, 64)
	}

	// Renewable: best-effort extraction from the funding jsonb.
	if renewable, ok := renewableFromFunding(funding); ok {
		r.IsRenewable = &renewable
		fv["is_renewable"] = strconv.FormatBool(renewable)
	}

	// Merge any legacy/backfilled custom-field values stored on the
	// contents row (eligibility, how_to_apply, contact_email, etc.).
	mergeContentFieldValues(fv, fieldValues)

	r.FieldValues = fv
	projectScholarshipFields(r)
}

// awardAmountFromFunding extracts the award_amount_usd value from the funding
// jsonb blob, returning ok=false when the blob is empty or lacks the field.
func awardAmountFromFunding(funding []byte) (float64, bool) {
	if len(funding) == 0 || string(funding) == "{}" {
		return 0, false
	}

	var f map[string]interface{}
	if err := json.Unmarshal(funding, &f); err != nil {
		return 0, false
	}

	v, ok := f["award_amount_usd"]
	if !ok {
		return 0, false
	}

	return toFloat(v)
}

// toFloat coerces a json-decoded value to float64.
func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0, false
		}

		return f, true
	}

	return 0, false
}

// IsValidStatus checks if a status value is valid.
func IsValidStatus(status string) bool {
	switch status {
	case StatusSaved, StatusResearching, StatusApplied, StatusAccepted, StatusRejected, StatusWithdrawn:
		return true
	}

	return false
}

// Service implements the scholarship finder business logic.
type Service struct {
	store       *Store
	settings    *config.Settings
	enqueuer    TaskEnqueuer
	checker     FeatureChecker
	searcher    Searcher
	stubAuthorID pgtype.UUID
}

// Searcher resolves finder text queries through the search engine
// (§13/§73): matching projection ids come back engine-ranked and the SQL
// query filters to them, so typo tolerance and ranking replace ILIKE.
// A nil searcher degrades to the SQL ILIKE fallback.
type Searcher interface {
	SearchScholarshipIDs(ctx context.Context, query string, limit int) ([]pgtype.UUID, error)
}

// SetSearcher injects the search-engine adapter for finder text search.
func (s *Service) SetSearcher(sr Searcher) { s.searcher = sr }

// NewService creates a scholarships service.
func NewService(store *Store, settings *config.Settings) *Service {
	return &Service{store: store, settings: settings}
}

// FeatureChecker resolves feature flag state from the feature_flags table —
// the single source of truth for reachability (Ref: internal/features/features.go).
// system_settings is consulted only as a fallback when no checker is injected.
type FeatureChecker interface {
	IsEnabled(ctx context.Context, key string) bool
}

// SetFeatureChecker injects the feature flag checker so Enabled reads the
// feature_flags table instead of drifting against system_settings.
func (s *Service) SetFeatureChecker(c FeatureChecker) { s.checker = c }

// Enabled reads the scholarship_finder.enabled flag (ADR-073, §73). Prefers
// the injected FeatureChecker; falls back to system_settings for backward
// compatibility.
func (s *Service) Enabled(ctx context.Context) bool {
	if s.checker != nil {
		return s.checker.IsEnabled(ctx, "scholarship_finder.enabled")
	}

	if s.settings == nil {
		return true
	}

	return s.settings.GetBoolOr(ctx, "scholarship_finder.enabled", true)
}

// Option is a single selectable value exposed by the statuses endpoint.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Statuses returns the canonical saved-scholarship status options.
func (s *Service) Statuses() []Option {
	return []Option{
		{Value: StatusSaved, Label: "Saved"},
		{Value: StatusResearching, Label: "Researching"},
		{Value: StatusApplied, Label: "Applied"},
		{Value: StatusAccepted, Label: "Accepted"},
		{Value: StatusRejected, Label: "Rejected"},
		{Value: StatusWithdrawn, Label: "Withdrawn"},
	}
}

// SetEnqueuer injects the Asynq task enqueuer.
func (s *Service) SetEnqueuer(e TaskEnqueuer) { s.enqueuer = e }

// findScholarshipsQuery builds the dynamic SQL and argument list for
// FindScholarships. It is extracted so the filter logic can be unit-tested
// without a live database. The `now` argument lets tests pin the
// "hide expired" cutoff to a fixed date.
func findScholarshipsQuery(filters ScholarshipFilters, now time.Time) (string, []interface{}) {
	if filters.Limit <= 0 || filters.Limit > 100 {
		filters.Limit = 20
	}

	if filters.Page <= 0 {
		filters.Page = 1
	}
	// Clamp page to the largest value that keeps (page-1)*limit inside the int32 range.
	maxPage := math.MaxInt32 / filters.Limit
	if filters.Page > maxPage {
		filters.Page = maxPage
	}

	offset := (filters.Page - 1) * filters.Limit

	// Build dynamic WHERE clauses against the `scholarships` table.
	var conditions []string

	var args []interface{}

	argIdx := 1

	// The editorial contents wrapper is optional (ADR-112 + the
	// projection-keyed saves amendment): projection rows are canonical and
	// surface in the finder before — or without — a published guide. The
	// wrapper's publication gates therefore live in the LEFT JOIN clause
	// below, never in the WHERE clause, so projection-only rows are not
	// suppressed.
	if filters.Country != "" {
		conditions = append(conditions, fmt.Sprintf("s.country ILIKE '%%' || $%d || '%%'", argIdx))
		args = append(args, filters.Country)
		argIdx++
	}

	if filters.EligibleCountry != "" {
		// Matches when the value appears in the projection's
		// eligible_countries array (mirrors the intel search semantics).
		conditions = append(conditions, fmt.Sprintf("$%d = ANY(s.eligible_countries)", argIdx))
		args = append(args, filters.EligibleCountry)
		argIdx++
	}

	if filters.FundingType != "" {
		// Match against the VALUES of the plausible funding-type keys only —
		// a raw funding::text cast would false-positive on key names (every
		// row carrying a "tuition" key would match regardless of value).
		conditions = append(conditions, fmt.Sprintf("(s.funding->>'type' ILIKE '%%' || $%d || '%%' OR s.funding->>'funding_type' ILIKE '%%' || $%d || '%%' OR s.funding->>'coverage' ILIKE '%%' || $%d || '%%')", argIdx, argIdx, argIdx))
		args = append(args, filters.FundingType)
		argIdx++
	}

	if filters.Level != "" {
		conditions = append(conditions, fmt.Sprintf("s.degree_level ILIKE '%%' || $%d || '%%'", argIdx))
		args = append(args, filters.Level)
		argIdx++
	}

	if filters.DeadlineFrom != "" {
		conditions = append(conditions, fmt.Sprintf("s.deadline >= $%d::date", argIdx))
		args = append(args, filters.DeadlineFrom)
		argIdx++
	} else if !filters.IncludeExpired {
		// Default: hide expired records. Open-ended (NULL deadline) scholarships
		// remain visible so active opportunities without a fixed date surface.
		conditions = append(conditions, fmt.Sprintf("(s.deadline IS NULL OR s.deadline >= $%d::date)", argIdx))
		args = append(args, now.UTC().Format("2006-01-02"))
		argIdx++
	}

	if filters.DeadlineTo != "" {
		conditions = append(conditions, fmt.Sprintf("s.deadline <= $%d::date", argIdx))
		args = append(args, filters.DeadlineTo)
		argIdx++
	}

	matchIDsArgIdx := 0

	if filters.MatchIDs != nil {
		// Search-engine round-trip already resolved the text query to
		// projection ids (§13): filter to them. An empty slice matches no
		// rows — the engine's zero-hit answer is authoritative.
		matchIDsArgIdx = argIdx
		conditions = append(conditions, fmt.Sprintf("s.id = ANY($%d)", argIdx))
		args = append(args, filters.MatchIDs)
		argIdx++
	} else if filters.Q != "" {
		// SQL fallback when no search engine is wired: match the projection
		// title (canonical, always present) plus university and description
		// so projection-only rows match identically to guide-backed rows.
		conditions = append(conditions, fmt.Sprintf("(s.title ILIKE '%%' || $%d || '%%' OR s.university ILIKE '%%' || $%d || '%%' OR s.description ILIKE '%%' || $%d || '%%')", argIdx, argIdx, argIdx))
		args = append(args, filters.Q)
		argIdx++
	}

	// Award amount and renewable filters look at both the scholarships.funding
	// JSONB and the legacy contents.field_values so backfilled guides still
	// match. A safe regex guard prevents non-numeric values from breaking the
	// cast.
	const numericRE = `'^[0-9]+(\.[0-9]+)?$'`

	amountValue := "COALESCE(s.funding->>'award_amount_usd', c.field_values->>'award_amount_usd', '')"

	if filters.MinAmount > 0 {
		conditions = append(conditions, fmt.Sprintf("(%s ~ %s AND (%s)::numeric >= $%d)", amountValue, numericRE, amountValue, argIdx))
		args = append(args, filters.MinAmount)
		argIdx++
	}

	if filters.MaxAmount > 0 {
		conditions = append(conditions, fmt.Sprintf("(%s ~ %s AND (%s)::numeric <= $%d)", amountValue, numericRE, amountValue, argIdx))
		args = append(args, filters.MaxAmount)
		argIdx++
	}

	if filters.Renewable != nil {
		// s.renewable column (extraction) → funding jsonb → legacy field_values.
		renewableValue := "COALESCE(s.renewable::text, s.funding->>'is_renewable', c.field_values->>'is_renewable', '')"
		if *filters.Renewable {
			conditions = append(conditions, fmt.Sprintf("(LOWER(%s) = 'true' OR %s = '1')", renewableValue, renewableValue))
		} else {
			conditions = append(conditions, fmt.Sprintf("(LOWER(%s) = 'false' OR %s = '0')", renewableValue, renewableValue))
		}
	}

	// Sort order. `amount_desc` has no direct column on the scholarships
	// table (award amount lives in the `funding` jsonb, which is empty for
	// backfilled rows); fall back to created_at so the sort param is
	// accepted without erroring.
	//
	// `relevance` orders by the search engine's ranking — array_position
	// against the engine-returned id list — and is the implicit default
	// whenever a text query is resolved through the engine, matching
	// universal search UX. Without an engine round-trip it degrades to
	// created_at DESC (ILIKE carries no ranking signal).
	effectiveSort := filters.Sort
	if effectiveSort == "" && filters.MatchIDs != nil {
		effectiveSort = "relevance"
	}

	var orderBy string

	switch effectiveSort {
	case "relevance":
		if matchIDsArgIdx > 0 {
			orderBy = fmt.Sprintf("array_position($%d::uuid[], s.id)", matchIDsArgIdx)
		} else {
			orderBy = "s.created_at DESC"
		}
	case "deadline_asc":
		orderBy = "s.deadline ASC NULLS LAST"
	case "amount_desc":
		// Award amount is not a column; try to order by the first non-null
		// numeric award_amount_usd from funding or field_values. Non-numeric
		// values fall to the bottom via NULLS LAST.
		orderBy = fmt.Sprintf("(CASE WHEN %s ~ %s THEN (%s)::numeric ELSE NULL END) DESC NULLS LAST", amountValue, numericRE, amountValue)
	default:
		orderBy = "s.created_at DESC"
	}

	whereClause := strings.Join(conditions, " AND ")
	if whereClause == "" {
		whereClause = "TRUE"
	}

	fieldValueKeys := []string{
		"'eligibility_criteria'",
		"'how_to_apply'",
		"'contact_email'",
		"'award_amount_usd'",
		"'is_renewable'",
		"'provider_institution'",
		"'countries_eligible'",
		"'level_of_study'",
		"'application_deadline'",
		"'application_link'",
		"'description'",
	}
	fieldValuesSQL := fmt.Sprintf(`(
		SELECT COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb)
		FROM custom_field_values cfv
		JOIN custom_fields cf ON cf.id = cfv.field_id
		WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
		  AND cf.key IN (%s)
	)`, strings.Join(fieldValueKeys, ", "))

	// Single query with COUNT(*) OVER() to get the total count and the
	// page rows in one pass. The window function appends the full-result
	// count to every row; we read it from the first row (identical across
	// rows in the same result set).
	dataQuery := fmt.Sprintf(`
		SELECT s.id, s.intel_record_id,
		       CASE WHEN c.id IS NOT NULL THEN s.guide_id ELSE NULL::uuid END AS guide_id,
		       s.title, s.slug, c.slug AS guide_slug, c.meta_description,
		       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
		       s.university, s.eligible_countries, s.funding, s.description, %s AS field_values,
		       COUNT(*) OVER() AS total_count
		FROM scholarships s
		LEFT JOIN contents c ON c.id = s.guide_id
		 AND c.status = 'published'
		 AND c.deleted_at IS NULL
		 AND c.guide_category = 'scholarship'
		WHERE %s
		ORDER BY %s
		LIMIT $%d OFFSET $%d`,
		fieldValuesSQL, whereClause, orderBy, argIdx, argIdx+1)

	args = append(args, filters.Limit, offset)

	return dataQuery, args
}

// ErrInvalidAmount is returned when min/max amount filters are not numeric.
var ErrInvalidAmount = errors.New("scholarships: invalid amount filter")

// FindScholarships queries published scholarship guides with server-side
// filtering. Per ADR-112 the structured fields live in the dedicated
// `scholarships` table (country, degree_level, deadline, application_url,
// university, eligible_countries, funding); the editorial wrapper (slug,
// meta_description/summary) comes from the joined `contents` row. The
// previous custom_field_values projection is no longer the source of
// truth. Uses a direct pgx query for dynamic filtering.
func (s *Service) FindScholarships(ctx context.Context, filters ScholarshipFilters) ([]ScholarshipResult, int64, error) {
	// Text search goes through the search engine when one is wired (§13):
	// the engine resolves ?q= to matching projection ids and the SQL query
	// filters to them. Engine errors degrade to the SQL ILIKE fallback;
	// a successful zero-hit answer is honoured as-is.
	if filters.Q != "" && s.searcher != nil {
		if ids, err := s.searcher.SearchScholarshipIDs(ctx, filters.Q, 200); err == nil {
			filters.MatchIDs = ids
		}
	}

	dataQuery, args := findScholarshipsQuery(filters, time.Now())

	pool := s.store.pool.Reader

	rows, err := pool.Query(ctx, dataQuery, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("scholarships: data query: %w", err)
	}

	defer rows.Close()

	var results []ScholarshipResult

	var total int64

	for rows.Next() {
		var (
			r                 ScholarshipResult
			id                pgtype.UUID
			intelRecordID     pgtype.UUID
			guideID           pgtype.UUID
			slug              *string
			guideSlug         *string
			summary           *string
			country           string
			countrySpaceID    pgtype.UUID
			degreeLevel       *string
			fieldsOfStudy     []string
			deadline          pgtype.Date
			applicationURL    *string
			university        *string
			eligibleCountries []string
			funding           []byte
			description       *string
			fieldValues       []byte
			rowCount          int64
		)

		if err := rows.Scan(
			&id, &intelRecordID, &guideID, &r.Title, &slug, &guideSlug, &summary,
			&country, &countrySpaceID, &degreeLevel, &fieldsOfStudy, &deadline, &applicationURL,
			&university, &eligibleCountries, &funding, &description, &fieldValues,
			&rowCount,
		); err != nil {
			return nil, 0, fmt.Errorf("scholarships: scan row: %w", err)
		}

		if rowCount > 0 {
			total = rowCount
		}

		r.ID = pgtypeUUIDString(id)
		r.IntelRecordID = pgtypeUUIDString(intelRecordID)
		r.GuideID = pgtypeUUIDString(guideID)
		r.CountrySpaceID = pgtypeUUIDString(countrySpaceID)
		r.FieldsOfStudy = fieldsOfStudy

		if slug != nil {
			r.Slug = *slug
		}

		if guideSlug != nil {
			r.GuideSlug = *guideSlug
		}

		if summary != nil && *summary != "" {
			r.Summary = *summary
		} else if description != nil && *description != "" {
			r.Summary = *description
		}

		populateScholarshipResult(&r, country, degreeLevel, deadline, applicationURL, university, eligibleCountries, funding, description, fieldValues)
		results = append(results, r)
	}

	// Attach source attribution in a single batch query.
	recordIDs := make([]pgtype.UUID, 0, len(results))

	for _, r := range results {
		if r.IntelRecordID != "" {
			recordIDs = append(recordIDs, pgtypeUUID(r.IntelRecordID))
		}
	}

	if len(recordIDs) > 0 {
		sources, err := s.store.MapSourcesByRecordIDs(ctx, recordIDs)
		if err == nil {
			for i := range results {
				if src, ok := sources[results[i].IntelRecordID]; ok {
					results[i].Source = sourceAttributionFromRow(src)
				}
			}
		}
	}

	return results, total, nil
}

// GetScholarshipDetail returns a single scholarship guide with all field
// values. Per ADR-112 the structured fields are read from the `scholarships`
// table joined with `contents` (editorial wrapper). A guide that has no row
// in `scholarships` is not a finder-eligible scholarship and returns an error,
// which SaveScholarship maps to ErrGuideNotFound.
func (s *Service) GetScholarshipDetail(ctx context.Context, guideID pgtype.UUID) (ScholarshipResult, error) {
	return s.getScholarshipDetail(ctx, guideID, "")
}

// GetScholarshipDetailBySlug resolves the canonical /scholarship/{slug}
// key (migration 000906 made scholarships.slug NOT NULL + UNIQUE) through
// the same projection as id-based detail.
func (s *Service) GetScholarshipDetailBySlug(ctx context.Context, slug string) (ScholarshipResult, error) {
	return s.getScholarshipDetail(ctx, pgtype.UUID{}, slug)
}

func (s *Service) getScholarshipDetail(ctx context.Context, guideID pgtype.UUID, slugKey string) (ScholarshipResult, error) {
	query := `
		SELECT s.id, s.intel_record_id,
		       CASE WHEN c.id IS NOT NULL THEN s.guide_id ELSE NULL::uuid END AS guide_id,
		       s.title, s.slug, c.slug AS guide_slug, c.meta_description,
		       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
		       s.university, s.eligible_countries, s.funding, s.description,
		       (
			   SELECT COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb)
			   FROM custom_field_values cfv
			   JOIN custom_fields cf ON cf.id = cfv.field_id
			   WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
			     AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
		       ) AS field_values
		FROM scholarships s
		LEFT JOIN contents c ON c.id = s.guide_id
		 AND c.status = 'published'
		 AND c.deleted_at IS NULL
		 AND c.guide_category = 'scholarship'
		WHERE s.id = $1 OR s.guide_id = $1 OR ($2::text <> '' AND s.slug = $2)
		ORDER BY (s.id = $1) DESC
		LIMIT 1`

	var (
		r                 ScholarshipResult
		id                pgtype.UUID
		intelRecordID     pgtype.UUID
		gID               pgtype.UUID
		slug              *string
		guideSlug         *string
		summary           *string
		country           string
		countrySpaceID    pgtype.UUID
		degreeLevel       *string
		fieldsOfStudy     []string
		deadline          pgtype.Date
		applicationURL    *string
		university        *string
		eligibleCountries []string
		funding           []byte
		description       *string
		fieldValues       []byte
	)

	if err := s.store.pool.Reader.QueryRow(ctx, query, guideID, slugKey).Scan(
		&id, &intelRecordID, &gID, &r.Title, &slug, &guideSlug, &summary,
		&country, &countrySpaceID, &degreeLevel, &fieldsOfStudy, &deadline, &applicationURL,
		&university, &eligibleCountries, &funding, &description, &fieldValues,
	); err != nil {
		return ScholarshipResult{}, fmt.Errorf("scholarships: get detail: %w", err)
	}

	r.ID = pgtypeUUIDString(id)
	r.IntelRecordID = pgtypeUUIDString(intelRecordID)
	r.GuideID = pgtypeUUIDString(gID)
	r.CountrySpaceID = pgtypeUUIDString(countrySpaceID)
	r.FieldsOfStudy = fieldsOfStudy

	if slug != nil {
		r.Slug = *slug
	}

	if guideSlug != nil {
		r.GuideSlug = *guideSlug
	}

	if summary != nil && *summary != "" {
		r.Summary = *summary
	} else if description != nil && *description != "" {
		r.Summary = *description
	}

	populateScholarshipResult(&r, country, degreeLevel, deadline, applicationURL, university, eligibleCountries, funding, description, fieldValues)

	if intelRecordID.Valid {
		if src, err := s.store.GetSourceByRecordID(ctx, intelRecordID); err == nil {
			r.Source = sourceAttributionFromRow(src)
		}
	}

	return r, nil
}

func sourceAttributionFromRow(src gen.ListSourcesByRecordIDsRow) SourceAttribution {
	a := SourceAttribution{
		ID:         pgtypeUUIDString(src.SourceID),
		Name:       src.Name,
		SourceURL:  src.SourceUrl,
		TrustLevel: src.TrustLevel,
	}
	if src.Slug != nil {
		a.Slug = *src.Slug
	}

	if src.LogoUrl != nil {
		a.LogoURL = *src.LogoUrl
	}

	return a
}

// resolveSavedTargetIDs resolves a polymorphic save target (scholarships.id
// or its linked contents guide id) to the pair of identifiers a tracker row
// may carry. Unknown ids are returned in both positions so legacy guide-only
// rows remain addressable and update/delete simply match no row for truly
// invalid input. New-save validation uses resolveScholarshipForSave instead.
func (s *Service) resolveSavedTargetIDs(ctx context.Context, targetID pgtype.UUID) (pgtype.UUID, pgtype.UUID, error) {
	if !targetID.Valid {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("%w: scholarship target id", errpkg.ErrRequired)
	}

	if sch, err := s.store.GetScholarship(ctx, targetID); err == nil {
		return sch.GuideID, sch.ID, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("scholarships: resolve target: %w", err)
	}

	if sch, err := s.store.GetScholarshipByGuide(ctx, targetID); err == nil {
		return targetID, sch.ID, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("scholarships: resolve target guide: %w", err)
	}

	return targetID, targetID, nil
}

// resolveScholarshipForSave resolves a polymorphic target id to the canonical
// scholarships projection row. Direct projection ids are always savable —
// including projection-only Radar rows awaiting Studio editorial content.
// Guide ids retain the legacy validation that the contents row is a published
// scholarship guide, preventing arbitrary content ids from entering the tracker.
func (s *Service) resolveScholarshipForSave(ctx context.Context, targetID pgtype.UUID) (gen.Scholarship, error) {
	if !targetID.Valid {
		return gen.Scholarship{}, ErrGuideNotFound
	}

	if sch, err := s.store.GetScholarship(ctx, targetID); err == nil {
		return sch, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return gen.Scholarship{}, fmt.Errorf("scholarships: resolve save target: %w", err)
	}

	// Not a projection id — treat it as the legacy guide id. GetScholarshipDetail
	// enforces published+guide_category='scholarship' before the save is allowed.
	if _, err := s.GetScholarshipDetail(ctx, targetID); err != nil {
		return gen.Scholarship{}, ErrGuideNotFound
	}

	sch, err := s.store.GetScholarshipByGuide(ctx, targetID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return gen.Scholarship{}, ErrGuideNotFound
		}
		return gen.Scholarship{}, fmt.Errorf("scholarships: resolve save target guide: %w", err)
	}

	return sch, nil
}

// SaveScholarship saves a scholarship to the user's tracker. The target may
// be either a scholarships projection id (including projection-only Radar
// rows) or the legacy contents guide id. New rows are keyed by the stable
// projection id; guide_id is also written when a guide is already linked.
// Duplicate saves return the existing tracker row so repeated saves are
// idempotent.
func (s *Service) SaveScholarship(ctx context.Context, userID, targetID pgtype.UUID) (gen.SavedScholarship, error) {
	projection, err := s.resolveScholarshipForSave(ctx, targetID)
	if err != nil {
		return gen.SavedScholarship{}, err
	}

	target := gen.GetSavedScholarshipParams{
		UserID:        userID,
		GuideID:       projection.GuideID,
		ScholarshipID: projection.ID,
	}

	// Fast idempotency check. Besides the direct projection key this matches
	// a legacy guide-only row, preventing a second tracker entry when the same
	// opportunity is later saved through its projection id.
	if existing, err := s.store.GetSavedScholarship(ctx, target); err == nil {
		return existing, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return gen.SavedScholarship{}, err
	}

	defaultReminderDays := int32(14)
	if s.settings != nil {
		defaultReminderDays = safeInt32(s.settings.GetIntOr(ctx, "scholarship_finder.default_reminder_days", 14))
	}

	saved, err := s.store.SaveScholarship(ctx, gen.SaveScholarshipParams{
		UserID:           userID,
		GuideID:          projection.GuideID,
		ScholarshipID:    projection.ID,
		RemindBeforeDays: defaultReminderDays,
	})
	if err != nil {
		// ON CONFLICT DO NOTHING returns no row when a concurrent save won the
		// race; surface the existing row so a repeat save remains idempotent.
		if errors.Is(err, pgx.ErrNoRows) {
			existing, gerr := s.store.GetSavedScholarship(ctx, target)
			if gerr != nil {
				return gen.SavedScholarship{}, gerr
			}

			return existing, nil
		}

		return gen.SavedScholarship{}, err
	}

	// Award completion points if this is the user's first save (fire-and-forget).
	if s.enqueuer != nil {
		completionPoints := 10
		if s.settings != nil {
			completionPoints = s.settings.GetIntOr(ctx, "scholarship_finder.completion_points", 10)
		}

		if completionPoints > 0 {
			payload, _ := json.Marshal(map[string]interface{}{
				"user_id": userID.String(),
				"amount":  completionPoints,
				"reason":  "scholarship_saved",
			})
			if err := s.enqueuer.Enqueue(TaskAwardPoints, payload); err != nil {
				slog.Warn("scholarships: enqueue award points failed", "error", err)
			}
		}
	}

	return saved, nil
}

// UpdateSavedScholarship updates the status/notes/reminder_days.
// `notes` is a pointer so callers can clear notes with an explicit empty
// string (nil means "leave unchanged", matching the SQL COALESCE update).
// The target id may be either the canonical projection id or its guide id.
func (s *Service) UpdateSavedScholarship(ctx context.Context, userID, targetID pgtype.UUID, status string, notes *string, remindBeforeDays *int32) (gen.SavedScholarship, error) {
	if status != "" && !IsValidStatus(status) {
		return gen.SavedScholarship{}, fmt.Errorf("%w: invalid status: %s", errpkg.ErrInvalid, status)
	}

	guideID, scholarshipID, err := s.resolveSavedTargetIDs(ctx, targetID)
	if err != nil {
		return gen.SavedScholarship{}, err
	}

	var statusArg *string
	if status != "" {
		statusArg = &status
	}

	var remindArg *int32
	if remindBeforeDays != nil {
		remindArg = remindBeforeDays
	}

	return s.store.UpdateSavedScholarship(ctx, gen.UpdateSavedScholarshipParams{
		UserID:           userID,
		GuideID:          guideID,
		ScholarshipID:    scholarshipID,
		Status:           statusArg,
		Notes:            notes,
		RemindBeforeDays: remindArg,
	})
}

// SavedScholarshipResponse returns the saved-tracker row for a polymorphic
// target as a SavedScholarshipResponse (nested scholarship object) — the PATCH
// save response contract.
func (s *Service) SavedScholarshipResponse(ctx context.Context, userID, targetID pgtype.UUID) (SavedScholarshipResponse, error) {
	guideID, scholarshipID, err := s.resolveSavedTargetIDs(ctx, targetID)
	if err != nil {
		return SavedScholarshipResponse{}, err
	}

	row, err := s.store.GetSavedScholarship(ctx, gen.GetSavedScholarshipParams{
		UserID:        userID,
		GuideID:       guideID,
		ScholarshipID: scholarshipID,
	})
	if err != nil {
		return SavedScholarshipResponse{}, err
	}

	var sch ScholarshipResult
	if row.ScholarshipID.Valid {
		details, derr := s.getScholarshipDetailsByIDs(ctx, []pgtype.UUID{row.ScholarshipID})
		if derr != nil {
			return SavedScholarshipResponse{}, derr
		}
		sch = details[row.ScholarshipID]
	} else if row.GuideID.Valid {
		details, derr := s.getScholarshipDetails(ctx, []pgtype.UUID{row.GuideID})
		if derr != nil {
			return SavedScholarshipResponse{}, derr
		}
		sch = details[row.GuideID]
	}

	if sch.ID == "" {
		sch = ScholarshipResult{
			GuideID: pgtypeUUIDString(row.GuideID),
			ID:      pgtypeUUIDString(row.ScholarshipID),
		}
		if sch.ID == "" {
			sch.ID = pgtypeUUIDString(row.GuideID)
		}
	}

	return SavedScholarshipResponse{
		ID:               pgtypeUUIDString(row.ID),
		Scholarship:      sch,
		Status:           row.Status,
		Notes:            pgtypeStringRef(row.Notes),
		RemindBeforeDays: row.RemindBeforeDays,
		LastRemindedAt:   pgtypeTimestampString(row.LastRemindedAt),
		CreatedAt:        pgtypeTimestampString(row.CreatedAt),
		UpdatedAt:        pgtypeTimestampString(row.UpdatedAt),
	}, nil
}

// DeleteSavedScholarship removes a scholarship from the tracker. The target
// may be either the canonical projection id or its linked legacy guide id.
func (s *Service) DeleteSavedScholarship(ctx context.Context, userID, targetID pgtype.UUID) error {
	guideID, scholarshipID, err := s.resolveSavedTargetIDs(ctx, targetID)
	if err != nil {
		return err
	}

	return s.store.DeleteSavedScholarship(ctx, gen.DeleteSavedScholarshipParams{
		UserID:        userID,
		GuideID:       guideID,
		ScholarshipID: scholarshipID,
	})
}

// ListLevels returns the canonical "Level of Study" option set defined in
// custom_fields for the guide_scholarship_fields group — the same vocabulary
// the guide create/edit form offers (Rule 16: one canonical option list, not
// distinct raw values). Options are stored as plain strings; value = label.
// Falls back to distinct degree_level values only if the field def is missing.
func (s *Service) ListLevels(ctx context.Context) ([]Option, error) {
	var raw []byte
	err := s.store.pool.Reader.QueryRow(ctx, `
		SELECT cf.options
		FROM custom_fields cf
		JOIN custom_field_groups g ON g.id = cf.group_id
		WHERE g.slug = 'guide_scholarship_fields' AND cf.key = 'level_of_study'`).Scan(&raw)
	if err == nil {
		var opts []string
		if json.Unmarshal(raw, &opts) == nil && len(opts) > 0 {
			out := make([]Option, 0, len(opts))
			for _, o := range opts {
				out = append(out, Option{Value: o, Label: o})
			}
			return out, nil
		}
	}

	const query = `
		SELECT DISTINCT s.degree_level
		FROM scholarships s
		JOIN contents c ON c.id = s.guide_id
		WHERE c.status = 'published' AND c.deleted_at IS NULL
		  AND c.guide_category = 'scholarship'
		  AND s.degree_level IS NOT NULL AND s.degree_level <> ''
		ORDER BY s.degree_level`

	rows, err := s.store.pool.Reader.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("scholarships: list levels: %w", err)
	}
	defer rows.Close()

	out := []Option{}

	for rows.Next() {
		var level string
		if err := rows.Scan(&level); err != nil {
			return nil, fmt.Errorf("scholarships: scan level: %w", err)
		}

		out = append(out, Option{Value: level, Label: level})
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scholarships: iterate levels: %w", err)
	}

	return out, nil
}

// IsSavedScholarship checks whether the user has saved the given scholarship
// target. The id may be either the canonical projection id or its linked
// legacy guide id. Returns false (not an error) when no tracker row exists.
func (s *Service) IsSavedScholarship(ctx context.Context, userID, targetID pgtype.UUID) (bool, error) {
	guideID, scholarshipID, err := s.resolveSavedTargetIDs(ctx, targetID)
	if err != nil {
		return false, err
	}

	_, err = s.store.GetSavedScholarship(ctx, gen.GetSavedScholarshipParams{
		UserID:        userID,
		GuideID:       guideID,
		ScholarshipID: scholarshipID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

// ListSavedScholarships returns a user's saved scholarships as
// SavedScholarshipResponse rows (nested scholarship object). An optional
// targetID filter scopes the list to a single scholarship — used by detail
// pages to check saved state without paging through the tracker. The target
// may be either a scholarships projection id or a legacy contents guide id.
// Projection details are fetched in one batch query plus one batch source
// lookup (no per-row detail fan-out).
func (s *Service) ListSavedScholarships(ctx context.Context, userID pgtype.UUID, status, targetID string, page, limit int) ([]SavedScholarshipResponse, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := safeOffset(page, limit)

	var guideFilter, scholarshipFilter pgtype.UUID
	if targetID != "" {
		var target pgtype.UUID
		if err := target.Scan(targetID); err != nil {
			return nil, 0, fmt.Errorf("scholarships: invalid target_id filter: %w", err)
		}

		var err error
		guideFilter, scholarshipFilter, err = s.resolveSavedTargetIDs(ctx, target)
		if err != nil {
			return nil, 0, err
		}
	}

	rows, err := s.store.ListSavedScholarships(ctx, gen.ListSavedScholarshipsParams{
		UserID:        userID,
		Status:        status,
		GuideID:       guideFilter,
		ScholarshipID: scholarshipFilter,
		PageLimit:     safeInt32(limit),
		PageOffset:    offset,
	})
	if err != nil {
		return nil, 0, err
	}

	total, err := s.store.CountSavedScholarships(ctx, gen.CountSavedScholarshipsParams{
		UserID:        userID,
		Status:        status,
		GuideID:       guideFilter,
		ScholarshipID: scholarshipFilter,
	})
	if err != nil {
		return nil, 0, err
	}

	projectionDetails, err := s.getScholarshipDetailsByIDs(ctx, savedProjectionIDs(rows))
	if err != nil {
		return nil, 0, err
	}

	legacyDetails, err := s.getScholarshipDetails(ctx, savedLegacyGuideIDs(rows))
	if err != nil {
		return nil, 0, err
	}

	out := make([]SavedScholarshipResponse, 0, len(rows))

	for _, row := range rows {
		var sch ScholarshipResult
		var ok bool

		if row.ProjectionID.Valid {
			sch, ok = projectionDetails[row.ProjectionID]
		}
		if !ok && row.EffectiveGuideID.Valid {
			sch, ok = legacyDetails[row.EffectiveGuideID]
		}
		if !ok {
			// Fallback: build a minimal scholarship from the row's joined
			// guide/projection identifiers so a missing detail doesn't drop
			// the saved entry from the tracker list.
			projectionID := row.ProjectionID
			if !projectionID.Valid {
				projectionID = row.ScholarshipID
			}

			effectiveGuideID := row.EffectiveGuideID
			if !effectiveGuideID.Valid {
				effectiveGuideID = row.GuideID
			}

			fallbackID := projectionID
			if !fallbackID.Valid {
				fallbackID = effectiveGuideID
			}

			sch = ScholarshipResult{
				GuideID: pgtypeUUIDString(effectiveGuideID),
				ID:      pgtypeUUIDString(fallbackID),
				Title:   pgtypeStringRef(row.GuideTitle),
				Slug:    pgtypeStringRef(row.GuideSlug),
			}
		}

		out = append(out, SavedScholarshipResponse{
			ID:               pgtypeUUIDString(row.ID),
			Scholarship:      sch,
			Status:           row.Status,
			Notes:            pgtypeStringRef(row.Notes),
			RemindBeforeDays: row.RemindBeforeDays,
			LastRemindedAt:   pgtypeTimestampString(row.LastRemindedAt),
			CreatedAt:        pgtypeTimestampString(row.CreatedAt),
			UpdatedAt:        pgtypeTimestampString(row.UpdatedAt),
		})
	}

	return out, total, nil
}

func savedProjectionIDs(rows []gen.ListSavedScholarshipsRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	seen := make(map[[16]byte]struct{}, len(rows))

	for _, row := range rows {
		if !row.ProjectionID.Valid {
			continue
		}
		if _, ok := seen[row.ProjectionID.Bytes]; ok {
			continue
		}
		seen[row.ProjectionID.Bytes] = struct{}{}
		ids = append(ids, row.ProjectionID)
	}

	return ids
}

func savedLegacyGuideIDs(rows []gen.ListSavedScholarshipsRow) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	seen := make(map[[16]byte]struct{}, len(rows))

	for _, row := range rows {
		// Projection-backed rows are served by getScholarshipDetailsByIDs;
		// this fallback exists for pre-migration guide-only tracker rows.
		if row.ProjectionID.Valid || !row.EffectiveGuideID.Valid {
			continue
		}
		if _, ok := seen[row.EffectiveGuideID.Bytes]; ok {
			continue
		}
		seen[row.EffectiveGuideID.Bytes] = struct{}{}
		ids = append(ids, row.EffectiveGuideID)
	}

	return ids
}

// getScholarshipDetailsByIDs batch-fetches scholarship details keyed by
// projection id. Unlike the public finder detail projection this deliberately
// LEFT JOINs contents and does not require publication: a user must be able
// to see and manage a projection-only row they explicitly saved before the
// Studio has written its editorial wrapper.
func (s *Service) getScholarshipDetailsByIDs(ctx context.Context, scholarshipIDs []pgtype.UUID) (map[pgtype.UUID]ScholarshipResult, error) {
	out := make(map[pgtype.UUID]ScholarshipResult, len(scholarshipIDs))
	if len(scholarshipIDs) == 0 {
		return out, nil
	}

	rows, err := s.store.ListScholarshipDetailsByIDs(ctx, scholarshipIDs)
	if err != nil {
		return nil, err
	}

	var intelIDs []pgtype.UUID

	for _, row := range rows {
		var r ScholarshipResult
		r.ID = pgtypeUUIDString(row.ID)
		r.IntelRecordID = pgtypeUUIDString(row.IntelRecordID)
		r.GuideID = pgtypeUUIDString(row.GuideID)
		r.Title = row.Title
		r.CountrySpaceID = pgtypeUUIDString(row.CountrySpaceID)
		r.FieldsOfStudy = row.FieldsOfStudy

		r.Slug = row.Slug

		if row.MetaDescription != nil && *row.MetaDescription != "" {
			r.Summary = *row.MetaDescription
		} else if row.Description != nil && *row.Description != "" {
			r.Summary = *row.Description
		}

		populateScholarshipResult(
			&r,
			row.Country,
			row.DegreeLevel,
			row.Deadline,
			row.ApplicationUrl,
			row.University,
			row.EligibleCountries,
			[]byte(row.Funding),
			row.Description,
			[]byte(row.FieldValues),
		)
		out[row.ID] = r

		if row.IntelRecordID.Valid {
			intelIDs = append(intelIDs, row.IntelRecordID)
		}
	}

	if len(intelIDs) > 0 {
		srcMap, err := s.store.MapSourcesByRecordIDs(ctx, intelIDs)
		if err == nil {
			for id, r := range out {
				if r.IntelRecordID == "" {
					continue
				}

				if src, ok := srcMap[r.IntelRecordID]; ok {
					r.Source = sourceAttributionFromRow(src)
					out[id] = r
				}
			}
		}
	}

	return out, nil
}

// getScholarshipDetails batch-fetches published scholarship details for the
// given guide IDs — the same projection as GetScholarshipDetail, applied to
// the whole set in one query, plus one batch source-attribution lookup.
func (s *Service) getScholarshipDetails(ctx context.Context, guideIDs []pgtype.UUID) (map[pgtype.UUID]ScholarshipResult, error) {
	out := make(map[pgtype.UUID]ScholarshipResult, len(guideIDs))
	if len(guideIDs) == 0 {
		return out, nil
	}

	const query = `
		SELECT s.id, s.intel_record_id, s.guide_id, s.title, s.slug, c.slug AS guide_slug, c.meta_description,
		       s.country, s.country_space_id, s.degree_level, s.fields_of_study, s.deadline, s.application_url,
		       s.university, s.eligible_countries, s.funding, s.description,
		       (
				   SELECT COALESCE(jsonb_object_agg(cf.key, cfv.value_text), '{}'::jsonb) || COALESCE(c.field_values, '{}'::jsonb)
				   FROM custom_field_values cfv
				   JOIN custom_fields cf ON cf.id = cfv.field_id
				   WHERE cfv.entity_id = c.id AND cfv.entity_type = 'content'
				     AND cf.key IN ('eligibility_criteria','how_to_apply','contact_email','award_amount_usd','is_renewable','provider_institution','countries_eligible','level_of_study','application_deadline','application_link','description')
		       ) AS field_values
		FROM scholarships s
		JOIN contents c ON c.id = s.guide_id
		WHERE s.guide_id = ANY($1)
		  AND c.status = 'published' AND c.deleted_at IS NULL
		  AND c.guide_category = 'scholarship'`

	rows, err := s.store.pool.Reader.Query(ctx, query, guideIDs)
	if err != nil {
		return nil, fmt.Errorf("scholarships: list details: %w", err)
	}
	defer rows.Close()

	var intelIDs []pgtype.UUID

	for rows.Next() {
		var (
			r                 ScholarshipResult
			id                pgtype.UUID
			intelRecordID     pgtype.UUID
			gID               pgtype.UUID
			slug              *string
			guideSlug         *string
			summary           *string
			country           string
			countrySpaceID    pgtype.UUID
			degreeLevel       *string
			fieldsOfStudy     []string
			deadline          pgtype.Date
			applicationURL    *string
			university        *string
			eligibleCountries []string
			funding           []byte
			description       *string
			fieldValues       []byte
		)

		if err := rows.Scan(
			&id, &intelRecordID, &gID, &r.Title, &slug, &guideSlug, &summary,
			&country, &countrySpaceID, &degreeLevel, &fieldsOfStudy, &deadline, &applicationURL,
			&university, &eligibleCountries, &funding, &description, &fieldValues,
		); err != nil {
			return nil, fmt.Errorf("scholarships: scan detail: %w", err)
		}

		r.ID = pgtypeUUIDString(id)
		r.IntelRecordID = pgtypeUUIDString(intelRecordID)
		r.GuideID = pgtypeUUIDString(gID)
		r.CountrySpaceID = pgtypeUUIDString(countrySpaceID)
		r.FieldsOfStudy = fieldsOfStudy

		if slug != nil {
			r.Slug = *slug
		}

		if guideSlug != nil {
			r.GuideSlug = *guideSlug
		}

		if summary != nil && *summary != "" {
			r.Summary = *summary
		} else if description != nil && *description != "" {
			r.Summary = *description
		}

		populateScholarshipResult(&r, country, degreeLevel, deadline, applicationURL, university, eligibleCountries, funding, description, fieldValues)

		out[gID] = r

		if intelRecordID.Valid {
			intelIDs = append(intelIDs, intelRecordID)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("scholarships: iterate details: %w", err)
	}

	if len(intelIDs) > 0 {
		srcMap, err := s.store.MapSourcesByRecordIDs(ctx, intelIDs)
		if err == nil {
			for gID, r := range out {
				if r.IntelRecordID == "" {
					continue
				}

				if src, ok := srcMap[r.IntelRecordID]; ok {
					r.Source = sourceAttributionFromRow(src)
					out[gID] = r
				}
			}
		}
	}

	return out, nil
}

// AdminStats returns aggregate save counts, upcoming-deadline count,
// reminders-sent count, unique-users count, and the per-status
// distribution for the admin panel. Counts use dedicated COUNT(*) queries
// so the aggregates stay correct regardless of page size.
func (s *Service) AdminStats(ctx context.Context) (AdminStats, error) {
	dist, err := s.store.AdminStatusDistribution(ctx)
	if err != nil {
		return AdminStats{}, err
	}

	var total int64
	for _, d := range dist {
		total += d.Count
	}

	upcoming, err := s.store.CountUpcomingDeadlines(ctx)
	if err != nil {
		return AdminStats{}, err
	}

	remindersSent, err := s.store.CountReminderLog(ctx)
	if err != nil {
		return AdminStats{}, err
	}

	uniqueUsers, err := s.store.CountUniqueSaverUsers(ctx)
	if err != nil {
		return AdminStats{}, err
	}

	return AdminStats{
		TotalScholarships: total,
		UpcomingDeadlines: upcoming,
		RemindersSent:     remindersSent,
		UniqueUsers:       uniqueUsers,
		Distribution:      dist,
	}, nil
}

// AdminDeadlines returns the upcoming-deadline report mapped to the
// AdminDeadlineItem shape (id, title, deadline, days_until, status) that
// the admin panel's DeadlineItem contract expects.
func (s *Service) AdminDeadlines(ctx context.Context, page, limit int) ([]AdminDeadlineItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := safeOffset(page, limit)

	rows, err := s.store.AdminUpcomingDeadlines(ctx, gen.AdminScholarshipUpcomingDeadlinesParams{
		PageLimit:  safeInt32(limit),
		PageOffset: offset,
	})
	if err != nil {
		return nil, err
	}

	out := make([]AdminDeadlineItem, 0, len(rows))
	now := time.Now().UTC()

	for _, row := range rows {
		item := AdminDeadlineItem{
			ID:            pgtypeUUIDString(row.ID),
			Title:         row.GuideTitle,
			Deadline:      row.DeadlineValue,
			Status:        row.Status,
			GuideID:       pgtypeUUIDString(row.GuideID),
			ScholarshipID: pgtypeUUIDString(row.ScholarshipID),
			UserID:        pgtypeUUIDString(row.UserID),
			Username:      row.Username,
		}

		if row.DeadlineValue != "" {
			if t, err := time.Parse("2006-01-02", row.DeadlineValue); err == nil {
				days := int(t.Sub(now).Hours() / 24)
				item.DaysUntil = &days
			} else if t, err := time.Parse(time.RFC3339, row.DeadlineValue); err == nil {
				days := int(t.Sub(now).Hours() / 24)
				item.DaysUntil = &days
			}
		}

		out = append(out, item)
	}

	return out, nil
}

// uniqueUserIDsFromDeadlines returns the distinct set of user IDs from a
// deadlines row slice (used for the admin unique-users stat).
func uniqueUserIDsFromDeadlines(rows []gen.AdminScholarshipUpcomingDeadlinesRow) []pgtype.UUID {
	seen := make(map[[16]byte]struct{}, len(rows))
	out := make([]pgtype.UUID, 0, len(rows))

	for _, r := range rows {
		if !r.UserID.Valid {
			continue
		}

		var key [16]byte

		copy(key[:], r.UserID.Bytes[:])

		if _, ok := seen[key]; ok {
			continue
		}

		seen[key] = struct{}{}

		out = append(out, r.UserID)
	}

	return out
}

// pgtypeUUID converts a UUID string to a pgtype.UUID. Invalid input becomes
// an invalid (NULL) pgtype.UUID.
func pgtypeUUID(s string) pgtype.UUID {
	if s == "" {
		return pgtype.UUID{}
	}

	id, err := uuid.Parse(s)
	if err != nil {
		return pgtype.UUID{}
	}

	return pgtype.UUID{Bytes: [16]byte(id), Valid: true}
}

// pgtypeUUIDString returns the canonical string form of a pgtype.UUID,
// or "" when invalid.
func pgtypeUUIDString(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}

	return id.String()
}

// pgtypeStringRef dereferences a *string, returning "" for nil.
func pgtypeStringRef(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}

// pgtypeTimestampString returns the ISO8601 UTC string for a pgtype
// timestamptz, or "" when invalid.
func pgtypeTimestampString(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}

	return t.Time.UTC().Format(time.RFC3339)
}

// AdminStatusDistribution returns the status distribution of saved scholarships.
func (s *Service) AdminStatusDistribution(ctx context.Context) ([]gen.AdminScholarshipStatusDistributionRow, error) {
	return s.store.AdminStatusDistribution(ctx)
}

// AdminTopSaved returns the most-saved scholarships.
func (s *Service) AdminTopSaved(ctx context.Context, page, limit int) ([]gen.AdminScholarshipTopSavedRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := safeOffset(page, limit)

	return s.store.AdminTopSaved(ctx, gen.AdminScholarshipTopSavedParams{
		PageLimit:  safeInt32(limit),
		PageOffset: offset,
	})
}

// AdminUpcomingDeadlines returns upcoming deadline report.
func (s *Service) AdminUpcomingDeadlines(ctx context.Context, page, limit int) ([]gen.AdminScholarshipUpcomingDeadlinesRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := safeOffset(page, limit)

	return s.store.AdminUpcomingDeadlines(ctx, gen.AdminScholarshipUpcomingDeadlinesParams{
		PageLimit:  safeInt32(limit),
		PageOffset: offset,
	})
}

// AdminReminderLog returns the reminder delivery history.
func (s *Service) AdminReminderLog(ctx context.Context, page, limit int) ([]gen.AdminScholarshipReminderLogRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	offset := safeOffset(page, limit)

	return s.store.AdminReminderLog(ctx, gen.AdminScholarshipReminderLogParams{
		PageLimit:  safeInt32(limit),
		PageOffset: offset,
	})
}

// FindNeedingReminders returns saved scholarships needing deadline reminders.
// Called by the scholarship:check_deadlines worker task.
// // The store query returns every saved scholarship with a non-null deadline
// and no recent reminder; this method additionally enforces the
// remind_before_days window so reminders are only dispatched for deadlines
// that are still ahead and within the user's configured lead time. Without
// this filter the daily sweep would notify users about far-future deadlines
// (and re-notify every day), which is notification spam (ADR-073 §3).
func (s *Service) FindNeedingReminders(ctx context.Context, batchLimit int32) ([]gen.FindScholarshipsNeedingRemindersRow, error) {
	rows, err := s.store.FindNeedingReminders(ctx, batchLimit)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	out := make([]gen.FindScholarshipsNeedingRemindersRow, 0, len(rows))

	for _, r := range rows {
		if !withinReminderWindow(r, now) {
			continue
		}

		out = append(out, r)
	}

	return out, nil
}

// withinReminderWindow reports whether a saved scholarship should receive a
// deadline reminder right now: the deadline must be parseable, still ahead,
// and within the user's configured remind_before_days lead time.
func withinReminderWindow(r gen.FindScholarshipsNeedingRemindersRow, now time.Time) bool {
	if r.DeadlineValue == "" {
		return false
	}

	deadline, ok := parseDeadlineValue(r.DeadlineValue)
	if !ok {
		// Unparseable deadline — skip rather than emit a malformed reminder.
		return false
	}

	// Compare by calendar day (UTC) so a deadline later today still counts as
	// "ahead of" now rather than being treated as already passed.
	deadlineDay := time.Date(deadline.Year(), deadline.Month(), deadline.Day(), 0, 0, 0, 0, time.UTC)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	if deadlineDay.Before(today) {
		return false
	}

	windowEnd := today.AddDate(0, 0, int(r.RemindBeforeDays))

	return !deadlineDay.After(windowEnd)
}

// parseDeadlineValue parses an application_deadline custom-field value, which
// is stored as text in either YYYY-MM-DD or RFC3339 form (matching the admin
// deadline report parsing in AdminDeadlines).
func parseDeadlineValue(v string) (time.Time, bool) {
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return t, true
	}

	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, true
	}

	return time.Time{}, false
}

// safeInt32 converts an int to int32, clamping to the int32 range. It
// prevents G115 integer-overflow conversions from untrusted input.
func safeInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}

	if v < math.MinInt32 {
		return math.MinInt32
	}

	return int32(v)
}

// safeOffset computes (page-1)*limit and returns it as an int32, clamping
// page to the largest value that keeps the offset inside the int32 range.
// limit is expected to be positive and already bounded (e.g. <= 100);
// if it is not, it falls back to 20 before the calculation.
func safeOffset(page, limit int) int32 {
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	if page <= 0 {
		page = 1
	}

	maxPage := math.MaxInt32 / limit
	if page > maxPage {
		page = maxPage
	}
	// #nosec G115 -- page and limit are clamped so (page-1)*limit <= math.MaxInt32.
	return int32((page - 1) * limit)
}

// MarkReminderSent updates last_reminded_at for a saved scholarship.
func (s *Service) MarkReminderSent(ctx context.Context, id pgtype.UUID) error {
	return s.store.MarkReminderSent(ctx, id)
}
