package newsletter

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jedafe/japa/internal/db"
	gen "github.com/jedafe/japa/internal/db/gen"
)

// Regression coverage for migration 001356 (§62 scoped one-click
// unsubscribe, email-audit E-23): redemption must flip only the token's
// stream flag, the master status flips only when nothing remains, and a
// fresh signup on a both-off row must re-enable the streams.
func scopeTestDB(t *testing.T) *db.DB {
	t.Helper()

	dsn := os.Getenv("JC_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("JC_TEST_DATABASE_URL not set — skipping DB integration test")
	}

	d, err := db.New(context.Background(), dsn)
	if err != nil {
		t.Skipf("cannot connect to test DB: %v", err)
	}

	t.Cleanup(func() { d.Writer.Close(); d.Reader.Close() })

	return d
}

func scopeFixture(ctx context.Context, t *testing.T, d *db.DB) gen.NewsletterSubscriber {
	t.Helper()

	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	email := "scopetest_" + suffix + "@test.dev"

	sub, err := gen.New(d.Writer).Subscribe(ctx, gen.SubscribeParams{
		Email:  email,
		Source: "api",
	})
	if err != nil {
		t.Fatalf("inserting subscriber: %v", err)
	}

	t.Cleanup(func() {
		_, _ = d.Writer.Exec(ctx, `DELETE FROM newsletter_unsubscribe_tokens WHERE subscriber_id = $1`, sub.ID)
		_, _ = d.Writer.Exec(ctx, `DELETE FROM newsletter_subscribers WHERE id = $1`, sub.ID)
	})

	return sub
}

const (
	scopeDigest   = "digest"
	scopeCampaign = "campaign"
)

func TestUnsubscribeScopedDigestKeepsCampaign(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)

	updated, err := gen.New(d.Writer).UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{
		Scope: scopeDigest,
		ID:    sub.ID,
	})
	if err != nil {
		t.Fatalf("scoped unsubscribe: %v", err)
	}

	if updated.DigestEnabled {
		t.Error("digest_enabled = true after digest-scope redemption, want false")
	}

	if !updated.CampaignEnabled {
		t.Error("campaign_enabled = false after digest-scope redemption, want true (other stream untouched)")
	}

	if updated.Status == StatusUnsubscribed {
		t.Error("status flipped to unsubscribed with campaign stream still enabled — over-unsubscribe regression")
	}
}

func TestUnsubscribeScopedBothOffFlipsStatus(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)
	q := gen.New(d.Writer)

	if _, err := q.UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{Scope: scopeDigest, ID: sub.ID}); err != nil {
		t.Fatalf("digest redemption: %v", err)
	}

	updated, err := q.UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{Scope: scopeCampaign, ID: sub.ID})
	if err != nil {
		t.Fatalf("campaign redemption: %v", err)
	}

	if updated.DigestEnabled || updated.CampaignEnabled {
		t.Error("a stream flag still true after both scopes redeemed")
	}

	if updated.Status != StatusUnsubscribed {
		t.Errorf("status = %q with both flags false, want %q — the master gate must reflect reality", updated.Status, StatusUnsubscribed)
	}

	if !updated.UnsubscribedAt.Valid {
		t.Error("unsubscribed_at not stamped when status flipped")
	}
}

func TestUnsubscribeScopeAllKeepsFlags(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)

	updated, err := gen.New(d.Writer).UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{
		Scope: "all",
		ID:    sub.ID,
	})
	if err != nil {
		t.Fatalf("all-scope redemption: %v", err)
	}

	if updated.Status != StatusUnsubscribed {
		t.Errorf("status = %q after all-scope redemption, want %q", updated.Status, StatusUnsubscribed)
	}

	if !updated.DigestEnabled || !updated.CampaignEnabled {
		t.Error("all-scope redemption mutated stream flags — legacy semantics must leave preferences untouched")
	}
}

func TestResubscribeResetsBothOffFlags(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)
	q := gen.New(d.Writer)

	// Drive both flags off, then resubscribe — a fresh explicit signup with
	// zero enabled streams is never the subscriber's intent.
	if _, err := q.UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{Scope: scopeDigest, ID: sub.ID}); err != nil {
		t.Fatalf("digest redemption: %v", err)
	}

	if _, err := q.UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{Scope: scopeCampaign, ID: sub.ID}); err != nil {
		t.Fatalf("campaign redemption: %v", err)
	}

	resub, err := q.Subscribe(ctx, gen.SubscribeParams{Email: sub.Email, Source: "footer"})
	if err != nil {
		t.Fatalf("resubscribe: %v", err)
	}

	if resub.Status != StatusSubscribed {
		t.Errorf("status = %q after resubscribe, want %q", resub.Status, StatusSubscribed)
	}

	if !resub.DigestEnabled || !resub.CampaignEnabled {
		t.Error("both-off row resubscribed into receiving nothing — the reset is broken")
	}
}

func TestResubscribePreservesSingleStreamOptOut(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)
	q := gen.New(d.Writer)

	// Exactly one stream off is a deliberate preference — it must survive.
	if _, err := q.UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{Scope: scopeDigest, ID: sub.ID}); err != nil {
		t.Fatalf("digest redemption: %v", err)
	}

	resub, err := q.Subscribe(ctx, gen.SubscribeParams{Email: sub.Email, Source: "footer"})
	if err != nil {
		t.Fatalf("resubscribe: %v", err)
	}

	if resub.DigestEnabled {
		t.Error("digest opt-out erased by resubscribe — deliberate single-stream preferences must survive")
	}

	if !resub.CampaignEnabled {
		t.Error("campaign_enabled flipped by resubscribe — untouched stream must stay on")
	}
}

func TestScopedRedemptionRejectsBogusScope(t *testing.T) {
	t.Parallel()

	d := scopeTestDB(t)
	ctx := context.Background()
	sub := scopeFixture(ctx, t, d)

	// A scope outside the CHECK domain must never silently flip anything;
	// the insert path constrains scope values, but defense in depth: an
	// unknown scope degrades to a no-op on flags (both ANDs stay true).
	updated, err := gen.New(d.Writer).UnsubscribeScopedByID(ctx, gen.UnsubscribeScopedByIDParams{
		Scope: "bogus",
		ID:    sub.ID,
	})
	if err != nil {
		t.Fatalf("bogus-scope redemption: %v", err)
	}

	if !updated.DigestEnabled || !updated.CampaignEnabled {
		t.Error("unknown scope flipped a stream flag — must degrade to no-op")
	}
}
