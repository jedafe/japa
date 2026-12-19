// Package control — console_helpers.go: small shared utilities for the
// agent-console handlers. Separated so the handler file reads as the
// endpoint contract.
//
// Ref: .jeos/specs/2026-12-19-control-agent-console.md
package control

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	errpkg "github.com/jedafe/japa/internal/errors"
)

func uuidText(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }

func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

// consoleUUIDParam parses a chi URL uuid parameter, writing the 400 itself.
func consoleUUIDParam(w http.ResponseWriter, r *http.Request, param string) (pgtype.UUID, bool) {
	id, err := parseUUIDParam(r, param)
	if err != nil {
		errpkg.WriteError(w, http.StatusBadRequest, "invalid_id", "Invalid id")
		return pgtype.UUID{}, false
	}
	return id, true
}

// decodeJSON parses a required JSON body with the standard 422 contract.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "invalid JSON body")
		return err
	}
	return nil
}

// decodeJSONOptional tolerates an empty body (EOF) — used by endpoints
// whose payload is entirely optional.
func decodeJSONOptional(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		errpkg.WriteError(w, http.StatusUnprocessableEntity, "validation_error", "invalid JSON body")
		return err
	}
	return nil
}

// writeNotFoundOrErr renders 404 for pgx.ErrNoRows with the given machine
// code; anything else is an unexpected 500 with the log context.
func writeNotFoundOrErr(w http.ResponseWriter, err error, code, msg, logCtx string) {
	if errors.Is(err, pgx.ErrNoRows) {
		errpkg.WriteError(w, http.StatusNotFound, code, msg)
		return
	}
	slog.Error(logCtx, "error", err)
	errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Internal error")
}

// writeConflictOrErr renders 409 for pgx.ErrNoRows on guarded UPDATEs —
// the row exists but its current state fails the transition guard, which
// is a conflict, not an absence. Anything else is an unexpected 500.
func writeConflictOrErr(w http.ResponseWriter, err error, code, msg, logCtx string) {
	if errors.Is(err, pgx.ErrNoRows) {
		errpkg.WriteError(w, http.StatusConflict, code, msg)
		return
	}
	slog.Error(logCtx, "error", err)
	errpkg.WriteError(w, http.StatusInternalServerError, "internal_error", "Internal error")
}
