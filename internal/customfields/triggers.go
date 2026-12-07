package customfields

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	neturl "net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jedafe/japa/internal/db/gen"
	"github.com/jedafe/japa/internal/linkpreview"
	"github.com/jedafe/japa/internal/rbac"
	"github.com/jedafe/japa/internal/valkey"
)

// TriggerDispatcher dispatches form submission triggers. It is the
// customfields package's implementation of worker.FormTriggerProcessor.
//
// The dispatcher holds optional references to the platform services that
// each trigger type needs (rbac for assign_user_group, tickets for
// create_ticket, notifications for notify_admin). Missing dependencies are
// logged and skipped — a form with a trigger whose backing service is not
// wired does not block submission processing.
//
// Ref: japaconnect-engineering/sections/06-custom-field-builder-form-builder.md.
type TriggerDispatcher struct {
	service *Service

	// rbacAssigner assigns a user to a user group (assign_user_group trigger).
	// Matches the rbac.Store.AddUserToGroup signature.
	rbacAssigner func(ctx context.Context, userID, groupID pgtype.UUID) error

	// ticketCreator creates a ticket (create_ticket trigger). typeSlug is the
	// configured ticket_type slug — empty means the wiring's default.
	ticketCreator func(ctx context.Context, typeSlug, subject, description string, submitterUserID *pgtype.UUID) error

	// notifyAdmin sends an admin notification (notify_admin trigger).
	notifyAdmin func(ctx context.Context, title, body, actionURL string) error

	// emailSender sends an email (send_email trigger). Returns the send error.
	emailSender func(ctx context.Context, mail TriggerEmail) error

	// httpClient is used for send_webhook triggers. Defaults to a 10s-timeout
	// client when nil.
	httpClient *http.Client
}

// NewTriggerDispatcher creates a dispatcher backed by the given service. The
// optional service hooks (rbacAssigner, ticketCreator, notifyAdmin,
// emailSender) are wired via Set* methods after construction.
func NewTriggerDispatcher(service *Service) *TriggerDispatcher {
	return &TriggerDispatcher{
		service:    service,
		httpClient: newSSRFSafeWebhookClient(),
	}
}

// newSSRFSafeWebhookClient returns an http.Client whose redirect hops are
// validated against the shared SSRF blocklist — same posture as the oEmbed
// resolver (CF-S2). A webhook target that 30x's into a private/reserved IP
// is aborted before the request is sent.
func newSSRFSafeWebhookClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}

			if err := linkpreview.ValidateRedirectURL(req.URL.String()); err != nil {
				slog.Warn("customfields: blocking webhook redirect to private/reserved IP",
					"url", req.URL.String(), "error", err)
				return fmt.Errorf("webhook redirect blocked: %w", err)
			}

			return nil
		},
	}
}

// SetRBACAssigner wires the function used to add a user to a group for the
// assign_user_group trigger type.
func (d *TriggerDispatcher) SetRBACAssigner(f func(ctx context.Context, userID, groupID pgtype.UUID) error) {
	d.rbacAssigner = f
}

// SetTicketCreator wires the function used to create a ticket for the
// create_ticket trigger type.
func (d *TriggerDispatcher) SetTicketCreator(f func(ctx context.Context, typeSlug, subject, description string, submitterUserID *pgtype.UUID) error) {
	d.ticketCreator = f
}

// SetNotifyAdmin wires the function used to send an admin notification for
// the notify_admin trigger type.
func (d *TriggerDispatcher) SetNotifyAdmin(f func(ctx context.Context, title, body, actionURL string) error) {
	d.notifyAdmin = f
}

// SetEmailSender wires the function used to send email for the send_email
// trigger type.
func (d *TriggerDispatcher) SetEmailSender(f func(ctx context.Context, mail TriggerEmail) error) {
	d.emailSender = f
}

// TriggerEmail describes one send_email trigger dispatch. TemplateSlug is the
// optional email_templates slug wrapping the message in a branded,
// admin-editable shell — empty falls back to the sender's default template.
// ActionURL feeds the template's optional CTA button.
type TriggerEmail struct {
	To           string
	Subject      string
	Body         string
	TemplateSlug string
	ActionURL    string
}

// FireSubmissionTriggers implements worker.FormTriggerProcessor. It loads the
// triggers configured on the form and dispatches each by trigger_type. Errors
// from individual triggers are logged but do not abort the batch — a
// misconfigured send_webhook should not prevent an assign_user_group from
// firing. Errors that prevent loading the triggers themselves are returned.
//
// Idempotency/retry: successful triggers are marked complete per
// (submission, trigger); returning an error lets Asynq retry failed triggers
// without refiring completed ones. External receivers must still treat
// webhook deliveries as at-least-once because a timeout can occur after the
// receiver processed the request.
func (d *TriggerDispatcher) FireSubmissionTriggers(
	ctx context.Context,
	submissionID, formID pgtype.UUID,
	submitterUserID *pgtype.UUID,
	fieldValues []byte,
) error {
	triggers, err := d.service.read.ListFormSubmissionTriggersByForm(ctx, formID)
	if err != nil {
		return fmt.Errorf("listing form submission triggers: %w", err)
	}

	if len(triggers) == 0 {
		return nil
	}

	// Parse field_values once for triggers that need to read submission data.
	var values map[string]any
	if len(fieldValues) > 0 {
		_ = json.Unmarshal(fieldValues, &values)
	}

	var failures []error

	for _, trig := range triggers {
		// CF-B3: dedupe per (submission, trigger) after successful completion.
		// Marking before dispatch suppressed transient failures for 24h; instead,
		// successes are marked so an Asynq retry skips them while failures are
		// retried. Cache errors fail open so a Valkey outage does not disable
		// workflow delivery.
		var completionKey string
		if d.service.cache != nil {
			completionKey = valkey.MustKey("form_trigger_fired:%s:%s", submissionID.String(), trig.ID.String())
			if fired, err := d.service.cache.Get(ctx, completionKey).Result(); err == nil && fired == "1" {
				continue
			}
		}

		if err := d.dispatchOne(ctx, trig, submissionID, submitterUserID, values); err != nil {
			failures = append(failures, fmt.Errorf("%s %s: %w", trig.TriggerType, trig.ID.String(), err))
			slog.Warn("customfields: form trigger failed",
				"submission_id", submissionID.String(),
				"trigger_type", trig.TriggerType,
				"trigger_id", trig.ID.String(),
				"error", err)
			continue
		}

		if completionKey != "" {
			if err := d.service.cache.Set(ctx, completionKey, "1", 24*time.Hour).Err(); err != nil {
				slog.Warn("customfields: form trigger completion marker failed", "trigger_id", trig.ID.String(), "error", err)
			}
		}
	}

	return errors.Join(failures...)
}

// dispatchOne fires a single trigger by type.
func (d *TriggerDispatcher) dispatchOne(
	ctx context.Context,
	trig gen.FormSubmissionTrigger,
	submissionID pgtype.UUID,
	submitterUserID *pgtype.UUID,
	values map[string]any,
) error {
	var cfg map[string]any
	if len(trig.Config) > 0 {
		if err := json.Unmarshal(trig.Config, &cfg); err != nil {
			return fmt.Errorf("decoding trigger config: %w", err)
		}
	}

	switch trig.TriggerType {
	case "assign_user_group":
		return d.fireAssignUserGroup(ctx, cfg, submitterUserID)

	case "send_email":
		return d.fireSendEmail(ctx, trig.ID, cfg, values)

	case "send_webhook":
		return d.fireSendWebhook(ctx, cfg, submissionID, values)

	case "create_ticket":
		return d.fireCreateTicket(ctx, cfg, submitterUserID, values)

	case "notify_admin":
		return d.fireNotifyAdmin(ctx, cfg, submissionID, values)

	default:
		slog.Warn("customfields: unknown form trigger type, skipping",
			"trigger_type", trig.TriggerType, "trigger_id", trig.ID.String())
		return nil
	}
}

// fireAssignUserGroup adds the submitter to the configured user group. No-op
// for anonymous submissions (no submitterUserID).
func (d *TriggerDispatcher) fireAssignUserGroup(ctx context.Context, cfg map[string]any, submitterUserID *pgtype.UUID) error {
	if submitterUserID == nil {
		slog.Info("customfields: assign_user_group trigger skipped — anonymous submission")
		return nil
	}

	if d.rbacAssigner == nil {
		slog.Warn("customfields: assign_user_group trigger — no rbac assigner wired, skipping")
		return nil
	}

	groupIDStr, _ := cfg["user_group_id"].(string)
	if groupIDStr == "" {
		return errors.New("assign_user_group: missing user_group_id in config")
	}

	var groupID pgtype.UUID
	if err := groupID.Scan(groupIDStr); err != nil {
		return fmt.Errorf("assign_user_group: invalid user_group_id: %w", err)
	}

	// CF-S1: re-check the escalation guard at fire time — rows predating
	// the create/update gate must not grant a system group either.
	if g, err := d.service.GetUserGroup(ctx, groupID); err != nil {
		return fmt.Errorf("assign_user_group: group lookup: %w", err)
	} else if rbac.IsSystemGroup(g.Slug) {
		return fmt.Errorf("assign_user_group: %q is a system group and cannot be assigned via form triggers", g.Slug)
	}

	return d.rbacAssigner(ctx, *submitterUserID, groupID)
}

// fireSendEmail sends an email to the configured address. Supports templating
// of to/subject/body/action_url with field values via {{field_key}}
// placeholders (a {{email}} 'to' mails the submitter), and an optional
// template_slug selecting the email_templates row that wraps the message
// (the sender's default applies when unset).
func (d *TriggerDispatcher) fireSendEmail(ctx context.Context, triggerID pgtype.UUID, cfg, values map[string]any) error {
	if d.emailSender == nil {
		slog.Warn("customfields: send_email trigger — no email sender wired, skipping")
		return nil
	}

	to, _ := cfg["to"].(string)
	subject, _ := cfg["subject"].(string)
	body, _ := cfg["body"].(string)
	slug, _ := cfg["template_slug"].(string)
	actionURL, _ := cfg["action_url"].(string)

	if to == "" {
		return errors.New("send_email: missing 'to' in config")
	}

	// 'to' may be a literal address or a {{field_key}} placeholder (e.g.
	// {{email}} to mail the submitter). Expand then validate the result —
	// a field value that doesn't yield an address skips the send.
	to = expandTemplate(to, values)
	if addr, err := mail.ParseAddress(to); err != nil || addr.Address != to {
		return fmt.Errorf("send_email: 'to' resolved to an invalid address %q", to)
	}

	// Fire-time re-check for rows predating the create/update gate — same
	// posture as the send_webhook URL allowlist (CF14).
	if slug != "" && !guideCategorySlugRe.MatchString(slug) {
		return fmt.Errorf("send_email: invalid template_slug %q", slug)
	}

	// CF-S6: throttle to one delivery per recipient per trigger per hour.
	// A {{field_key}} 'to' lets a submitter direct the email anywhere —
	// without this, repeated submissions turn a form into a relay that
	// spams an arbitrary address with branded mail. Fail-open on cache
	// errors, same posture as the form_trigger_fired dedupe above.
	if d.service != nil && d.service.cache != nil {
		key := valkey.MustKey("form_trigger_email_sent:%s:%s", triggerID.String(), sha256Sum(to))
		if acquired, err := d.service.cache.SetNX(ctx, key, "1", time.Hour).Result(); err == nil && !acquired {
			slog.Info("customfields: send_email trigger throttled — recipient already mailed recently",
				"trigger_id", triggerID.String())
			return nil
		}
	}

	return d.emailSender(ctx, TriggerEmail{
		To:           to,
		Subject:      expandTemplate(subject, values),
		Body:         expandTemplate(body, values),
		TemplateSlug: slug,
		ActionURL:    expandTemplate(actionURL, values),
	})
}

// fireSendWebhook POSTs the submission payload to the configured URL.
// The URL scheme allowlist (http/https) is enforced at trigger create/update
// time (validateTriggerConfig) and re-checked here so rows predating the
// gate can never fire a non-http(s) sink (CF14).
func (d *TriggerDispatcher) fireSendWebhook(ctx context.Context, cfg map[string]any, submissionID pgtype.UUID, values map[string]any) error {
	url, _ := cfg["url"].(string)
	if url == "" {
		return errors.New("send_webhook: missing 'url' in config")
	}

	if !validWebhookURL(url) {
		return errors.New("send_webhook: 'url' must be an http(s) URL")
	}

	// CF-S2: SSRF guard — reject private/reserved targets, not just
	// non-http(s) schemes. Redirect hops are validated by the client.
	if err := linkpreview.ValidateURL(url); err != nil {
		return fmt.Errorf("send_webhook: 'url' rejected: %w", err)
	}

	payload := map[string]any{
		"submission_id": submissionID.String(),
		"field_values":  values,
		"sent_at":       time.Now().UTC().Format(time.RFC3339),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("send_webhook: encoding payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("send_webhook: building request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", submissionID.String())

	if secret, _ := cfg["secret"].(string); secret != "" {
		req.Header.Set("X-Form-Webhook-Secret", secret)
	}

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send_webhook: POST %s: %w", url, err)
	}

	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("send_webhook: POST %s returned %d", url, resp.StatusCode)
	}

	return nil
}

// fireCreateTicket creates a ticket from the submission.
func (d *TriggerDispatcher) fireCreateTicket(ctx context.Context, cfg map[string]any, submitterUserID *pgtype.UUID, values map[string]any) error {
	if d.ticketCreator == nil {
		slog.Warn("customfields: create_ticket trigger — no ticket creator wired, skipping")
		return nil
	}

	subject, _ := cfg["subject"].(string)
	if subject == "" {
		subject = "Form submission"
	}

	description, _ := cfg["description"].(string)
	if description == "" {
		// Default to a JSON dump of the field values so the ticket body is useful.
		if b, err := json.MarshalIndent(values, "", "  "); err == nil {
			description = string(b)
		}
	}

	// Optional ticket_type slug — empty falls back to the wiring's default
	// support type (JC_SUPPORT_TICKET_TYPE).
	typeSlug, _ := cfg["type_slug"].(string)

	return d.ticketCreator(ctx, typeSlug, expandTemplate(subject, values), expandTemplate(description, values), submitterUserID)
}

// fireNotifyAdmin sends an admin notification about the submission.
func (d *TriggerDispatcher) fireNotifyAdmin(ctx context.Context, cfg map[string]any, submissionID pgtype.UUID, values map[string]any) error {
	if d.notifyAdmin == nil {
		slog.Warn("customfields: notify_admin trigger — no notifyAdmin wired, skipping")
		return nil
	}

	title, _ := cfg["title"].(string)
	if title == "" {
		title = "New form submission"
	}

	body, _ := cfg["body"].(string)
	if body == "" {
		body = fmt.Sprintf("Submission %s received.", submissionID.String())
	}

	actionURL, _ := cfg["action_url"].(string)

	return d.notifyAdmin(ctx, expandTemplate(title, values), expandTemplate(body, values), expandTemplate(actionURL, values))
}

// validWebhookURL reports whether raw is an http(s) URL with a host — the
// CF14 scheme allowlist shared by the create/update validator and the
// fire-time re-check.
func validWebhookURL(raw string) bool {
	parsed, err := neturl.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}

	return parsed.Scheme == "http" || parsed.Scheme == "https"
}

// expandTemplate replaces {{key}} placeholders in s with the corresponding
// value from values. Unknown keys are left as-is.
func expandTemplate(s string, values map[string]any) string {
	for k, v := range values {
		placeholder := "{{" + k + "}}"
		s = strings.ReplaceAll(s, placeholder, fmt.Sprintf("%v", v))
	}

	return s
}

// sha256Sum returns the lowercase hex SHA-256 of s — used to keep raw email
// addresses out of Valkey keys.
func sha256Sum(s string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(s)))
}
