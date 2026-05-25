// Package httpx wires the league service to HTTP.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mehmetborasarioglu/insider-case-study/internal/domain"
)

// maxBodyBytes caps incoming JSON bodies. Our biggest payload is a few
// dozen bytes, so 1 MiB is generous; anything larger is buggy or hostile.
const maxBodyBytes = 1 << 20

// errorBody is the JSON envelope for error responses.
//
// Shape:
//
//	{ "error": "must be a positive integer",
//	  "code":  "invalid_input",
//	  "field": "id" }
//
// "error" is the human readable message. "code" is a stable
// machine readable token clients can switch on. "field" is set when
// the failure is tied to a specific input.
type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	Field string `json:"field,omitempty"`
}

// Error codes returned to clients. Keep these short, snake_case, and
// stable: clients may switch on them.
const (
	codeInvalidInput     = "invalid_input"
	codeNotFound         = "not_found"
	codeSeasonComplete   = "season_complete"
	codeMatchAlreadyDone = "match_already_played"
	codeMatchNotPlayed   = "match_not_played"
	codeInternal         = "internal"
)

// writeError turns a domain error into an HTTP status plus JSON body.
// Internal errors get logged and replaced with a generic message so
// we never leak implementation details to the client.
func writeError(w http.ResponseWriter, r *http.Request, err error) {
	// FieldError carries field + message. Check first so the rich
	// payload reaches the client even when wrapped.
	var fe *domain.FieldError
	if errors.As(err, &fe) {
		writeJSON(w, http.StatusBadRequest, errorBody{
			Error: fe.Message,
			Code:  codeInvalidInput,
			Field: fe.Field,
		})
		return
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{
			Error: err.Error(),
			Code:  codeNotFound,
		})
	case errors.Is(err, domain.ErrSeasonComplete):
		writeJSON(w, http.StatusConflict, errorBody{
			Error: err.Error(),
			Code:  codeSeasonComplete,
		})
	case errors.Is(err, domain.ErrAlreadyPlayed):
		writeJSON(w, http.StatusConflict, errorBody{
			Error: err.Error(),
			Code:  codeMatchAlreadyDone,
		})
	case errors.Is(err, domain.ErrNotPlayed):
		writeJSON(w, http.StatusConflict, errorBody{
			Error: err.Error(),
			Code:  codeMatchNotPlayed,
		})
	case errors.Is(err, domain.ErrInvalidInput):
		// Service-layer wraps with %w(ErrInvalidInput) without a
		// FieldError. Surface the wrapped message as-is.
		writeJSON(w, http.StatusBadRequest, errorBody{
			Error: err.Error(),
			Code:  codeInvalidInput,
		})
	default:
		slog.ErrorContext(r.Context(), "internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, errorBody{
			Error: "internal error",
			Code:  codeInternal,
		})
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}

// decodeJSON enforces the body size cap and unknown-field rejection,
// then translates any decode failure into a precise FieldError so the
// client gets a useful message instead of a leaky stdlib string.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return translateDecodeError(err)
	}
	// Reject trailing junk (e.g. two JSON objects concatenated). The
	// decoder ignores anything after the first value by default; calling
	// Decode again should return io.EOF. json.RawMessage is the
	// canonical "anything" target and avoids the struct allocation.
	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return domain.Invalid("", "request body must contain a single JSON object")
	}
	return nil
}

// translateDecodeError converts a json.Decoder failure into a
// FieldError with a concrete, client-safe message.
func translateDecodeError(err error) error {
	var (
		syntaxErr   *json.SyntaxError
		typeErr     *json.UnmarshalTypeError
		maxBytesErr *http.MaxBytesError
	)
	switch {
	case errors.As(err, &maxBytesErr):
		return domain.Invalid("", fmt.Sprintf("request body too large (max %d bytes)", maxBytesErr.Limit))
	case errors.Is(err, io.EOF):
		return domain.Invalid("", "request body must not be empty")
	case errors.As(err, &syntaxErr):
		return domain.Invalid("", fmt.Sprintf("request body is not valid JSON (offset %d)", syntaxErr.Offset))
	case errors.As(err, &typeErr):
		return domain.Invalid(typeErr.Field, fmt.Sprintf("expected %s", typeErr.Type.String()))
	}
	// json.Decoder reports unknown fields as a plain errors.New, so we
	// have to string-match. Format: `json: unknown field "foo"`.
	if msg := err.Error(); strings.HasPrefix(msg, "json: unknown field ") {
		field := strings.Trim(strings.TrimPrefix(msg, "json: unknown field "), `"`)
		return domain.Invalid(field, "unknown field")
	}
	return domain.Invalid("", "request body could not be parsed")
}
