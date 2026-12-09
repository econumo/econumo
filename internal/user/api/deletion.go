package api

import (
	"context"
	"net/http"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/middleware"
)

// scheduleWriteDeadline matches the page's wait for the final request: in
// desktop mode it runs the whole wipe, which may outlast the server's
// 60-second write timeout. In server mode it is a quick mark either way.
const scheduleWriteDeadline = 5 * time.Minute

// RequestUserDeletion handles POST /api/v1/user/request-user-deletion (auth).
//
// @Summary     Request deleting the user's data
// @Description Verifies the password (an empty one for a user without a password, or when password sign-in is disabled on the server) and emails a code that confirms the deletion. Returns an empty success envelope. In desktop mode nothing is emailed: only the user's own session may call it (403 for any other token), the request is stored confirmed, and the response carries the code for schedule-user-deletion.
// @Tags        User
// @Accept      json
// @Produce     json
// @Param       request body     model.RequestUserDeletionRequest true "Request user deletion request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.RequestUserDeletionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     403     {object} apidoc.JsonResponseError "Desktop mode only: a full-scope token that is not the caller's own session (a personal or OAuth token). The body is the 403 envelope, with errors as an empty array. Scope-restricted tokens are refused earlier with 401."
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/user/request-user-deletion [post]
func (h *Handlers) RequestUserDeletion(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.RequestUserDeletionRequest) (*model.RequestUserDeletionResult, error) {
		req.TokenID, _ = middleware.TokenIDFromCtx(ctx)
		return h.svc.RequestUserDeletion(ctx, userID, req)
	})
}

// ConfirmUserDeletion handles POST /api/v1/user/confirm-user-deletion (auth).
//
// @Summary     Confirm the code for deleting the user's data
// @Description Checks the emailed code and records the confirmation; nothing is deleted and no one is signed out. Repeating it with the same code while the code is valid succeeds again. Within 15 minutes of the first confirmation, schedule-user-deletion marks the user for deletion. Returns an empty success envelope.
// @Tags        User
// @Accept      json
// @Produce     json
// @Param       request body     model.ConfirmUserDeletionRequest true "Confirm user deletion request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ConfirmUserDeletionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/user/confirm-user-deletion [post]
func (h *Handlers) ConfirmUserDeletion(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ConfirmUserDeletionRequest) (*model.ConfirmUserDeletionResult, error) {
		return h.svc.ConfirmUserDeletion(ctx, userID, req)
	})
}

// ScheduleUserDeletion handles POST /api/v1/user/schedule-user-deletion (auth).
// The mark revokes every credential, the presenting session included, so this
// is the session's last successful request.
//
// @Summary     Schedule deleting the user's data
// @Description Marks the user for deletion, which signs them out everywhere, once the emailed code was confirmed with confirm-user-deletion no more than 15 minutes earlier. Takes the same emailed code again; wrong codes count toward the same attempt limit as confirm-user-deletion. Signing in again before the wipe cancels it. Returns an empty success envelope. In desktop mode it marks AND deletes the user's data at once, in one transaction, with no grace period and no undo (the code comes from request-user-deletion; there is no confirm step); a failure changes nothing.
// @Tags        User
// @Accept      json
// @Produce     json
// @Param       request body     model.ScheduleUserDeletionRequest true "Schedule user deletion request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.ScheduleUserDeletionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/user/schedule-user-deletion [post]
func (h *Handlers) ScheduleUserDeletion(w http.ResponseWriter, r *http.Request) {
	middleware.ExtendWriteDeadline(w, scheduleWriteDeadline)
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ScheduleUserDeletionRequest) (*model.ScheduleUserDeletionResult, error) {
		return h.svc.ScheduleUserDeletion(ctx, userID, req)
	})
}
