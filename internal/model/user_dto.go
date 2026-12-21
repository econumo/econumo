// Request/result DTOs (with their tier-1 Validate() methods) for the user
// use-cases. JSON field names are frozen to the existing API wire contract;
// see CLAUDE.md.
package model

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ---------------------------------------------------------------------------
// Shared result shapes
// ---------------------------------------------------------------------------

// OptionResult is one user option in the API. Value is a pointer so a SQL NULL
// (e.g. budget) serializes as JSON null.
type OptionResult struct {
	Name  string  `json:"name"`
	Value *string `json:"value"`
}

// CurrentUserResult is the current-user shape. email is the decoded plaintext;
// options always includes a synthetic currency_id entry resolved from the
// currency code. currency/reportPeriod are deprecated duplicate fields.
type CurrentUserResult struct {
	Id           string         `json:"id"`
	Name         string         `json:"name"`
	Email        string         `json:"email"`
	Avatar       string         `json:"avatar"`
	CreatedAt    string         `json:"createdAt"`
	Options      []OptionResult `json:"options"`
	Currency     string         `json:"currency"`
	ReportPeriod string         `json:"reportPeriod"`
	AccessLevel  string         `json:"accessLevel"`
	AccessUntil  string         `json:"accessUntil"`
	HasPassword  bool           `json:"hasPassword"`
	// InactivityMonths is the caller's effective inactivity period, 0 when the
	// server does not delete inactive accounts; InactivityChoices are the periods
	// update-inactivity-period accepts, empty when it does not.
	InactivityMonths  int   `json:"inactivityMonths"`
	InactivityChoices []int `json:"inactivityChoices"`
}

// ---------------------------------------------------------------------------
// login-user
// ---------------------------------------------------------------------------

// LoginRequest is the login request body (username and password both NotBlank).
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Validate enforces the NotBlank constraints on username and password.
func (r LoginRequest) Validate() error {
	var fields []errs.FieldError
	if strings.TrimSpace(r.Username) == "" {
		fields = append(fields, errs.FieldError{Key: "username", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.Password == "" {
		fields = append(fields, errs.FieldError{Key: "password", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// LoginResult is the login response: an opaque session token plus the current user.
type LoginResult struct {
	Token string            `json:"token"`
	User  CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// register-user
// ---------------------------------------------------------------------------

// Password length policy for newly-set passwords (register, update, reset).
// Login is intentionally exempt so pre-existing short passwords still work; the
// upper bound caps the plaintext fed to Argon2id.
const (
	PasswordMinLen = 8
	PasswordMaxLen = 128
)

// RegisterRequest is the register request body.
type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

// Validate enforces: email NotBlank+Email+max256, password NotBlank+len 8..128,
// name NotBlank+len 3..20.
func (r RegisterRequest) Validate() error {
	var fields []errs.FieldError
	fields = append(fields, validateEmailField("email", r.Email, 256)...)
	fields = append(fields, validateLenRangeField("password", r.Password, PasswordMinLen, PasswordMaxLen)...)
	fields = append(fields, validateLenRangeField("name", r.Name, 3, 20)...)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// RegisterResult is the register response: the user WITHOUT a token.
type RegisterResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// get-user-data
// ---------------------------------------------------------------------------

// GetUserDataResult is the get-user-data response.
type GetUserDataResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// get-option-list
// ---------------------------------------------------------------------------

// GetOptionListResult is the get-option-list response: the raw persisted
// options (no synthetic currency_id, unlike CurrentUserResult).
type GetOptionListResult struct {
	Items []OptionResult `json:"items"`
}

// ---------------------------------------------------------------------------
// update-name
// ---------------------------------------------------------------------------

// UpdateNameRequest is the update-name request body.
type UpdateNameRequest struct {
	Name string `json:"name"`
}

// Validate enforces NotBlank + length 3..20.
func (r UpdateNameRequest) Validate() error {
	if fields := validateLenRangeField("name", r.Name, 3, 20); len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// UpdateNameResult is the update-name response.
type UpdateNameResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-currency
// ---------------------------------------------------------------------------

// UpdateCurrencyRequest is the update-currency request body.
type UpdateCurrencyRequest struct {
	Currency string `json:"currency"`
	// CurrencyID picks one currency when the user holds two with the same code (a custom and a
	// global); it wins over Currency, which alone resolves to the user's own one first.
	CurrencyID string `json:"currencyId,omitempty"`
}

// Validate enforces NotBlank (the 3-char CurrencyCode invariant is checked in
// the service via the value-object constructor — tier 2).
func (r UpdateCurrencyRequest) Validate() error {
	if strings.TrimSpace(r.Currency) == "" && strings.TrimSpace(r.CurrencyID) == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "currency", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// UpdateCurrencyResult is the update-currency response.
type UpdateCurrencyResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-report-period
// ---------------------------------------------------------------------------

// UpdateReportPeriodRequest is the update-report-period request body (the field
// name is "value").
type UpdateReportPeriodRequest struct {
	Value string `json:"value"`
}

// Validate enforces NotBlank (the ReportPeriod invariant is checked in the
// service via the value-object constructor — tier 2).
func (r UpdateReportPeriodRequest) Validate() error {
	if strings.TrimSpace(r.Value) == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "value", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// UpdateReportPeriodResult is the update-report-period response.
type UpdateReportPeriodResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-language
// ---------------------------------------------------------------------------

// UpdateLanguageRequest is the update-language request body. Membership in the
// supported-language set is checked in the feature (tier-2), like ReportPeriod.
type UpdateLanguageRequest struct {
	Language string `json:"language"`
}

// Validate enforces NotBlank (the supported-language invariant is checked in
// the service — tier 2).
func (r UpdateLanguageRequest) Validate() error {
	if strings.TrimSpace(r.Language) == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "language", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// UpdateLanguageResult is the update-language response.
type UpdateLanguageResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-analytics
// ---------------------------------------------------------------------------

// UpdateAnalyticsRequest is the update-analytics request body. Enabled is a
// pointer so an absent field is a validation error rather than a silent false.
type UpdateAnalyticsRequest struct {
	Enabled *bool `json:"enabled"`
}

func (r UpdateAnalyticsRequest) Validate() error {
	if r.Enabled == nil {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "enabled", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// UpdateAnalyticsResult is the update-analytics response.
type UpdateAnalyticsResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-ai
// ---------------------------------------------------------------------------

// UpdateAIRequest is the update-ai request body; Enabled is required.
type UpdateAIRequest struct {
	Enabled *bool `json:"enabled"`
}

func (r UpdateAIRequest) Validate() error {
	if r.Enabled == nil {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "enabled", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// UpdateAIResult is the update-ai response.
type UpdateAIResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-number-format
// ---------------------------------------------------------------------------

// UpdateNumberFormatRequest is the update-number-format request body. Recipe is
// kept raw because moneyfmt.Parse is the strict validator (every key required,
// exact spelling); OnlyIfUnset is required.
type UpdateNumberFormatRequest struct {
	Recipe      *json.RawMessage `json:"recipe" swaggertype:"object"`
	OnlyIfUnset *bool            `json:"onlyIfUnset"`
}

// UpdateNumberFormatDoc is the Swagger-only shape of the request: it documents
// recipe with its real fields, which a raw message cannot.
type UpdateNumberFormatDoc struct {
	Recipe      moneyfmt.Recipe `json:"recipe"`
	OnlyIfUnset bool            `json:"onlyIfUnset"`
}

func (r UpdateNumberFormatRequest) Validate() error {
	var fields []errs.FieldError
	if r.OnlyIfUnset == nil {
		fields = append(fields, errs.FieldError{Key: "onlyIfUnset", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if _, ok := r.ParsedRecipe(); !ok {
		fields = append(fields, errs.FieldError{Key: "recipe", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// ParsedRecipe is the validated recipe; ok is false for a missing or invalid one.
func (r UpdateNumberFormatRequest) ParsedRecipe() (moneyfmt.Recipe, bool) {
	if r.Recipe == nil {
		return moneyfmt.Recipe{}, false
	}
	return moneyfmt.Parse(string(*r.Recipe))
}

// UpdateNumberFormatResult is the update-number-format response.
type UpdateNumberFormatResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-inactivity-period
// ---------------------------------------------------------------------------

// UpdateInactivityPeriodRequest is the update-inactivity-period request body.
// Months is kept raw so a fraction or a string is the field's validation error,
// not the decoder's "not valid JSON". Whether it is one of the server's choices
// is checked by the service.
type UpdateInactivityPeriodRequest struct {
	Months json.RawMessage `json:"months" swaggertype:"integer" example:"6"`
}

func (r UpdateInactivityPeriodRequest) Validate() error {
	if _, ok := r.months(); !ok {
		return InvalidInactivityMonths()
	}
	return nil
}

// MonthsValue is the validated value; call it after Validate.
func (r UpdateInactivityPeriodRequest) MonthsValue() int {
	n, _ := r.months()
	return n
}

func (r UpdateInactivityPeriodRequest) months() (int, bool) {
	n, err := strconv.Atoi(string(bytes.TrimSpace(r.Months)))
	return n, err == nil
}

func InvalidInactivityMonths() error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: "months", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
}

// UpdateInactivityPeriodResult is the update-inactivity-period response.
type UpdateInactivityPeriodResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-ai-suggestions
// ---------------------------------------------------------------------------

// UpdateAISuggestionsRequest is the update-ai-suggestions request body; every
// switch is required.
type UpdateAISuggestionsRequest struct {
	SuggestRules *bool `json:"suggestRules"`
	SuggestFill  *bool `json:"suggestFill"`
	SuggestIcons *bool `json:"suggestIcons"`
	ImportFiles  *bool `json:"importFiles"`
}

func (r UpdateAISuggestionsRequest) Validate() error {
	var fields []errs.FieldError
	if r.SuggestRules == nil {
		fields = append(fields, errs.FieldError{Key: "suggestRules", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.SuggestFill == nil {
		fields = append(fields, errs.FieldError{Key: "suggestFill", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.SuggestIcons == nil {
		fields = append(fields, errs.FieldError{Key: "suggestIcons", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.ImportFiles == nil {
		fields = append(fields, errs.FieldError{Key: "importFiles", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// UpdateAISuggestionsResult is the update-ai-suggestions response.
type UpdateAISuggestionsResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-onboarding
// ---------------------------------------------------------------------------

// UpdateOnboardingRequest is the update-onboarding request body. Value is
// "started" (nothing answered) or a comma-separated list of steps (import,
// categories, accounts, plan, apps, notifications, connect, and apple_wallet,
// which clients before the connect step wrote), each at most once with an optional
// "!" prefix meaning skipped ("~" pending, for notifications only).
// "completed" is refused: completion goes through complete-onboarding. The
// stored notifications entry is kept whatever this carries for it.
type UpdateOnboardingRequest struct {
	Value *string `json:"value"`
}

var onboardingSteps = map[string]bool{"plan": true, "import": true, "apple_wallet": true, "connect": true, "categories": true, "accounts": true, "apps": true, OnboardingStepNotifications: true}

func (r UpdateOnboardingRequest) Validate() error {
	if r.Value == nil || *r.Value == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "value", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if *r.Value == OnboardingStarted {
		return nil
	}
	invalid := errs.NewValidation("Validation failed", errs.FieldError{Key: "value", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	seen := map[string]bool{}
	for _, item := range strings.Split(*r.Value, ",") {
		key := strings.TrimPrefix(item, "!")
		if pending, ok := strings.CutPrefix(item, "~"); ok {
			key = pending
			if key != OnboardingStepNotifications {
				return invalid
			}
		}
		if !onboardingSteps[key] || seen[key] {
			return invalid
		}
		seen[key] = true
	}
	return nil
}

// UpdateOnboardingResult is the update-onboarding response.
type UpdateOnboardingResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-last-seen-version
// ---------------------------------------------------------------------------

// UpdateLastSeenVersionRequest is the update-last-seen-version request body.
type UpdateLastSeenVersionRequest struct {
	Version string `json:"version"`
}

func (r UpdateLastSeenVersionRequest) Validate() error {
	if strings.TrimSpace(r.Version) == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "version", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if !IsReleaseVersion(r.Version) {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "version", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
	}
	return nil
}

// UpdateLastSeenVersionResult is the update-last-seen-version response.
type UpdateLastSeenVersionResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-password
// ---------------------------------------------------------------------------

// UpdatePasswordRequest is the update-password request body.
type UpdatePasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

// Validate enforces oldPassword NotBlank, newPassword NotBlank + len 8..128.
func (r UpdatePasswordRequest) Validate() error {
	var fields []errs.FieldError
	if r.OldPassword == "" {
		fields = append(fields, errs.FieldError{Key: "oldPassword", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	fields = append(fields, validateLenRangeField("newPassword", r.NewPassword, PasswordMinLen, PasswordMaxLen)...)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// UpdatePasswordResult is the update-password response (empty object).
type UpdatePasswordResult struct{}

// GetProfileListResult is the desktop profile screen's list. It never carries
// an email: the window that shows it must not learn anyone's address.
type GetProfileListResult struct {
	Items []ProfileResult `json:"items"`
}

type ProfileResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Avatar      string `json:"avatar"`
	HasPassword int    `json:"hasPassword"`
}

type OpenProfileRequest struct {
	ID       string `json:"id"`
	Password string `json:"password"`
}

func (r OpenProfileRequest) Validate() error {
	if strings.TrimSpace(r.ID) == "" {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "id", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

type CreateProfileRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

// Validate applies RegisterRequest's rules, except that an empty password is
// allowed: it creates a passwordless profile.
func (r CreateProfileRequest) Validate() error {
	var fields []errs.FieldError
	fields = append(fields, validateEmailField("email", r.Email, 256)...)
	if r.Password != "" {
		fields = append(fields, validateLenRangeField("password", r.Password, PasswordMinLen, PasswordMaxLen)...)
	}
	fields = append(fields, validateLenRangeField("name", r.Name, 3, 20)...)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type SetPasswordRequest struct {
	Password string `json:"password"`
}

func (r SetPasswordRequest) Validate() error {
	if fields := validateLenRangeField("password", r.Password, PasswordMinLen, PasswordMaxLen); len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type SetPasswordResult struct{}

type RemovePasswordRequest struct {
	Password string `json:"password"`
}

func (r RemovePasswordRequest) Validate() error {
	if r.Password == "" {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "password", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

type RemovePasswordResult struct{}

// ---------------------------------------------------------------------------
// complete-onboarding
// ---------------------------------------------------------------------------

// CompleteOnboardingRequest is the optional complete-onboarding body.
// SkipHandoff completes over a pending install hand-off to a phone; a missing
// body is a request without it.
type CompleteOnboardingRequest struct {
	SkipHandoff bool `json:"skipHandoff"`
}

func (r CompleteOnboardingRequest) Validate() error { return nil }

// CompleteOnboardingResult is the complete-onboarding response.
type CompleteOnboardingResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-budget
// ---------------------------------------------------------------------------

// UpdateActiveBudgetRequest is the user update-budget request body (the
// endpoint sets the user's active budget). The wire field name is "value" (a
// budget id) — frozen, do not rename. Named distinctly from the budget
// feature's own UpdateBudgetRequest (a different endpoint, same-shape name).
type UpdateActiveBudgetRequest struct {
	Value string `json:"value"`
}

// Validate enforces value NotBlank + Uuid. The budget-existence check
// (-> "Plan not found") is tier 2, in the service.
func (r UpdateActiveBudgetRequest) Validate() error {
	if strings.TrimSpace(r.Value) == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "value", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if _, err := vo.ParseId(r.Value); err != nil {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "value", Message: "This value is not a valid UUID.", Code: errs.CodeInvalidUUID})
	}
	return nil
}

// UpdateActiveBudgetResult is the user update-budget response.
type UpdateActiveBudgetResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// update-avatar
// ---------------------------------------------------------------------------

// UpdateAvatarRequest is the update-avatar request body. Icon is a Material
// ligature name; color must be one of the avatar color slugs (tier-2, in the
// service).
type UpdateAvatarRequest struct {
	Icon  string `json:"icon"`
	Color string `json:"color"`
}

// Validate enforces NotBlank on both fields; format/choice checks are tier 2.
func (r UpdateAvatarRequest) Validate() error {
	var fields []errs.FieldError
	if strings.TrimSpace(r.Icon) == "" {
		fields = append(fields, errs.FieldError{Key: "icon", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if strings.TrimSpace(r.Color) == "" {
		fields = append(fields, errs.FieldError{Key: "color", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// UpdateAvatarResult is the update-avatar response.
type UpdateAvatarResult struct {
	User CurrentUserResult `json:"user"`
}

// ---------------------------------------------------------------------------
// remind-password / reset-password
// ---------------------------------------------------------------------------

// RemindPasswordRequest is the remind-password request body.
type RemindPasswordRequest struct {
	Username string `json:"username"`
}

// Validate enforces NotBlank + Email.
func (r RemindPasswordRequest) Validate() error {
	if fields := validateEmailField("username", r.Username, 0); len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// RemindPasswordResult is the remind-password response (empty object).
type RemindPasswordResult struct{}

// ResetPasswordRequest is the reset-password request body.
type ResetPasswordRequest struct {
	Username string `json:"username"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

// Validate enforces username NotBlank+Email, code NotBlank, password NotBlank+len 8..128.
func (r ResetPasswordRequest) Validate() error {
	var fields []errs.FieldError
	fields = append(fields, validateEmailField("username", r.Username, 0)...)
	if strings.TrimSpace(r.Code) == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	fields = append(fields, validateLenRangeField("password", r.Password, PasswordMinLen, PasswordMaxLen)...)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// ResetPasswordResult is the reset-password response (empty object).
type ResetPasswordResult struct{}

// ---------------------------------------------------------------------------
// confirm-email / resend-verification-code
// ---------------------------------------------------------------------------

// ConfirmEmailRequest is the confirm-email request body. No password: the
// emailed code is the proof of ownership, so this route mirrors
// reset-password's error and rate-limit discipline instead.
type ConfirmEmailRequest struct {
	Username string `json:"username"`
	Code     string `json:"code"`
}

// Validate enforces username NotBlank+Email, code NotBlank.
func (r ConfirmEmailRequest) Validate() error {
	var fields []errs.FieldError
	fields = append(fields, validateEmailField("username", r.Username, 0)...)
	if strings.TrimSpace(r.Code) == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// ConfirmEmailResult is the confirm-email response (empty object).
type ConfirmEmailResult struct{}

// ResendVerificationCodeRequest is the resend-verification-code request body.
type ResendVerificationCodeRequest struct {
	Username string `json:"username"`
}

// Validate enforces NotBlank + Email.
func (r ResendVerificationCodeRequest) Validate() error {
	if fields := validateEmailField("username", r.Username, 0); len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// ResendVerificationCodeResult is the resend-verification-code response (empty
// object). The wait before another code may be requested travels on the
// standard Retry-After header, not in the body — one representation, so the
// two can never disagree.
type ResendVerificationCodeResult struct{}

// ---------------------------------------------------------------------------
// request-email-change / confirm-email-change / resend-email-change-code
// ---------------------------------------------------------------------------

// RequestEmailChangeRequest is the request-email-change body.
type RequestEmailChangeRequest struct {
	NewEmail string `json:"newEmail"`
	Password string `json:"password"`
}

// Validate enforces newEmail NotBlank+Email and password NotBlank.
func (r RequestEmailChangeRequest) Validate() error {
	fields := validateEmailField("newEmail", r.NewEmail, 256)
	if r.Password == "" {
		fields = append(fields, errs.FieldError{Key: "password", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// RequestEmailChangeResult is the request-email-change response (empty object).
type RequestEmailChangeResult struct{}

// ConfirmEmailChangeRequest is the confirm-email-change body. No password: the
// emailed code (to the new address) is the proof of ownership.
type ConfirmEmailChangeRequest struct {
	Code string `json:"code"`
}

// Validate enforces code NotBlank.
func (r ConfirmEmailChangeRequest) Validate() error {
	if strings.TrimSpace(r.Code) == "" {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// ResendEmailChangeCodeResult is the resend-email-change-code response (empty
// object). The wait travels on the Retry-After header, not in the body.
type ResendEmailChangeCodeResult struct{}

// ---------------------------------------------------------------------------
// logout-user
// ---------------------------------------------------------------------------

// LogoutResult is the logout response. The wire shape keeps the frozen
// {"result":"test"} quirk; logoutUrl/provider are additive: logoutUrl is the
// IdP's end-session URL to navigate to ("" when none), provider the session's
// OAuth provider id ("" for password sessions) so the client can name it.
type LogoutResult struct {
	Result    string `json:"result"`
	LogoutUrl string `json:"logoutUrl"`
	Provider  string `json:"provider"`
}

// ---------------------------------------------------------------------------
// tier-1 field validators (shared)
// ---------------------------------------------------------------------------

// validateEmailField checks NotBlank, RFC-ish email, and optional max length.
// maxLen <= 0 disables the length check. The messages are frozen exact strings;
// see CLAUDE.md.
func validateEmailField(key, v string, maxLen int) []errs.FieldError {
	if strings.TrimSpace(v) == "" {
		return []errs.FieldError{{Key: key, Message: "This value should not be blank.", Code: errs.CodeIsBlank}}
	}
	if !looksLikeEmail(v) {
		return []errs.FieldError{{Key: key, Message: "This value is not a valid email address.", Code: errs.CodeInvalidEmail}}
	}
	if maxLen > 0 && len([]rune(v)) > maxLen {
		return []errs.FieldError{{Key: key, Message: "This value is too long.", Code: errs.CodeTooLong}}
	}
	return nil
}

func validateLenRangeField(key, v string, minLen, maxLen int) []errs.FieldError {
	if strings.TrimSpace(v) == "" {
		return []errs.FieldError{{Key: key, Message: "This value should not be blank.", Code: errs.CodeIsBlank}}
	}
	n := len([]rune(v))
	if n < minLen {
		return []errs.FieldError{{Key: key, Message: "This value is too short.", Code: errs.CodeTooShort}}
	}
	if n > maxLen {
		return []errs.FieldError{{Key: key, Message: "This value is too long.", Code: errs.CodeTooLong}}
	}
	return nil
}

// looksLikeEmail is a minimal, dependency-free check: a single @ with non-empty
// local and domain parts and a dot in the domain. This is close enough for
// tier-1; the canonical email invariant is enforced in tier 2. See notes.
func looksLikeEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return false
	}
	if strings.ContainsRune(s[at+1:], '@') {
		return false
	}
	domain := s[at+1:]
	return strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

// CreateBillingLinkRequest optionally preselects a beneficiary. For is a
// preselection hint only — the portal authorizes it against the connection
// list it fetches server-side.
type CreateBillingLinkRequest struct {
	For string `json:"for"`
}

// Validate is a no-op: For needs id parsing, which the service does, and
// checking it here too would report the same failure twice with different
// wording.
func (r CreateBillingLinkRequest) Validate() error { return nil }

type CreateBillingLinkResult struct {
	URL string `json:"url"`
}

// BillingAccessUser is billing's subscription view of the caller. Dates use
// the frozen datetime layout, "" when none. Paid is paid access in effect
// now; Renewing a subscription still billing, whose next renewal is RenewsAt
// (which can be just behind us until the payment lands); EndsAt when
// paid access ends without renewing (a scheduled cancellation);
// PaymentFailed a renewal charge that failed and is being retried;
// DiscountUntil the last discounted period of the subscription.
type BillingAccessUser struct {
	Paid          bool   `json:"paid"`
	Renewing      bool   `json:"renewing"`
	RenewsAt      string `json:"renewsAt"`
	EndsAt        string `json:"endsAt"`
	PaymentFailed bool   `json:"paymentFailed"`
	DiscountUntil string `json:"discountUntil"`
}

// BillingAccessConnection is billing's view of one of the caller's connections.
type BillingAccessConnection struct {
	Id       string `json:"id"`
	Paid     bool   `json:"paid"`
	Renewing bool   `json:"renewing"`
}

// GetBillingAccessResult is get-billing-access. Available is false when billing
// is not configured or did not answer; User is then null and Connections
// empty, and clients behave as without billing data.
type GetBillingAccessResult struct {
	Available   bool                      `json:"available"`
	User        *BillingAccessUser        `json:"user"`
	Connections []BillingAccessConnection `json:"connections"`
}
