package sources

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jedafe/japa/internal/db"
	"github.com/jedafe/japa/internal/db/gen"
)

func strPtr(s string) *string { return &s }

// TestChannelFailureAttemptsPaceScheduling guards the scheduler contract for
// bot walls/access-denied responses: they must not burn consecutive_failures,
// but they must stamp last_crawled_at so a continuously walled channel waits
// for its configured crawl interval instead of remaining due on every
// scheduler tick.
func TestChannelFailureAttemptsPaceScheduling(t *testing.T) {
	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping live Postgres test")
	}

	ctx := t.Context()
	database, err := db.New(ctx, dsn)
	if err != nil {
		t.Skipf("test database unreachable: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	store := NewStore(database)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	src, err := store.Create(ctx, gen.CreateIntelSourceParams{
		Name:               "Wall scheduling " + suffix,
		Domain:             "wall-" + suffix + ".example.test",
		SourceUrl:          "https://wall-" + suffix + ".example.test/",
		Category:           "news",
		SourceType:         "web",
		SourceKind:         "publisher",
		TrustLevel:         3,
		CrawlMethod:        "static",
		CrawlFrequency:     "daily",
		CrawlFrequencyMins: 1440,
		RobotsPolicy:       []byte("{}"),
		ProviderConfig:     []byte("{}"),
		Enabled:            true,
		Status:             "active",
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	t.Cleanup(func() {
		_ = store.Delete(context.Background(), src.ID)
	})

	ch, err := store.CreateChannel(ctx, gen.CreateIntelSourceChannelParams{
		SourceID:           src.ID,
		Label:              "Default",
		EntryUrl:           "https://wall-" + suffix + ".example.test/feed",
		CrawlMethod:        string(CrawlMethodStatic),
		EntityTypes:        []string{"article"},
		Pipeline:           string(PipelineCurate),
		ProviderConfig:     []byte("{}"),
		CrawlFrequencyMins: 1440,
		Enabled:            true,
		Origin:             string(ChannelOriginAdmin),
		RelevanceMode:      string(RelevanceOpen),
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	// Establish a successful crawl, then backdate it so the channel is due.
	if err := store.UpdateChannelCrawlStatus(ctx, gen.UpdateIntelChannelCrawlStatusParams{ID: ch.ID, Success: true}); err != nil {
		t.Fatalf("stamp successful crawl: %v", err)
	}
	if _, err := database.Writer.Exec(ctx,
		`UPDATE intel_source_channels SET last_crawled_at = now() - interval '2 days' WHERE id = $1`, ch.ID); err != nil {
		t.Fatalf("backdate crawl: %v", err)
	}

	due, err := store.ListDueChannels(ctx, 500)
	if err != nil {
		t.Fatalf("list due before wall: %v", err)
	}
	found := false
	for _, row := range due {
		if row.ID == ch.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("backdated channel was not due before wall sighting")
	}

	// A transient upstream fetch failure is also not a content failure, but
	// the upstream fetch was attempted and must pace the schedule once retries
	// exhaust instead of leaving the channel continuously due.
	if err := store.NoteChannelFetchAttemptError(ctx, gen.NoteIntelChannelFetchAttemptErrorParams{
		ID:               ch.ID,
		LastErrorMessage: strPtr("test transient upstream failure"),
	}); err != nil {
		t.Fatalf("note transient fetch failure: %v", err)
	}

	due, err = store.ListDueChannels(ctx, 500)
	if err != nil {
		t.Fatalf("list due after transient failure: %v", err)
	}
	for _, row := range due {
		if row.ID == ch.ID {
			t.Fatal("transiently failing channel remained continuously due after scheduling stamp")
		}
	}

	got, err := store.GetChannel(ctx, ch.ID)
	if err != nil {
		t.Fatalf("reload transiently failing channel: %v", err)
	}
	if got.ConsecutiveFailures != 0 {
		t.Fatalf("consecutive_failures = %d, want 0 for transient failure", got.ConsecutiveFailures)
	}

	// Backdate again so the wall path is exercised from a due state too.
	if _, err := database.Writer.Exec(ctx,
		`UPDATE intel_source_channels SET last_crawled_at = now() - interval '2 days' WHERE id = $1`, ch.ID); err != nil {
		t.Fatalf("backdate crawl before wall: %v", err)
	}

	// The wall is not a content failure, but it is a scheduling attempt.
	if err := store.NoteChannelWall(ctx, ch.ID, "test bot wall", 21600); err != nil {
		t.Fatalf("note wall: %v", err)
	}
	if err := store.NoteChannelWall(ctx, ch.ID, "test bot wall", 21600); err != nil {
		t.Fatalf("note second wall: %v", err)
	}

	got, err = store.GetChannel(ctx, ch.ID)
	if err != nil {
		t.Fatalf("reload walled channel: %v", err)
	}
	if got.ConsecutiveFailures != 0 {
		t.Fatalf("consecutive_failures = %d, want 0 for wall", got.ConsecutiveFailures)
	}
	if got.BlockedReason == nil || *got.BlockedReason != "test bot wall" {
		t.Fatalf("blocked_reason = %v, want test bot wall", got.BlockedReason)
	}
	if got.WallSeenCount != 1 {
		t.Fatalf("wall_seen_count = %d, want one episode despite two sightings", got.WallSeenCount)
	}
	if !got.LastCrawledAt.Valid || time.Since(got.LastCrawledAt.Time) > time.Minute {
		t.Fatalf("last_crawled_at = %v, want fresh wall scheduling stamp", got.LastCrawledAt)
	}

	due, err = store.ListDueChannels(ctx, 500)
	if err != nil {
		t.Fatalf("list due after wall: %v", err)
	}
	for _, row := range due {
		if row.ID == ch.ID {
			t.Fatal("walled channel remained continuously due after wall scheduling stamp")
		}
	}
}
