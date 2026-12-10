// Request/result DTOs for the onboarding use cases.
package model

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Caps on one onboarding step call: a screen's worth of rows.
const (
	MaxOnboardingCategories = 60
	MaxOnboardingAccounts   = 50
	MaxOnboardingAmounts    = 200
	MaxOnboardingCurrencies = 200
	MaxOnboardingReviewIDs  = 200
	maxOnboardingKeyLength  = 64
)

var onboardingDecimalRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func onboardingFieldError(key, msg, code string) error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: key, Message: msg, Code: code})
}

func blankError(key string) error {
	return onboardingFieldError(key, "This value should not be blank.", errs.CodeIsBlank)
}

func tooLongError(key string) error {
	return onboardingFieldError(key, "This value is too long.", errs.CodeTooLong)
}

func invalidUUIDError(key string) error {
	return onboardingFieldError(key, "This value is not a valid UUID.", errs.CodeInvalidUUID)
}

func invalidFormatError(key string) error {
	return onboardingFieldError(key, "This value is not valid.", errs.CodeInvalidFormat)
}

// validateRowKeys requires every row key non-blank, at most 64 characters and
// unique within the call: the response maps each key to the id it produced.
func validateRowKeys(field string, keys []string) error {
	seen := map[string]bool{}
	for _, k := range keys {
		if strings.TrimSpace(k) == "" {
			return blankError(field)
		}
		if len(k) > maxOnboardingKeyLength {
			return tooLongError(field)
		}
		if seen[k] {
			return onboardingFieldError(field, "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
		}
		seen[k] = true
	}
	return nil
}

// OnboardingCategoryRow is one category the categories step creates. Key is
// the client's own row key; the response maps it to the category id.
type OnboardingCategoryRow struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
	Icon string `json:"icon"`
}

// OnboardingIconChange sets the icon of one of the user's existing categories
// or accounts in a step's review.
type OnboardingIconChange struct {
	Id   string `json:"id"`
	Icon string `json:"icon"`
}

// OnboardingSaveCategoriesRequest is the save-categories body. Categories are
// in display order; Order, when present, is the user's full wanted order of
// existing category ids and row keys (each type ordered on its own). Archive
// and Restore name existing own categories to archive or bring back; Icons
// repaints existing own categories.
type OnboardingSaveCategoriesRequest struct {
	Categories []OnboardingCategoryRow `json:"categories"`
	Order      []string                `json:"order"`
	Archive    []string                `json:"archive"`
	Restore    []string                `json:"restore"`
	Icons      []OnboardingIconChange  `json:"icons"`
}

// Validate checks the shape; names, types and icons are checked by the
// category create use case itself. No rows is valid: a user who already has
// categories finishes the step by reordering them or by keeping them as they are.
func (r OnboardingSaveCategoriesRequest) Validate() error {
	if len(r.Categories) > MaxOnboardingCategories {
		return tooLongError("categories")
	}
	keys := make([]string, 0, len(r.Categories))
	for _, c := range r.Categories {
		keys = append(keys, c.Key)
	}
	if err := validateRowKeys("categories", keys); err != nil {
		return err
	}
	if len(r.Order) > MaxOnboardingCategories*4 {
		return tooLongError("order")
	}
	if err := validateIconChanges(r.Icons); err != nil {
		return err
	}
	return validateReviewIDs("archive", r.Archive, "restore", r.Restore)
}

// validateIconChanges checks the review's icon list: UUIDs, a non-blank icon,
// at most MaxOnboardingReviewIDs and each id once.
func validateIconChanges(changes []OnboardingIconChange) error {
	if len(changes) > MaxOnboardingReviewIDs {
		return tooLongError("icons")
	}
	seen := map[string]bool{}
	for _, c := range changes {
		id, err := vo.ParseId(strings.TrimSpace(c.Id))
		if err != nil {
			return invalidUUIDError("icons")
		}
		if strings.TrimSpace(c.Icon) == "" {
			return blankError("icons")
		}
		if seen[id.String()] {
			return onboardingFieldError("icons", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
		}
		seen[id.String()] = true
	}
	return nil
}

// validateReviewIDs checks two id lists that toggle one state: UUIDs, at most
// MaxOnboardingReviewIDs each, and no id in both.
func validateReviewIDs(onKey string, on []string, offKey string, off []string) error {
	seen := map[string]bool{}
	for _, list := range []struct {
		key string
		ids []string
	}{{onKey, on}, {offKey, off}} {
		if len(list.ids) > MaxOnboardingReviewIDs {
			return tooLongError(list.key)
		}
		for _, raw := range list.ids {
			id, err := vo.ParseId(strings.TrimSpace(raw))
			if err != nil {
				return invalidUUIDError(list.key)
			}
			if list.key == offKey && seen[id.String()] {
				return onboardingFieldError(offKey, "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
			}
			if list.key == onKey {
				seen[id.String()] = true
			}
		}
	}
	return nil
}

// OnboardingSaveCategoriesResult answers save-categories: the user (with the
// step marked), the category id each row key maps to, and the budget id ("" when
// the user still has none).
type OnboardingSaveCategoriesResult struct {
	User       CurrentUserResult `json:"user"`
	Categories map[string]string `json:"categories"`
	BudgetId   string            `json:"budgetId"`
}

// OnboardingAccountRow is one account the accounts step creates. Balance is
// the opening balance; "" means zero.
type OnboardingAccountRow struct {
	Key        string        `json:"key"`
	Name       string        `json:"name"`
	Balance    vo.FlexString `json:"balance" swaggertype:"string"`
	CurrencyId string        `json:"currencyId"`
	Icon       string        `json:"icon"`
}

// OnboardingAccountCurrency moves an existing own account to another currency
// (a CSV import creates every account in the instance base currency).
type OnboardingAccountCurrency struct {
	AccountId  string `json:"accountId"`
	CurrencyId string `json:"currencyId"`
}

// OnboardingAccountBalance sets an existing own account's balance; the
// difference is booked as a correction like update-account does.
type OnboardingAccountBalance struct {
	AccountId string        `json:"accountId"`
	Balance   vo.FlexString `json:"balance" swaggertype:"string"`
}

// OnboardingAccountRevision is one existing account's change in the review:
// "" leaves the currency or the balance as it is.
type OnboardingAccountRevision struct {
	AccountId  string
	CurrencyId string
	Balance    string
}

// OnboardingSaveAccountsRequest is the save-accounts body. CurrencyIds are the
// currencies the user keeps visible (with the main one and every account's
// own); MainCurrencyId becomes the profile currency. Hide and Unhide name
// existing own accounts to move into the hidden archive folder (and out of the
// budget) or back; Currencies, Balances and Icons change existing own
// accounts' currency, balance and icon.
type OnboardingSaveAccountsRequest struct {
	Accounts       []OnboardingAccountRow      `json:"accounts"`
	CurrencyIds    []string                    `json:"currencyIds"`
	MainCurrencyId string                      `json:"mainCurrencyId"`
	Hide           []string                    `json:"hide"`
	Unhide         []string                    `json:"unhide"`
	Currencies     []OnboardingAccountCurrency `json:"currencies"`
	Balances       []OnboardingAccountBalance  `json:"balances"`
	Icons          []OnboardingIconChange      `json:"icons"`
}

// Validate checks the shape and the balances; names, icons and currencies are
// checked by the account create use case itself. No rows is valid: a user who
// already has accounts still picks the currencies.
func (r OnboardingSaveAccountsRequest) Validate() error {
	if len(r.Accounts) > MaxOnboardingAccounts {
		return tooLongError("accounts")
	}
	keys := make([]string, 0, len(r.Accounts))
	for _, a := range r.Accounts {
		keys = append(keys, a.Key)
		if b := strings.TrimSpace(a.Balance.String()); b != "" && !onboardingDecimalRe.MatchString(b) {
			return invalidFormatError("balance")
		}
		if _, err := vo.ParseId(strings.TrimSpace(a.CurrencyId)); err != nil {
			return invalidUUIDError("currencyId")
		}
	}
	if err := validateRowKeys("accounts", keys); err != nil {
		return err
	}
	if len(r.CurrencyIds) > MaxOnboardingCurrencies {
		return tooLongError("currencyIds")
	}
	for _, id := range r.CurrencyIds {
		if _, err := vo.ParseId(strings.TrimSpace(id)); err != nil {
			return invalidUUIDError("currencyIds")
		}
	}
	if strings.TrimSpace(r.MainCurrencyId) == "" {
		return blankError("mainCurrencyId")
	}
	if _, err := vo.ParseId(strings.TrimSpace(r.MainCurrencyId)); err != nil {
		return invalidUUIDError("mainCurrencyId")
	}
	if len(r.Currencies) > MaxOnboardingReviewIDs {
		return tooLongError("currencies")
	}
	seen := map[string]bool{}
	for _, c := range r.Currencies {
		id, err := vo.ParseId(strings.TrimSpace(c.AccountId))
		if err != nil {
			return invalidUUIDError("currencies")
		}
		if _, err := vo.ParseId(strings.TrimSpace(c.CurrencyId)); err != nil {
			return invalidUUIDError("currencies")
		}
		if seen[id.String()] {
			return onboardingFieldError("currencies", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
		}
		seen[id.String()] = true
	}
	if len(r.Balances) > MaxOnboardingReviewIDs {
		return tooLongError("balances")
	}
	seenBalance := map[string]bool{}
	for _, b := range r.Balances {
		id, err := vo.ParseId(strings.TrimSpace(b.AccountId))
		if err != nil {
			return invalidUUIDError("balances")
		}
		if !onboardingDecimalRe.MatchString(strings.TrimSpace(b.Balance.String())) {
			return invalidFormatError("balances")
		}
		if seenBalance[id.String()] {
			return onboardingFieldError("balances", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
		}
		seenBalance[id.String()] = true
	}
	if err := validateIconChanges(r.Icons); err != nil {
		return err
	}
	return validateReviewIDs("hide", r.Hide, "unhide", r.Unhide)
}

// OnboardingSaveAccountsResult answers save-accounts.
type OnboardingSaveAccountsResult struct {
	User     CurrentUserResult `json:"user"`
	Accounts map[string]string `json:"accounts"`
	BudgetId string            `json:"budgetId"`
}

// OnboardingPlanAmount is one category's plan for the budget's current period;
// "0" is a real zero plan.
type OnboardingPlanAmount struct {
	CategoryId string        `json:"categoryId"`
	Amount     vo.FlexString `json:"amount" swaggertype:"string"`
}

// OnboardingSavePlanRequest is the save-plan body. BudgetId is optional: the
// user's default budget is used without it.
type OnboardingSavePlanRequest struct {
	BudgetId string                 `json:"budgetId"`
	Amounts  []OnboardingPlanAmount `json:"amounts"`
}

// Validate checks ids and amounts: a plan is never below zero.
func (r OnboardingSavePlanRequest) Validate() error {
	if b := strings.TrimSpace(r.BudgetId); b != "" {
		if _, err := vo.ParseId(b); err != nil {
			return invalidUUIDError("budgetId")
		}
	}
	if len(r.Amounts) > MaxOnboardingAmounts {
		return tooLongError("amounts")
	}
	for _, a := range r.Amounts {
		if _, err := vo.ParseId(strings.TrimSpace(a.CategoryId)); err != nil {
			return invalidUUIDError("categoryId")
		}
		amount := strings.TrimSpace(a.Amount.String())
		if amount == "" {
			return blankError("amount")
		}
		if !onboardingDecimalRe.MatchString(amount) || strings.HasPrefix(amount, "-") {
			return invalidFormatError("amount")
		}
	}
	return nil
}

// OnboardingSavePlanResult answers save-plan.
type OnboardingSavePlanResult struct {
	User     CurrentUserResult `json:"user"`
	BudgetId string            `json:"budgetId"`
}

// OnboardingFinishImportRequest is the finish-import body: the accounts this
// upload created. Only their format is checked; the ones that are not the
// caller's own live visible accounts are ignored. A body id is ignored.
type OnboardingFinishImportRequest struct {
	AccountIds []string `json:"accountIds"`
}

func (r OnboardingFinishImportRequest) Validate() error {
	for _, id := range r.AccountIds {
		if _, err := vo.ParseId(strings.TrimSpace(id)); err != nil {
			return invalidUUIDError("accountIds")
		}
	}
	return nil
}

// OnboardingFinishImportResult answers finish-import: the user (import step
// marked) and the budget id ("" when the user has no account to budget).
type OnboardingFinishImportResult struct {
	User     CurrentUserResult `json:"user"`
	BudgetId string            `json:"budgetId"`
}

// OnboardingSetNotificationsStepRequest is the set-notifications-step body:
// "handoff" (the install hand-off to the phone started), "skipped" or "done".
type OnboardingSetNotificationsStepRequest struct {
	State string `json:"state"`
}

func (r OnboardingSetNotificationsStepRequest) Validate() error {
	switch r.State {
	case NotificationsHandoff, NotificationsSkipped, NotificationsDone:
		return nil
	case "":
		return blankError("state")
	}
	return onboardingFieldError("state", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
}

// OnboardingSetNotificationsStepResult answers set-notifications-step.
type OnboardingSetNotificationsStepResult struct {
	User CurrentUserResult `json:"user"`
}

// OnboardingTurnOnReminderResult answers turn-on-reminder. TurnedOn is true
// only when this call switched the daily reminder on.
type OnboardingTurnOnReminderResult struct {
	User     CurrentUserResult `json:"user"`
	TurnedOn bool              `json:"turnedOn"`
}

// OnboardingGetPlanSuggestionsRequest selects the budget; "" is the default one.
type OnboardingGetPlanSuggestionsRequest struct {
	BudgetId string `json:"budgetId"`
}

func (r OnboardingGetPlanSuggestionsRequest) Validate() error {
	if b := strings.TrimSpace(r.BudgetId); b != "" {
		if _, err := vo.ParseId(b); err != nil {
			return invalidUUIDError("budgetId")
		}
	}
	return nil
}

// OnboardingPlanSuggestion is one category's suggested plan for the current
// period, in the category element's currency.
type OnboardingPlanSuggestion struct {
	CategoryId string `json:"categoryId"`
	Amount     string `json:"amount"`
}

// OnboardingGetPlanSuggestionsResult answers get-plan-suggestions; BudgetId is
// "" (and Items empty) when the user has no budget.
type OnboardingGetPlanSuggestionsResult struct {
	BudgetId string                     `json:"budgetId"`
	Items    []OnboardingPlanSuggestion `json:"items"`
}

// Icon suggestions: the kinds of item, the longest name asked about (a
// category's and an account's name limit) and the most icons a client may
// list as taken (more than the catalogue holds).
const (
	SuggestIconCategory      = "category"
	SuggestIconAccount       = "account"
	SuggestIconEnvelope      = "envelope"
	maxSuggestIconNameLength = 64
	maxSuggestIconExcluded   = 256
)

var suggestIconCurrencyRe = regexp.MustCompile(`^[A-Za-z]{3,4}$`)

// OnboardingSuggestIconRequest is the name being typed in a new category,
// account or envelope form. Type (expense or income) only describes a
// category, Currency (a currency code) an account; both are optional. Exclude
// lists the icons the client already shows for that kind, which a category or
// envelope suggestion avoids (accounts may share icons); names outside the
// catalogue are ignored.
type OnboardingSuggestIconRequest struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Currency string   `json:"currency"`
	Exclude  []string `json:"exclude"`
}

func (r OnboardingSuggestIconRequest) Validate() error {
	switch r.Kind {
	case "":
		return blankError("kind")
	case SuggestIconCategory, SuggestIconAccount, SuggestIconEnvelope:
	default:
		return onboardingFieldError("kind", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		return blankError("name")
	}
	if utf8.RuneCountInString(name) > maxSuggestIconNameLength {
		return tooLongError("name")
	}
	if r.Type != "" && r.Type != "expense" && r.Type != "income" {
		return onboardingFieldError("type", "The value you selected is not a valid choice.", errs.CodeInvalidChoice)
	}
	if r.Currency != "" && !suggestIconCurrencyRe.MatchString(r.Currency) {
		return invalidFormatError("currency")
	}
	if len(r.Exclude) > maxSuggestIconExcluded {
		return tooLongError("exclude")
	}
	return nil
}

// OnboardingSuggestIconResult answers suggest-icon: an icon from the app's
// catalogue, or "" when there is no suggestion.
type OnboardingSuggestIconResult struct {
	Icon string `json:"icon"`
}

// OnboardingApplySuggestedIconRequest sets a suggested icon on the caller's
// category, but only while it still shows ExpectedIcon (the icon the client
// created it with).
type OnboardingApplySuggestedIconRequest struct {
	CategoryId   string `json:"categoryId"`
	Icon         string `json:"icon"`
	ExpectedIcon string `json:"expectedIcon"`
}

func (r OnboardingApplySuggestedIconRequest) Validate() error {
	id := strings.TrimSpace(r.CategoryId)
	if id == "" {
		return blankError("categoryId")
	}
	if _, err := vo.ParseId(id); err != nil {
		return invalidUUIDError("categoryId")
	}
	if strings.TrimSpace(r.Icon) == "" {
		return blankError("icon")
	}
	if strings.TrimSpace(r.ExpectedIcon) == "" {
		return blankError("expectedIcon")
	}
	return nil
}

// OnboardingApplySuggestedIconResult reports whether the icon changed: false
// when the category no longer showed the expected icon (or already showed the
// suggested one).
type OnboardingApplySuggestedIconResult struct {
	Applied bool `json:"applied"`
}

// IconReassignChange is one category icon replaced (or, in a dry run, to be
// replaced) by the operator's icon reassignment.
type IconReassignChange struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// IconReassignResult is the outcome of reassigning a user's category icons.
// Skipped means the icon gate was off and nothing was asked or written.
type IconReassignResult struct {
	Skipped bool
	Changes []IconReassignChange
	Kept    int
}
