package model

import (
	"strings"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const appURLMax = 2048

func appValidation(f errs.FieldError) error { return errs.NewValidation("Validation failed", f) }

func invalidUUIDField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value is not a valid UUID.", Code: errs.CodeInvalidUUID}
}

func appIDFieldError(key, raw string) error {
	if strings.TrimSpace(raw) == "" {
		return appValidation(blankField(key))
	}
	if _, err := vo.ParseId(raw); err != nil {
		return appValidation(invalidUUIDField(key))
	}
	return nil
}

func appURLFieldError(key, raw string) error {
	switch {
	case strings.TrimSpace(raw) == "":
		return appValidation(blankField(key))
	case len(raw) > appURLMax:
		return appValidation(tooLongField(key))
	}
	if _, err := NormalizeAppOrigin(raw); err != nil {
		return appValidation(invalidFormatField(key))
	}
	return nil
}

func appAccessFieldError(raw string) error {
	if TokenScope(raw) != TokenScopeRead && TokenScope(raw) != TokenScopeWrite {
		return appValidation(invalidChoiceField("access"))
	}
	return nil
}

type PreviewAppRequest struct {
	URL string `json:"url"`
}

func (r PreviewAppRequest) Validate() error { return appURLFieldError("url", r.URL) }

// InstallAppRequest installs a global app by id or a user app by address,
// never both.
type InstallAppRequest struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	Access        string `json:"access"`
	Notifications bool   `json:"notifications"`
	// True when the screen showed the user that the app may send notifications;
	// without it an approval never grants them.
	NotificationsAcknowledged bool `json:"notificationsAcknowledged"`
}

func (r InstallAppRequest) Validate() error {
	hasID, hasURL := strings.TrimSpace(r.ID) != "", strings.TrimSpace(r.URL) != ""
	switch {
	case hasID && hasURL:
		return appValidation(invalidFormatField("id"))
	case hasID:
		return appIDFieldError("id", r.ID)
	}
	if err := appURLFieldError("url", r.URL); err != nil {
		return err
	}
	return appAccessFieldError(r.Access)
}

type AppIDRequest struct {
	ID string `json:"id"`
}

func (r AppIDRequest) Validate() error { return appIDFieldError("id", r.ID) }

type ApproveAppRequest struct {
	ID            string `json:"id"`
	Origin        string `json:"origin"`
	Access        string `json:"access"`
	Notifications bool   `json:"notifications"`
	// True when the screen showed the user that the app may send notifications;
	// without it an approval never grants them.
	NotificationsAcknowledged bool `json:"notificationsAcknowledged"`
}

func (r ApproveAppRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	if err := appURLFieldError("origin", r.Origin); err != nil {
		return err
	}
	return appAccessFieldError(r.Access)
}

type SetAppOrderRequest struct {
	IDs []string `json:"ids"`
}

func (r SetAppOrderRequest) Validate() error {
	if len(r.IDs) > AppOrderRequestMax {
		return appValidation(tooLongField("ids"))
	}
	seen := make(map[vo.Id]bool, len(r.IDs))
	for _, raw := range r.IDs {
		id, err := vo.ParseId(raw)
		if err != nil {
			return appValidation(invalidUUIDField("ids"))
		}
		if seen[id] {
			return appValidation(invalidFormatField("ids"))
		}
		seen[id] = true
	}
	return nil
}

type AppNotificationSettings struct {
	Send bool `json:"send"`
	Dot  bool `json:"dot"`
}

// SetAppNotificationsRequest sets both switches absolutely, so both are required.
type SetAppNotificationsRequest struct {
	ID   string `json:"id"`
	Send *bool  `json:"send"`
	Dot  *bool  `json:"dot"`
}

func (r SetAppNotificationsRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	if r.Send == nil || r.Dot == nil {
		return appValidation(errs.FieldError{Key: "send", Message: "Send and dot are required"})
	}
	return nil
}

type IssueAppCodeRequest struct {
	ID            string `json:"id"`
	CodeChallenge string `json:"codeChallenge"`
	Origin        string `json:"origin"`
}

func (r IssueAppCodeRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	if strings.TrimSpace(r.CodeChallenge) == "" {
		return appValidation(blankField("codeChallenge"))
	}
	if strings.TrimSpace(r.Origin) == "" {
		return appValidation(blankField("origin"))
	}
	return nil
}

type IssueAppCodeResult struct {
	Code string `json:"code"`
}

type SetAppLauncherRequest struct {
	Text string `json:"text"`
}

func (r SetAppLauncherRequest) Validate() error {
	if utf8.RuneCountInString(CleanAppText(r.Text)) > AppLauncherTextMax {
		return appValidation(tooLongField("text"))
	}
	return nil
}

type AppEmptyResult struct{}

type AppView struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Logo          string `json:"logo"`
	Icon          string `json:"icon"`
	Origin        string `json:"origin"`
	Page          string `json:"page"`
	Settings      string `json:"settings"`
	Website       string `json:"website"`
	Access        string `json:"access"`
	Notifications bool   `json:"notifications"`
	LauncherText  string `json:"launcherText"`
	// NotificationSettings are the install's switches, both on when there is no install.
	NotificationSettings AppNotificationSettings `json:"notificationSettings"`
	// HasNotifications is the launcher dot: the current approval has notifications waiting.
	HasNotifications bool `json:"hasNotifications"`
	IsGlobal         bool `json:"isGlobal"`
	IsInstalled      bool `json:"isInstalled"`
	IsApproved       bool `json:"isApproved"`
}

type AppPreviewResult struct {
	Origin        string `json:"origin"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Logo          string `json:"logo"`
	Icon          string `json:"icon"`
	Website       string `json:"website"`
	Access        string `json:"access"`
	Notifications bool   `json:"notifications"`
	ExistingID    string `json:"existingId"` // "" when the caller has no app at this origin
}
