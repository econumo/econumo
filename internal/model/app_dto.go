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

// AppURLFieldError is the field error for an app address on a server without
// ECONUMO_APPS_ALLOW_HTTP.
func AppURLFieldError(key, raw string) error {
	if httpOnly, err := appURLCheck(key, raw); err != nil || httpOnly {
		return appValidation(invalidFormatField(key))
	}
	return nil
}

// appURLCheck answers httpOnly for an address that is valid only with
// ECONUMO_APPS_ALLOW_HTTP. Validate cannot read the switch, so it leaves the
// rest of such a request to the service: AppURLFieldError while the switch is
// off (the answer from before the switch existed), the remaining field checks
// (AppAccessFieldError) while it is on.
func appURLCheck(key, raw string) (httpOnly bool, err error) {
	switch {
	case strings.TrimSpace(raw) == "":
		return false, appValidation(blankField(key))
	case len(raw) > appURLMax:
		return false, appValidation(tooLongField(key))
	}
	if _, err := NormalizeAppOrigin(raw); err == nil {
		return false, nil
	}
	if _, err := NormalizeAppOriginAllowingHTTP(raw); err == nil {
		return true, nil
	}
	return false, appValidation(invalidFormatField(key))
}

// AppAccessFieldError is the access check Validate skips for an address that
// needs ECONUMO_APPS_ALLOW_HTTP.
func AppAccessFieldError(raw string) error { return appAccessFieldError(raw) }

func appAccessFieldError(raw string) error {
	if TokenScope(raw) != TokenScopeRead && TokenScope(raw) != TokenScopeWrite {
		return appValidation(invalidChoiceField("access"))
	}
	return nil
}

type PreviewAppRequest struct {
	URL string `json:"url"`
}

func (r PreviewAppRequest) Validate() error {
	_, err := appURLCheck("url", r.URL)
	return err
}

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
	httpOnly, err := appURLCheck("url", r.URL)
	if err != nil || httpOnly {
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
	// As in InstallAppRequest.
	NotificationsAcknowledged bool `json:"notificationsAcknowledged"`
}

func (r ApproveAppRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	httpOnly, err := appURLCheck("origin", r.Origin)
	if err != nil || httpOnly {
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
	// ApprovedByOperator: the approval is the operator's (app:preinstall), not the user's.
	ApprovedByOperator bool `json:"approvedByOperator"`
	// NotificationsGranted: the approval lets the app notify; Notifications is what the manifest asks.
	NotificationsGranted bool `json:"notificationsGranted"`
	// NotForServer: the manifest's issuers leave this server out, so the app cannot be opened or allowed here.
	NotForServer bool `json:"notForServer"`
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
