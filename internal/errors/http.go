// Package errors — HTTP response helpers for the canonical error envelope.
//
// These functions centralize the sentinel→HTTP-status mapping so that every
// handler package returns the same status code and machine-readable error
// code for the same sentinel error.  Callers should use HandleServiceError
// for service-layer errors and WriteError / WriteJSON for ad-hoc responses.
//
// Ref: japaconnect-engineering/conventions/api-response-format.md
// Ref: japaconnect-engineering/AGENTS.md Rule 5
package errors

import (
	"encoding"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	"github.com/jackc/pgx/v5"
)

// errorResponse is the JSON body returned for error responses.
// {"error": {"code": "...", "message": "..."}}.
type errorResponse struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// WriteJSON serializes the given value as JSON and writes it to the
// response with the given status code. It sets the Content-Type header
// to application/json. If serialization fails it logs the error so a
// truncated response is diagnosable. A nil value produces no body — this
// is correct for 204 No Content and other nil-body responses, avoiding
// the incorrect "null" payload that json.Encode would emit. Nil slices
// anywhere in the payload are normalized to empty arrays so list readers
// always see [] rather than null (see NormalizeJSON).
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if v == nil {
		return
	}

	if err := json.NewEncoder(w).Encode(NormalizeJSON(v)); err != nil {
		slog.Error("encoding JSON response", "error", err, "status", status)
	}
}

// NormalizeJSON rewrites nil slices as empty slices anywhere in a JSON
// response payload so list fields serialize as [] rather than null. Without
// this, zero-row queries surface "data": null — indistinguishable from a
// missing payload — because Go marshals nil slices to null. It is exported
// for the few specialized writers (MCP, AI tools, exports) that cannot use
// WriteJSON because they control their own headers or protocol envelope.
//
// The traversal handles the shapes response payloads actually contain:
// slices at any depth, structs (so NULL Postgres array columns scanned into
// nil slice fields of sqlc rows become []), string-keyed maps including
// map[string]any envelopes, and pointers to composites. Two kinds of values
// are deliberately opaque:
//
//   - types implementing json.Marshaler or encoding.TextMarshaler (or whose
//     pointer does) control their own serialization — this keeps nil
//     json.RawMessage marshaling as null instead of corrupting it into an
//     invalid empty document, and leaves pgtype/time internals untouched;
//   - structs with any unexported field, because reflection cannot rebuild
//     those without zeroing the hidden state (time.Time would be destroyed);
//   - byte slices, which are binary payloads rather than semantic lists.
//
// Normalization is type-preserving throughout, so reflection Set calls are
// always assignable. Real nulls (nil pointers, nil interfaces, nil maps) are
// never rewritten — only nil slices.
func NormalizeJSON(v any) any {
	return normalizeJSONValue(v, 0)
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

func isOpaqueType(typ reflect.Type) bool {
	return typ.Implements(jsonMarshalerType) ||
		reflect.PointerTo(typ).Implements(jsonMarshalerType) ||
		typ.Implements(textMarshalerType) ||
		reflect.PointerTo(typ).Implements(textMarshalerType)
}

func normalizeJSONValue(v any, depth int) any {
	if v == nil || depth > 12 {
		return v
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return v
		}
		switch rv.Type().Elem().Kind() {
		case reflect.Struct, reflect.Slice, reflect.Map, reflect.Interface:
			nv := normalizeJSONValue(rv.Elem().Interface(), depth+1)
			if nv == nil {
				return v
			}
			np := reflect.New(rv.Type().Elem())
			np.Elem().Set(reflect.ValueOf(nv))
			return np.Interface()
		}
		return v

	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 || isOpaqueType(rv.Type()) {
			return v
		}
		if rv.IsNil() {
			return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		for i := 0; i < rv.Len(); i++ {
			el := normalizeJSONValue(rv.Index(i).Interface(), depth+1)
			if el == nil {
				out.Index(i).Set(reflect.Zero(rv.Type().Elem()))
			} else {
				out.Index(i).Set(reflect.ValueOf(el))
			}
		}
		return out.Interface()

	case reflect.Map:
		if rv.IsNil() || rv.Type().Key().Kind() != reflect.String {
			return v
		}
		switch rv.Type().Elem().Kind() {
		case reflect.Struct, reflect.Slice, reflect.Map, reflect.Interface, reflect.Pointer:
			out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				nv := normalizeJSONValue(iter.Value().Interface(), depth+1)
				if nv == nil {
					out.SetMapIndex(iter.Key(), reflect.Zero(rv.Type().Elem()))
				} else {
					out.SetMapIndex(iter.Key(), reflect.ValueOf(nv))
				}
			}
			return out.Interface()
		}
		return v

	case reflect.Struct:
		typ := rv.Type()
		if isOpaqueType(typ) {
			return v
		}
		for i := 0; i < typ.NumField(); i++ {
			if typ.Field(i).PkgPath != "" {
				return v
			}
		}
		out := reflect.New(typ).Elem()
		for i := 0; i < typ.NumField(); i++ {
			nv := normalizeJSONValue(rv.Field(i).Interface(), depth+1)
			if nv == nil {
				out.Field(i).Set(reflect.Zero(typ.Field(i).Type))
			} else {
				out.Field(i).Set(reflect.ValueOf(nv))
			}
		}
		return out.Interface()
	}

	return v
}

// WriteError writes a JSON error response following the JapaConnect API
// error format. The code is a machine-readable snake_case string the
// frontend can switch on; the message is a human-readable explanation.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, errorResponse{
		Error: errorBody{
			Code:    code,
			Message: message,
		},
	})
}

// WriteErrorData writes a JSON error response following the JapaConnect
// API error format, with an optional data object carrying
// machine-readable context (e.g. a conflicting resource id or a
// retry timestamp). The data field is omitted when nil or empty.
func WriteErrorData(w http.ResponseWriter, status int, code, message string, data map[string]any) {
	body := errorBody{
		Code:    code,
		Message: message,
	}
	if len(data) > 0 {
		body.Data = data
	}

	WriteJSON(w, status, errorResponse{Error: body})
}

// stripSentinelPrefix removes the sentinel error's message prefix from
// a wrapped error message.  For fmt.Errorf("%w: detail", sentinel) it
// returns just "detail".  If the error message does not contain the
// sentinel prefix, the full message is returned unchanged.  When the
// error IS the bare sentinel (message == sentinel message), the sentinel
// message itself is returned so the caller never gets an empty string.
func stripSentinelPrefix(err, sentinel error) string {
	msg := err.Error()
	prefix := sentinel.Error()

	if !strings.HasPrefix(msg, prefix) {
		return msg
	}

	rest := strings.TrimPrefix(msg, prefix)
	// Strip the common ": " separator, then any leading whitespace.
	rest = strings.TrimPrefix(rest, ": ")
	rest = strings.TrimLeft(rest, " ")

	if rest == "" {
		return prefix
	}

	return rest
}

// HandleServiceError translates a service-layer error into the canonical
// HTTP response for the JapaConnect API.  It checks every sentinel
// defined in this package plus pgx.ErrNoRows, so callers do not need to
// enumerate sentinels individually.
//
// Handlers that have additional package-specific error sentinels should
// check those first, then call this function for the shared set.
//
// The mapping is:
//
//	ErrNotFound / pgx.ErrNoRows        → 404 not_found
//	ErrDuplicate / ErrAlreadyExists    → 409 already_exists
//	ErrRequired                        → 400 validation_error
//	ErrInvalid                         → 400 validation_error
//	ErrForbidden                       → 403 forbidden
//	ErrBelongsToAnother                → 403 forbidden
//	ErrExpired                         → 401 expired
//	ErrMaxDepth                        → 400 depth_exceeded
//	ErrInvalidStatusTransition         → 409 invalid_status_transition
//	ErrStatusDerived                   → 409 status_derived
//	ErrNotDeleted                      → 409 not_deleted
//	ErrInsufficientBalance             → 422 insufficient_balance
//	ErrRateLimited                     → 429 rate_limit_exceeded
//	ErrNotImplemented                  → 501 not_implemented
//	default                            → 500 internal_error
func HandleServiceError(w http.ResponseWriter, err error) {
	switch {
	// --- 404 Not Found ---
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, ErrNotFound):
		WriteError(w, http.StatusNotFound, "not_found", "Resource not found")
	case errors.Is(err, ErrFeatureDisabled):
		WriteError(w, http.StatusNotFound, "feature_disabled", "Feature is disabled")

	// --- 409 Conflict ---
	case errors.Is(err, ErrDuplicate), errors.Is(err, ErrAlreadyExists):
		WriteError(w, http.StatusConflict, "already_exists", "Resource already exists")
	case errors.Is(err, ErrStaleWrite):
		WriteError(w, http.StatusConflict, "stale_write",
			"This resource was modified by someone else. Reload and retry.")
	case errors.Is(err, ErrInvalidStatusTransition):
		WriteError(w, http.StatusConflict, "invalid_status_transition", stripSentinelPrefix(err, ErrInvalidStatusTransition))
	case errors.Is(err, ErrStatusDerived):
		WriteError(w, http.StatusConflict, "status_derived", stripSentinelPrefix(err, ErrStatusDerived))
	case errors.Is(err, ErrInUse):
		WriteError(w, http.StatusConflict, "in_use", stripSentinelPrefix(err, ErrInUse))
	case errors.Is(err, ErrNotDeleted):
		WriteError(w, http.StatusConflict, "not_deleted",
			"Resource must be deleted before it can be permanently removed")

	// --- 400 Bad Request ---
	case errors.Is(err, ErrRequired):
		WriteError(w, http.StatusBadRequest, "validation_error", stripSentinelPrefix(err, ErrRequired))
	case errors.Is(err, ErrInvalid):
		WriteError(w, http.StatusBadRequest, "validation_error", stripSentinelPrefix(err, ErrInvalid))
	case errors.Is(err, ErrMaxDepth):
		WriteError(w, http.StatusBadRequest, "depth_exceeded", stripSentinelPrefix(err, ErrMaxDepth))

	// --- 403 Forbidden ---
	case errors.Is(err, ErrForbidden):
		WriteError(w, http.StatusForbidden, "forbidden", stripSentinelPrefix(err, ErrForbidden))
	case errors.Is(err, ErrBelongsToAnother):
		WriteError(w, http.StatusForbidden, "forbidden", stripSentinelPrefix(err, ErrBelongsToAnother))
	case errors.Is(err, ErrQuotaExceeded):
		WriteError(w, http.StatusForbidden, "quota_exceeded", stripSentinelPrefix(err, ErrQuotaExceeded))

	// --- 401 Unauthorized ---
	case errors.Is(err, ErrExpired):
		WriteError(w, http.StatusUnauthorized, "expired", stripSentinelPrefix(err, ErrExpired))

	// --- 422 Unprocessable Entity ---
	case errors.Is(err, ErrInsufficientBalance):
		WriteError(w, http.StatusUnprocessableEntity, "insufficient_balance", stripSentinelPrefix(err, ErrInsufficientBalance))

	// --- 429 Too Many Requests ---
	case errors.Is(err, ErrRateLimited):
		WriteError(w, http.StatusTooManyRequests, "rate_limit_exceeded", stripSentinelPrefix(err, ErrRateLimited))

	// --- 501 Not Implemented ---
	case errors.Is(err, ErrNotImplemented):
		WriteError(w, http.StatusNotImplemented, "not_implemented", stripSentinelPrefix(err, ErrNotImplemented))

	// --- Postgres constraint violations ---
	// Services that bubble a raw pg error up through fmt.Errorf("...: %w")
	// without mapping it to a sentinel would otherwise land in the 500
	// default below — a misleading status and message for what is really a
	// client-correctable conflict. Map the two common conflict classes
	// centrally so every handler gets a useful response for free.
	case IsUniqueViolation(err):
		WriteError(w, http.StatusConflict, "already_exists", "Resource already exists")
	case IsFKViolation(err):
		// Deliberately NOT "in_use": that code is reserved for the ErrInUse
		// sentinel emitted on delete-side conflicts (admin UIs offer a
		// force-delete flow on it). A 23503 here can also be insert-side
		// (a child referencing a missing parent), where "in use" and
		// force-delete are the wrong semantics entirely.
		WriteError(w, http.StatusConflict, "reference_conflict",
			"Operation conflicts with a related record")
	case IsNotNullViolation(err):
		// A required column was left unset — when the column maps to a
		// request field this is a validation failure, not a server fault.
		// Generic message on purpose: column/constraint names are schema
		// internals, not user-facing detail.
		WriteError(w, http.StatusBadRequest, "validation_error",
			"A required field is missing")
	case IsCheckViolation(err):
		WriteError(w, http.StatusBadRequest, "validation_error",
			"The request violates a data constraint")

	// --- 500 Internal Server Error ---
	default:
		WriteError(w, http.StatusInternalServerError, "internal_error", "An unexpected error occurred. Please try again later.")
	}
}
