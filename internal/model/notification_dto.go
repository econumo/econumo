// Request/result DTOs for the notification feature. JSON field names are the
// wire contract of /api/v1/notification/*.
package model

import (
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type NotificationRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type NotificationToggle struct {
	Enabled bool `json:"enabled"`
}

// Channel kinds: how the Settings page works a channel. A toggle channel is
// switched on and off with update-settings; a link channel is connected and
// disconnected through the *-channel-link routes; a device channel lists
// the user's devices, each added and removed through the *-channel-device
// routes.
const (
	ChannelKindToggle = "toggle"
	ChannelKindLink   = "link"
	ChannelKindDevice = "device"
)

// ChannelInbox is the built-in channel; it is never a destination provider.
const ChannelInbox = "inbox"

// NotificationChannel is the part every entry of get-settings' channels
// carries; the provider decides the rest of the entry's fields.
type NotificationChannel struct {
	Provider string `json:"provider"`
	Kind     string `json:"kind"`
}

type InboxChannel struct {
	NotificationChannel
	Toggleable bool `json:"toggleable"`
	Enabled    bool `json:"enabled"`
}

type ChannelPendingLink struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	ExpiresAt   string `json:"expiresAt"`
}

type TelegramChannel struct {
	NotificationChannel
	Available bool `json:"available"`
	// Checking: a bot token is configured but the server has not reached the
	// bot yet (or getUpdates answers 409), so Available and ReconnectNeeded
	// are not settled; the client asks again shortly.
	Checking        bool                `json:"checking"`
	Connected       bool                `json:"connected"`
	ReconnectNeeded bool                `json:"reconnectNeeded"`
	DisplayName     string              `json:"displayName"`
	ConnectedAt     string              `json:"connectedAt"`
	Pending         *ChannelPendingLink `json:"pending"`
}

// Push device states as get-settings lists them.
const (
	PushDeviceActive    = "active"
	PushDeviceSignedOut = "signedOut"
	PushDeviceExpired   = "expired"
	PushDeviceRepair    = "repair"
)

// PushDevice: ThisSession is whether the device is bound to the session
// making the request.
type PushDevice struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	ConnectedAt string `json:"connectedAt"`
	State       string `json:"state"`
	ThisSession bool   `json:"thisSession"`
}

// WebPushChannel: PublicKey is the VAPID public key (base64url), empty
// unless the server offers push; stored devices are listed either way.
type WebPushChannel struct {
	NotificationChannel
	Available bool         `json:"available"`
	PublicKey string       `json:"publicKey"`
	Devices   []PushDevice `json:"devices"`
}

const (
	ReminderPausedReadonly  = "readonly"
	ReminderPausedNoAccount = "noAccount"
)

// NotificationReminder is the daily reminder's setting. Paused says why it
// cannot fire now: "", "readonly" or "noAccount".
type NotificationReminder struct {
	Enabled bool   `json:"enabled"`
	Hour    int    `json:"hour"`
	Paused  string `json:"paused"`
}

type NotificationSettings struct {
	Range      NotificationRange    `json:"range"`
	LowBalance NotificationToggle   `json:"lowBalance"`
	Reminder   NotificationReminder `json:"reminder"`
	// Channels holds an InboxChannel first, then the external channels the
	// installation offers or the user has a stored destination of.
	Channels []any `json:"channels" swaggertype:"array,object"`
}

type UpdateNotificationSettingsRequest struct {
	From       int  `json:"from"`
	To         int  `json:"to"`
	LowBalance bool `json:"lowBalance"`
	Inbox      bool `json:"inbox"`
}

// Apply replaces the existing fields and keeps the stored reminder: reminder
// settings are written only through UpdateReminderRequest.
func (r UpdateNotificationSettingsRequest) Apply(cur NotifySettings) NotifySettings {
	s := NotifySettings{LowBalance: r.LowBalance, Inbox: r.Inbox, From: r.From, To: r.To, Reminder: cur.Reminder}
	s.ReminderHour = ClampReminderHour(cur.ReminderHour, s.From, s.To)
	return s
}

type UpdateReminderRequest struct {
	Reminder     *bool `json:"reminder"`
	ReminderHour *int  `json:"reminderHour"`
}

// Apply keeps every omitted field at its current value.
func (r UpdateReminderRequest) Apply(cur NotifySettings) NotifySettings {
	if r.Reminder != nil {
		cur.Reminder = *r.Reminder
	}
	if r.ReminderHour != nil {
		cur.ReminderHour = *r.ReminderHour
	}
	cur.ReminderHour = ClampReminderHour(cur.ReminderHour, cur.From, cur.To)
	return cur
}

func (r UpdateReminderRequest) Validate() error {
	if r.ReminderHour != nil && (*r.ReminderHour < ReminderHourMin || *r.ReminderHour > ReminderHourMax) {
		return errs.NewValidation("Validation failed", errs.FieldError{Key: "reminderHour", Message: "This value is out of range.", Code: errs.CodeOutOfRange})
	}
	return nil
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

func providerBlank(fields []errs.FieldError, provider string) []errs.FieldError {
	if provider == "" {
		fields = append(fields, errs.FieldError{Key: "provider", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return fields
}

func validationOrNil(fields []errs.FieldError) error {
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type StartChannelLinkRequest struct {
	Provider string `json:"provider"`
}

func (r StartChannelLinkRequest) Validate() error {
	return validationOrNil(providerBlank(nil, r.Provider))
}

// StartChannelLinkResult: Url is what the user opens to continue, when the
// provider has one.
type StartChannelLinkResult struct {
	Provider  string `json:"provider"`
	Url       string `json:"url,omitempty"`
	ExpiresAt string `json:"expiresAt"`
}

type ConfirmChannelLinkRequest struct {
	Provider       string `json:"provider"`
	VerificationId string `json:"verificationId"`
	Code           string `json:"code"`
}

func (r ConfirmChannelLinkRequest) Validate() error {
	fields := providerBlank(nil, r.Provider)
	if r.VerificationId == "" {
		fields = append(fields, errs.FieldError{Key: "verificationId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	if r.Code == "" {
		fields = append(fields, errs.FieldError{Key: "code", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return validationOrNil(fields)
}

type CancelChannelLinkRequest struct {
	Provider       string `json:"provider"`
	VerificationId string `json:"verificationId"`
}

func (r CancelChannelLinkRequest) Validate() error {
	fields := providerBlank(nil, r.Provider)
	if r.VerificationId == "" {
		fields = append(fields, errs.FieldError{Key: "verificationId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return validationOrNil(fields)
}

type DisconnectChannelRequest struct {
	Provider string `json:"provider"`
}

func (r DisconnectChannelRequest) Validate() error {
	return validationOrNil(providerBlank(nil, r.Provider))
}

type NotificationListItem struct {
	Id             string  `json:"id"`
	Kind           string  `json:"kind"`
	AccountId      string  `json:"accountId"`
	AccountName    string  `json:"accountName"`
	CurrencyId     string  `json:"currencyId"`
	CurrencyCode   string  `json:"currencyCode"`
	CurrencySymbol string  `json:"currencySymbol"`
	PaymentKind    string  `json:"paymentKind"`
	PaymentId      string  `json:"paymentId"`
	PaymentDate    string  `json:"paymentDate"`
	NameKind       string  `json:"nameKind"`
	Name           *string `json:"name"`
	Amount         string  `json:"amount"`
	Needed         string  `json:"needed"`
}

type NotificationReminderItem struct {
	Id        string `json:"id"`
	Date      string `json:"date"`
	ExpiresAt string `json:"expiresAt"`
}

type GetNotificationListResult struct {
	Items []NotificationListItem `json:"items"`
	// Reminder is today's open daily reminder, never part of Items.
	Reminder *NotificationReminderItem `json:"reminder"`
	// NumberFormat is the caller's stored recipe as canonical JSON, null when
	// none is stored.
	NumberFormat *string `json:"numberFormat"`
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

// Results of add-channel-device.
const (
	AddDeviceOK           = "ok"
	AddDeviceKeyChanged   = "keyChanged"
	AddDeviceTaken        = "taken"
	AddDeviceReplacedGone = "replacedGone"
)

// MaxPushEndpointBytes bounds a subscription endpoint.
const MaxPushEndpointBytes = 2048

// MaxPushDeviceLabelRunes bounds a device label.
const MaxPushDeviceLabelRunes = 64

type PushSubscriptionKeys struct {
	P256dh string `json:"p256dh"`
	Auth   string `json:"auth"`
}

type PushSubscription struct {
	Endpoint string               `json:"endpoint"`
	Keys     PushSubscriptionKeys `json:"keys"`
}

// AddChannelDeviceRequest: PublicKey is the server key the browser
// subscribed with; Replaces names the device this subscription takes over.
type AddChannelDeviceRequest struct {
	Provider     string           `json:"provider"`
	PublicKey    string           `json:"publicKey"`
	Subscription PushSubscription `json:"subscription"`
	Label        string           `json:"label"`
	Replaces     string           `json:"replaces,omitempty"`
}

// TrimmedLabel is the label with surrounding space and control characters
// dropped.
func (r AddChannelDeviceRequest) TrimmedLabel() string {
	var b strings.Builder
	for _, c := range r.Label {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError {
			continue
		}
		b.WriteRune(c)
	}
	return strings.TrimSpace(b.String())
}

// ValidateShape checks what needs no push-service knowledge; the endpoint
// allowlist and the subscription keys are checked by the service. No message
// repeats a value.
func (r AddChannelDeviceRequest) ValidateShape() []errs.FieldError {
	var fields []errs.FieldError
	switch r.Provider {
	case "":
		fields = providerBlank(fields, r.Provider)
	case ProviderWebPush:
	default:
		fields = append(fields, errs.FieldError{Key: "provider", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	switch {
	case r.Subscription.Endpoint == "":
		fields = append(fields, errs.FieldError{Key: "subscription", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	case len(r.Subscription.Endpoint) > MaxPushEndpointBytes:
		fields = append(fields, errs.FieldError{Key: "subscription", Message: "This value is too long.", Code: errs.CodeTooLong})
	}
	if r.Subscription.Keys.P256dh == "" || r.Subscription.Keys.Auth == "" {
		fields = append(fields, errs.FieldError{Key: "subscription.keys", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	label := r.TrimmedLabel()
	switch n := utf8.RuneCountInString(label); {
	case n == 0:
		fields = append(fields, errs.FieldError{Key: "label", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	case n > MaxPushDeviceLabelRunes:
		fields = append(fields, errs.FieldError{Key: "label", Message: "This value is too long.", Code: errs.CodeTooLong})
	}
	return fields
}

type AddChannelDeviceResult struct {
	Result string      `json:"result"`
	Device *PushDevice `json:"device,omitempty"`
}

type RemoveChannelDeviceRequest struct {
	Provider string `json:"provider"`
	DeviceId string `json:"deviceId"`
}

func (r RemoveChannelDeviceRequest) Validate() error {
	fields := providerBlank(nil, r.Provider)
	if r.DeviceId == "" {
		fields = append(fields, errs.FieldError{Key: "deviceId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return validationOrNil(fields)
}

const (
	TestSent        = "sent"
	TestUnreachable = "unreachable"
	TestFailed      = "failed"
)

// SendTestNotificationRequest: DeviceId names the push device to test and is
// read only for provider "webpush".
type SendTestNotificationRequest struct {
	Provider string `json:"provider"`
	DeviceId string `json:"deviceId,omitempty"`
}

func (r SendTestNotificationRequest) Validate() error {
	fields := providerBlank(nil, r.Provider)
	if r.Provider == ProviderWebPush {
		if r.DeviceId == "" {
			fields = append(fields, errs.FieldError{Key: "deviceId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
		} else if _, err := vo.ParseId(r.DeviceId); err != nil {
			fields = append(fields, errs.FieldError{Key: "deviceId", Message: "This value is not a valid UUID.", Code: errs.CodeInvalidUUID})
		}
	}
	return validationOrNil(fields)
}

type SendTestNotificationResult struct {
	Result string `json:"result"`
}

const (
	AppNotificationIDMax   = 200
	AppNotificationTextMax = 200
)

type SendAppNotificationRequest struct {
	ID        string  `json:"id"`
	Text      string  `json:"text"`
	Path      *string `json:"path"`
	ExpiresAt *string `json:"expiresAt"`
}

// Validate checks the shape only; the expiry's range depends on the clock and
// is checked by the use case.
func (r SendAppNotificationRequest) Validate() error {
	if err := appNotificationIDError(r.ID); err != nil {
		return err
	}
	switch {
	case appTextBlank(r.Text):
		return appValidation(errs.FieldError{Key: "text", Message: "Text must not be empty"})
	case utf8.RuneCountInString(r.Text) > AppNotificationTextMax:
		return appValidation(errs.FieldError{Key: "text", Message: "Text must be at most 200 characters"})
	case hasAppTextInvisible(r.Text):
		return appValidation(errs.FieldError{Key: "text", Message: "Text must not contain control characters"})
	}
	if r.Path != nil && !validAppNotificationPath(*r.Path) {
		return appValidation(errs.FieldError{Key: "path", Message: "Path is not valid"})
	}
	if r.ExpiresAt != nil {
		// Parse also takes a fraction of a second, which the stored second
		// would drop, turning a deadline just ahead into one already passed.
		at, err := time.ParseInLocation(datetime.Layout, *r.ExpiresAt, time.UTC)
		if err != nil || at.Format(datetime.Layout) != *r.ExpiresAt {
			return appValidation(errs.FieldError{Key: "expiresAt", Message: "Expiry is not valid"})
		}
	}
	return nil
}

const appZeroWidthJoiner = '\u200d'

// IsBlankFiller reports the Hangul fillers (the halfwidth one included) and
// the braille blank: letters and symbols, not control or format characters,
// that still render as nothing. Only an app notification refuses them; widening isAppInvisible
// would also refuse manifests already stored.
func IsBlankFiller(r rune) bool {
	switch r {
	case '\u115f', '\u1160', '\u3164', '\uffa0', '\u2800':
		return true
	}
	return false
}

// hasAppTextInvisible is HasAppInvisible except for the zero-width joiner,
// which emoji sequences (a family, a profession, a flag) are built with.
func hasAppTextInvisible(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return (isAppInvisible(r) && r != appZeroWidthJoiner) || r == utf8.RuneError || IsBlankFiller(r)
	})
}

// appTextBlank reports a text that would render as nothing: only spaces,
// joiners, variation selectors and fillers.
func appTextBlank(s string) bool {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == appZeroWidthJoiner || (r >= '\ufe00' && r <= '\ufe0f') || IsBlankFiller(r) {
			return -1
		}
		return r
	}, s)) == ""
}

// validAppNotificationPath is ValidAppFramePath plus a check of the whole path,
// query and fragment included, after percent-decoding: it must decode, and
// what it decodes to holds no invisible character or blank filler.
func validAppNotificationPath(p string) bool {
	if !ValidAppFramePath(p) || strings.ContainsFunc(p, IsBlankFiller) {
		return false
	}
	unescaped, err := url.PathUnescape(p)
	return err == nil && !HasAppInvisible(unescaped) && !strings.ContainsFunc(unescaped, IsBlankFiller)
}

// AppPath is the path to store, "" when the app gave none.
func (r SendAppNotificationRequest) AppPath() string {
	if r.Path == nil {
		return ""
	}
	return *r.Path
}

type ClearAppNotificationRequest struct {
	ID string `json:"id"`
}

func (r ClearAppNotificationRequest) Validate() error {
	return appNotificationIDError(r.ID)
}

type AppNotificationItem struct {
	ID        string `json:"id"`
	AppID     string `json:"appId"`
	Text      string `json:"text"`
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt"`
}

type AppNotificationApp struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
	Icon string `json:"icon"`
}

type GetAppNotificationListResult struct {
	Items []AppNotificationItem         `json:"items"`
	Apps  map[string]AppNotificationApp `json:"apps"`
}

// appNotificationIDError keeps the id exactly as sent, so it refuses what
// could make two ids look alike: every control and format character (U+0000
// also cannot be stored on PostgreSQL), the line and paragraph separators,
// the blank fillers and U+FFFD (what the JSON decoder leaves of invalid UTF-8).
func appNotificationIDError(id string) error {
	n := utf8.RuneCountInString(id)
	if n == 0 || n > AppNotificationIDMax || HasAppInvisible(id) || strings.ContainsFunc(id, IsBlankFiller) {
		return appValidation(errs.FieldError{Key: "id", Message: "Id must be 1 to 200 characters"})
	}
	return nil
}
