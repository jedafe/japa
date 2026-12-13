// Package trending — background processor for computing trending snapshots.
// // The Processor computes velocity-based trending scores for content, tags,
// spaces, and users using raw SQL. It runs as an Asynq periodic task.
package trending

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/config"
	"github.com/jedafe/japa/internal/db"

	"github.com/jedafe/japa/internal/db/gen"
)

// trendingWindows defines the time windows for trending computation.
// Expiry durations are defaults; BUG-016 makes them configurable via
// system_settings (trending.expiry.<window>_hours).
var trendingWindows = []struct {
	Name        string
	ExpiryHours int
}{
	{"24h", 2},
	{"7d", 8},
	{"30d", 32},
}

// scoringConfig holds the configurable trending scoring parameters read from
// system_settings (BUG-016, Rule 3). Defaults match the original hardcoded
// values so behaviour is unchanged when settings are absent.
type scoringConfig struct {
	// Content/User velocity weights (BUG-002: HN gravity formula).
	ViewsWeight     float64
	CommentsWeight  float64
	VotesWeight     float64
	BookmarksWeight float64
	SharesWeight    float64
	Gravity         float64 // HN gravity exponent (default 1.8, ADR-032)

	// Tag trending weights.
	TagFollowerWeight float64
	TagContentWeight  float64

	// Space trending weights.
	SpaceMemberWeight float64
	SpacePostWeight   float64
	SpaceRecentWeight float64

	// Expiry durations (hours) per window.
	Expiry24hHours int
	Expiry7dHours  int
	Expiry30dHours int
}

// defaultScoringConfig returns the default scoring configuration matching the
// original hardcoded values.
func defaultScoringConfig() scoringConfig {
	return scoringConfig{
		ViewsWeight:       1.0,
		CommentsWeight:    5.0,
		VotesWeight:       10.0,
		BookmarksWeight:   3.0,
		SharesWeight:      8.0,
		Gravity:           1.8,
		TagFollowerWeight: 1.0,
		TagContentWeight:  3.0,
		SpaceMemberWeight: 1.0,
		SpacePostWeight:   2.0,
		SpaceRecentWeight: 5.0,
		Expiry24hHours:    2,
		Expiry7dHours:     8,
		Expiry30dHours:    32,
	}
}

// loadScoringConfig reads the scoring configuration from system_settings,
// falling back to defaults when keys are unset (BUG-016, Rule 3).
func (p *Processor) loadScoringConfig(ctx context.Context) scoringConfig {
	sc := defaultScoringConfig()
	if p.settings == nil {
		return sc
	}

	sc.ViewsWeight = p.settings.GetFloatOr(ctx, "trending.weight.views", sc.ViewsWeight)
	sc.CommentsWeight = p.settings.GetFloatOr(ctx, "trending.weight.comments", sc.CommentsWeight)
	sc.VotesWeight = p.settings.GetFloatOr(ctx, "trending.weight.votes", sc.VotesWeight)
	sc.BookmarksWeight = p.settings.GetFloatOr(ctx, "trending.weight.bookmarks", sc.BookmarksWeight)
	sc.SharesWeight = p.settings.GetFloatOr(ctx, "trending.weight.shares", sc.SharesWeight)
	sc.Gravity = p.settings.GetFloatOr(ctx, "trending.gravity", sc.Gravity)
	sc.TagFollowerWeight = p.settings.GetFloatOr(ctx, "trending.weight.tag_follower", sc.TagFollowerWeight)
	sc.TagContentWeight = p.settings.GetFloatOr(ctx, "trending.weight.tag_content", sc.TagContentWeight)
	sc.SpaceMemberWeight = p.settings.GetFloatOr(ctx, "trending.weight.space_member", sc.SpaceMemberWeight)
	sc.SpacePostWeight = p.settings.GetFloatOr(ctx, "trending.weight.space_post", sc.SpacePostWeight)
	sc.SpaceRecentWeight = p.settings.GetFloatOr(ctx, "trending.weight.space_recent", sc.SpaceRecentWeight)
	sc.Expiry24hHours = p.settings.GetIntOr(ctx, "trending.expiry.24h_hours", sc.Expiry24hHours)
	sc.Expiry7dHours = p.settings.GetIntOr(ctx, "trending.expiry.7d_hours", sc.Expiry7dHours)
	sc.Expiry30dHours = p.settings.GetIntOr(ctx, "trending.expiry.30d_hours", sc.Expiry30dHours)

	return sc
}

// expiryForWindow returns the expiry duration for the given window name.
func (sc scoringConfig) expiryForWindow(window string) time.Duration {
	hours := sc.Expiry24hHours

	switch window {
	case "7d":
		hours = sc.Expiry7dHours
	case "30d":
		hours = sc.Expiry30dHours
	}

	return time.Duration(hours) * time.Hour
}

// Processor computes trending snapshots for all platforms.
type Processor struct {
	db       *db.DB
	logger   *slog.Logger
	settings *config.Settings // nil → use defaults (BUG-016)
}

// NewProcessor creates a Processor backed by the given database.
func NewProcessor(database *db.DB, logger *slog.Logger) *Processor {
	return &Processor{db: database, logger: logger}
}

// SetSettings injects the system settings service for configurable scoring
// weights and expiry durations (BUG-016, Rule 3).
func (p *Processor) SetSettings(s *config.Settings) {
	p.settings = s
}

// ComputeTrending recomputes trending snapshots.
// It deletes expired snapshots, then computes velocity-based
// scores for content, tags, spaces, and users across three time windows.
// BUG-001: computes both global (NULL geo_code) and per-country snapshots so
// that geo-filtered reads (ADR-064) return results.
func (p *Processor) ComputeTrending(ctx context.Context) error {
	start := time.Now()

	p.logger.Info("trending: compute_trending starting")

	totalSnapshots, err := p.computeForPlatform(ctx)
	if err != nil {
		p.logger.Error("trending: failed", "error", err)
		return err
	}

	p.logger.Info("trending: compute_trending complete",
		"snapshots", totalSnapshots,
		"elapsed", time.Since(start).String())

	return nil
}

// ComputeSuggestions is a no-op. Suggestions are computed on-demand via SQL
// queries (GetSuggestedUsers, GetSuggestedSpaces, GetSuggestedTags) and do
// not require pre-computation.
func (p *Processor) ComputeSuggestions(_ context.Context) error {
	p.logger.Info("trending: compute_suggestions is a no-op (computed on-demand)")
	return nil
}

// computeForPlatform deletes expired snapshots and computes new ones.
// BUG-001: computes both global (NULL geo_code) and per-country snapshots.
func (p *Processor) computeForPlatform(ctx context.Context) (int64, error) {
	sc := p.loadScoringConfig(ctx)

	// Delete expired snapshots for this platform.
	if err := gen.New(p.db.Writer).DeleteExpiredTrendingSnapshots(ctx); err != nil {
		return 0, fmt.Errorf("deleting expired snapshots: %w", err)
	}

	// Gather active geo scopes — restricted to country codes that
	// actually have published content (resolved via the content→space chain,
	// same rollup as the feed's geo proximity). Using every spaces.geo_code
	// fans out to ~2000 seeded world geos and writes N duplicate snapshot rows
	// per entity per geo — on a populated DB that is millions of rows per run.
	geoRows, err := gen.New(p.db.Writer).ListTrendingGeoScopes(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing geo scopes: %w", err)
	}

	geoCodes := make([]string, 0, len(geoRows))
	for _, gc := range geoRows {
		geoCodes = append(geoCodes, gc)
	}

	// Compute snapshots for global (NULL geo_code) + each geo scope.
	// nil → NULL in pgx, string → the country code.
	geoScopes := make([]any, 0, 1+len(geoCodes))
	geoScopes = append(geoScopes, nil) // global first

	for _, gc := range geoCodes {
		geoScopes = append(geoScopes, gc)
	}

	var total int64

	var errs []error

	// Error isolation: a failure in one entity type must not abort the
	// remaining types — otherwise a single broken query (e.g. a renamed
	// table) leaves tags/spaces/users permanently empty.
	for _, w := range trendingWindows {
		expiresAt := time.Now().Add(sc.expiryForWindow(w.Name))

		for _, geoScope := range geoScopes {
			contentN, err := p.computeContentTrending(ctx, w.Name, expiresAt, geoScope, sc)
			if err != nil {
				errs = append(errs, fmt.Errorf("content trending (%s, geo=%v): %w", w.Name, geoScope, err))
			} else {
				total += contentN
			}

			tagN, err := p.computeTagTrending(ctx, w.Name, expiresAt, geoScope, sc)
			if err != nil {
				errs = append(errs, fmt.Errorf("tag trending (%s, geo=%v): %w", w.Name, geoScope, err))
			} else {
				total += tagN
			}

			spaceN, err := p.computeSpaceTrending(ctx, w.Name, expiresAt, geoScope, sc)
			if err != nil {
				errs = append(errs, fmt.Errorf("space trending (%s, geo=%v): %w", w.Name, geoScope, err))
			} else {
				total += spaceN
			}

			userN, err := p.computeUserTrending(ctx, w.Name, expiresAt, geoScope, sc)
			if err != nil {
				errs = append(errs, fmt.Errorf("user trending (%s, geo=%v): %w", w.Name, geoScope, err))
			} else {
				total += userN
			}
		}
	}

	return total, errors.Join(errs...)
}

// computeContentTrending computes velocity scores for published content.
// BUG-002: uses the Section 32 HN gravity formula:
// //	velocity = engagement / (hours_old + 2)^gravity
// // where gravity comes from system_settings (default 1.8, ADR-032).
// BUG-001: geoScope is nil for global or a country code string for geo-scoped.
// BUG-016: weights are configurable via system_settings.
// trendingGeoParam adapts the geoScope any — nil maps to NULL (the global
// list), a string to the country code — exactly the pgx passthrough
// semantics the positional contract documented.
func trendingGeoParam(geoScope any) *string {
	if geoScope == nil {
		return nil
	}
	if gs, ok := geoScope.(string); ok {
		return &gs
	}
	return nil
}

func trendingTs(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func (p *Processor) computeContentTrending(ctx context.Context, window string, expiresAt time.Time, geoScope any, sc scoringConfig) (int64, error) {
	interval := windowInterval(window)

	result, err := gen.New(p.db.Writer).ComputeContentTrending(ctx, gen.ComputeContentTrendingParams{
		Window:    window,
		ExpiresAt: trendingTs(expiresAt),
		Column3:   interval,
		Column4:   sc.ViewsWeight,
		Column5:   sc.CommentsWeight,
		Column6:   sc.VotesWeight,
		Column7:   sc.BookmarksWeight,
		Column8:   sc.SharesWeight,
		Column9:   sc.Gravity,
		GeoCode:   trendingGeoParam(geoScope),
	})
	if err != nil {
		return 0, fmt.Errorf("upserting content trending: %w", err)
	}

	return result, nil
}

// computeTagTrending computes trending tags by follower count and recent usage.
// BUG-001: geoScope is nil for global or a country code string for geo-scoped.
// BUG-016: weights are configurable via system_settings.
func (p *Processor) computeTagTrending(ctx context.Context, window string, expiresAt time.Time, geoScope any, sc scoringConfig) (int64, error) {
	interval := windowInterval(window)

	result, err := gen.New(p.db.Writer).ComputeTagTrending(ctx, gen.ComputeTagTrendingParams{
		Window:    window,
		ExpiresAt: trendingTs(expiresAt),
		Column3:   interval,
		Column4:   sc.TagFollowerWeight,
		Column5:   sc.TagContentWeight,
		GeoCode:   trendingGeoParam(geoScope),
	})
	if err != nil {
		return 0, fmt.Errorf("upserting tag trending: %w", err)
	}

	return result, nil
}

// computeSpaceTrending computes trending spaces by member count and recent post activity.
// BUG-001: geoScope is nil for global or a country code string for geo-scoped.
// BUG-016: weights are configurable via system_settings.
func (p *Processor) computeSpaceTrending(ctx context.Context, window string, expiresAt time.Time, geoScope any, sc scoringConfig) (int64, error) {
	interval := windowInterval(window)

	result, err := gen.New(p.db.Writer).ComputeSpaceTrending(ctx, gen.ComputeSpaceTrendingParams{
		Window:    window,
		ExpiresAt: trendingTs(expiresAt),
		Column3:   interval,
		Column4:   sc.SpaceMemberWeight,
		Column5:   sc.SpacePostWeight,
		Column6:   sc.SpaceRecentWeight,
		GeoCode:   trendingGeoParam(geoScope),
	})
	if err != nil {
		return 0, fmt.Errorf("upserting space trending: %w", err)
	}

	return result, nil
}

// computeUserTrending computes trending users by content engagement in the window.
// BUG-002: uses the Section 32 HN gravity formula.
// BUG-001: geoScope is nil for global or a country code string for geo-scoped.
// BUG-016: weights are configurable via system_settings.
func (p *Processor) computeUserTrending(ctx context.Context, window string, expiresAt time.Time, geoScope any, sc scoringConfig) (int64, error) {
	interval := windowInterval(window)

	result, err := gen.New(p.db.Writer).ComputeUserTrending(ctx, gen.ComputeUserTrendingParams{
		Window:    window,
		ExpiresAt: trendingTs(expiresAt),
		Column3:   interval,
		Column4:   sc.ViewsWeight,
		Column5:   sc.CommentsWeight,
		Column6:   sc.VotesWeight,
		Column7:   sc.BookmarksWeight,
		Column8:   sc.SharesWeight,
		Column9:   sc.Gravity,
		GeoCode:   trendingGeoParam(geoScope),
	})
	if err != nil {
		return 0, fmt.Errorf("upserting user trending: %w", err)
	}

	return result, nil
}

// windowInterval maps a window name to a PostgreSQL interval string.
func windowInterval(window string) string {
	switch window {
	case "7d":
		return "7 days"
	case "30d":
		return "30 days"
	default:
		return "24 hours"
	}
}
