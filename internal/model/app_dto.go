package model

import (
	"slices"
	"strings"
	"time"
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
// (AppGrantFieldError) while it is on.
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

// AppGrantFieldError is the grant check Validate skips for an address that
// needs ECONUMO_APPS_ALLOW_HTTP: grant may hold only optional names the
// request's permissions list.
func AppGrantFieldError(permissions, grant []string) error {
	for _, name := range grant {
		if _, err := ParseOptionalPermission("grant", name); err != nil || !slices.Contains(permissions, name) {
			return appValidation(invalidChoiceField("grant"))
		}
	}
	return nil
}

// ParseOptionalPermission reads a name the user may switch: a known optional
// permission, or the invalid-choice field error on key.
func ParseOptionalPermission(key, name string) (Permission, error) {
	p := Permission(name)
	if !p.known() || !p.Optional() {
		return "", appValidation(invalidChoiceField(key))
	}
	return p, nil
}

// SwitchableIn is ParseOptionalPermission limited to the names s holds.
func (s PermissionSet) SwitchableIn(key, name string) (Permission, error) {
	p, err := ParseOptionalPermission(key, name)
	if err != nil || !s.Has(p) {
		return "", appValidation(invalidChoiceField(key))
	}
	return p, nil
}

// AppGrant is what an approval of requested stores when the user switched on
// the optional names in grant: every required name, and those.
func AppGrant(requested PermissionSet, grant []string) (PermissionSet, error) {
	if err := AppGrantFieldError(requested.Names(), grant); err != nil {
		return "", err
	}
	granted := requested.Required()
	for _, name := range grant {
		granted = granted.With(Permission(name))
	}
	return granted, nil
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
	ID  string `json:"id"`
	URL string `json:"url"`
	// Permissions is the list the screen showed; it must still be the manifest's.
	Permissions []string `json:"permissions"`
	// Grant is the optional permissions the user switched on.
	Grant []string `json:"grant"`
	// Notify: the notification switches, when grant holds notifications.
	Notify *AppNotifyChoice `json:"notify"`
}

// AppNotifyChoice is the user's notification switches, stored with the grant
// of notifications in the same write: Send left off never delivers. Status
// absent keeps the stored one (on for a new grant), so a client that knows
// only Send and Dot never turns it off. Every switch off is no grant at all,
// so it is refused.
type AppNotifyChoice struct {
	Send   bool  `json:"send"`
	Dot    bool  `json:"dot"`
	Status *bool `json:"status"`
}

// Over is the choice applied to the switches stored now.
func (n AppNotifyChoice) Over(cur AppNotificationSettings) AppNotificationSettings {
	sw := AppNotificationSettings{Send: n.Send, Dot: n.Dot, Status: cur.Status}
	if n.Status != nil {
		sw.Status = *n.Status
	}
	return sw
}

// AppNotifyFieldError is checked by the services too, which a direct call
// reaches without Validate.
func AppNotifyFieldError(n *AppNotifyChoice) error {
	if n != nil && !n.Send && !n.Dot && (n.Status == nil || !*n.Status) {
		return appValidation(invalidChoiceField("notify"))
	}
	return nil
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
	if err := AppNotifyFieldError(r.Notify); err != nil {
		return err
	}
	return AppGrantFieldError(r.Permissions, r.Grant)
}

type AppIDRequest struct {
	ID string `json:"id"`
}

func (r AppIDRequest) Validate() error { return appIDFieldError("id", r.ID) }

type ApproveAppRequest struct {
	ID     string `json:"id"`
	Origin string `json:"origin"`
	// Permissions and Grant: as in InstallAppRequest.
	Permissions []string         `json:"permissions"`
	Grant       []string         `json:"grant"`
	Notify      *AppNotifyChoice `json:"notify"`
}

func (r ApproveAppRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	httpOnly, err := appURLCheck("origin", r.Origin)
	if err != nil || httpOnly {
		return err
	}
	if err := AppNotifyFieldError(r.Notify); err != nil {
		return err
	}
	return AppGrantFieldError(r.Permissions, r.Grant)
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

// MoveAppRequest: AfterID is an account or an app, null for the front. A null
// FolderID takes the app out of its folder, and AfterID is ignored.
type MoveAppRequest struct {
	ID       string  `json:"id"`
	AfterID  *string `json:"afterId"`
	FolderID *string `json:"folderId"`
}

func (r MoveAppRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	if r.AfterID != nil {
		if _, err := vo.ParseId(*r.AfterID); err != nil {
			return appValidation(invalidUUIDField("afterId"))
		}
	}
	if r.FolderID == nil {
		return nil
	}
	return appIDFieldError("folderId", *r.FolderID)
}

// AppNotificationSettings: Status shows the app's launcher text.
type AppNotificationSettings struct {
	Send   bool `json:"send"`
	Dot    bool `json:"dot"`
	Status bool `json:"status"`
}

func (a AppNotificationSettings) AllOff() bool { return !a.Send && !a.Dot && !a.Status }

// SetAppNotificationsRequest sets Send and Dot absolutely, so both are
// required; Status absent keeps the stored one, or is off when both are.
type SetAppNotificationsRequest struct {
	ID     string `json:"id"`
	Send   *bool  `json:"send"`
	Dot    *bool  `json:"dot"`
	Status *bool  `json:"status"`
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

// SetAppPermissionsRequest switches one optional permission of an approved
// app: Permissions is the list the screen showed, Permission the name, On its
// new state.
type SetAppPermissionsRequest struct {
	ID          string   `json:"id"`
	Permissions []string `json:"permissions"`
	Permission  string   `json:"permission"`
	On          *bool    `json:"on"`
	// Notify: the switches, when the call switches notifications on.
	Notify *AppNotifyChoice `json:"notify"`
}

func (r SetAppPermissionsRequest) Validate() error {
	if err := appIDFieldError("id", r.ID); err != nil {
		return err
	}
	return r.SwitchFieldError()
}

// SwitchFieldError is Validate without the id, for the service, which a
// direct call reaches without Validate.
func (r SetAppPermissionsRequest) SwitchFieldError() error {
	if _, err := ParseOptionalPermission("permission", r.Permission); err != nil {
		return err
	}
	if r.On == nil {
		return appValidation(blankField("on"))
	}
	return AppNotifyFieldError(r.Notify)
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
	// Approval is the approval the code was issued under.
	Approval string `json:"approval"`
}

// AppRemovalResult names what an uninstall or a revoke ended: the app and the
// approval its access was issued under, both "" when there was none.
type AppRemovalResult struct {
	AppID    string `json:"appId"`
	Approval string `json:"approval"`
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
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Logo        string `json:"logo"`
	Icon        string `json:"icon"`
	Origin      string `json:"origin"`
	Page        string `json:"page"`
	Website     string `json:"website"`
	// Permissions is what the manifest asks; Granted what the approval grants
	// of it (empty while the app is not approved).
	Permissions  []string `json:"permissions"`
	Granted      []string `json:"granted"`
	LauncherText string   `json:"launcherText"`
	// NotificationSettings are the install's switches, all on when there is no install.
	NotificationSettings AppNotificationSettings `json:"notificationSettings"`
	// HasNotifications is the launcher dot: the current approval has notifications waiting.
	HasNotifications bool `json:"hasNotifications"`
	IsGlobal         bool `json:"isGlobal"`
	IsInstalled      bool `json:"isInstalled"`
	IsApproved       bool `json:"isApproved"`
	// ApprovedByOperator: the approval is the operator's (app:install), not the user's.
	ApprovedByOperator bool `json:"approvedByOperator"`
	// NotForServer: the manifest's issuers leave this server out, so the app cannot be opened or allowed here.
	NotForServer bool `json:"notForServer"`
	// Offline: the app keeps its code in the browser and Econumo can reset it.
	Offline bool `json:"offline"`
	// DeletesData: uninstalling asks the app to delete the user's data.
	DeletesData bool `json:"deletesData"`
	// MCPURL is the address of the app's own MCP server; "" when it has none users can connect to.
	MCPURL string `json:"mcpUrl"`
	// Approval is the stored approval's id while IsApproved; "" otherwise.
	Approval string `json:"approval"`
	// FolderID and SortKey are the app's place among the user's accounts and
	// apps, null and "" for an app that stands in no folder. The key is opaque: clients
	// compare it bytewise with the accounts' keys.
	FolderID *string `json:"folderId"`
	SortKey  string  `json:"sortKey"`
}

type AppPreviewResult struct {
	Origin      string   `json:"origin"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Logo        string   `json:"logo"`
	Icon        string   `json:"icon"`
	Website     string   `json:"website"`
	Permissions []string `json:"permissions"`
	ExistingID  string   `json:"existingId"` // "" when the caller has no app at this origin
	IsGlobal    bool     `json:"isGlobal"`   // the address is an official app's
}

// AppDataDeletionConfirmation is what a confirmed deletion token tells the
// app; every value comes from the stored request, never from the caller.
type AppDataDeletionConfirmation struct {
	ID, UserID, Origin, Reason string
	RequestedAt                time.Time
}
