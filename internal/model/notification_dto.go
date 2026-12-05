// Request/result DTOs for the notification feature. JSON field names are the
// wire contract of /api/v1/notification/*.
package model

import "github.com/econumo/econumo/internal/shared/errs"

type LowBalanceSettings struct {
	Enabled bool `json:"enabled"`
	Days    int  `json:"days"`
	Hour    int  `json:"hour"`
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
	LowBalance LowBalanceSettings `json:"lowBalance"`
	Telegram   TelegramStatus     `json:"telegram"`
}

type UpdateNotificationSettingsRequest struct {
	Enabled bool `json:"enabled"`
	Days    int  `json:"days"`
	Hour    int  `json:"hour"`
}

func (r UpdateNotificationSettingsRequest) Validate() error {
	var fields []errs.FieldError
	if r.Days < NotifyDaysMin || r.Days > NotifyDaysMax {
		fields = append(fields, errs.FieldError{Key: "days", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	if r.Hour < NotifyHourMin || r.Hour > NotifyHourMax {
		fields = append(fields, errs.FieldError{Key: "hour", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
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
