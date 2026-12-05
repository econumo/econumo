package model

import (
	"strings"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// RequestUserDeletionRequest has no Validate: a passwordless user, or anyone
// on a server with password sign-in disabled, sends an empty password.
type RequestUserDeletionRequest struct {
	Password string `json:"password"`
	// TokenID is the presenting token's row id, set by the handler, never
	// decoded: desktop mode answers only a session.
	TokenID vo.Id `json:"-"`
}

// RequestUserDeletionResult carries the code only in desktop mode, where no
// email is sent: it is the proof the final call presents, held by the client
// that passed the password check.
type RequestUserDeletionResult struct {
	Code string `json:"code,omitempty"`
}

type ConfirmUserDeletionRequest struct {
	Code string `json:"code"`
}

func (r ConfirmUserDeletionRequest) Validate() error {
	if strings.TrimSpace(r.Code) == "" {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

type ConfirmUserDeletionResult struct{}

// ScheduleUserDeletionRequest carries the emailed code again, so another
// credential of the same user cannot finish a deletion it never saw the code for.
type ScheduleUserDeletionRequest struct {
	Code string `json:"code"`
}

func (r ScheduleUserDeletionRequest) Validate() error {
	return ConfirmUserDeletionRequest(r).Validate()
}

type ScheduleUserDeletionResult struct{}
