package domain

import "errors"

// Sentinel errors, matched with errors.Is. Adapters wrap them with
// fmt.Errorf("context: %w", domain.ErrXxx), so the HTTP layer can still
// match while keeping context. Messages are user-facing (the HTTP layer
// returns err.Error() to the client), so keep them short and jargon-free.
var (
	ErrNotFound       = errors.New("not found")
	ErrSeasonComplete = errors.New("season already complete")
	ErrAlreadyPlayed  = errors.New("match already played")
	ErrNotPlayed      = errors.New("match not yet played")
	ErrInvalidInput   = errors.New("invalid input")
)

// FieldError is a validation error that names the offending input
// field. It satisfies errors.Is(err, ErrInvalidInput) so the HTTP
// layer maps it to 400 and can extract Field for the response body.
type FieldError struct {
	Field   string // e.g. "team_ids", "home_goals", "" when whole body
	Message string // e.g. "must be even and at least 2"
}

func (e *FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// Is reports whether err matches ErrInvalidInput. Lets handlers and
// the HTTP layer use errors.Is uniformly across plain sentinels and
// rich FieldError values.
func (e *FieldError) Is(target error) bool { return target == ErrInvalidInput }

// Invalid returns a *FieldError. Field may be empty when the failure
// is about the request as a whole (e.g. body too large).
func Invalid(field, msg string) error {
	return &FieldError{Field: field, Message: msg}
}
