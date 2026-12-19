// Package control — console.go implements the operator agent-console API:
// the dispatch workflow registry, console job CRUD, and dispatch-outcome
// recording. The console is single-operator by design (specs/2026-12-19):
// job rows honestly track the dispatch itself, never the CLI agent's work —
// work product is tracked by the platform surfaces the agent writes to
// through MCP.
//
// Ref: .jeos/specs/2026-12-19-control-agent-console.md
package control

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jedafe/japa/internal/db/gen"
	errpkg "github.com/jedafe/japa/internal/errors"
	"github.com/jedafe/japa/internal/pagination"
)

// consoleWorkflow is one entry of the server-owned dispatch workflow
// registry — static product metadata mirroring the japa-publisher skill
// set, version-controlled exactly like the §119 MCP prompt catalog.
type consoleWorkflow struct {
	Key         string               `json:"key"`
	Label       string               `json:"label"`
	Description string               `json:"description"`
	Fields      []consoleWorkflowArg `json:"fields"`
	Template    string               `json:"template"`
}

type consoleWorkflowArg struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type"` // text | select
	Required    bool     `json:"required"`
	Placeholder string   `json:"placeholder,omitempty"`
	Options     []string `json:"options,omitempty"`
}

// kickoffBudget is the rendered-kickoff byte ceiling — Terminu's insert
// path caps payloads at 4096 bytes; the console keeps margin for the
// framing of any future envelope around the instruction itself.
const kickoffBudget = 4000

// consoleWorkflows is the v1 registry. Templates are single-line by
// construction — the row-level CHECK constraint makes a multi-line
// kickoff undeliverable-by-impossibility, and renderKickoff rejects
// control bytes in every substitution input before they reach a row.
var consoleWorkflows = []consoleWorkflow{
	{
		Key:         "publish",
		Label:       "Publish (orchestrator)",
		Description: "Route a publishing goal to the right surface playbook — the orchestrator skill decides content/docs/wiki/academy/campaign and runs it end to end.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish {goal} — follow the playbook exactly; draft mode unless the operator said otherwise; reuse client_operation_id {opid} verbatim on every write of this run.`,
	},
	{
		Key:         "publish-content",
		Label:       "Publish content",
		Description: "Editorial content — blog posts, guides, news, stories, events, jobs, pages — with dedupe preflight, structured fields, HITL handling, and verification.",
		Fields: []consoleWorkflowArg{
			{Key: "content_type", Label: "Content type", Type: "select", Options: []string{"blog_post", "guide", "news", "article", "story", "event", "job", "page"}, Placeholder: "guide"},
		},
		Template: `/japa-publisher:publish-content {goal}{content_type_line} — follow the playbook exactly; draft mode; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-docs",
		Label:       "Publish docs",
		Description: "Documentation pages — draft → in_review → approve → publish state machine with nav placement, spec-grounded.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-docs {goal} — follow the playbook exactly; respect the review state machine; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-wiki",
		Label:       "Publish wiki",
		Description: "Destination wiki pages — generation pipeline or manual revisions with review-state verification.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-wiki {goal} — follow the playbook exactly; verify review states honestly; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-academy",
		Label:       "Publish academy",
		Description: "Learning tracks, modules, and lessons in correct hierarchy with publish-flag discipline.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-academy {goal} — follow the playbook exactly; hierarchy order; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-comparison",
		Label:       "Publish comparison",
		Description: "Comparison matrices — JCE structured/semi-structured/unstructured tiers with provenance-attached values.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-comparison {goal} — follow the playbook exactly; provenance on every value; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-tool-record",
		Label:       "Publish tool record",
		Description: "Reference-data records for the tools surface — visa routes, scholarships, POF requirements, processing times, housing/tax/language data.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-tool-record {goal} — follow the playbook exactly; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-release",
		Label:       "Publish release",
		Description: "Roadmap items, releases, and changelog entries — version creation, item attachment, polished release notes, publish sweep.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-release {goal} — follow the playbook exactly; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "publish-campaign",
		Label:       "Publish campaign",
		Description: "Multi-piece persona-driven content campaigns — provider-free external execution into first-class campaign rows; strict confirmation, per-piece verification.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:publish-campaign {goal} — external execution mode; confirm before creating; reuse client_operation_id {opid} verbatim on every write of this run.`,
	},
	{
		Key:         "audit-content",
		Label:       "Audit content",
		Description: "Audit existing content for staleness, accuracy, and completeness — then refresh through the correct write paths.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:audit-content {goal} — report before rewriting; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "regenerate-from-intel",
		Label:       "Regenerate from intel",
		Description: "Refresh or create articles grounded in Japa Intel extracted data — external generation with canonical provenance, draft/HITL terminal states.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:regenerate-from-intel {goal} — provenance is mandatory; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "intel-extract",
		Label:       "Intel extract",
		Description: "Externally extract structured data for Japa Intel review-queue stubs — submissions merge back through intel.extract_external and stay in human review.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:intel-extract {goal} — submissions stay in review; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "provision-persona",
		Label:       "Provision persona",
		Description: "Governed AI persona provisioning — dedupe, voice/tone selection, geo resolution, explicit operator approval, verification.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:provision-persona {goal} — dedupe first, ask before creating; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "provision-space",
		Label:       "Provision space",
		Description: "Governed space provisioning — dedupe, live type discovery, parent-chain validation, explicit operator approval, verification.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:provision-space {goal} — dedupe first, ask before creating; reuse client_operation_id {opid} verbatim on every write.`,
	},
	{
		Key:         "resume-publish",
		Label:       "Resume publish",
		Description: "Resume an interrupted publishing run from its manifest — continues without duplicating writes.",
		Fields:      []consoleWorkflowArg{},
		Template:    `/japa-publisher:resume-publish {goal} — resume from the manifest, never restart; reuse client_operation_id {opid} verbatim on every write.`,
	},
}

func workflowByKey(key string) *consoleWorkflow {
	for i := range consoleWorkflows {
		if consoleWorkflows[i].Key == key {
			return &consoleWorkflows[i]
		}
	}
	return nil
}

// singleLine strips control bytes and collapses whitespace — every
// substitution input is flattened so the rendered kickoff satisfies the
// row's single-line CHECK by construction AND passes the Terminu insert
// path's no-control-bytes payload rule.
func singleLine(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return -1 // drop C0/C1 control bytes the insert path rejects
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// renderKickoff substitutes {goal}, {opid}, and param-derived fragments
// into the workflow template. Unknown placeholders survive verbatim — the
// operator edits the render before dispatch, and the row stores the final
// text, so a missed substitution is visible rather than silently wrong.
func renderKickoff(wf *consoleWorkflow, goal string, params map[string]string, opid string) string {
	out := wf.Template
	// opid before goal: a goal containing the literal text "{opid}" must
	// stay literal — substituting the key first means the operator's text
	// can never be mistaken for the template's own placeholder.
	out = strings.ReplaceAll(out, "{opid}", opid)
	out = strings.ReplaceAll(out, "{goal}", singleLine(goal))
	for _, f := range wf.Fields {
		frag := ""
		if v := singleLine(params[f.Key]); v != "" {
			frag = " (type: " + v + ")"
		}
		out = strings.ReplaceAll(out, "{"+f.Key+"_line}", frag)
	}
	return out
}

// consoleJobJSON is the wire shape — pgtype columns flattened to plain
// values, never the driver representations.
type consoleJobJSON struct {
	ID                string         `json:"id"`
	Workflow          string         `json:"workflow"`
	Goal              string         `json:"goal"`
	Params            map[string]any `json:"params"`
	Kickoff           string         `json:"kickoff"`
	ClientOperationID string         `json:"client_operation_id"`
	Status            string         `json:"status"`
	SessionRef        *string        `json:"session_ref"`
	Error             *string        `json:"error"`
	CreatedBy         string         `json:"created_by"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DispatchedAt      *time.Time     `json:"dispatched_at"`
}

func consoleJobWire(j gen.ConsoleJob) consoleJobJSON {
	params := map[string]any{}
	if len(j.Params) > 0 {
		// Params is operator-supplied display metadata; a malformed shape
		// degrades to empty rather than failing the row read.
		_ = jsonUnmarshal(j.Params, &params)
	}
	out := consoleJobJSON{
		ID:                uuidText(j.ID),
		Workflow:          j.Workflow,
		Goal:              j.Goal,
		Params:            params,
		Kickoff:           j.Kickoff,
		ClientOperationID: uuidText(j.ClientOperationID),
		Status:            j.Status,
		CreatedBy:         uuidText(j.CreatedBy),
		CreatedAt:         j.CreatedAt.Time,
		UpdatedAt:         j.UpdatedAt.Time,
	}
	out.SessionRef = j.SessionRef
	out.Error = j.Error
	if j.DispatchedAt.Valid {
		t := j.DispatchedAt.Time
		out.DispatchedAt = &t
	}
	return out
}

// ListConsoleWorkflows handles GET /control/console-workflows.
func (h *Handlers) ListConsoleWorkflows(w http.ResponseWriter, r *http.Request) {
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleWorkflows})
}

// GetConsoleConfig handles GET /control/console-config — the operator-
// tunable Terminu connection facts (system settings, hot-reloadable).
func (h *Handlers) GetConsoleConfig(w http.ResponseWriter, r *http.Request) {
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"terminu_origin": h.Settings.GetStringOr(r.Context(), "control.console.terminu_origin", "https://shell.japa.to"),
			"session_name":   h.Settings.GetStringOr(r.Context(), "control.console.session_name", "publisher"),
		},
	})
}

// ListConsoleJobs handles GET /control/console-jobs.
func (h *Handlers) ListConsoleJobs(w http.ResponseWriter, r *http.Request) {
	pg := pagination.Parse(r, 25, 100)
	status := r.URL.Query().Get("status")
	switch status {
	case "", "pending", "dispatched", "delivery_failed", "cancelled":
	default:
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "status must be one of pending, dispatched, delivery_failed, cancelled")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	total, err := gen.New(h.DB.Reader).CountConsoleJobs(r.Context(), gen.CountConsoleJobsParams{Status: status, Q: q})
	if err != nil {
		slog.Error("control: count console jobs", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to count console jobs")
		return
	}
	rows, err := gen.New(h.DB.Reader).ListConsoleJobs(r.Context(), gen.ListConsoleJobsParams{
		Status:       status,
		Q:            q,
		ResultLimit:  pg.PageSize,
		ResultOffset: pg.Offset,
	})
	if err != nil {
		slog.Error("control: list console jobs", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to list console jobs")
		return
	}
	jobs := make([]consoleJobJSON, 0, len(rows))
	for _, row := range rows {
		jobs = append(jobs, consoleJobWire(row))
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": jobs, "meta": pg.Meta(total)})
}

// GetConsoleJob handles GET /control/console-jobs/{id}.
func (h *Handlers) GetConsoleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := consoleUUIDParam(w, r, "id")
	if !ok {
		return
	}
	row, err := gen.New(h.DB.Reader).GetConsoleJob(r.Context(), id)
	if err != nil {
		writeNotFoundOrErr(w, err, "console_job_not_found", "Console job not found", "control: get console job")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleJobWire(row)})
}

type createConsoleJobInput struct {
	Workflow string            `json:"workflow"`
	Goal     string            `json:"goal"`
	Params   map[string]string `json:"params"`
}

// CreateConsoleJob handles POST /control/console-jobs — validates the
// workflow, renders the single-line kickoff, mints the client_operation_id
// the CLI agent will reuse verbatim on every write of the run.
func (h *Handlers) CreateConsoleJob(w http.ResponseWriter, r *http.Request) {
	userID, ok := requireUser(w, r)
	if !ok {
		return
	}
	var in createConsoleJobInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	wf := workflowByKey(in.Workflow)
	if wf == nil {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "unknown workflow")
		return
	}
	goal := strings.TrimSpace(in.Goal)
	if goal == "" {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "goal is required")
		return
	}
	if len(goal) > 2000 {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "goal must be at most 2000 characters")
		return
	}
	if in.Params == nil {
		in.Params = map[string]string{}
	}
	for _, f := range wf.Fields {
		if f.Required && strings.TrimSpace(in.Params[f.Key]) == "" {
			errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", f.Key+" is required for this workflow")
			return
		}
	}

	opid := uuid.New()
	kickoff := renderKickoff(wf, goal, in.Params, opid.String())
	if len(kickoff) > kickoffBudget {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "rendered kickoff exceeds the terminal insertion budget — shorten the goal")
		return
	}

	paramsJSON, _ := jsonMarshal(in.Params)
	row, err := gen.New(h.DB.Writer).CreateConsoleJob(r.Context(), gen.CreateConsoleJobParams{
		Workflow:          wf.Key,
		Goal:              goal,
		Params:            paramsJSON,
		Kickoff:           kickoff,
		ClientOperationID: pgtype.UUID{Bytes: opid, Valid: true},
		CreatedBy:         userID,
	})
	if err != nil {
		slog.Error("control: create console job", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to create console job")
		return
	}
	errpkg.WriteJSON(w, http.StatusCreated, map[string]any{"data": consoleJobWire(row)})
}

type patchConsoleJobInput struct {
	Kickoff    *string `json:"kickoff"`
	Status     *string `json:"status"`
	SessionRef *string `json:"session_ref"`
	Error      *string `json:"error"`
}

// UpdateConsoleJob handles PATCH /control/console-jobs/{id} — pre-dispatch
// kickoff edits and dispatch-outcome recording. The transition vocabulary
// is deliberately about delivery truth, never the agent's progress.
func (h *Handlers) UpdateConsoleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := consoleUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var in patchConsoleJobInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if in.Kickoff == nil && in.Status == nil {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "nothing to update")
		return
	}
	// Kickoff edits and outcome transitions are disjoint operations — a
	// request carrying both is ambiguous, and silently dropping one side
	// would hide a client bug. Reject it.
	if in.Kickoff != nil && in.Status != nil {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "kickoff and status cannot be patched together")
		return
	}

	// Validation precedes resource construction: a bad request must never
	// depend on the database being there to reject it.
	if in.Kickoff != nil {
		kickoff := singleLine(*in.Kickoff)
		if kickoff == "" {
			errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "kickoff must not be empty")
			return
		}
		if len(kickoff) > kickoffBudget {
			errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "kickoff exceeds the terminal insertion budget")
			return
		}
		q := gen.New(h.DB.Writer)
		row, err := q.UpdateConsoleJobKickoff(r.Context(), gen.UpdateConsoleJobKickoffParams{ID: id, Kickoff: kickoff})
		if err != nil {
			writeConflictOrErr(w, err, "console_job_not_editable", "Only pending jobs can be edited", "control: edit console job kickoff")
			return
		}
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleJobWire(row)})
		return
	}

	var sessionRef *string
	if in.SessionRef != nil && strings.TrimSpace(*in.SessionRef) != "" {
		v := strings.TrimSpace(*in.SessionRef)
		sessionRef = &v
	}

	switch *in.Status {
	case "dispatched", "delivery_failed", "cancelled":
	default:
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "status must be one of dispatched, delivery_failed, cancelled")
		return
	}

	q := gen.New(h.DB.Writer)
	switch *in.Status {
	case "dispatched":
		row, err := q.MarkConsoleJobDispatched(r.Context(), gen.MarkConsoleJobDispatchedParams{ID: id, SessionRef: sessionRef})
		if err != nil {
			writeConflictOrErr(w, err, "console_job_not_pending", "Only pending jobs can be marked dispatched", "control: dispatch console job")
			return
		}
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleJobWire(row)})
	case "delivery_failed":
		var errText *string
		if in.Error != nil && strings.TrimSpace(*in.Error) != "" {
			v := strings.TrimSpace(*in.Error)
			errText = &v
		}
		row, err := q.MarkConsoleJobDeliveryFailed(r.Context(), gen.MarkConsoleJobDeliveryFailedParams{ID: id, SessionRef: sessionRef, Error: errText})
		if err != nil {
			writeConflictOrErr(w, err, "console_job_not_failable", "Job cannot be marked delivery_failed from its current state", "control: fail console job")
			return
		}
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleJobWire(row)})
	case "cancelled":
		row, err := q.CancelConsoleJob(r.Context(), id)
		if err != nil {
			writeConflictOrErr(w, err, "console_job_not_cancellable", "Only pending or delivery_failed jobs can be cancelled", "control: cancel console job")
			return
		}
		errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": consoleJobWire(row)})
	}
}

// DeleteConsoleJob handles DELETE /control/console-jobs/{id}.
func (h *Handlers) DeleteConsoleJob(w http.ResponseWriter, r *http.Request) {
	id, ok := consoleUUIDParam(w, r, "id")
	if !ok {
		return
	}
	n, err := gen.New(h.DB.Writer).DeleteConsoleJob(r.Context(), id)
	if err != nil {
		slog.Error("control: delete console job", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to delete console job")
		return
	}
	if n == 0 {
		errpkg.WriteError(w, http.StatusNotFound, "console_job_not_found", "Console job not found")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"deleted": true}})
}

type clearConsoleJobsInput struct {
	OlderThanDays *int `json:"older_than_days"`
}

// ClearConsoleJobs handles POST /control/console-jobs/clear — bulk-removes
// finished rows. Pending rows are undelivered intent, never history, and
// are never cleared.
func (h *Handlers) ClearConsoleJobs(w http.ResponseWriter, r *http.Request) {
	var in clearConsoleJobsInput
	// Body is optional — absence clears all finished rows.
	if err := decodeJSONOptional(w, r, &in); err != nil {
		return
	}
	olderThan := pgtype.Timestamptz{}
	if in.OlderThanDays != nil && *in.OlderThanDays > 0 {
		olderThan = pgtype.Timestamptz{Time: time.Now().Add(-time.Duration(*in.OlderThanDays) * 24 * time.Hour), Valid: true}
	}
	n, err := gen.New(h.DB.Writer).ClearConsoleJobsFinished(r.Context(), olderThan)
	if err != nil {
		slog.Error("control: clear console jobs", "error", err)
		errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to clear console jobs")
		return
	}
	errpkg.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"cleared": n}})
}
