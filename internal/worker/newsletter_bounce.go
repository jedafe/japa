// Package worker — newsletter_bounce.go polls an IMAP bounce/complaint
// mailbox and applies subscriber suppression (§62 self-hosted MTA
// transport, ADR-080 §4). Provider transports deliver bounce/complaint
// webhooks to POST /newsletter/webhook; a bare SMTP MTA returns DSNs and
// ARF reports to the envelope return-path mailbox instead. This task
// parses them: delivery-status reports (Action: failed / Status: 5.x)
// mark the recipient 'bounced'; feedback reports (Feedback-Type: abuse)
// mark 'complained'; the X-Failed-Recipients header covers non-DSN
// notices. Processed messages are flagged \Seen — unparseable mail is
// logged and marked seen too, so a poison message cannot loop the poll.
//
// Env: JC_BOUNCE_IMAP_HOST (unset = no-op), JC_BOUNCE_IMAP_PORT (993),
// JC_BOUNCE_IMAP_USER, JC_BOUNCE_IMAP_PASS, JC_BOUNCE_IMAP_MAILBOX
// (INBOX), JC_BOUNCE_IMAP_TLS (true), JC_BOUNCE_IMAP_BATCH (200).
//
// Ref: japaconnect-engineering/sections/62-newsletter-digest.md
package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/hibiken/asynq"
	"github.com/jedafe/japa/internal/db/gen"
)

// bounceIMAPConfig carries the bounce-mailbox connection settings.
type bounceIMAPConfig struct {
	host    string
	port    string
	user    string
	pass    string
	mailbox string
	tls     bool
	batch   int
}

// readBounceIMAPConfig reads bounce-mailbox settings from JC_BOUNCE_IMAP_*
// env vars. Returns nil when the host is unset (feature off).
func readBounceIMAPConfig() *bounceIMAPConfig {
	host := strings.TrimSpace(os.Getenv("JC_BOUNCE_IMAP_HOST"))
	if host == "" {
		return nil
	}

	port := strings.TrimSpace(os.Getenv("JC_BOUNCE_IMAP_PORT"))
	if port == "" {
		port = "993"
	}

	mailbox := strings.TrimSpace(os.Getenv("JC_BOUNCE_IMAP_MAILBOX"))
	if mailbox == "" {
		mailbox = "INBOX"
	}

	tls := !strings.EqualFold(os.Getenv("JC_BOUNCE_IMAP_TLS"), "false")

	batch := 200
	if v := strings.TrimSpace(os.Getenv("JC_BOUNCE_IMAP_BATCH")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			batch = n
		}
	}

	return &bounceIMAPConfig{
		host:    host,
		port:    port,
		user:    os.Getenv("JC_BOUNCE_IMAP_USER"),
		pass:    os.Getenv("JC_BOUNCE_IMAP_PASS"),
		mailbox: mailbox,
		tls:     tls,
		batch:   batch,
	}
}

// bounceEvent is one extracted suppression candidate: an address, the
// status it should be moved to ("bounced" or "complained"), or "infra" for
// infrastructure-class failures that must never suppress (§62 suppression
// taxonomy). status carries the RFC 3463 enhanced code for ops logging.
type bounceEvent struct {
	email  string
	kind   string
	status string
}

// suppressibleBounceStatus reports whether an RFC 3463 enhanced status
// code indicates a recipient-permanent failure — the only evidence class
// that may mark a subscriber bounced. 5.1.x is the address class (unknown
// user, bad destination system); 5.2.0/5.2.1 are the disabled/inactive
// mailbox codes. Everything else — 5.0.0 generic, 5.3.x system, 5.4.x
// network/routing/DNS, 5.5.x protocol, 5.6.x content, 5.7.x policy — is
// sender- or transport-side: the December 2026 incident proved those must
// never disenfranchise a recipient (Stalwart emitted 5.0.0 DSNs for a
// local DNS outage and every gmail subscriber was mass-suppressed).
func suppressibleBounceStatus(status string) bool {
	if strings.HasPrefix(status, "5.1.") {
		return true
	}
	return status == "5.2.0" || status == "5.2.1"
}

// HandleNewsletterPollBounces polls the configured IMAP bounce mailbox,
// parses DSN/ARF/non-DSN notices, and suppresses the extracted addresses
// via MarkBounced/MarkComplained — the self-hosted-transport counterpart
// of POST /newsletter/webhook (§62). Scheduled every 15 min on the low
// tier; singleton across replicas via jc:newsletter:bounce_poll_lock.
// No-ops cleanly when JC_BOUNCE_IMAP_HOST is unset.
func HandleNewsletterPollBounces(ctx context.Context, t *asynq.Task) error {
	slog.Info("task:newsletter:poll_bounces")

	if dbPool == nil {
		slog.Warn("task:newsletter:poll_bounces: no database, skipping")
		return nil
	}

	// Honor the feature.newsletter kill-switch — no subscriber mutation
	// when the flag is off (same gate as newsletter:send/digest, §62).
	if featureChecker != nil && !featureChecker.IsEnabled(ctx, "feature.newsletter") {
		slog.Info("task:newsletter:poll_bounces: feature.newsletter disabled, skipping")
		return nil
	}

	cfg := readBounceIMAPConfig()
	if cfg == nil {
		slog.Debug("task:newsletter:poll_bounces: JC_BOUNCE_IMAP_HOST unset, skipping")
		return nil
	}

	// Singleton lock — the scheduler fires on every replica, but only one
	// should hold the IMAP session per window (SET NX, 10m TTL — the lock
	// self-heals on crash).
	if rdb != nil {
		taskID, _ := asynq.GetTaskID(ctx)
		if taskID == "" {
			taskID = "poll"
		}

		ok, err := rdb.SetNX(ctx, "jc:newsletter:bounce_poll_lock", taskID, 10*time.Minute).Result()
		if err != nil {
			slog.Warn("task:newsletter:poll_bounces: lock check failed, proceeding unlocked", "error", err)
		} else if !ok {
			slog.Info("task:newsletter:poll_bounces: another replica holds the lock, skipping")
			return nil
		}
	}

	if err := pollBounceMailbox(ctx, cfg); err != nil {
		return fmt.Errorf("task:newsletter:poll_bounces: %w", err)
	}

	return nil
}

// pollBounceMailbox runs one IMAP session: select, search UNSEEN, fetch
// up to cfg.batch messages, apply extracted suppressions, flag all
// processed messages \Seen.
func pollBounceMailbox(ctx context.Context, cfg *bounceIMAPConfig) error {
	if cfg.user == "" || cfg.pass == "" {
		return errors.New("imap: JC_BOUNCE_IMAP_USER and JC_BOUNCE_IMAP_PASS are required when HOST is set")
	}

	addr := cfg.host + ":" + cfg.port

	var client *imapclient.Client

	var err error

	if cfg.tls {
		client, err = imapclient.DialTLS(addr, nil)
	} else {
		// Plain-text IMAP is a dev convenience — in production credentials
		// and mail content must never travel unencrypted.
		if os.Getenv("JC_ENV") == "production" {
			return errors.New("JC_BOUNCE_IMAP_TLS=false refused in production")
		}

		client, err = imapclient.DialInsecure(addr, nil)
	}

	if err != nil {
		return fmt.Errorf("imap dial %s: %w", addr, err)
	}

	defer func() {
		// Graceful LOGOUT first so the server can checkpoint flag state;
		// Close drops the connection regardless (best-effort both).
		if err := client.Logout().Wait(); err != nil {
			slog.Debug("task:newsletter:poll_bounces: imap logout failed", "error", err)
		}

		if err := client.Close(); err != nil {
			slog.Warn("task:newsletter:poll_bounces: client close failed", "error", err)
		}
	}()

	if err := client.Login(cfg.user, cfg.pass).Wait(); err != nil {
		return fmt.Errorf("imap login %s: %w", cfg.host, err)
	}

	if _, err := client.Select(cfg.mailbox, nil).Wait(); err != nil {
		return fmt.Errorf("imap select %s: %w", cfg.mailbox, err)
	}

	searchData, err := client.Search(&imap.SearchCriteria{
		NotFlag: []imap.Flag{imap.FlagSeen},
	}, nil).Wait()
	if err != nil {
		return fmt.Errorf("imap search: %w", err)
	}

	seqNums := searchData.AllSeqNums()
	if len(seqNums) == 0 {
		return nil
	}

	if len(seqNums) > cfg.batch {
		seqNums = seqNums[:cfg.batch]
	}

	// Partial fetch caps each message at 1MB — delivery-status/feedback
	// report parts sit at the front of a multipart/report, so the bound
	// never loses a real event; it just stops a bloated original-message
	// attachment (or a giant forwarded mail) from ballooning memory.
	bodySection := &imap.FetchItemBodySection{
		Specifier: imap.PartSpecifierNone,
		Partial:   &imap.SectionPartial{Size: 1 << 20},
		Peek:      true,
	}

	fetchCmd := client.Fetch(imap.SeqSetNum(seqNums...), &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{bodySection},
	})

	q := gen.New(dbPool.Writer)
	processed := make([]uint32, 0, len(seqNums))
	bounced, complained, fetched := 0, 0, 0

	// Stream message-by-message — Collect() would buffer every body
	// literal at once (up to batch×1MiB); Next() keeps only one
	// message live at a time.
	for {
		msgData := fetchCmd.Next()
		if msgData == nil {
			break
		}

		fetched++

		var raw []byte

		for {
			item := msgData.Next()
			if item == nil {
				break
			}

			bs, ok := item.(imapclient.FetchItemDataBodySection)
			if !ok || bs.Literal == nil || raw != nil {
				continue
			}

			if b, err := io.ReadAll(bs.Literal); err == nil {
				raw = b
			}
		}

		if len(raw) == 0 {
			// Body literal not returned — leave UNSEEN so the next poll
			// re-fetches rather than dropping a possible bounce.
			continue
		}

		markFailed := false
		events := parseBounceEvents(raw)

		if len(events) == 0 {
			// Spec: unparseable mail is logged — but severity depends on
			// whether it *looked* like a bounce. A message with a report
			// content-type or X-Failed-Recipients that still yielded no
			// events is a parser gap worth investigating (Warn); ordinary
			// non-bounce mail (forwards, auto-replies) is routine (Debug).
			if looksLikeBounceReport(raw) {
				slog.Warn("task:newsletter:poll_bounces: bounce-shaped message yielded no events", "seq", msgData.SeqNum)
			} else {
				slog.Debug("task:newsletter:poll_bounces: no events extracted", "seq", msgData.SeqNum)
			}
		}

		for _, ev := range events {
			var markErr error

			switch ev.kind {
			case "bounced":
				markErr = q.MarkBounced(ctx, ev.email)
			case "complained":
				markErr = q.MarkComplained(ctx, ev.email)
			case "infra":
				// §62 suppression taxonomy: infrastructure-class failure —
				// the transport or sender side is broken, the recipient is
				// innocent. Never suppress; the WARN stream is the ops
				// canary — a burst means the outbound path needs attention.
				slog.Warn("task:newsletter:poll_bounces: bounce_infra_event", "email", ev.email, "status", ev.status)
			default:
				continue
			}

			if markErr != nil {
				slog.Warn("task:newsletter:poll_bounces: mark failed", "email", ev.email, "kind", ev.kind, "error", markErr)
				markFailed = true
				continue
			}

			if ev.kind == "bounced" {
				bounced++
			} else if ev.kind == "complained" {
				complained++
			}
		}

		// Messages are flagged \Seen once fully handled: unparseable mail
		// is marked seen so a poison message can't re-enter the poll
		// forever, but a message whose suppression hit a transient DB
		// error stays UNSEEN so the next poll retries the mark instead
		// of dropping the bounce event.
		if !markFailed {
			processed = append(processed, msgData.SeqNum)
		}
	}

	if err := fetchCmd.Close(); err != nil {
		return fmt.Errorf("imap fetch: %w", err)
	}

	if len(processed) > 0 {
		if err := client.Store(imap.SeqSetNum(processed...), &imap.StoreFlags{
			Op:     imap.StoreFlagsAdd,
			Silent: true,
			Flags:  []imap.Flag{imap.FlagSeen},
		}, nil).Close(); err != nil {
			return fmt.Errorf("imap store \\Seen: %w", err)
		}
	}

	slog.Info("task:newsletter:poll_bounces: mailbox processed",
		"mailbox", cfg.mailbox, "messages", fetched,
		"bounced", bounced, "complained", complained)

	return nil
}

// parseBounceEvents extracts suppression events from a raw RFC 5322
// message: DSN per-recipient blocks (multipart/report +
// message/delivery-status), ARF feedback reports
// (message/feedback-report), and the X-Failed-Recipients header used by
// Postfix/Gmail-style non-DSN notices. Addresses are returned
// deduplicated — the first event kind wins when both appear, and the
// report walk is processed before the header fallback so delivery-status
// evidence outranks the courtesy copy.
func parseBounceEvents(raw []byte) []bounceEvent {
	if len(raw) == 0 {
		return nil
	}

	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return nil
	}

	events := make([]bounceEvent, 0, 4)
	seen := make(map[string]bool)

	add := func(addr, kind, status string) {
		addr = strings.ToLower(strings.TrimSpace(addr))
		if addr == "" || !strings.Contains(addr, "@") || seen[addr] {
			return
		}

		seen[addr] = true

		events = append(events, bounceEvent{email: addr, kind: kind, status: status})
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))

	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		walkMultipart(msg.Body, params["boundary"], 0, add)
	case strings.HasPrefix(mediaType, "message/delivery-status"):
		// Rare non-wrapped DSN — the whole body is the status report.
		data, err := io.ReadAll(io.LimitReader(msg.Body, 1<<20))
		if err == nil {
			for _, ev := range parseDeliveryStatusData(data) {
				add(ev.email, ev.kind, ev.status)
			}
		}
	}

	// X-Failed-Recipients — Postfix/Gmail-style non-DSN delivery notices.
	// Processed AFTER the report walk so authoritative delivery-status
	// evidence classifies first (§62 suppression taxonomy): the header is
	// a fallback for notices with no parseable status part, and first-wins
	// dedupe then keeps the DSN verdict for addresses present in both.
	for _, hdr := range msg.Header["X-Failed-Recipients"] {
		for _, addr := range strings.Split(hdr, ",") {
			add(bounceAddr(addr), "bounced", "")
		}
	}

	return events
}

// walkMultipart recurses a multipart body looking for report parts —
// DSN/ARF parts can sit a level down when a relay wraps the report in
// multipart/mixed. message/rfc822 parts (the bounced original) are NOT
// descended: their content isn't a status report. depth is capped so a
// self-nesting MIME can't exhaust the stack — real reports sit within
// 2-3 levels.
func walkMultipart(r io.Reader, boundary string, depth int, add func(addr, kind, status string)) {
	if boundary == "" || depth >= 8 {
		return
	}

	mr := multipart.NewReader(r, boundary)

	for {
		part, err := mr.NextPart()
		if err != nil {
			return
		}

		partType, partParams, _ := mime.ParseMediaType(part.Header.Get("Content-Type"))

		switch {
		case strings.HasPrefix(partType, "multipart/"):
			walkMultipart(part, partParams["boundary"], depth+1, add)
		case strings.HasPrefix(partType, "message/delivery-status"):
			for _, ev := range parseDeliveryStatus(part) {
				add(ev.email, ev.kind, ev.status)
			}
		case strings.HasPrefix(partType, "message/feedback-report"):
			for _, ev := range parseFeedbackReport(part) {
				add(ev.email, ev.kind, ev.status)
			}
		}
	}
}

// looksLikeBounceReport reports whether a zero-event message had a
// shape that should always yield a suppression: an X-Failed-Recipients
// header (addresses failed normalization) or a top-level ARF feedback
// report (a complaint we couldn't attribute). Both signal a parser gap
// worth a Warn. multipart/report and message/delivery-status are NOT
// warn-worthy — transient/delayed (4.x) DSNs legitimately produce no
// events, so they stay at debug alongside ordinary mailbox noise.
func looksLikeBounceReport(raw []byte) bool {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return false
	}

	if len(msg.Header["X-Failed-Recipients"]) > 0 {
		return true
	}

	mediaType, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if mediaType == "multipart/report" && params["report-type"] == "feedback-report" {
		// The report-type param distinguishes ARF complaint reports from
		// delivery-status reports at the top level — the actual
		// message/feedback-report part is nested inside.
		return true
	}

	// A Feedback-Type: abuse header anywhere in the message means a
	// complaint was reported but no recipient could be attributed —
	// parser gap. Non-abuse ARF types legitimately produce no events.
	return bytes.Contains(bytes.ToLower(raw), []byte("feedback-type: abuse"))
}

// parseDeliveryStatus walks the per-recipient blocks of a
// message/delivery-status part (RFC 3464): the first header block is
// per-message; each subsequent block carries Final-Recipient, Action and
// Status. Action "failed" or a 5.x Status means permanent failure —
// 'bounced'. Transient (4.x, delayed, expanded, relayed, delivered) is
// ignored: suppressing on a soft bounce would kill deliverable addresses.
func parseDeliveryStatus(part *multipart.Part) []bounceEvent {
	data, err := io.ReadAll(io.LimitReader(part, 1<<20))
	if err != nil {
		return nil
	}

	return parseDeliveryStatusData(data)
}

// parseDeliveryStatusData extracts per-recipient failure events from the
// raw body of a message/delivery-status part.
func parseDeliveryStatusData(data []byte) []bounceEvent {
	// Blocks are separated by a blank line in either CRLF or LF form.
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	blocks := strings.Split(normalized, "\n\n")

	var events []bounceEvent

	seenFirst := false // first non-empty block is per-message (Reporting-MTA etc.)

	for _, block := range blocks {
		if strings.TrimSpace(block) == "" {
			continue
		}

		if !seenFirst {
			seenFirst = true
			continue
		}

		sub, err := mail.ReadMessage(strings.NewReader(block))
		if err != nil {
			continue
		}

		// Final-Recipient carries the bounced address; some MTAs emit only
		// Original-Recipient. Both use the "rfc822;addr" form.
		final := sub.Header.Get("Final-Recipient")
		if final == "" {
			final = sub.Header.Get("Original-Recipient")
		}

		action := strings.ToLower(strings.TrimSpace(sub.Header.Get("Action")))
		status := strings.TrimSpace(sub.Header.Get("Status"))
		addr := bounceAddr(final)

		if action == "failed" || strings.HasPrefix(status, "5") {
			kind := "infra"
			if suppressibleBounceStatus(status) {
				kind = "bounced"
			}
			events = append(events, bounceEvent{email: addr, kind: kind, status: status})
		}
	}

	return events
}

// parseFeedbackReport extracts the complained-about recipient from an
// ARF (message/feedback-report, RFC 6449) part. Only Feedback-Type
// "abuse" suppresses (§62): fraud/virus reports concern message content,
// not the recipient's subscription — suppressing them would drop a
// victim address that never opted out. Original-Rcpt-To carries the
// original recipient in CFBL reports.
func parseFeedbackReport(part *multipart.Part) []bounceEvent {
	sub, err := mail.ReadMessage(part)
	if err != nil {
		return nil
	}

	fbType := strings.ToLower(strings.TrimSpace(sub.Header.Get("Feedback-Type")))
	if fbType != "abuse" {
		return nil
	}

	addr := sub.Header.Get("Original-Rcpt-To")
	if addr == "" {
		// Some FBLs omit Original-Rcpt-To; User-Agent-style generators put
		// it in Original-Recipient or leave only the embedded original —
		// in which case suppression can't be attributed safely.
		addr = sub.Header.Get("Original-Recipient")
	}

	addr = bounceAddr(addr)
	if addr == "" {
		return nil
	}

	return []bounceEvent{{email: addr, kind: "complained"}}
}

// bounceAddr normalizes an address extracted from a bounce notice to a
// bare mailbox: strips the "addrtype;" prefix used by Final-/Original-
// Recipient fields (rfc822;user@x), display names, and angle brackets.
// Without this, "rfc822;user@x" or "Name <user@x>" would be stored
// verbatim and never match a subscriber row (suppression silently lost).
func bounceAddr(raw string) string {
	raw = strings.TrimSpace(raw)

	if idx := strings.Index(raw, ";"); idx >= 0 {
		raw = strings.TrimSpace(raw[idx+1:])
	}

	if a, err := mail.ParseAddress(raw); err == nil && a.Address != "" {
		return a.Address
	}

	return strings.Trim(raw, `<>""'`)
}
