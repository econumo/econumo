package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// appBusy turns an app change that kept losing races into a refusal the user
// can retry; the CLI keeps the plain error.
func appBusy(err error) error {
	if errors.Is(err, authserver.ErrAppBusy) {
		return &errs.ValidationError{Msg: "This app is being updated. Try again in a moment.", MsgCode: errs.CodeAuthServerAppBusy}
	}
	return err
}

func tokenID(ctx context.Context) vo.Id {
	id, _ := middleware.TokenIDFromCtx(ctx)
	return id
}

// GetAppList handles GET /api/v1/apps/get-app-list.
//
// @Summary     List apps
// @Description Returns the embedded apps the caller sees (official ones and the ones they installed by address), those in an account folder first, in the order of the folders, then the rest in the launcher order with a null folderId. A session token only.
// @Tags        Apps
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=[]model.AppView}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/get-app-list [get]
func (h *Handlers) GetAppList(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, func(ctx context.Context, userID vo.Id) ([]model.AppView, error) {
		return h.svc.ListUserApps(ctx, userID, tokenID(ctx))
	})
}

// PreviewApp handles POST /api/v1/apps/preview-app.
//
// @Summary     Preview an app by its address
// @Description Fetches the app's manifest and returns what the install screen shows. Stores nothing. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.PreviewAppRequest true "App address"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppPreviewResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/preview-app [post]
func (h *Handlers) PreviewApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.PreviewAppRequest) (model.AppPreviewResult, error) {
		return h.svc.PreviewApp(ctx, userID, tokenID(ctx), req)
	})
}

// InstallApp handles POST /api/v1/apps/install-app.
//
// @Summary     Install an app
// @Description Puts an official app on the launcher (id), or installs and approves the app at an address (url): permissions is the list the user was shown, grant the optional permissions they switched on. A read-only account may install by id only. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.InstallAppRequest true "Install request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/install-app [post]
func (h *Handlers) InstallApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.InstallAppRequest) (model.AppView, error) {
		// The route is open to a read-only account so it can install an official
		// app, which only puts it on the launcher; installing by address adds a
		// client and stays a write.
		if level, _ := middleware.AccessLevelFromCtx(ctx); level != model.AccessLevelFull && strings.TrimSpace(req.ID) == "" {
			return model.AppView{}, &errs.PaymentRequiredError{Msg: "Read-only access. Write operations are disabled.", Code: errs.CodeReadonlyAccess}
		}
		return h.svc.InstallApp(ctx, userID, tokenID(ctx), req)
	})
}

// UpdateApp handles POST /api/v1/apps/update-app.
//
// @Summary     Update an app
// @Description Fetches the manifest of an app the user installed by address again. A change to its permission list or origin clears the approval. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.AppIDRequest true "App id"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/update-app [post]
func (h *Handlers) UpdateApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.AppIDRequest) (model.AppView, error) {
		v, err := h.svc.UpdateUserApp(ctx, userID, tokenID(ctx), req)
		return v, appBusy(err)
	})
}

// UninstallApp handles POST /api/v1/apps/uninstall-app.
//
// @Summary     Uninstall an app
// @Description Ends the user's access to the app: its approval, codes and connections go. An app installed by address is deleted; an official one stays available to install again. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.AppIDRequest true "App id"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppRemovalResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/uninstall-app [post]
func (h *Handlers) UninstallApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.AppIDRequest) (model.AppRemovalResult, error) {
		v, err := h.svc.UninstallApp(ctx, userID, tokenID(ctx), req)
		return v, appBusy(err)
	})
}

// ApproveApp handles POST /api/v1/apps/approve-app.
//
// @Summary     Approve an app
// @Description Records the user's approval of the origin and permission list they were shown, granting every required permission and the optional ones in grant; refused with authserver.manifest_changed when the app's stored ones differ. The same consent again keeps the approval; any other mints a new one. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.ApproveAppRequest true "Approval"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/approve-app [post]
func (h *Handlers) ApproveApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.ApproveAppRequest) (model.AppView, error) {
		return h.svc.ApproveApp(ctx, userID, tokenID(ctx), req)
	})
}

// SetAppOrder handles POST /api/v1/apps/set-app-order.
//
// @Summary     Order the app launcher
// @Description Stores the launcher order, which apps in no account folder follow; ids of apps the user does not see are dropped. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.SetAppOrderRequest true "App ids in launcher order"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppEmptyResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/set-app-order [post]
func (h *Handlers) SetAppOrder(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SetAppOrderRequest) (model.AppEmptyResult, error) {
		return h.svc.SetAppOrder(ctx, userID, tokenID(ctx), req)
	})
}

// MoveApp handles POST /api/v1/apps/move-app.
//
// @Summary     Move an app
// @Description Puts an installed app into one of the caller's account folders, right after the account or app named by afterId (null: to the front; an unknown id: to the end), or takes it out of its folder when folderId is null (afterId is then ignored), and answers the app view. Allowed while the account is read-only. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.MoveAppRequest true "App id, the row before it and the folder, or null for none"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     403     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/move-app [post]
func (h *Handlers) MoveApp(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.MoveAppRequest) (model.AppView, error) {
		return h.svc.MoveApp(ctx, userID, tokenID(ctx), req)
	})
}

// SetAppNotifications handles POST /api/v1/apps/set-app-notifications.
//
// @Summary     Set an app's notification switches
// @Description Sets both switches of an approved app absolutely and answers the app view. Send off stops what is still on its way to external channels; both off also deletes every stored notification of the app for the user. Refused with authserver.app_not_approved when the app has no current approval, and with authserver.app_notifications_not_approved when the approval does not include notifications. Allowed while the account is read-only. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.SetAppNotificationsRequest true "App id and both switches"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/set-app-notifications [post]
func (h *Handlers) SetAppNotifications(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SetAppNotificationsRequest) (model.AppView, error) {
		return h.svc.SetAppNotifySwitches(ctx, userID, tokenID(ctx), req)
	})
}

// SetAppPermissions handles POST /api/v1/apps/set-app-permissions.
//
// @Summary     Switch one of an app's optional permissions
// @Description Switches one optional permission of an approved app on or off without a new approval, and answers the app view: the app's tokens keep working and get the new set on their next call. permissions is the list the screen showed and must still be the manifest's (authserver.manifest_changed otherwise); permission names an optional permission the manifest asks for (notifications or ai), on is its new state, and the other permissions keep their stored state. Withdrawing notifications deletes the app's stored notifications for the user; granting them again turns both notification switches on. ai is refused with authserver.app_ai_not_allowed for an app that is not official. Refused with authserver.app_not_approved when the app has no current approval. Allowed while the account is read-only. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.SetAppPermissionsRequest true "App id, the permissions shown, the optional permission and its new state"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppView}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/set-app-permissions [post]
func (h *Handlers) SetAppPermissions(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SetAppPermissionsRequest) (model.AppView, error) {
		return h.svc.SetAppPermissions(ctx, userID, tokenID(ctx), req)
	})
}

// IssueAppCode handles POST /api/v1/apps/issue-app-code.
//
// @Summary     Issue an app code
// @Description Mints a one-time authorization code for an app the user approved, bound to the approved origin and to that approval; the app exchanges it at /oauth/token with redirect_uri set to its origin. Refused with authserver.app_not_approved when there is no current approval for this origin. Sent without an Idempotency-Key: a replay issues another code. A session token only.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.IssueAppCodeRequest true "App id, PKCE challenge and the app's origin"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.IssueAppCodeResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/issue-app-code [post]
func (h *Handlers) IssueAppCode(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.IssueAppCodeRequest) (model.IssueAppCodeResult, error) {
		return h.svc.IssueAppCode(ctx, userID, tokenID(ctx), req)
	})
}

// SetAppLauncher handles POST /api/v1/apps/set-app-launcher.
//
// @Summary     Set an app's launcher text
// @Description Called by an embedded app with its own app token (never a session or any other token) to set the short text under its own launcher entry; an empty text clears it. Invisible and control characters are removed. A token whose approval is no longer current gets 401.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.SetAppLauncherRequest true "Launcher text, at most 40 characters"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AppEmptyResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/set-app-launcher [post]
func (h *Handlers) SetAppLauncher(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.SetAppLauncherRequest) (model.AppEmptyResult, error) {
		clientID, ok := middleware.ClientIDFromCtx(ctx)
		if !ok {
			return model.AppEmptyResult{}, errs.NewUnauthorized("Invalid access token")
		}
		return h.svc.SetAppLauncher(ctx, userID, clientID, tokenID(ctx), req)
	})
}

// AskAI handles POST /api/v1/apps/ask-ai.
//
// @Summary     Ask the AI as an app
// @Description Called by an official (global) embedded app with its own app token, never a session or any other token, when the user allowed it to use AI: sends system (at most 8192 bytes) and prompt (1 to 65536 bytes) to the server's AI model as one request and answers its text. With schema (name matching ^[A-Za-z0-9_-]{1,64}$, name and json together at most 16384 bytes) the reply must follow the JSON schema, which must fit the structured-output subset (every object closed with additionalProperties false and all its properties required; no minLength, maxLength, minimum, maximum, minItems, maxItems, pattern or format): text is then the JSON document as a string. The whole body is at most 131072 bytes. The reply is capped at 4096 tokens and the call at 60 seconds. Every request that reaches the route with a live app token whose approval grants ai counts against 20 per minute and 300 per day per user and app, both AI routes together, malformed ones included. Refused with authserver.app_ai_not_approved when the app's current approval does not grant ai or the app is not official, authserver.app_ai_unavailable when this server has no AI model or cannot enforce a reply schema, authserver.app_ai_off when the user's AI is off and authserver.app_ai_failed when the provider fails, times out or answers unusably; a token whose approval is no longer current gets 401. Nothing of the request or the reply is stored or logged.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.AskAIRequest true "System text, prompt and an optional reply schema"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.AskAIResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/ask-ai [post]
func (h *Handlers) AskAI(w http.ResponseWriter, r *http.Request) {
	h.appAICall(w, r, false, model.AskAIBodyMax, func() {
		endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.AskAIRequest) (model.AskAIResult, error) {
			clientID, _ := middleware.ClientIDFromCtx(ctx)
			return h.svc.AskAI(ctx, userID, clientID, tokenID(ctx), req)
		})
	})
}

// MakeAIDecision handles POST /api/v1/apps/make-ai-decision.
//
// @Summary     Ask the AI for decisions as an app
// @Description Called by an official (global) embedded app with its own app token, never a session or any other token, when the user allowed it to use AI: asks the server's decision model 1 to 25 questions about one state (a JSON object of at most 16384 bytes, optional). A question id and an option key match ^[a-z0-9_]{1,32}$; a question's type is yesno (criteria exactly true and false) or choice (2 to 50 options); instructions are 1 to 2048 bytes and each criterion at most 2048. The whole body is at most 262144 bytes; the call has 30 seconds. Every asked id is answered: yesno with value and confidence, choice with choice, confidence and probabilities, and none when the provider gave no usable answer. Every request that reaches the route with a live app token whose approval grants ai counts against 20 per minute and 300 per day per user and app, both AI routes together, malformed ones included. Refused with authserver.app_ai_not_approved when the app's current approval does not grant ai or the app is not official, authserver.app_ai_unavailable when this server has no decision model, authserver.app_ai_off when the user's AI is off and authserver.app_ai_failed when the provider fails or times out; a token whose approval is no longer current gets 401. Nothing of the request or the reply is stored or logged.
// @Tags        Apps
// @Accept      json
// @Produce     json
// @Param       request body     model.MakeAIDecisionRequest true "The state and the questions"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.MakeAIDecisionResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     429     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/apps/make-ai-decision [post]
func (h *Handlers) MakeAIDecision(w http.ResponseWriter, r *http.Request) {
	h.appAICall(w, r, true, model.AIDecisionBodyMax, func() {
		endpoint.Handle(w, r, func(ctx context.Context, userID vo.Id, req model.MakeAIDecisionRequest) (model.MakeAIDecisionResult, error) {
			clientID, _ := middleware.ClientIDFromCtx(ctx)
			return h.svc.MakeAIDecision(ctx, userID, clientID, tokenID(ctx), req)
		})
	})
}

// appAIWriteSlack is how long the answer may take to write after the
// provider's deadline.
const appAIWriteSlack = 15 * time.Second

// appAICall admits and charges the call before the body is read, then reads
// the whole body under its cap, trailing bytes included, so the decoder sees
// only a body that fits.
func (h *Handlers) appAICall(w http.ResponseWriter, r *http.Request, decisions bool, maxBody int64, call func()) {
	ctx := r.Context()
	userID, okUser := middleware.UserIDFromCtx(ctx)
	clientID, okClient := middleware.ClientIDFromCtx(ctx)
	if !okUser || !okClient {
		httpx.WriteError(ctx, w, errs.NewUnauthorized("Invalid access token"))
		return
	}
	if err := h.svc.AdmitAppAI(ctx, userID, clientID, tokenID(ctx), decisions); err != nil {
		httpx.WriteError(ctx, w, err)
		return
	}
	var raw []byte
	if r.Body != nil {
		var err error
		if raw, err = io.ReadAll(io.LimitReader(r.Body, maxBody+1)); err != nil {
			// The read error names the client's address: it reaches neither the
			// answer nor the access log.
			httpx.WriteError(ctx, w, errs.NewValidation("Validation failed", errs.FieldError{Key: "body", Message: "The request body could not be read"}))
			return
		}
	}
	if int64(len(raw)) > maxBody {
		httpx.WriteError(ctx, w, errs.NewValidation("Validation failed", errs.FieldError{Key: "body", Message: "The request is too large"}))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	// Set once the body is in: the deadline counts from now, and the upload may
	// have taken up to the server's read timeout.
	middleware.ExtendWriteDeadline(w, h.svc.AppAIDeadline(decisions)+appAIWriteSlack)
	call()
}
