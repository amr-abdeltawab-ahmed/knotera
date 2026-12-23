package controller

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"knotera/internal/service"
)

const maxBody = 1 << 20

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string, details any) {
	writeJSON(w, status, map[string]apiError{"error": {code, message, details}})
}

// fail maps a service error to a response. Unknown errors are logged, not shown.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	if invalid, ok := errors.AsType[service.ValidationError](err); ok {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "Input is not valid", invalid)
		return
	}
	if inUse, ok := errors.AsType[service.InUseError](err); ok {
		writeError(w, http.StatusConflict, "conflict", inUse.Error(), nil)
		return
	}
	switch {
	case errors.Is(err, service.ErrUnauthenticated), errors.Is(err, service.ErrInvalidLogin),
		errors.Is(err, service.ErrBadSignature):
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error(), nil)
	case errors.Is(err, service.ErrRegistrationClosed):
		writeError(w, http.StatusForbidden, "forbidden", err.Error(), nil)
	case errors.Is(err, service.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Not found", nil)
	case errors.Is(err, service.ErrEmailTaken), errors.Is(err, service.ErrStaleVersion), errors.Is(err, service.ErrFinished):
		writeError(w, http.StatusConflict, "conflict", err.Error(), nil)
	case errors.Is(err, service.ErrUnreadable):
		writeError(w, http.StatusInternalServerError, "internal", err.Error(), nil)
	default:
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Something went wrong", nil)
	}
}

func tooMany(w http.ResponseWriter, window time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
	writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests, try again later", nil)
}

// readPage parses the cursor and limit query parameters.
func readPage(r *http.Request) (cursor *string, limit int) {
	if value := r.FormValue("cursor"); value != "" {
		cursor = &value
	}
	limit, _ = strconv.Atoi(r.FormValue("limit"))
	if limit < 1 || limit > 100 {
		limit = 50
	}
	return cursor, limit
}

// writePage expects one item more than limit when there is a next page.
func writePage[T any](w http.ResponseWriter, items []T, limit int, id func(T) string) {
	var next *string
	if len(items) > limit {
		items = items[:limit]
		last := id(items[limit-1])
		next = &last
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": next})
}

// readJSON decodes the body into dst, or writes an error and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json", nil)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if err == nil {
		if _, err = dec.Token(); err == io.EOF {
			return true
		}
		err = errors.New("unexpected data after JSON body")
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "Request body is too large", nil)
	} else {
		writeError(w, http.StatusBadRequest, "bad_request", "Request body is not valid JSON for this endpoint", nil)
	}
	return false
}

// ProtectCrossOrigin rejects state-changing requests from other sites. Webhooks
// do not use the session cookie, so they are exempt.
func ProtectCrossOrigin(next http.Handler) http.Handler {
	csrf := http.NewCrossOriginProtection()
	csrf.AddInsecureBypassPattern("/hooks/")
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "forbidden", "Cross-origin request rejected", nil)
	}))
	return csrf.Handler(next)
}
