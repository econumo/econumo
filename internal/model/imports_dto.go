package model

import (
	"encoding/base64"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	ImportIngestStatusCreated   = "created"
	ImportIngestStatusMatched   = "matched"
	ImportIngestStatusQueued    = "queued"
	ImportIngestStatusSkipped   = "skipped"
	ImportIngestStatusDuplicate = "duplicate"
	ImportIngestStatusFailed    = "failed"

	ImportCardStateMapped   = "mapped"
	ImportCardStateIgnored  = "ignored"
	ImportCardStateUnmapped = "unmapped"

	ImportQueueReasonUnmapped       = "unmapped"
	ImportQueueReasonAccountDeleted = "account_deleted"
	ImportQueueReasonNoRate         = "no_rate"
	ImportQueueReasonNoAccess       = "no_access"
)

func blankField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value should not be blank.", Code: errs.CodeIsBlank}
}

func requireNonBlank(pairs ...string) error {
	var fields []errs.FieldError
	for i := 0; i+1 < len(pairs); i += 2 {
		if strings.TrimSpace(pairs[i+1]) == "" {
			fields = append(fields, blankField(pairs[i]))
		}
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

const importCredentialFieldMax = 4096

// The card name is echoed back to the UI and stored on the mapping row, so it
// is bounded like every other user-visible name.
const importExternalNameMax = 255

// The client-side format of an encrypted credential (see importCrypto.ts).
// Rejecting anything else here is what stops a client bug from persisting the
// plaintext access URL the whole design exists to keep off the server.
const importCredentialPrefix = "v1:"

func tooLongField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value is too long.", Code: errs.CodeTooLong}
}

func checkExternalName(name string) error {
	if len(name) > importExternalNameMax {
		return errs.NewValidation("Validation failed", tooLongField("externalName"))
	}
	return nil
}

type CreateImportSourceRequest struct {
	Provider             string `json:"provider"`
	Name                 string `json:"name"`
	CredentialCiphertext string `json:"credentialCiphertext"`
}

func (r CreateImportSourceRequest) Validate() error {
	if err := requireNonBlank("provider", r.Provider, "name", r.Name); err != nil {
		return err
	}
	switch {
	case r.Provider == ImportProviderAppleWallet:
		return nil
	case importPullProviderValid(r.Provider):
		// a pull source is unusable without the encrypted access URL
		if err := requireNonBlank("credentialCiphertext", r.CredentialCiphertext); err != nil {
			return err
		}
		switch {
		case len(r.CredentialCiphertext) > importCredentialFieldMax:
			return errs.NewValidation("Validation failed", tooLongField("credentialCiphertext"))
		case !strings.HasPrefix(r.CredentialCiphertext, importCredentialPrefix):
			return errs.NewValidation("Validation failed", errs.FieldError{Key: "credentialCiphertext", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
		}
		return nil
	default:
		return unsupportedProviderField()
	}
}

func unsupportedProviderField() error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: "provider", Message: "This import provider is not supported.", Code: errs.CodeImportProviderUnsupported})
}

func importPullProviderValid(provider string) bool {
	if provider == ImportProviderSimpleFIN {
		return true
	}
	_, ok := ImportBridgeProviderID(provider)
	return ok
}

type ClaimSetupTokenRequest struct {
	SetupToken string `json:"setupToken"`
	// Provider is "simplefin" or "bridge:<id>"; absent or empty means simplefin.
	Provider string `json:"provider"`
}

func (r ClaimSetupTokenRequest) Validate() error {
	if err := requireNonBlank("setupToken", r.SetupToken); err != nil {
		return err
	}
	if r.Provider != "" && !importPullProviderValid(r.Provider) {
		return unsupportedProviderField()
	}
	return nil
}

type ClaimSetupTokenResult struct {
	AccessUrl string `json:"accessUrl"`
}

type GetImportCredentialKeyResult struct {
	WrappedDataKey string `json:"wrappedDataKey"`
	Kdf            string `json:"kdf"`
	UpdatedAt      string `json:"updatedAt"`
	// Revision is 0 while the user has no key.
	Revision             int64  `json:"revision"`
	PublicKey            string `json:"publicKey"`
	PrivateKeyCiphertext string `json:"privateKeyCiphertext"`
}

type SetImportCredentialKeyRequest struct {
	WrappedDataKey       string `json:"wrappedDataKey"`
	Kdf                  string `json:"kdf"`
	PublicKey            string `json:"publicKey"`
	PrivateKeyCiphertext string `json:"privateKeyCiphertext"`
	// Replaces is the revision of the key the browser has read, 0 for none.
	// Older browsers leave it out.
	Replaces *int64 `json:"replaces"`
}

func (r SetImportCredentialKeyRequest) Validate() error {
	var fields []errs.FieldError
	for _, f := range []struct{ key, val string }{{"wrappedDataKey", r.WrappedDataKey}, {"kdf", r.Kdf}} {
		switch {
		case strings.TrimSpace(f.val) == "":
			fields = append(fields, blankField(f.key))
		case len(f.val) > importCredentialFieldMax:
			fields = append(fields, tooLongField(f.key))
		}
	}
	if r.PublicKey != "" || r.PrivateKeyCiphertext != "" {
		key, err := base64.RawURLEncoding.Strict().DecodeString(r.PublicKey)
		if err != nil || len(key) != 32 || strings.ContainsAny(r.PublicKey, "\r\n") {
			fields = append(fields, invalidField("publicKey"))
		}
		if r.PrivateKeyCiphertext == "" || len(r.PrivateKeyCiphertext) > importCredentialFieldMax {
			fields = append(fields, invalidField("privateKeyCiphertext"))
		}
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type ListExternalAccountsRequest struct {
	SourceId  string `json:"sourceId"`
	AccessUrl string `json:"accessUrl"`
}

func (r ListExternalAccountsRequest) Validate() error {
	return requireNonBlank("sourceId", r.SourceId, "accessUrl", r.AccessUrl)
}

type ExternalAccountResult struct {
	ExternalAccountId string `json:"externalAccountId"`
	ExternalName      string `json:"externalName"`
	ExternalCurrency  string `json:"externalCurrency"`
	Balance           string `json:"balance"`
	OrgName           string `json:"orgName"`
	State             string `json:"state"`
	AccountId         string `json:"accountId"`
}

type ListExternalAccountsResult struct {
	Items []ExternalAccountResult `json:"items"`
}

const ImportDateLayout = "2006-01-02"

type SyncImportSourceRequest struct {
	SourceId  string `json:"sourceId"`
	AccessUrl string `json:"accessUrl"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

func (r SyncImportSourceRequest) Validate() error {
	var fields []errs.FieldError
	for _, f := range []struct{ key, val string }{{"sourceId", r.SourceId}, {"accessUrl", r.AccessUrl}, {"startDate", r.StartDate}} {
		if strings.TrimSpace(f.val) == "" {
			fields = append(fields, blankField(f.key))
		}
	}
	for _, f := range []struct{ key, val string }{{"startDate", r.StartDate}, {"endDate", r.EndDate}} {
		if strings.TrimSpace(f.val) == "" {
			continue
		}
		if _, err := time.Parse(ImportDateLayout, f.val); err != nil {
			fields = append(fields, errs.FieldError{Key: f.key, Message: "This value is not a valid datetime.", Code: errs.CodeInvalidDatetime})
		}
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type SyncImportSourceResult struct {
	Run          ImportRunResult         `json:"run"`
	Accounts     []ExternalAccountResult `json:"accounts"`
	PendingCount int                     `json:"pendingCount"`
}

type ImportCardResult struct {
	ExternalAccountId string `json:"externalAccountId"`
	ExternalName      string `json:"externalName"`
	ExternalCurrency  string `json:"externalCurrency"`
	State             string `json:"state"`
	AccountId         string `json:"accountId"`
	QueuedCount       int    `json:"queuedCount"`
	TapCount          int    `json:"tapCount"`
	LastSeenAt        string `json:"lastSeenAt"`
}

type ImportSourceResult struct {
	Id                    string             `json:"id"`
	Provider              string             `json:"provider"`
	Name                  string             `json:"name"`
	Status                string             `json:"status"`
	CreatedAt             string             `json:"createdAt"`
	LastSyncedAt          string             `json:"lastSyncedAt"`
	LastRunStatus         string             `json:"lastRunStatus"`
	LastRunAt             string             `json:"lastRunAt"`
	LastRunError          string             `json:"lastRunError"`
	LastRunErrorAccountId string             `json:"lastRunErrorAccountId"`
	LastRunErrorCode      string             `json:"lastRunErrorCode"`
	CredentialCiphertext  string             `json:"credentialCiphertext"`
	Cards                 []ImportCardResult `json:"cards"`
	// PendingEnabled is a bridge's "Show pending transactions" switch; true
	// for every provider that has none.
	PendingEnabled bool `json:"pendingEnabled"`
	// SyncIntervalHours: the app's sync button skips the source until this long
	// after its last sync. Absent for a provider that is never synced.
	SyncIntervalHours int `json:"syncIntervalHours,omitempty"`
	// Only for a service of a bridge that speaks the Econumo protocol.
	// Connected: accounts came through the current connection, on any device.
	// Background: the service syncs without the user.
	ConnectionId string `json:"connectionId,omitempty"`
	Connected    bool   `json:"connected,omitempty"`
	Background   bool   `json:"background,omitempty"`
	// Via is the service's name when the source has the name of its bank.
	Via string `json:"via,omitempty"`
	// Bridge is the operator's name of the bridge.
	Bridge string `json:"bridge,omitempty"`
}

type CreateImportSourceResult struct {
	Item ImportSourceResult `json:"item"`
}

type GetImportSourceListResult struct {
	Items []ImportSourceResult `json:"items"`
}

// ImportBridgeResult names a configured bridge; its address is never sent.
type ImportBridgeResult struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
}

type GetImportBridgeListResult struct {
	Items []ImportBridgeResult `json:"items"`
}

// ImportPendingTransactionResult is one hold a bridge reported at its last
// sync: not a transaction, never in a balance. Date and CheckedAt are UTC
// "2006-01-02 15:04:05" or "".
type ImportPendingTransactionResult struct {
	Id          string `json:"id"`
	AccountId   string `json:"accountId"`
	SourceId    string `json:"sourceId"`
	SourceName  string `json:"sourceName"`
	Payee       string `json:"payee"`
	Description string `json:"description"`
	Amount      string `json:"amount"`
	Currency    string `json:"currency"`
	Date        string `json:"date"`
	CheckedAt   string `json:"checkedAt"`
}

type GetImportPendingTransactionListResult struct {
	Items []ImportPendingTransactionResult `json:"items"`
}

type DeleteImportSourceRequest struct {
	Id string `json:"id"`
}

func (r DeleteImportSourceRequest) Validate() error { return requireNonBlank("id", r.Id) }

// UpdateImportSourcePendingRequest sets a bridge source's "Show pending
// transactions" switch. Enabled is a pointer so an absent field is a
// validation error rather than a silent false.
type UpdateImportSourcePendingRequest struct {
	Id      string `json:"id"`
	Enabled *bool  `json:"enabled"`
}

func (r UpdateImportSourcePendingRequest) Validate() error {
	if err := requireNonBlank("id", r.Id); err != nil {
		return err
	}
	if r.Enabled == nil {
		return errs.NewValidation("Validation failed", blankField("enabled"))
	}
	return nil
}

type UpdateImportSourceSyncIntervalRequest struct {
	Id    string `json:"id"`
	Hours int    `json:"hours"`
}

func (r UpdateImportSourceSyncIntervalRequest) Validate() error {
	if err := requireNonBlank("id", r.Id); err != nil {
		return err
	}
	if r.Hours < 1 || r.Hours > ImportSyncIntervalMaxHours {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "hours", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	return nil
}

type UpdateImportSourceSyncIntervalResult struct {
	Item ImportSourceResult `json:"item"`
}

type UpdateImportSourcePendingResult struct {
	Item ImportSourceResult `json:"item"`
}

type LinkImportAccountRequest struct {
	SourceId          string `json:"sourceId"`
	ExternalAccountId string `json:"externalAccountId"`
	AccountId         string `json:"accountId"`
	ExternalName      string `json:"externalName"`
}

func (r LinkImportAccountRequest) Validate() error {
	if err := requireNonBlank("sourceId", r.SourceId, "externalAccountId", r.ExternalAccountId, "accountId", r.AccountId); err != nil {
		return err
	}
	return checkExternalName(r.ExternalName)
}

type ImportAccountActionRequest struct {
	SourceId          string `json:"sourceId"`
	ExternalAccountId string `json:"externalAccountId"`
	ExternalName      string `json:"externalName"`
}

func (r ImportAccountActionRequest) Validate() error {
	if err := requireNonBlank("sourceId", r.SourceId, "externalAccountId", r.ExternalAccountId); err != nil {
		return err
	}
	return checkExternalName(r.ExternalName)
}

type ImportRunResult struct {
	Id                  string           `json:"id"`
	SourceId            string           `json:"sourceId"`
	Provider            string           `json:"provider"`
	Status              string           `json:"status"`
	Trigger             string           `json:"trigger"`
	ImportedCount       int              `json:"importedCount"`
	MatchedCount        int              `json:"matchedCount"`
	AmountsUpdatedCount int              `json:"amountsUpdatedCount"`
	QueuedCount         int              `json:"queuedCount"`
	SkippedCount        int              `json:"skippedCount"`
	FailedCount         int              `json:"failedCount"`
	Errors              []ImportRunError `json:"errors"`
	StartedAt           string           `json:"startedAt"`
	FinishedAt          string           `json:"finishedAt"`
}

type GetImportRunListResult struct {
	Items []ImportRunResult `json:"items"`
}

type ImportRunLinkResult struct {
	Id                    string `json:"id"`
	ExternalAccountId     string `json:"externalAccountId"`
	ExternalTransactionId string `json:"externalTransactionId"`
	TransactionId         string `json:"transactionId"`
	Status                string `json:"status"`
	ExternalPayee         string `json:"externalPayee"`
	ExternalAmount        string `json:"externalAmount"`
	ExternalCurrency      string `json:"externalCurrency"`
	ExternalPostedAt      string `json:"externalPostedAt"`
}

type GetImportSourceHistoryResult struct {
	Items   []ImportRunLinkResult `json:"items"`
	HasMore bool                  `json:"hasMore"`
}

type GetImportRunResult struct {
	Item  ImportRunResult       `json:"item"`
	Links []ImportRunLinkResult `json:"links"`
}

// UpdateImportAccountResult is shared by link/ignore/unlink: the source with
// its refreshed card list, plus the conversion run link-account triggered
// (null for ignore/unlink).
type UpdateImportAccountResult struct {
	Item ImportSourceResult `json:"item"`
	Run  *ImportRunResult   `json:"run"`
}

type IngestEventResult struct {
	Status  string `json:"status"`
	EventId string `json:"eventId"`
}

type ImportQueuedEventResult struct {
	LinkId            string `json:"linkId"`
	SourceId          string `json:"sourceId"`
	ExternalAccountId string `json:"externalAccountId"`
	AccountId         string `json:"accountId"`
	Payee             string `json:"payee"`
	Amount            string `json:"amount"`
	Currency          string `json:"currency"`
	Type              string `json:"type"`
	PostedAt          string `json:"postedAt"`
	Reason            string `json:"reason"`
}

// Payload is the raw body as received (the queue page's "needs attention"
// section shows it so the user can see what the shortcut actually sent).
type ImportFailedEventResult struct {
	EventId    string `json:"eventId"`
	SourceId   string `json:"sourceId"`
	ReceivedAt string `json:"receivedAt"`
	Error      string `json:"error"`
	Payload    string `json:"payload"`
}

type GetImportQueueResult struct {
	Queued  []ImportQueuedEventResult `json:"queued"`
	Skipped []ImportQueuedEventResult `json:"skipped"`
	Failed  []ImportFailedEventResult `json:"failed"`
}

type ImportQueuedEventRequest struct {
	LinkId      string                   `json:"linkId"`
	Transaction CreateTransactionRequest `json:"transaction"`
}

func (r ImportQueuedEventRequest) Validate() error {
	if err := requireNonBlank("linkId", r.LinkId); err != nil {
		return err
	}
	return r.Transaction.Validate()
}

type ImportLinkActionRequest struct {
	LinkId string `json:"linkId"`
}

func (r ImportLinkActionRequest) Validate() error { return requireNonBlank("linkId", r.LinkId) }

type RetryImportEventRequest struct {
	EventId string `json:"eventId"`
}

func (r RetryImportEventRequest) Validate() error { return requireNonBlank("eventId", r.EventId) }

type DiscardImportEventRequest struct {
	EventId string `json:"eventId"`
}

func (r DiscardImportEventRequest) Validate() error { return requireNonBlank("eventId", r.EventId) }

type TransactionImportListRequest struct {
	TransactionId string `json:"transactionId"`
}

func (r TransactionImportListRequest) Validate() error {
	return requireNonBlank("transactionId", r.TransactionId)
}

type TransactionImportLinkResult struct {
	Id                    string   `json:"id"`
	SourceId              string   `json:"sourceId"`
	Provider              string   `json:"provider"`
	SourceName            string   `json:"sourceName"`
	RunId                 string   `json:"runId"`
	ExternalAccountId     string   `json:"externalAccountId"`
	ExternalTransactionId string   `json:"externalTransactionId"`
	ExternalPayee         string   `json:"externalPayee"`
	ExternalDescription   string   `json:"externalDescription"`
	ExternalAmount        string   `json:"externalAmount"`
	ExternalCurrency      string   `json:"externalCurrency"`
	ExternalPostedAt      string   `json:"externalPostedAt"`
	Status                string   `json:"status"`
	AppliedCategoryId     string   `json:"appliedCategoryId"`
	AppliedPayeeId        string   `json:"appliedPayeeId"`
	AppliedTagId          string   `json:"appliedTagId"`
	AppliedLabelIds       []string `json:"appliedLabelIds"`
	AppliedRuleId         string   `json:"appliedRuleId"`
	ImportedAt            string   `json:"importedAt"`
}

type GetTransactionImportListResult struct {
	Items []TransactionImportLinkResult `json:"items"`
}

const importRuleMatchValueMax = 255

func invalidChoiceField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice}
}

func invalidFormatField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value is not valid.", Code: errs.CodeInvalidFormat}
}

func optionalIDField(key string, raw *string, fields *[]errs.FieldError) {
	if raw == nil || *raw == "" {
		return
	}
	if _, err := vo.ParseId(*raw); err != nil {
		*fields = append(*fields, invalidFormatField(key))
	}
}

type ImportRuleSpec struct {
	SourceId        *string  `json:"sourceId"` // nil/"" = every source
	Action          string   `json:"action"`
	MatchField      string   `json:"matchField"`
	MatchType       string   `json:"matchType"`
	MatchValue      string   `json:"matchValue"`
	IsCaseSensitive bool     `json:"isCaseSensitive"`
	CategoryId      *string  `json:"categoryId"`
	PayeeId         *string  `json:"payeeId"`
	TagId           *string  `json:"tagId"`
	LabelIds        []string `json:"labelIds"`
	Priority        int      `json:"priority"`
}

func (r ImportRuleSpec) Validate() error {
	var fields []errs.FieldError
	switch r.Action {
	case ImportRuleActionClassify, ImportRuleActionSkip:
	default:
		fields = append(fields, invalidChoiceField("action"))
	}
	switch r.MatchField {
	case ImportRuleMatchFieldDescription, ImportRuleMatchFieldExternalPayee:
	default:
		// external_category is reserved by the design; no provider supplies one yet
		fields = append(fields, invalidChoiceField("matchField"))
	}
	switch r.MatchType {
	case ImportRuleMatchTypeExact, ImportRuleMatchTypeContains, ImportRuleMatchTypePrefix:
	default:
		fields = append(fields, invalidChoiceField("matchType"))
	}
	if strings.TrimSpace(r.MatchValue) == "" {
		fields = append(fields, blankField("matchValue"))
	} else if len(r.MatchValue) > importRuleMatchValueMax {
		fields = append(fields, tooLongField("matchValue"))
	}
	optionalIDField("sourceId", r.SourceId, &fields)
	optionalIDField("categoryId", r.CategoryId, &fields)
	optionalIDField("payeeId", r.PayeeId, &fields)
	optionalIDField("tagId", r.TagId, &fields)
	for _, id := range r.LabelIds {
		if _, err := vo.ParseId(id); err != nil {
			fields = append(fields, invalidFormatField("labelIds"))
			break
		}
	}
	if len(r.LabelIds) > MaxImportRuleLabels {
		fields = append(fields, tooLongField("labelIds"))
	}
	hasTarget := hasID(r.CategoryId) || hasID(r.PayeeId) || hasID(r.TagId) || len(r.LabelIds) > 0
	switch r.Action {
	case ImportRuleActionClassify:
		if !hasTarget {
			fields = append(fields, invalidChoiceField("action"))
		}
	case ImportRuleActionSkip:
		// the CHECK constraint covers the target columns; labels are rows in
		// another table, so the service is the only guard for them
		for _, f := range []struct {
			key string
			set bool
		}{
			{"categoryId", hasID(r.CategoryId)}, {"payeeId", hasID(r.PayeeId)}, {"tagId", hasID(r.TagId)}, {"labelIds", len(r.LabelIds) > 0},
		} {
			if f.set {
				fields = append(fields, invalidChoiceField(f.key))
			}
		}
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

func hasID(raw *string) bool { return raw != nil && *raw != "" }

type CreateImportRuleRequest struct {
	Id string `json:"id"`
	ImportRuleSpec
}

func (r CreateImportRuleRequest) Validate() error {
	if r.Id != "" {
		if _, err := vo.ParseId(r.Id); err != nil {
			return errs.NewValidation("Validation failed", invalidFormatField("id"))
		}
	}
	return r.ImportRuleSpec.Validate()
}

type UpdateImportRuleRequest struct {
	Id string `json:"id"`
	ImportRuleSpec
}

func (r UpdateImportRuleRequest) Validate() error {
	if err := requireNonBlank("id", r.Id); err != nil {
		return err
	}
	return r.ImportRuleSpec.Validate()
}

type DeleteImportRuleRequest struct {
	Id string `json:"id"`
}

func (r DeleteImportRuleRequest) Validate() error { return requireNonBlank("id", r.Id) }

func validateRuleScope(scope, runID, sourceID string) error {
	var fields []errs.FieldError
	switch scope {
	case ImportRuleScopeRun:
		if strings.TrimSpace(runID) == "" {
			fields = append(fields, blankField("runId"))
		}
	case ImportRuleScopeSource:
		if strings.TrimSpace(sourceID) == "" {
			fields = append(fields, blankField("scopeSourceId"))
		}
	case ImportRuleScopeAll:
	default:
		fields = append(fields, invalidChoiceField("scope"))
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type PreviewImportRuleRequest struct {
	ImportRuleSpec
	Scope         string `json:"scope"`
	RunId         string `json:"runId"`
	ScopeSourceId string `json:"scopeSourceId"`
}

func (r PreviewImportRuleRequest) Validate() error {
	// Accumulate rather than short-circuit: a caller that gets both the spec
	// and the scope wrong (e.g. a classify rule with no target AND
	// scope=run with no runId) must see every field error, not just the
	// first one checked.
	var fields []errs.FieldError
	if ve, ok := r.ImportRuleSpec.Validate().(*errs.ValidationError); ok {
		fields = append(fields, ve.Fields...)
	}
	if ve, ok := validateRuleScope(r.Scope, r.RunId, r.ScopeSourceId).(*errs.ValidationError); ok {
		fields = append(fields, ve.Fields...)
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type PreviewImportRuleResult struct {
	Matched int `json:"matched"`
	// Changes is how many of the matched rows applying the rule would change;
	// AlreadyEdited counts among them.
	Changes       int `json:"changes"`
	AlreadyEdited int `json:"alreadyEdited"`
}

type ApplyImportRuleRequest struct {
	RuleId        string `json:"ruleId"`
	Scope         string `json:"scope"`
	RunId         string `json:"runId"`
	ScopeSourceId string `json:"scopeSourceId"`
	IncludeEdited bool   `json:"includeEdited"`
}

func (r ApplyImportRuleRequest) Validate() error {
	if err := requireNonBlank("ruleId", r.RuleId); err != nil {
		return err
	}
	return validateRuleScope(r.Scope, r.RunId, r.ScopeSourceId)
}

type ApplyImportRuleResult struct {
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

type ImportRuleResult struct {
	Id              string   `json:"id"`
	SourceId        string   `json:"sourceId"`
	Action          string   `json:"action"`
	MatchField      string   `json:"matchField"`
	MatchType       string   `json:"matchType"`
	MatchValue      string   `json:"matchValue"`
	IsCaseSensitive bool     `json:"isCaseSensitive"`
	CategoryId      string   `json:"categoryId"`
	PayeeId         string   `json:"payeeId"`
	TagId           string   `json:"tagId"`
	LabelIds        []string `json:"labelIds"`
	Priority        int      `json:"priority"`
	CreatedAt       string   `json:"createdAt"`
	UpdatedAt       string   `json:"updatedAt"`
}

type GetImportRuleListResult struct {
	Items []ImportRuleResult `json:"items"`
}

type ImportSuggestionTransactionResult struct {
	TransactionId string `json:"transactionId"`
	AccountId     string `json:"accountId"`
	Amount        string `json:"amount"`
	Currency      string `json:"currency"` // the account's currency code
	Date          string `json:"date"`
	ExternalPayee string `json:"externalPayee"`
}

type ImportSuggestionResult struct {
	Id           string                              `json:"id"`
	MatchField   string                              `json:"matchField"`
	MatchText    string                              `json:"matchText"`
	Type         string                              `json:"type"` // "income" | "expense", of every listed transaction
	CategoryId   string                              `json:"categoryId"`
	PayeeId      string                              `json:"payeeId"`
	PayeeName    string                              `json:"payeeName"`    // a payee to create on save, for a well-known merchant; "" when none
	Transactions []ImportSuggestionTransactionResult `json:"transactions"` // newest first
}

type GetImportSuggestionListResult struct {
	Items []ImportSuggestionResult `json:"items"` // oldest first, so the Inbox order is stable
}

type AcceptImportSuggestionRequest struct {
	Id     string `json:"id"`
	RuleId string `json:"ruleId"`
}

func (r AcceptImportSuggestionRequest) Validate() error {
	var fields []errs.FieldError
	requireIDField("id", r.Id, &fields)
	requireIDField("ruleId", r.RuleId, &fields)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type AcceptImportSuggestionResult struct {
	Updated int `json:"updated"`
}

type DismissImportSuggestionRequest struct {
	Id string `json:"id"`
}

func (r DismissImportSuggestionRequest) Validate() error {
	var fields []errs.FieldError
	requireIDField("id", r.Id, &fields)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type SuggestImportMatchTextRequest struct {
	LinkId string `json:"linkId"`
}

func (r SuggestImportMatchTextRequest) Validate() error {
	var fields []errs.FieldError
	requireIDField("linkId", r.LinkId, &fields)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type SuggestImportMatchTextResult struct {
	MatchField string `json:"matchField"` // "" when no text could be picked
	MatchText  string `json:"matchText"`
}

func requireIDField(key, raw string, fields *[]errs.FieldError) {
	if strings.TrimSpace(raw) == "" {
		*fields = append(*fields, blankField(key))
		return
	}
	if _, err := vo.ParseId(strings.TrimSpace(raw)); err != nil {
		*fields = append(*fields, invalidFormatField(key))
	}
}

const (
	ClassifyMaxRows      = 500
	ClassifyMaxTextRunes = 500
	ClassifyMaxPayeeRune = 200

	ClassifyByRule = "rule"
	ClassifyByAI   = "ai"

	ClassifyAISkippedOff     = "off"
	ClassifyAISkippedLimited = "limited"
	ClassifyAISkippedFailed  = "failed"
)

type ClassifyRowsRequest struct {
	AccountID *string            `json:"accountId"`
	RunID     string             `json:"runId"`
	Options   ClassifyOptions    `json:"options"`
	Rows      []ClassifyRowInput `json:"rows"`
}

type ClassifyOptions struct {
	AICategories  bool `json:"aiCategories"`
	NewCategories bool `json:"newCategories"`
	AIPayees      bool `json:"aiPayees"`
	NewPayees     bool `json:"newPayees"`
}

type ClassifyRowInput struct {
	Key   string  `json:"key"`
	Type  string  `json:"type"`
	Text  string  `json:"text"`
	Payee *string `json:"payee"`
}

type ClassifyEntity struct {
	ID    *string `json:"id"`
	Name  string  `json:"name"`
	By    string  `json:"by"`
	IsNew bool    `json:"isNew"`
}

type ClassifyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ClassifyRowResult struct {
	Key        string          `json:"key"`
	Skip       bool            `json:"skip"`
	SkipRuleID *string         `json:"skipRuleId"`
	Category   *ClassifyEntity `json:"category"`
	Payee      *ClassifyEntity `json:"payee"`
	Tag        *ClassifyRef    `json:"tag"`
	Labels     []ClassifyRef   `json:"labels"`
}

type ClassifyRowsResult struct {
	Rows      []ClassifyRowResult `json:"rows"`
	AISkipped string              `json:"aiSkipped"`
	AICapped  int                 `json:"aiCapped"`
	CanCreate bool                `json:"canCreate"`
}

func (r ClassifyRowsRequest) Validate() error {
	var fields []errs.FieldError
	invalid := func(key string) {
		fields = append(fields, errs.FieldError{Key: key, Message: "This value is not valid.", Code: errs.CodeInvalidChoice})
	}
	if _, err := vo.ParseId(r.RunID); err != nil {
		fields = append(fields, errs.FieldError{Key: "runId", Message: "This value is not valid.", Code: errs.CodeInvalidUUID})
	}
	if r.AccountID != nil {
		if _, err := vo.ParseId(strings.TrimSpace(*r.AccountID)); err != nil {
			fields = append(fields, errs.FieldError{Key: "accountId", Message: "This value is not valid.", Code: errs.CodeInvalidUUID})
		}
	}
	if n := len(r.Rows); n == 0 {
		fields = append(fields, blankField("rows"))
	} else if n > ClassifyMaxRows {
		fields = append(fields, tooLongField("rows"))
	}
	seen := make(map[string]bool, len(r.Rows))
	for _, row := range r.Rows {
		switch {
		case strings.TrimSpace(row.Key) == "" || seen[strings.TrimSpace(row.Key)]:
			invalid("rows.key")
		case row.Type != "expense" && row.Type != "income":
			invalid("rows.type")
		case utf8.RuneCountInString(strings.TrimSpace(row.Text)) > ClassifyMaxTextRunes:
			fields = append(fields, tooLongField("rows.text"))
		case row.Payee != nil && utf8.RuneCountInString(strings.TrimSpace(*row.Payee)) > ClassifyMaxPayeeRune:
			fields = append(fields, tooLongField("rows.payee"))
		}
		seen[strings.TrimSpace(row.Key)] = true
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}
