package api

import (
	"net/http"
	"strings"

	"github.com/econumo/econumo/internal/model"
	apponboarding "github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/web/apidoc"
	"github.com/econumo/econumo/internal/web/endpoint"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// Forces the apidoc import so swag annotations can resolve its envelope schemas.
var _ = apidoc.JsonResponseOk{}

type Handlers struct {
	svc *apponboarding.Service
}

func NewHandlers(svc *apponboarding.Service) *Handlers {
	return &Handlers{svc: svc}
}

// SaveCategories handles POST /api/v1/onboarding/save-categories (auth).
//
// @Summary     Save the onboarding categories step
// @Description In one transaction: creates the categories in display order (validated like category/create-category; a row named like an active category of its type, or like an earlier row, maps to that category instead), applies the optional order (existing category ids and row keys, each type ordered on its own), archives the categories in archive and restores those in restore (the caller's own; another id is a 400 on that list), creates the budget when the user owns a live account but has no budget, and marks the categories step done. A call after the step is done (a resend under a fresh Idempotency-Key, another tab) writes nothing and answers with the current state (row keys matched by name); a repeated Idempotency-Key answers HTTP 409 without a resourceId. A body id is ignored.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingSaveCategoriesRequest true "Save categories request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingSaveCategoriesResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/save-categories [post]
func (h *Handlers) SaveCategories(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SaveCategories)
}

// SaveAccounts handles POST /api/v1/onboarding/save-accounts (auth).
//
// @Summary     Save the onboarding accounts step
// @Description In one transaction: creates the accounts (validated like account/create-account, opening balance as a correction; the first account of a user with no folder creates one), moves each existing account in currencies (the caller's own live accounts and a currency they may use, else a 400 on currencies) to its currency and sets each existing account in balances (same rules, else a 400 on balances) to its balance, both through account/update-account with the account's name and icon unchanged (a changed balance books a Balance adjustment correction dated now in the caller's timezone, an untouched one none), sets the profile currency to mainCurrencyId, keeps only the main, listed and account currencies visible, moves the accounts in hide into the user's hidden archive folder (named in the request language; created hidden when missing, with a number appended when a visible folder holds the name) and those in unhide into the first visible folder that does not hold only apps (a "General" folder when there is none, a hidden one shown again or a new one; the caller's own live accounts only, another id is a 400 on that list), then creates the budget over the user's live accounts outside hidden folders when they have none, else adds the new and unhidden accounts to their default budget and removes the hidden ones from it (an account that has transactions in a past period, or a savings member with plans or comments, stays a member), and switches that budget to mainCurrencyId when the caller owns it alone (no participant, invited or accepted) and it has no limit in any period yet, and marks the accounts step done. After the commit, when the server has an AI provider, a background job sends the new accounts' names and currencies with the caller's timezone and language to it and flags the ones it judges savings in that budget. A call after the step is done writes nothing and answers with the current state; a repeated Idempotency-Key answers HTTP 409 without a resourceId, like onboarding/save-categories.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingSaveAccountsRequest true "Save accounts request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingSaveAccountsResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     403     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/save-accounts [post]
func (h *Handlers) SaveAccounts(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SaveAccounts)
}

// SavePlan handles POST /api/v1/onboarding/save-plan (auth).
//
// @Summary     Save the onboarding plan step
// @Description In one transaction: writes each amount as the category's limit for the budget's current period (budgetId, else the user's default budget; the caller must be able to update it) like budget/set-limit, and marks the plan step done. A call after the step is done writes nothing and answers with the current state; a repeated Idempotency-Key answers HTTP 409 without a resourceId, like onboarding/save-categories.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingSavePlanRequest true "Save plan request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingSavePlanResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     403     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/save-plan [post]
func (h *Handlers) SavePlan(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SavePlan)
}

// FinishImport handles POST /api/v1/onboarding/finish-import (auth).
//
// @Summary     Finish an onboarding import
// @Description Finalises one CSV import of an onboarding still in progress, in one transaction. Every id in accountIds (the accounts this upload created; only the UUID format is checked) that is the caller's own live account outside a hidden folder joins their default budget when they may update it; the other ids are ignored, and a budget they may only read takes none. The first call (the import step not yet done) also creates the budget when the user has none (over their live accounts outside hidden folders, in the profile currency, named in the request language; no budget without such an account) and marks the import step done. The categories and accounts steps stay open for review. After the first call's commit, when the server has an AI provider, a background job sends the live accounts' names and currencies, with the caller's timezone and language, and flags the savings accounts it picks in the budget this call created. A completed onboarding, or one predating the option, writes nothing and answers with the current state; a repeated Idempotency-Key answers HTTP 409 without a resourceId, like onboarding/save-categories.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingFinishImportRequest true "Finish import request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingFinishImportResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/finish-import [post]
func (h *Handlers) FinishImport(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.FinishImport)
}

// SetNotificationsStep handles POST /api/v1/onboarding/set-notifications-step (auth).
//
// @Summary     Answer the onboarding notifications step
// @Description Writes the notifications step's entry in the onboarding option under the user row lock and returns the refreshed user. handoff (the install hand-off to the phone started) writes "~notifications" only while the step is unanswered; skipped writes "!notifications" unless the step is done; done writes "notifications" and leaves the daily reminder setting alone. update-onboarding never changes this entry. A completed onboarding, or one predating the option, writes nothing.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingSetNotificationsStepRequest true "Set notifications step request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingSetNotificationsStepResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/set-notifications-step [post]
func (h *Handlers) SetNotificationsStep(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.SetNotificationsStep)
}

// TurnOnReminder handles POST /api/v1/onboarding/turn-on-reminder (auth).
//
// @Summary     Turn on the daily reminder from onboarding
// @Description In one transaction under the user row lock: while onboarding is in progress and the notifications step is unanswered or its hand-off pending, switches the daily reminder on (its hour kept inside the notification hours) and marks the step done. turnedOn is true only when this call switched the reminder on. A skipped or done step, or a completed onboarding, changes nothing and answers with the current state. No request fields.
// @Tags        Onboarding
// @Produce     json
// @Success     200 {object} apidoc.JsonResponseOk{data=model.OnboardingTurnOnReminderResult}
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     402 {object} apidoc.JsonResponseError
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/turn-on-reminder [post]
func (h *Handlers) TurnOnReminder(w http.ResponseWriter, r *http.Request) {
	endpoint.HandleNoBody(w, r, h.svc.TurnOnReminder)
}

// GetPlanSuggestions handles GET /api/v1/onboarding/get-plan-suggestions (auth).
//
// @Summary     Suggest the onboarding plan
// @Description For the current period of the budget (budgetId, which the caller must be able to update; else the user's default budget, when they can update it), suggests per own active category, income and expense, the average monthly amount over the last three complete periods (sum divided by three, in the element currency, rounded to its fraction digits), only for categories with transactions in at least two of them. The history is read over every account the caller owns (archived and deleted ones included), not the budget's members; accounts other users share are left out. Read-only. budgetId is "" and items empty when the user has no default budget they can update.
// @Tags        Onboarding
// @Produce     json
// @Param       budgetId query    string false "Budget id (default: the user's default budget)"
// @Success     200      {object} apidoc.JsonResponseOk{data=model.OnboardingGetPlanSuggestionsResult}
// @Failure     400      {object} apidoc.JsonResponseError
// @Failure     401      {object} apidoc.JsonResponseUnauthorized
// @Failure     403      {object} apidoc.JsonResponseError
// @Failure     500      {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/get-plan-suggestions [get]
func (h *Handlers) GetPlanSuggestions(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	req := model.OnboardingGetPlanSuggestionsRequest{BudgetId: r.URL.Query().Get("budgetId")}
	if err := req.Validate(); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	res, err := h.svc.GetPlanSuggestions(r.Context(), userID, req)
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

// SuggestIcon handles GET /api/v1/onboarding/suggest-icon (auth).
//
// @Summary     Suggest an icon for a name
// @Description Asks the server's AI provider for the icon from the app's icon catalogue that fits a category, account or envelope name the user is typing (with the category's type or the account's currency code when given, and the caller's language and timezone). A category or envelope suggestion never offers a taken icon: for a category the icons in exclude plus the icons of the caller's own categories, for an envelope the icons in exclude only. Accounts may share icons, so exclude has no effect on them. Answers icon "" when there is no suggestion: no AI provider configured, the caller over their per-user limit, a failed, late (8 s) or unusable reply, or no free icon that fits. The model's raw answer is cached per user and name; taken icons are applied afresh on every read. Read-only; the name is never logged.
// @Tags        Onboarding
// @Produce     json
// @Param       kind     query    string true  "category, account or envelope"
// @Param       name     query    string true  "The name typed (1-64 characters after trimming)"
// @Param       type     query    string false "expense or income (categories)"
// @Param       currency query    string false "Currency code (accounts)"
// @Param       exclude  query    string false "Comma-separated icon names the client already shows for that kind (at most 256; names outside the catalogue are ignored)"
// @Success     200      {object} apidoc.JsonResponseOk{data=model.OnboardingSuggestIconResult}
// @Failure     400      {object} apidoc.JsonResponseError
// @Failure     401      {object} apidoc.JsonResponseUnauthorized
// @Failure     500      {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/suggest-icon [get]
func (h *Handlers) SuggestIcon(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	req := model.OnboardingSuggestIconRequest{Kind: q.Get("kind"), Name: q.Get("name"), Type: q.Get("type"), Currency: q.Get("currency"), Exclude: splitIconList(q.Get("exclude"))}
	if err := req.Validate(); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	res, err := h.svc.SuggestIcon(r.Context(), userID, req)
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

// ApplySuggestedIcon handles POST /api/v1/onboarding/apply-suggested-icon (auth).
//
// @Summary     Apply a suggested icon to a new category
// @Description Sets the icon of the caller's own category to icon (one from the app's icon catalogue, else a 400 on icon), but only while the category still shows expectedIcon: one conditional write, so an icon changed in the meantime is kept and nothing is written. The name and everything else stay as they are. applied reports whether the icon changed. Used after a category is created inline from a picker and suggest-icon answered for its name. Another user's or an unknown category is refused as not found.
// @Tags        Onboarding
// @Accept      json
// @Produce     json
// @Param       request body     model.OnboardingApplySuggestedIconRequest true "Apply suggested icon request"
// @Success     200     {object} apidoc.JsonResponseOk{data=model.OnboardingApplySuggestedIconResult}
// @Failure     400     {object} apidoc.JsonResponseError
// @Failure     401     {object} apidoc.JsonResponseUnauthorized
// @Failure     402     {object} apidoc.JsonResponseError
// @Failure     500     {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/onboarding/apply-suggested-icon [post]
func (h *Handlers) ApplySuggestedIcon(w http.ResponseWriter, r *http.Request) {
	endpoint.Handle(w, r, h.svc.ApplySuggestedIcon)
}

// splitIconList reads the comma-separated exclude parameter, skipping empty
// entries.
func splitIconList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
