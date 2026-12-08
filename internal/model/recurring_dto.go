// Request/result DTOs for the recurring transaction use cases (tier-1 Validate()).
// JSON field names are frozen to the existing API wire contract; see
// CLAUDE.md.
package model

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// RecurringTransactionResult is one recurring transaction in the API. type is
// the alias string; amount is a normalized decimal; nextPaymentAt is
// "2006-01-02 15:04:05" (space separator, no timezone). Optional ids are null
// when absent. LabelIds is always a list, never null; a transfer template
// always carries an empty list.
type RecurringTransactionResult struct {
	Id                 string   `json:"id"`
	OwnerUserId        string   `json:"ownerUserId"`
	Type               string   `json:"type"`
	AccountId          string   `json:"accountId"`
	AccountRecipientId *string  `json:"accountRecipientId"`
	Amount             string   `json:"amount"`
	CategoryId         *string  `json:"categoryId"`
	PayeeId            *string  `json:"payeeId"`
	TagId              *string  `json:"tagId"`
	Description        string   `json:"description"`
	Schedule           string   `json:"schedule"`
	NextPaymentAt      string   `json:"nextPaymentAt"`
	CreatedAt          string   `json:"createdAt"`
	UpdatedAt          string   `json:"updatedAt"`
	LabelIds           []string `json:"labelIds"`
	EndsAt             *string  `json:"endsAt"`
	CompletedAt        *string  `json:"completedAt"`
}

// GetRecurringTransactionListResult is the response: {items: [...]}.
type GetRecurringTransactionListResult struct {
	Items []RecurringTransactionResult `json:"items"`
}

// CreateRecurringTransactionRequest is the create-recurring-transaction body.
// amount is vo.FlexString: the frontend posts it as a JSON number, the contract
// treats it as a decimal string, and FlexString accepts either (see its doc).
type CreateRecurringTransactionRequest struct {
	Type               string        `json:"type"`
	Amount             vo.FlexString `json:"amount"`
	AccountId          string        `json:"accountId"`
	AccountRecipientId *string       `json:"accountRecipientId"`
	CategoryId         *string       `json:"categoryId"`
	PayeeId            *string       `json:"payeeId"`
	TagId              *string       `json:"tagId"`
	Description        *string       `json:"description"`
	Schedule           string        `json:"schedule"`
	NextPaymentAt      string        `json:"nextPaymentAt"`
	// EndsAt absent, null or "" means the series has no end.
	EndsAt *string `json:"endsAt"`
	// SourceTransactionId, when set, is an existing transaction the template is
	// created FROM; it is linked to the new template (its recurringId) in the
	// same write, so the source immediately reads as the series' first instance.
	SourceTransactionId *string `json:"sourceTransactionId"`
	// LabelIds is ignored for a transfer (transfers never carry labels); each
	// entry is validated (parses as an id, exists, owned by the template's
	// account owner) by the service, not here.
	LabelIds []string `json:"labelIds"`
}

// Validate enforces tier-1 NotBlank on type/amount/accountId/schedule/nextPaymentAt
// and checks that schedule is valid and nextPaymentAt matches the datetime format.
func (r CreateRecurringTransactionRequest) Validate() error {
	var endsAtErr error
	if r.EndsAt != nil {
		_, endsAtErr = parseEndsAt(*r.EndsAt)
	}
	return validateRecurringFields(nil, r.Type, r.Amount.String(), r.AccountId, r.Schedule, r.NextPaymentAt, endsAtErr)
}

// EndsAtValue parses endsAt; absent, null and "" all mean no end.
func (r CreateRecurringTransactionRequest) EndsAtValue() (*time.Time, error) {
	if r.EndsAt == nil {
		return nil, nil
	}
	return parseEndsAt(*r.EndsAt)
}

// CreateRecurringTransactionResult is the create response: {item}.
type CreateRecurringTransactionResult struct {
	Item RecurringTransactionResult `json:"item"`
}

// UpdateRecurringTransactionRequest is the update-recurring-transaction body
// (same fields as create; id is the recurring transaction id).
type UpdateRecurringTransactionRequest struct {
	Id                 string        `json:"id"`
	Type               string        `json:"type"`
	Amount             vo.FlexString `json:"amount"`
	AccountId          string        `json:"accountId"`
	AccountRecipientId *string       `json:"accountRecipientId"`
	CategoryId         *string       `json:"categoryId"`
	PayeeId            *string       `json:"payeeId"`
	TagId              *string       `json:"tagId"`
	Description        *string       `json:"description"`
	Schedule           string        `json:"schedule"`
	NextPaymentAt      string        `json:"nextPaymentAt"`
	// EndsAt is raw so absent can be told from null: absent keeps the stored
	// end date (an older SPA bundle that does not know the field must not wipe
	// one set elsewhere), null or "" clears it. Read it through EndsAtChange.
	EndsAt json.RawMessage `json:"endsAt" swaggertype:"string"`
	// LabelIds replaces the full label set (nil/empty clears it); ignored for a
	// transfer. See CreateRecurringTransactionRequest.LabelIds for the
	// validation rule.
	LabelIds []string `json:"labelIds"`
}

// Validate enforces tier-1 NotBlank on id/type/amount/accountId/schedule/nextPaymentAt
// and checks that schedule is valid and nextPaymentAt matches the datetime format.
func (r UpdateRecurringTransactionRequest) Validate() error {
	_, _, endsAtErr := r.EndsAtChange()
	return validateRecurringFields([]blankCheck{{"id", r.Id}}, r.Type, r.Amount.String(), r.AccountId, r.Schedule, r.NextPaymentAt, endsAtErr)
}

// EndsAtChange reports whether the request changes the end date (set=false
// when the field is absent) and, if so, the new value (nil clears it).
func (r UpdateRecurringTransactionRequest) EndsAtChange() (set bool, value *time.Time, err error) {
	if len(r.EndsAt) == 0 {
		return false, nil, nil
	}
	var raw *string
	if err := json.Unmarshal(r.EndsAt, &raw); err != nil {
		return false, nil, err
	}
	if raw == nil {
		return true, nil, nil
	}
	value, err = parseEndsAt(*raw)
	if err != nil {
		return false, nil, err
	}
	return true, value, nil
}

// UpdateRecurringTransactionResult is the update response: {item}.
type UpdateRecurringTransactionResult struct {
	Item RecurringTransactionResult `json:"item"`
}

// DeleteRecurringTransactionRequest is the delete-recurring-transaction body
// (id NotBlank).
type DeleteRecurringTransactionRequest struct {
	Id string `json:"id"`
}

// Validate enforces id NotBlank.
func (r DeleteRecurringTransactionRequest) Validate() error {
	return validateNotBlank([]blankCheck{{"id", r.Id}}, nil)
}

// DeleteRecurringTransactionResult is the delete response (empty).
type DeleteRecurringTransactionResult struct{}

// PostRecurringTransactionRequest is the post-recurring-transaction body
// (posts/materializes a single instance of a recurring transaction).
type PostRecurringTransactionRequest struct {
	RecurringId        string         `json:"recurringId"`
	Type               string         `json:"type"`
	Amount             vo.FlexString  `json:"amount"`
	AmountRecipient    *vo.FlexString `json:"amountRecipient"`
	AccountId          string         `json:"accountId"`
	AccountRecipientId *string        `json:"accountRecipientId"`
	CategoryId         *string        `json:"categoryId"`
	PayeeId            *string        `json:"payeeId"`
	TagId              *string        `json:"tagId"`
	Description        *string        `json:"description"`
	Date               string         `json:"date"`
	// Omit the field to inherit the template's labels; send a list to give the
	// posted transaction exactly those labels; send an empty list to give it
	// none. Absent and empty therefore mean different things. Each entry is
	// validated (parses, exists, owned by the account owner) by the transaction
	// create path, not here — same rule as CreateTransactionRequest.LabelIds.
	LabelIds *[]string `json:"labelIds"`
	// ExpectedNextPaymentAt is the occurrence the caller shows; a stored
	// nextPaymentAt that differs refuses the post. Omitted means no check.
	ExpectedNextPaymentAt *string `json:"expectedNextPaymentAt,omitempty"`
}

// Validate enforces NotBlank on recurringId/type/amount/accountId/date.
func (r PostRecurringTransactionRequest) Validate() error {
	return validateNotBlank([]blankCheck{
		{"recurringId", r.RecurringId}, {"type", r.Type},
		{"amount", r.Amount.String()}, {"accountId", r.AccountId}, {"date", r.Date},
	}, expectedNextPaymentAtErrors(r.ExpectedNextPaymentAt))
}

// PostRecurringTransactionResult is the post response: {item, accounts, nextPaymentAt}.
type PostRecurringTransactionResult struct {
	Item          TransactionResult `json:"item"`
	Accounts      []AccountResult   `json:"accounts"`
	NextPaymentAt string            `json:"nextPaymentAt"`
}

// CompleteRecurringTransactionRequest is the complete-recurring-transaction body.
type CompleteRecurringTransactionRequest struct {
	Id string `json:"id"`
}

// Validate enforces id NotBlank.
func (r CompleteRecurringTransactionRequest) Validate() error {
	return validateNotBlank([]blankCheck{{"id", r.Id}}, nil)
}

// CompleteRecurringTransactionResult is the complete response: {item}.
type CompleteRecurringTransactionResult struct {
	Item RecurringTransactionResult `json:"item"`
}

// UncompleteRecurringTransactionRequest is the uncomplete-recurring-transaction body.
type UncompleteRecurringTransactionRequest struct {
	Id string `json:"id"`
}

// Validate enforces id NotBlank.
func (r UncompleteRecurringTransactionRequest) Validate() error {
	return validateNotBlank([]blankCheck{{"id", r.Id}}, nil)
}

// UncompleteRecurringTransactionResult is the uncomplete response: {item}.
type UncompleteRecurringTransactionResult struct {
	Item RecurringTransactionResult `json:"item"`
}

// SkipRecurringTransactionRequest is the skip-recurring-transaction body.
type SkipRecurringTransactionRequest struct {
	Id string `json:"id"`
	// ExpectedNextPaymentAt is the occurrence the caller shows; a stored nextPaymentAt that differs refuses the skip. Omitted means no check.
	ExpectedNextPaymentAt *string `json:"expectedNextPaymentAt,omitempty"`
}

// Validate enforces id NotBlank.
func (r SkipRecurringTransactionRequest) Validate() error {
	return validateNotBlank([]blankCheck{{"id", r.Id}}, expectedNextPaymentAtErrors(r.ExpectedNextPaymentAt))
}

func expectedNextPaymentAtErrors(v *string) []errs.FieldError {
	if v == nil {
		return nil
	}
	// time.Parse accepts fractional seconds the layout omits; the check compares
	// the stored text, so only the canonical form can ever match it.
	if t, err := time.Parse(datetime.Layout, *v); err != nil || t.Format(datetime.Layout) != *v {
		return []errs.FieldError{{Key: "expectedNextPaymentAt", Message: "This value is not a valid datetime.", Code: errs.CodeInvalidDatetime}}
	}
	return nil
}

// SkipRecurringTransactionResult is the skip response: {item}.
type SkipRecurringTransactionResult struct {
	Item RecurringTransactionResult `json:"item"`
}

// blankCheck holds a field key and its value for blank validation.
type blankCheck struct {
	key string
	val string
}

// validateNotBlank checks that all fields in checks are not blank (after trim),
// and returns a ValidationError if any fail or if extra field errors are provided.
func validateNotBlank(checks []blankCheck, extra []errs.FieldError) error {
	var fields []errs.FieldError
	for _, c := range checks {
		if strings.TrimSpace(c.val) == "" {
			fields = append(fields, errs.FieldError{Key: c.key, Message: "This value should not be blank.", Code: errs.CodeIsBlank})
		}
	}
	fields = append(fields, extra...)
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

func parseEndsAt(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(datetime.Layout, s)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// validateRecurringFields checks that id/type/amount/accountId/schedule/nextPaymentAt
// are not blank, that schedule is a valid RecurringSchedule and nextPaymentAt
// matches the datetime format, and reports endsAtErr (an unparsable endsAt) on
// the endsAt field.
func validateRecurringFields(leading []blankCheck, typ, amount, accountID, schedule, nextPaymentAt string, endsAtErr error) error {
	var extra []errs.FieldError
	if strings.TrimSpace(schedule) != "" {
		if _, ok := ParseRecurringSchedule(schedule); !ok {
			extra = append(extra, errs.FieldError{Key: "schedule", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
		}
	}
	if strings.TrimSpace(nextPaymentAt) != "" {
		if _, err := time.Parse(datetime.Layout, nextPaymentAt); err != nil {
			extra = append(extra, errs.FieldError{Key: "nextPaymentAt", Message: "This value is not a valid datetime.", Code: errs.CodeInvalidDatetime})
		}
	}
	if endsAtErr != nil {
		extra = append(extra, errs.FieldError{Key: "endsAt", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
	}
	return validateNotBlank(append(leading, []blankCheck{
		{"type", typ}, {"amount", amount},
		{"accountId", accountID}, {"schedule", schedule}, {"nextPaymentAt", nextPaymentAt},
	}...), extra)
}
