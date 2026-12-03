package sources

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
)

// Channel store wrappers — thin adapters over the sqlc-generated
// intel_source_channels / intel_inbound_events queries, mirroring store.go:
// every error carries the "sources: <op>: %w" prefix so callers get a
// consistent, traceable error chain. All queries are platform-scoped (the
// post-de-tenant schema has no tenant_id columns), so wrappers take only
// IDs/values.

// CreateChannel inserts a new intel_source_channels row. A
// UNIQUE(source_id, entry_url, entity_types) collision maps to
// errpkg.ErrAlreadyExists.
//
// entity_types, relevance_topics, and relevance_url_patterns are
// text[] NOT NULL DEFAULT '{}' — a nil slice binds SQL NULL, overrides the
// default, and violates the constraint (SQLSTATE 23502). Normalize here so
// direct store callers (not just Service.CreateChannel) insert cleanly.
func (s *Store) CreateChannel(ctx context.Context, arg gen.CreateIntelSourceChannelParams) (Channel, error) {
	if arg.EntityTypes == nil {
		arg.EntityTypes = []string{}
	}

	if arg.RelevanceTopics == nil {
		arg.RelevanceTopics = []string{}
	}

	if arg.RelevanceUrlPatterns == nil {
		arg.RelevanceUrlPatterns = []string{}
	}

	// Webhook (WebSub) channels always carry a signing secret — without one
	// the push endpoint accepts unsigned deliveries from anyone who learns
	// the channel UUID. Provision at create so every path (admin form, probe
	// materialization) lands a signed channel.
	if arg.CrawlMethod == string(CrawlMethodWebhook) {
		arg.ProviderConfig = ensureWebhookSecret(arg.ProviderConfig)
	}

	row, err := s.queries.CreateIntelSourceChannel(ctx, arg)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Channel{}, errpkg.ErrAlreadyExists
		}

		return Channel{}, fmt.Errorf("sources: create channel: %w", err)
	}

	return row, nil
}

// ensureWebhookSecret returns provider_config with a "secret" key set —
// generating a 256-bit random secret when absent. A corrupt document is
// reset to {"secret": ...} rather than failing the create.
func ensureWebhookSecret(providerConfig []byte) []byte {
	cfg := map[string]any{}
	_ = json.Unmarshal(providerConfig, &cfg)

	if s, ok := cfg["secret"].(string); ok && s != "" {
		return providerConfig
	}

	var b [32]byte
	if _, err := rand.Read(b[:]); err == nil {
		cfg["secret"] = hex.EncodeToString(b[:])
	}

	out, err := json.Marshal(cfg)
	if err != nil {
		return providerConfig
	}

	return out
}

// GetChannel fetches a single channel by its primary key.
func (s *Store) GetChannel(ctx context.Context, id ChannelID) (Channel, error) {
	row, err := s.queries.GetIntelSourceChannel(ctx, id)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: get channel: %w", err)
	}

	return row, nil
}

// GetDefaultChannel resolves a source's oldest enabled channel — the legacy
// intel:fetch_source path uses it to delegate to the channel fetcher.
func (s *Store) GetDefaultChannel(ctx context.Context, sourceID SourceID) (Channel, error) {
	row, err := s.queries.GetIntelSourceDefaultChannel(ctx, sourceID)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: get default channel: %w", err)
	}

	return row, nil
}

// ListChannels returns all channels owned by a source, ordered by
// created_at.
func (s *Store) ListChannels(ctx context.Context, sourceID SourceID) ([]Channel, error) {
	rows, err := s.queries.ListIntelSourceChannels(ctx, sourceID)
	if err != nil {
		return nil, fmt.Errorf("sources: list channels: %w", err)
	}

	return rows, nil
}

// ListDueChannels returns up to limit enabled channels whose crawl interval
// has elapsed (or that have never been crawled), oldest-first. The query
// joins intel_sources so channels on disabled/inactive sources are skipped,
// and excludes manual and inbound (email/webhook) methods.
func (s *Store) ListDueChannels(ctx context.Context, limit int32) ([]Channel, error) {
	rows, err := s.queries.ListDueIntelChannels(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("sources: list due channels: %w", err)
	}

	return rows, nil
}

// UpdateChannel edits the scalar fields of a channel (label, entry_url,
// crawl_method, pipeline, provider_config, crawl_frequency_mins, enabled)
// via COALESCE — nil fields are left unchanged. Array columns go through
// UpdateChannelEntityTypes / UpdateChannelRelevance instead. Returns the
// updated row.
func (s *Store) UpdateChannel(ctx context.Context, arg gen.UpdateIntelSourceChannelParams) (Channel, error) {
	row, err := s.queries.UpdateIntelSourceChannel(ctx, arg)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: update channel: %w", err)
	}

	return row, nil
}

// UpdateChannelEntityTypes replaces a channel's entity_types array. Direct
// assignment (not COALESCE) so an empty array is an explicit clear.
func (s *Store) UpdateChannelEntityTypes(ctx context.Context, arg gen.UpdateIntelChannelEntityTypesParams) (Channel, error) {
	row, err := s.queries.UpdateIntelChannelEntityTypes(ctx, arg)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: update channel entity types: %w", err)
	}

	return row, nil
}

// UpdateChannelRelevance replaces a channel's relevance gate fields
// (relevance_mode, relevance_topics, relevance_url_patterns) by direct
// assignment — empty arrays are explicit clears.
func (s *Store) UpdateChannelRelevance(ctx context.Context, arg gen.UpdateIntelChannelRelevanceParams) (Channel, error) {
	row, err := s.queries.UpdateIntelChannelRelevance(ctx, arg)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: update channel relevance: %w", err)
	}

	return row, nil
}

// ListDisabledChannels returns up to limit auto-disabled channels eligible
// for the periodic re-probe sweep (intel:reprobe_dead_channels): channels the
// failure circuit-breakers switched off (consecutive_failures > 0 with a
// stamped last_error_message). Deliberate admin disables carry neither and
// are not touched by the sweep.
func (s *Store) ListDisabledChannels(ctx context.Context, limit int32) ([]Channel, error) {
	rows, err := s.queries.ListDisabledIntelChannels(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("sources: list disabled channels: %w", err)
	}

	return rows, nil
}

// DisableChannelMarked disables a channel with an attribution: the
// consecutive-failures breaker stamps 'circuit_breaker' (eligible for the
// intel:reprobe_dead_channels sweep), the license preflight gate stamps
// 'license'. Operator disables go through UpdateChannelEnabled /
// UpdateChannel and record 'admin'.
func (s *Store) DisableChannelMarked(ctx context.Context, id ChannelID, disabledBy string) error {
	if err := s.queries.DisableIntelChannelMarked(ctx, gen.DisableIntelChannelMarkedParams{
		ID:         id,
		DisabledBy: &disabledBy,
	}); err != nil {
		return fmt.Errorf("sources: disable channel marked: %w", err)
	}

	return nil
}

// UpdateChannelEnabled toggles the enabled flag for a channel.
func (s *Store) UpdateChannelEnabled(ctx context.Context, id ChannelID, enabled bool) error {
	if err := s.queries.UpdateIntelChannelEnabled(ctx, gen.UpdateIntelChannelEnabledParams{
		ID:      id,
		Enabled: enabled,
	}); err != nil {
		return fmt.Errorf("sources: update channel enabled: %w", err)
	}

	return nil
}

// UpdateChannelCrawlStatus records the outcome of a channel crawl attempt:
// on success last_success_at is stamped and consecutive_failures reset; on
// failure last_error_at/message are stamped and the counter incremented.
func (s *Store) UpdateChannelCrawlStatus(ctx context.Context, arg gen.UpdateIntelChannelCrawlStatusParams) error {
	if err := s.queries.UpdateIntelChannelCrawlStatus(ctx, arg); err != nil {
		return fmt.Errorf("sources: update channel crawl status: %w", err)
	}

	return nil
}

// MarkChannelChanged stamps a channel's last_changed_at when detect_changes
// observes a content change — the channel-scoped counterpart of
// MarkLastChanged on the source row.
func (s *Store) MarkChannelChanged(ctx context.Context, id ChannelID) error {
	if err := s.queries.MarkIntelChannelChanged(ctx, id); err != nil {
		return fmt.Errorf("sources: mark channel changed: %w", err)
	}

	return nil
}

// DeleteChannel removes a channel. intel_inbound_events and
// intel_raw_documents references are handled by the FK clauses (CASCADE /
// SET NULL respectively).
func (s *Store) DeleteChannel(ctx context.Context, id ChannelID) error {
	if err := s.queries.DeleteIntelSourceChannel(ctx, id); err != nil {
		return fmt.Errorf("sources: delete channel: %w", err)
	}

	return nil
}

// --- Inbound events ---

// CreateInboundEvent stores a raw push payload delivered to an inbound
// (email/webhook) channel. The content_hash is the idempotency key the
// handler computes before insert.
func (s *Store) CreateInboundEvent(ctx context.Context, arg gen.CreateIntelInboundEventParams) (InboundEvent, error) {
	row, err := s.queries.CreateIntelInboundEvent(ctx, arg)
	if err != nil {
		return InboundEvent{}, fmt.Errorf("sources: create inbound event: %w", err)
	}

	return row, nil
}

// MarkInboundEvent stamps an inbound event's terminal status
// (received|processing → processed|failed|ignored) and sets processed_at.
func (s *Store) MarkInboundEvent(ctx context.Context, arg gen.MarkIntelInboundEventParams) error {
	if err := s.queries.MarkIntelInboundEvent(ctx, arg); err != nil {
		return fmt.Errorf("sources: mark inbound event: %w", err)
	}

	return nil
}

// ClaimInboundEvent is the atomic received → processing mutex the
// intel:inbound_email task takes before materializing a delivery. true =
// this caller won the claim.
func (s *Store) ClaimInboundEvent(ctx context.Context, id pgtype.UUID) (bool, error) {
	n, err := s.queries.ClaimIntelInboundEvent(ctx, id)
	if err != nil {
		return false, fmt.Errorf("sources: claim inbound event: %w", err)
	}

	return n > 0, nil
}

// ReleaseInboundEvent returns a claimed event to 'received' when the
// processing run fails on a transient error and the task is being retried
// — the next attempt must be able to win the claim CAS again (the task
// early-outs on any non-'received' status). No-op unless the event is
// still 'processing', so a concurrently-marked terminal event is safe.
func (s *Store) ReleaseInboundEvent(ctx context.Context, id pgtype.UUID) error {
	if err := s.queries.ReleaseIntelInboundEvent(ctx, id); err != nil {
		return fmt.Errorf("sources: release inbound event: %w", err)
	}

	return nil
}

// PurgeInboundEvents deletes every inbound event whose received_at is
// older than retentionDays — the intel:purge_inbound_events sweep's write.
// Returns the deleted row count.
func (s *Store) PurgeInboundEvents(ctx context.Context, retentionDays int32) (int64, error) {
	n, err := s.queries.PurgeIntelInboundEvents(ctx, retentionDays)
	if err != nil {
		return 0, fmt.Errorf("sources: purge inbound events: %w", err)
	}

	return n, nil
}

// RedriveInboundEvent resets a failed/processing/ignored event back to
// 'received' for re-processing. A 'processing' event only resets once its
// claim is older than stuckSecs — anything fresher is a live worker
// mid-flight. false = terminal-processed, actively claimed, or waiting.
func (s *Store) RedriveInboundEvent(ctx context.Context, id pgtype.UUID, stuckSecs float64) (bool, error) {
	n, err := s.queries.RedriveIntelInboundEvent(ctx, gen.RedriveIntelInboundEventParams{
		ID:   id,
		Secs: stuckSecs,
	})
	if err != nil {
		return false, fmt.Errorf("sources: redrive inbound event: %w", err)
	}

	return n > 0, nil
}

// NoteChannelError flags a non-crawl error on the channel row (e.g. a hub
// denying a WebSub subscription) without touching failure counters.
func (s *Store) NoteChannelError(ctx context.Context, arg gen.NoteIntelChannelErrorParams) error {
	if err := s.queries.NoteIntelChannelError(ctx, arg); err != nil {
		return fmt.Errorf("sources: note channel error: %w", err)
	}

	return nil
}

// NoteChannelFetchAttemptError records a failed upstream fetch attempt while
// preserving the consecutive-failure budget. Unlike NoteChannelError it stamps
// last_crawled_at so transient failures pace the crawl schedule after retry.
func (s *Store) NoteChannelFetchAttemptError(ctx context.Context, arg gen.NoteIntelChannelFetchAttemptErrorParams) error {
	if err := s.queries.NoteIntelChannelFetchAttemptError(ctx, arg); err != nil {
		return fmt.Errorf("sources: note channel fetch attempt error: %w", err)
	}

	return nil
}

// NoteChannelWall stamps a bot-wall sighting on the channel row
// (blocked_reason + last_wall_at + wall_seen_count, mirrored into
// last_error_*). Failure counters are untouched, but last_crawled_at is
// stamped because the walling response was a scheduling attempt. The next
// successful crawl clears blocked_reason; the count remains as history.
func (s *Store) NoteChannelWall(ctx context.Context, id ChannelID, reason string, episodeWindowSecs int32) error {
	if err := s.queries.NoteIntelChannelWall(ctx, gen.NoteIntelChannelWallParams{
		ID:                id,
		BlockedReason:     &reason,
		EpisodeWindowSecs: episodeWindowSecs,
	}); err != nil {
		return fmt.Errorf("sources: note channel wall: %w", err)
	}

	return nil
}

// GetInboundEvent loads one inbound event row — the intel:inbound_email
// task's hand-off read after the HTTP layer persists the delivery.
func (s *Store) GetInboundEvent(ctx context.Context, id pgtype.UUID) (InboundEvent, error) {
	row, err := s.queries.GetIntelInboundEvent(ctx, id)
	if err != nil {
		return InboundEvent{}, fmt.Errorf("sources: get inbound event: %w", err)
	}

	return row, nil
}

// GetEmailChannelByAddress resolves an inbound delivery's recipient to the
// enabled email channel carrying it in provider_config.inbound_address
// (Phase 3 inbound routing). pgx.ErrNoRows = no such channel.
func (s *Store) GetEmailChannelByAddress(ctx context.Context, address string) (Channel, error) {
	row, err := s.queries.GetIntelEmailChannelByAddress(ctx, address)
	if err != nil {
		return Channel{}, fmt.Errorf("sources: get email channel by address: %w", err)
	}

	return row, nil
}

// UpdateSourceProbe stores a probe run's results on the parent source row
// (probe_report JSON + flattened detected_methods + last_probed_at).
func (s *Store) UpdateSourceProbe(ctx context.Context, arg gen.UpdateIntelSourceProbeParams) error {
	if err := s.queries.UpdateIntelSourceProbe(ctx, arg); err != nil {
		return fmt.Errorf("sources: update source probe: %w", err)
	}

	return nil
}
