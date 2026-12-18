package email

import (
	"html/template"
	"testing"
	texttemplate "text/template"
)

func TestStockCatalogComplete(t *testing.T) {
	t.Parallel()

	if err := StockTemplateError(); err != nil {
		t.Fatalf("embedded stock catalog must parse: %v", err)
	}

	// The closed ADR-055 catalog as seeded through 001352: 33 original rows
	// plus the 12 notification-specific additions.
	wantSlugs := []string{
		"academy_course_approved", "academy_instructor_approved", "account_deletion_confirmed",
		"admin_appeal_submitted", "admin_content_reported", "admin_new_user",
		"appeal_resolved", "broadcast", "calendar_reminder", "certificate_issued",
		"community_digest", "course_completed", "daily_digest", "email_changed",
		"email_verification", "login_alert", "newsletter", "newsletter_confirm",
		"notification", "org_verification_granted", "organization_invitation",
		"password_reset", "payment_failed", "payment_receipt",
		"service_booking_cancelled", "service_booking_confirmed", "service_booking_declined",
		"service_booking_disputed", "service_booking_fulfilled", "service_booking_new",
		"service_booking_reminder", "space_verification_granted", "space_verification_revoked",
		"subscription_cancelled", "subscription_created", "subscription_expiring",
		"ticket_confirmation", "ticket_response", "ticket_status_update",
		"tip_received", "verification_granted", "verification_review", "verification_revoked",
		"weekly_digest", "welcome",
	}

	for _, slug := range wantSlugs {
		row, ok := LookupStockTemplate(slug)
		if !ok {
			t.Errorf("stock catalog missing slug %q", slug)
			continue
		}
		if row.Subject == "" {
			t.Errorf("%s: empty stock subject", slug)
		}
		if row.HTMLBody == "" {
			t.Errorf("%s: empty stock html_body", slug)
		}
		if row.PlainTextBody == "" {
			t.Errorf("%s: empty stock plain_text_body", slug)
		}
		if _, err := template.New(slug).Parse(row.HTMLBody); err != nil {
			t.Errorf("%s: stock html_body does not parse: %v", slug, err)
		}
		if _, err := texttemplate.New(slug + "_subject").Parse(row.Subject); err != nil {
			t.Errorf("%s: stock subject does not parse: %v", slug, err)
		}
	}
}

func TestLookupStockTemplateUnknownSlug(t *testing.T) {
	t.Parallel()

	if _, ok := LookupStockTemplate("no_such_template"); ok {
		t.Error("unknown slug must report ok=false")
	}
}
