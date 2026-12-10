// Package httpx contains small, dependency-free helpers for JSON HTTP APIs:
// strict request decoding, typed API errors and consistent responses.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// MaxBodyBytes bounds every JSON request body.
const MaxBodyBytes = 1 << 20

// Error is an API error with a stable machine-readable code.
type Error struct {
	Status  int               `json:"-"`
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
	// RetryAfter, when > 0, is sent as the Retry-After header (seconds).
	RetryAfter int `json:"-"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// NewError builds an API error.
func NewError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Common errors.
var (
	ErrUnauthorized = NewError(http.StatusUnauthorized, "unauthorized", "authentication required")
	ErrForbidden    = NewError(http.StatusForbidden, "forbidden", "you do not have permission to perform this action")
	ErrNotFound     = NewError(http.StatusNotFound, "not_found", "resource not found")
	ErrRateLimited  = NewError(http.StatusTooManyRequests, "rate_limited", "too many requests, please slow down")
)

// BadRequest returns a 400 error with the given code.
func BadRequest(code, msg string) *Error { return NewError(http.StatusBadRequest, code, msg) }

// Conflict returns a 409 error.
func Conflict(code, msg string) *Error { return NewError(http.StatusConflict, code, msg) }

// WriteJSON writes v with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil || status == http.StatusNoContent {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// NoContent writes 204.
func NoContent(w http.ResponseWriter) { w.WriteHeader(http.StatusNoContent) }

// WriteError converts err into a JSON error response. Unknown errors are logged
// and reported as a generic 500 without leaking internals.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		slog.ErrorContext(r.Context(), "internal error", "err", err, "path", r.URL.Path, "method", r.Method)
		apiErr = NewError(http.StatusInternalServerError, "internal_error", "an internal error occurred")
	}
	if apiErr.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(apiErr.RetryAfter))
	}
	WriteJSON(w, apiErr.Status, map[string]any{"error": apiErr})
}

// DecodeJSON strictly decodes a single JSON object into dst.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	// A body without a Content-Type is refused too: browsers send such
	// requests cross-origin without a CORS preflight (e.g. a fetch() of a
	// Blob), so accepting them would weaken the CSRF defences of cookie flows.
	ct := r.Header.Get("Content-Type")
	if (ct == "" && r.ContentLength != 0) || (ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json")) {
		return NewError(http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		var syntaxErr *json.SyntaxError
		var typeErr *json.UnmarshalTypeError
		switch {
		case errors.As(err, &maxErr):
			return NewError(http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
		case errors.Is(err, io.EOF):
			return BadRequest("invalid_json", "request body must not be empty")
		case errors.As(err, &syntaxErr):
			return BadRequest("invalid_json", fmt.Sprintf("malformed JSON at offset %d", syntaxErr.Offset))
		case errors.As(err, &typeErr):
			return BadRequest("invalid_json", fmt.Sprintf("field %q has the wrong type", typeErr.Field))
		case strings.HasPrefix(err.Error(), "json: unknown field"):
			return BadRequest("invalid_json", strings.TrimPrefix(err.Error(), "json: "))
		default:
			return BadRequest("invalid_json", "malformed JSON body")
		}
	}
	if dec.More() {
		return BadRequest("invalid_json", "body must contain a single JSON object")
	}
	return nil
}

// Validator accumulates field validation errors.
type Validator struct{ fields map[string]string }

// Check records msg for field when ok is false (first error per field wins).
func (v *Validator) Check(ok bool, field, msg string) {
	if ok {
		return
	}
	if v.fields == nil {
		v.fields = map[string]string{}
	}
	if _, exists := v.fields[field]; !exists {
		v.fields[field] = msg
	}
}

// Err returns a 422 error when any check failed.
func (v *Validator) Err() error {
	if len(v.fields) == 0 {
		return nil
	}
	return &Error{Status: http.StatusUnprocessableEntity, Code: "validation_failed", Message: "one or more fields are invalid", Fields: v.fields}
}

// Pagination holds validated page parameters.
type Pagination struct {
	Limit  int
	Offset int
}

// ParsePagination reads ?limit=&offset= with sane bounds.
func ParsePagination(r *http.Request, defLimit, maxLimit int) Pagination {
	p := Pagination{Limit: defLimit}
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		p.Limit = min(v, maxLimit)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v > 0 {
		p.Offset = min(v, 1_000_000)
	}
	return p
}
