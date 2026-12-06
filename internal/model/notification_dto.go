// Request/result DTOs for the notification feature. JSON field names are the
// wire contract of /api/v1/notification/*.
package model

import "github.com/econumo/econumo/internal/shared/errs"

type NotificationRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type NotificationToggle struct {
	Enabled bool `json:"enabled"`
}

type TelegramPendingLink struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	ExpiresAt   string `json:"expiresAt"`
}

type TelegramStatus struct {
	Available       bool   `json:"available"`
	Connected       bool   `json:"connected"`
	DisplayName     string `json:"displayName"`
	ConnectedAt     string `json:"connectedAt"`
	ReconnectNeeded bool   `json:"reconnectNeeded"`
	// Checking: a bot token is configured but the server has not reached the
	// bot yet (or getUpdates answers 409), so Available and ReconnectNeeded
	// are not settled; the client asks again shortly.
	Checking bool                 `json:"checking"`
	Pending  *TelegramPendingLink `json:"pending"`
}

type NotificationSettings struct {
	Range      NotificationRange  `json:"range"`
	LowBalance NotificationToggle `json:"lowBalance"`
	Inbox      NotificationToggle `json:"inbox"`
	Telegram   TelegramStatus     `json:"telegram"`
}

type UpdateNotificationSettingsRequest struct {
	From       int  `json:"from"`
	To         int  `json:"to"`
	LowBalance bool `json:"lowBalance"`
	Inbox      bool `json:"inbox"`
}

func (r UpdateNotificationSettingsRequest) Settings() NotifySettings {
	return NotifySettings{LowBalance: r.LowBalance, Inbox: r.Inbox, From: r.From, To: r.To}
}

func (r UpdateNotificationSettingsRequest) Validate() error {
	var fields []errs.FieldError
	fromOK := r.From >= NotifyFromMin && r.From <= NotifyFromMax
	toOK := r.To >= NotifyToMin && r.To <= NotifyToMax
	if !fromOK {
		fields = append(fields, errs.FieldError{Key: "from", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	if !toOK {
		fields = append(fields, errs.FieldError{Key: "to", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	if fromOK && toOK && r.From >= r.To {
		fields = append(fields, errs.FieldError{Key: "to", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type CreateTelegramLinkResult struct {
	Url       string `json:"url"`
	ExpiresAt string `json:"expiresAt"`
}

type ConfirmTelegramLinkRequest struct {
	PairingId string `json:"pairingId"`
	Code      string `json:"code"`
}

func (r ConfirmTelegramLinkRequest) Validate() error {
	var fields []errs.FieldError
	if r.PairingId == "" {
		fields = append(fields, errs.FieldError{Key: "pairingId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.Code == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type CancelTelegramLinkRequest struct {
	PairingId string `json:"pairingId"`
}

func (r CancelTelegramLinkRequest) Validate() error {
	if r.PairingId == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "pairingId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

type NotificationListItem struct {
	Id          string  `json:"id"`
	Kind        string  `json:"kind"`
	AccountId   string  `json:"accountId"`
	AccountName string  `json:"accountName"`
	CurrencyId  string  `json:"currencyId"`
	PaymentKind string  `json:"paymentKind"`
	PaymentId   string  `json:"paymentId"`
	PaymentDate string  `json:"paymentDate"`
	NameKind    string  `json:"nameKind"`
	Name        *string `json:"name"`
	Amount      string  `json:"amount"`
	Needed      string  `json:"needed"`
}

type GetNotificationListResult struct {
	Items []NotificationListItem `json:"items"`
}

type DismissNotificationRequest struct {
	Id string `json:"id"`
}

func (r DismissNotificationRequest) Validate() error {
	if r.Id == "" {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "id", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}
