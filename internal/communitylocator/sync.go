// Package communitylocator — sync.go implements the OGA9 federation sync
// (ADR-141 phase 1): push intake verification + receipt handling, pull sync
// against the OGA9 public directory, and the reconcile sweep.
//
// Contract facts (verified against oga9/internal/integrations):
//   - push payload is only {"org_id","trigger"} — a ping, Bearer-authenticated;
//     the pull is the canonical data path and push merely triggers refreshes
//   - directory list shape: (id, name, slug, org_type, country_code, city);
//     detail adds maturity_level/member_count
//   - org_type mapping is lossy; the OGA9-native type is preserved in
//     sync_meta.oga9_org_type (§101 sync data-mapping contract)
//
// Ref: japaconnect-engineering/adr/ADR-141-oga9-community-locator-integration.md
//
//	japaconnect-engineering/sections/101-diaspora-community-locator.md
package communitylocator

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// Sync ownership values (migration 001252).
const (
	SyncSourceNative = "native"
	SyncSourceOGA9   = "oga9"
)

// Asynq task names — registered in .jeos/sections/11-job-queue-asynq.md and
// conventions/asynq-tasks.md before use (Rule 7).
const (
	TaskOGA9PullSync    = "integrations:oga9_locator_pull"
	TaskOGA9ProcessPing = "integrations:oga9_process_ping"
)

// DirectoryOrg is one entry of the OGA9 public directory read. The shape is
// OGA9's contract (oga9 db/queries ListPublicOrgs / PublicOrgBySlug) — fields
// absent from the wire stay zero-valued and are simply never synced.
type DirectoryOrg struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	OrgType     string `json:"org_type"`
	CountryCode string `json:"country_code"`
	City        string `json:"city"`
	MemberCount int    `json:"member_count"`
}

// SecretResolver resolves a pairing credential reference to the shared secret.
// The secret itself never lives in the database — the reference is resolved
// through whatever secrets backend the deployment wires. Nil resolver means
// verification always fails closed (correct pre-pairing behaviour: nothing is
// paired, so every push is rejected).
type SecretResolver func(ctx context.Context, ref string) (string, error)

// PushPing is the OGA9 push payload — a notification, not data.
type PushPing struct {
	OrgID   string `json:"org_id"`
	Trigger string `json:"trigger"`
}

// SyncService orchestrates pull sync, reconcile, and push intake for the
// OGA9 federation. It is deliberately separate from Service so the sync
// surface can evolve independently of the user-facing locator API.
type SyncService struct {
	store    *Store
	settings interface {
		GetSetting(ctx context.Context, key string) (string, error)
	}
	httpClient *http.Client
	resolver   SecretResolver
	enqueue    func(taskType string, payload []byte) error // nil disables ping fan-out
	logger     *slog.Logger
}

// NewSyncService wires the federation sync service. settings may be nil in
// tests — pull sync then no-ops because the directory base URL is empty.
func NewSyncService(store *Store, settings interface {
	GetSetting(ctx context.Context, key string) (string, error)
}, resolver SecretResolver, enqueue func(taskType string, payload []byte) error, logger *slog.Logger) *SyncService {
	if logger == nil {
		logger = slog.Default()
	}
	return &SyncService{
		store:      store,
		settings:   settings,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		resolver:   resolver,
		enqueue:    enqueue,
		logger:     logger,
	}
}

// ---------- org_type mapping (§101 sync data-mapping contract) ----------

// mapOrgType maps the OGA9 org taxonomy onto the locator's. The mapping is
// deliberately lossy — the native type survives in sync_meta so the taxonomy
// question can be revisited without data loss.
func mapOrgType(oga9Type string) string {
	switch strings.ToLower(strings.TrimSpace(oga9Type)) {
	case "union", "professional_body":
		return OrgTypeProfessionalNetwork
	case "alumni", "club", "association", "cooperative":
		return OrgTypeCulturalAssociation
	default:
		return OrgTypeOther
	}
}

// ---------- pull sync ----------

// PullResult summarises one pull-sync run for logs and operator visibility.
type PullResult struct {
	Fetched    int `json:"fetched"`
	Upserted   int `json:"upserted"`
	Skipped    int `json:"skipped"`
	Archived   int `json:"archived"`
	Reappeared int `json:"reappeared"`
}

// PullSync fetches the OGA9 public directory and upserts synced rows keyed on
// oga9_org_id, then runs the reconcile sweep: rows missing from the directory
// accumulate sync_missing_count and archive at the configured threshold —
// never delete (§101 contract). Empty base URL disables pull entirely.
func (s *SyncService) PullSync(ctx context.Context) (*PullResult, error) {
	base, err := s.setting(ctx, "oga9.directory_base_url")
	if err != nil {
		return nil, err
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return &PullResult{}, nil // disabled — not an error
	}
	threshold := 3
	if v, err := s.setting(ctx, "oga9.sync.archive_after_misses"); err == nil {
		if n, cerr := parsePositiveInt(v); cerr == nil {
			threshold = n
		}
	}

	orgs, complete, err := s.fetchDirectory(ctx, base)
	if err != nil {
		return nil, fmt.Errorf("oga9 pull: %w", err)
	}
	res := &PullResult{Fetched: len(orgs)}
	seen := make(map[string]bool, len(orgs))

	for _, o := range orgs {
		seen[o.ID] = true
		ok, err := s.upsertSyncedOrg(ctx, o)
		if err != nil {
			s.logger.Warn("oga9 pull: upsert failed", "org", o.Slug, "error", err)
			res.Skipped++
			continue
		}
		if ok {
			res.Upserted++
		} else {
			res.Skipped++
		}
	}

	if !complete {
		// Review finding F2: truncated directory data must NEVER drive the
		// reconcile sweep — orgs missing only because the read was incomplete
		// would accumulate misses and archive despite existing in OGA9.
		s.logger.Warn("oga9 pull: directory read truncated — skipping reconcile this sweep",
			"fetched", res.Fetched)
		return res, nil
	}
	arch, reapp, err := s.reconcile(ctx, seen, threshold)
	if err != nil {
		return res, fmt.Errorf("oga9 reconcile: %w", err)
	}
	res.Archived, res.Reappeared = arch, reapp
	return res, nil
}

// fetchDirectory pages the public directory with keyset cursors — the real
// pagination contract implemented OGA9-side (§23). Response shape:
// {"data":{"items":[...],"next_cursor":"…"}}; an empty next_cursor marks the
// final page. complete=false signals truncation — the caller must never
// reconcile against it. Defenses retained against older/misbehaving
// deployments: id dedupe, zero-new-id termination, and a hard page cap.
func (s *SyncService) fetchDirectory(ctx context.Context, base string) (orgs []DirectoryOrg, complete bool, err error) {
	const pageSize = 100
	const maxPages = 200 // 20k orgs — far beyond any realistic federation size
	seen := make(map[string]bool)
	var all []DirectoryOrg
	cursor := ""

	for page := 0; page < maxPages; page++ {
		url := fmt.Sprintf("%s/api/v1/directory/organizations?limit=%d", base, pageSize)
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, false, err
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			return nil, false, err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return nil, false, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, false, fmt.Errorf("directory read: status %d", resp.StatusCode)
		}

		rows, next, cursored, ok := parseDirectoryPage(body)
		if !ok {
			return nil, false, fmt.Errorf("directory read: undecodable page %d", page)
		}

		newInPage := 0
		for _, o := range rows {
			if o.ID == "" || seen[o.ID] {
				continue
			}
			seen[o.ID] = true
			all = append(all, o)
			newInPage++
		}

		if next == "" {
			// No further cursor. A cursored-shape page is authoritative —
			// including a legitimately empty final page when the total is an
			// exact multiple of the page size. Legacy shapes end data only on
			// a short page; a full legacy page is ambiguous — truncated.
			return all, cursored || len(rows) < pageSize, nil
		}
		if newInPage == 0 && cursor != "" {
			// The cursor advanced nothing — misbehaving deployment. Stop
			// rather than spin; data is suspect.
			return all, false, nil
		}
		cursor = next
	}
	return all, false, nil
}

// parseDirectoryPage tolerates the current cursored shape plus the legacy
// shapes of pre-pagination deployments, so a mixed-version rollout never
// hard-breaks the sweep. cursored reports the authoritative keyset shape;
// ok=false means undecodable.
func parseDirectoryPage(body []byte) (rows []DirectoryOrg, nextCursor string, cursored, ok bool) {
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err == nil && len(env.Data) > 0 {
		var shaped struct {
			Items      []DirectoryOrg `json:"items"`
			NextCursor string         `json:"next_cursor"`
		}
		if err := json.Unmarshal(env.Data, &shaped); err == nil && shaped.Items != nil {
			return shaped.Items, shaped.NextCursor, true, true
		}
		var legacy []DirectoryOrg
		if err := json.Unmarshal(env.Data, &legacy); err == nil {
			return legacy, "", false, true
		}
	}
	var bare []DirectoryOrg
	if err := json.Unmarshal(body, &bare); err == nil {
		return bare, "", false, true
	}
	return nil, "", false, false
}

// upsertSyncedOrg maps and upserts one directory org. Returns false when the
// org cannot be located (unresolvable destination country — never create
// half-located rows, §101 contract).
func (s *SyncService) upsertSyncedOrg(ctx context.Context, o DirectoryOrg) (bool, error) {
	orgUUID := parseUUID(o.ID)
	if !orgUUID.Valid {
		return false, fmt.Errorf("invalid org id %q", o.ID)
	}
	destID, err := s.store.spaceIDByGeoCode(ctx, strings.ToUpper(strings.TrimSpace(o.CountryCode)))
	if err != nil {
		return false, err
	}
	if !destID.Valid {
		return false, nil // unresolvable destination — skip, never half-locate
	}
	var cityID pgtype.UUID
	if strings.TrimSpace(o.City) != "" {
		cityID, _ = s.store.citySpaceByName(ctx, destID, o.City) // best-effort
	}
	meta, _ := json.Marshal(map[string]any{
		"oga9_org_type": o.OrgType,
		"member_count":  o.MemberCount,
	})
	return true, s.store.upsertSyncedOrg(ctx, syncedOrgWrite{
		Oga9OrgID: orgUUID,
		Name:      o.Name,
		Slug:      o.Slug + "-oga9",
		OrgType:   mapOrgType(o.OrgType),
		DestID:    destID,
		CityID:    cityID,
		Oga9Slug:  o.Slug,
		SyncMeta:  meta,
	})
}

// reconcile archives synced rows that have vanished from the directory for
// threshold consecutive sweeps, and resets the missing count on rows that
// reappear. Reappearing archived rows stay archived — republication is an
// operator decision, never silent (§101 contract).
func (s *SyncService) reconcile(ctx context.Context, seen map[string]bool, threshold int) (archived, reappeared int, err error) {
	rows, err := s.store.listSyncedOrgs(ctx)
	if err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		key := uuidString(r.Oga9OrgID)
		if seen[key] {
			if r.SyncMissingCount > 0 {
				if err := s.store.resetMissingCount(ctx, r.ID); err == nil {
					reappeared++
				}
			}
			continue
		}
		count, err := s.store.incrementMissingCount(ctx, r.ID)
		if err != nil {
			s.logger.Warn("oga9 reconcile: increment failed", "row", uuidString(r.ID), "error", err)
			continue
		}
		if count >= threshold && r.Status == StatusPublished {
			if err := s.store.archiveSyncedOrg(ctx, r.ID); err == nil {
				archived++
			}
		}
	}
	return archived, reappeared, nil
}

// ---------- push intake ----------

// IntakeOutcome is the intake verdict — persisted on the receipt either way.
type IntakeOutcome struct {
	Accepted bool
	Reason   string
}

// HandlePush implements the verify→persist→enqueue→return-fast intake shape
// (ADR-141). It never blocks on the refresh itself — acceptance means the
// receipt is durable and the processing task is queued.
func (s *SyncService) HandlePush(ctx context.Context, bearerToken string, raw []byte) IntakeOutcome {
	var ping PushPing
	if err := json.Unmarshal(raw, &ping); err != nil || parseUUID(ping.OrgID).Valid == false {
		s.persistReceipt(ctx, pgtype.UUID{}, pgtype.UUID{}, raw, false)
		return IntakeOutcome{Reason: "malformed_payload"}
	}
	claimed := parseUUID(ping.OrgID)

	row, err := s.store.syncedOrgByOga9ID(ctx, claimed)
	if err != nil || !row.ID.Valid {
		s.persistReceipt(ctx, claimed, pgtype.UUID{}, raw, false)
		return IntakeOutcome{Reason: "unknown_org"}
	}

	ok := false
	if row.PairingCredentialRef != "" && s.resolver != nil && bearerToken != "" {
		if secret, rerr := s.resolver(ctx, row.PairingCredentialRef); rerr == nil && secret != "" {
			ok = subtle.ConstantTimeCompare([]byte(secret), []byte(bearerToken)) == 1
		}
	}
	s.persistReceipt(ctx, claimed, row.ID, raw, ok)
	if !ok {
		return IntakeOutcome{Reason: "unauthorized"}
	}
	// Round-trip proof (ADR-141 §3): the first verified push demonstrates the
	// admin completed the OGA9-side connector configuration.
	if err := s.store.stampPairingVerified(ctx, row.ID); err != nil {
		s.logger.Warn("oga9 push: pairing verification stamp failed", "error", err)
	}

	if s.enqueue != nil {
		payload, _ := json.Marshal(map[string]string{"org_id": ping.OrgID, "trigger": ping.Trigger})
		if err := s.enqueue(TaskOGA9ProcessPing, payload); err != nil {
			s.logger.Warn("oga9 push: enqueue failed — receipt is durable, next pull covers it", "error", err)
		}
	}
	return IntakeOutcome{Accepted: true}
}

func (s *SyncService) persistReceipt(ctx context.Context, claimed, paired pgtype.UUID, raw []byte, ok bool) {
	if err := s.store.insertReceipt(ctx, claimed, paired, raw, ok); err != nil {
		s.logger.Warn("oga9 push: receipt persist failed", "error", err)
	}
}

// EnvSecretResolver resolves credential references of the form env:NAME from
// the process environment. It exists so operators can pair orgs manually
// (direct SQL + env var) before the phase-2 pairing ceremony ships — the
// secret still never touches the database. References in any other form fail
// closed.
func EnvSecretResolver() SecretResolver {
	return func(_ context.Context, ref string) (string, error) {
		name, ok := strings.CutPrefix(ref, "env:")
		if !ok || name == "" {
			return "", fmt.Errorf("unresolvable credential reference")
		}
		v := os.Getenv(name)
		if v == "" {
			return "", fmt.Errorf("credential reference resolves to empty secret")
		}
		return v, nil
	}
}

// ---------- helpers ----------

func (s *SyncService) setting(ctx context.Context, key string) (string, error) {
	if s.settings == nil {
		return "", nil
	}
	v, err := s.settings.GetSetting(ctx, key)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return v, nil
}

func parsePositiveInt(v string) (int, error) {
	var n int
	_, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &n)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("not a positive int")
	}
	return n, nil
}

func parseUUID(s string) pgtype.UUID {
	var u pgtype.UUID
	_ = u.Scan(strings.TrimSpace(s))
	return u
}

func uuidString(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	b, _ := u.Value()
	if s, ok := b.(string); ok {
		return s
	}
	return fmt.Sprintf("%x", u.Bytes[:])
}
