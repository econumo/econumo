package api

import (
	"net/http"

	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
)

// RegisterAPI mounts the user endpoints. The public group (login/register/
// remind/reset/confirm-email/resend-verification-code) is mounted bare; auth
// is applied per-handler so the public group stays unauthenticated.
func RegisterAPI(h *Handlers, authn middleware.TokenAuthenticator) router.RegisterAPI {
	return func(mux *http.ServeMux) {
		authMw := middleware.Auth(authn)
		auth := func(fn http.HandlerFunc) http.Handler { return authMw(fn) }

		// Public group (no auth).
		mux.HandleFunc("POST /api/v1/user/login-user", h.LoginUser)
		mux.HandleFunc("POST /api/v1/user/register-user", h.RegisterUser)
		mux.HandleFunc("POST /api/v1/user/remind-password", h.RemindPassword)
		mux.HandleFunc("POST /api/v1/user/reset-password", h.ResetPassword)
		mux.HandleFunc("POST /api/v1/user/confirm-email", h.ConfirmEmail)
		mux.HandleFunc("POST /api/v1/user/resend-verification-code", h.ResendVerificationCode)

		// Authenticated group.
		mux.Handle("POST /api/v1/user/logout-user", auth(h.LogoutUser))
		mux.Handle("GET /api/v1/user/get-session-list", auth(h.GetSessionList))
		mux.Handle("POST /api/v1/user/revoke-session", auth(h.RevokeSession))
		mux.Handle("POST /api/v1/user/revoke-other-sessions", auth(h.RevokeOtherSessions))
		mux.Handle("GET /api/v1/user/get-personal-token-list", auth(h.GetPersonalTokenList))
		mux.Handle("POST /api/v1/user/create-personal-token", auth(h.CreatePersonalToken))
		mux.Handle("POST /api/v1/user/revoke-personal-token", auth(h.RevokePersonalToken))
		mux.Handle("GET /api/v1/user/get-user-data", auth(h.GetUserData))
		mux.Handle("GET /api/v1/user/get-option-list", auth(h.GetOptionList))
		mux.Handle("POST /api/v1/user/update-budget", auth(h.UpdateBudget))
		mux.Handle("POST /api/v1/user/update-currency", auth(h.UpdateCurrency))
		mux.Handle("POST /api/v1/user/update-name", auth(h.UpdateName))
		mux.Handle("POST /api/v1/user/update-avatar", auth(h.UpdateAvatar))
		mux.Handle("POST /api/v1/user/update-password", auth(h.UpdatePassword))
		mux.Handle("POST /api/v1/user/request-email-change", auth(h.RequestEmailChange))
		mux.Handle("POST /api/v1/user/confirm-email-change", auth(h.ConfirmEmailChange))
		mux.Handle("POST /api/v1/user/resend-email-change-code", auth(h.ResendEmailChangeCode))
		mux.Handle("POST /api/v1/user/request-user-deletion", auth(h.RequestUserDeletion))
		mux.Handle("POST /api/v1/user/confirm-user-deletion", auth(h.ConfirmUserDeletion))
		mux.Handle("POST /api/v1/user/schedule-user-deletion", auth(h.ScheduleUserDeletion))
		mux.Handle("POST /api/v1/user/create-billing-link", auth(h.CreateBillingLink))
		mux.Handle("GET /api/v1/user/get-billing-access", auth(h.GetBillingAccess))
		mux.Handle("POST /api/v1/user/update-report-period", auth(h.UpdateReportPeriod))
		mux.Handle("POST /api/v1/user/update-language", auth(h.UpdateLanguage))
		mux.Handle("POST /api/v1/user/update-analytics", auth(h.UpdateAnalytics))
		mux.Handle("POST /api/v1/user/update-ai", auth(h.UpdateAI))
		mux.Handle("POST /api/v1/user/update-number-format", auth(h.UpdateNumberFormat))
		mux.Handle("POST /api/v1/user/update-inactivity-period", auth(h.UpdateInactivityPeriod))
		mux.Handle("POST /api/v1/user/update-ai-suggestions", auth(h.UpdateAISuggestions))
		mux.Handle("POST /api/v1/user/update-last-seen-version", auth(h.UpdateLastSeenVersion))
		mux.Handle("POST /api/v1/user/update-onboarding", auth(h.UpdateOnboarding))
		mux.Handle("POST /api/v1/user/complete-onboarding", auth(h.CompleteOnboarding))
	}
}
