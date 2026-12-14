package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

type NotificationKind string

const (
	NotificationKindLowBalance    NotificationKind = "low_balance"
	NotificationKindDailyReminder NotificationKind = "daily_reminder"
	NotificationKindApp           NotificationKind = "app"
)

type NotificationState string

const (
	NotificationCandidate NotificationState = "candidate"
	NotificationActive    NotificationState = "active"
	NotificationResolved  NotificationState = "resolved"
	NotificationDismissed NotificationState = "dismissed"
)

type PaymentKind string

const (
	PaymentKindTransaction PaymentKind = "transaction"
	PaymentKindRecurring   PaymentKind = "recurring"
)

type DeliveryStatus string

const (
	DeliveryPending DeliveryStatus = "pending"
	DeliverySending DeliveryStatus = "sending"
	DeliverySent    DeliveryStatus = "sent"
	DeliveryUnknown DeliveryStatus = "unknown"
	DeliveryFailed  DeliveryStatus = "failed"
	DeliverySkipped DeliveryStatus = "skipped"
)

const (
	// NotifyLookAheadDays is fixed: the projection window is [today, today+4).
	NotifyLookAheadDays = 3
	NotifyFromMin       = 5
	NotifyFromMax       = 22
	NotifyFromDef       = 9
	NotifyToMin         = 6
	NotifyToMax         = 23
	NotifyToDef         = 22
	ReminderHourMin     = 5
	ReminderHourMax     = 22
	// NotifyReminderHourDef is the hour a daily reminder fires when none is stored.
	NotifyReminderHourDef = 20

	ProviderTelegram = "telegram"
	ProviderWebPush  = "webpush"
)

// NotifySettings are a user's notification settings. From and To are whole
// hours bounding the send window [From:00, To:00) in the user's timezone.
type NotifySettings struct {
	LowBalance bool
	Inbox      bool
	From, To   int
	// Reminder is the opt-in daily reminder (off when absent); ReminderHour
	// always lies inside [From, To-1].
	Reminder     bool
	ReminderHour int
}

// ClampReminderHour keeps a reminder hour inside the send window.
func ClampReminderHour(hour, from, to int) int {
	return min(max(hour, from), to-1)
}

// ReminderCandidate is a user who opted in to the daily reminder.
// LatestReminderDate is the newest local day (Y-m-d) a reminder row exists
// for, "" when none.
type ReminderCandidate struct {
	UserID             vo.Id
	Timezone           string
	Settings           NotifySettings
	LatestReminderDate string
}

func DefaultNotifySettings() NotifySettings {
	return NotifySettings{LowBalance: true, Inbox: true, From: NotifyFromDef, To: NotifyToDef, ReminderHour: NotifyReminderHourDef}
}

// Notification is one notification of any kind. AccountID, PaymentKind,
// PaymentID, PaymentDate, Amount and Needed are the low balance facts and stay
// zero for a row of another kind. DueAtKey is the recurring template's due date
// (Y-m-d) and "" for a transaction, so the identity is never NULL; a daily
// reminder keys its day there. Amount, Needed and PaymentDate are cleared by
// retention while the identity row stays. ExpiresAt is a daily reminder's or an
// app notification's deadline. App is non-nil exactly when Kind is
// NotificationKindApp; its ExpiresAt equals the row's.
type Notification struct {
	ID, UserID, AccountID vo.Id
	Kind                  NotificationKind
	State                 NotificationState
	PaymentKind           PaymentKind
	PaymentID             vo.Id
	DueAtKey              string
	PaymentDate           *time.Time
	Amount, Needed        *vo.DecimalNumber
	FirstSeenAt           time.Time
	ActivatedAt           *time.Time
	ResolvedAt            *time.Time
	UpdatedAt             time.Time
	ExpiresAt             *time.Time
	App                   *AppNotificationFacts
}

// AppNotificationFacts are an app notification's own fields. Key is the id the
// app gave it; Path is "" when the app gave none (stored NULL).
type AppNotificationFacts struct {
	ClientID   vo.Id
	ApprovalID vo.Id
	Key        string
	Text       string
	Path       string
	ExpiresAt  time.Time
}

// Delivery is one warning's message to one destination. Its history outlives
// the destination: removing a destination skips its pending deliveries.
type Delivery struct {
	NotificationID vo.Id
	DestinationID  vo.Id
	Provider       string
	Status         DeliveryStatus
	Attempts       int
	NextAttemptAt  time.Time
	ClaimID        string
	ClaimUntil     *time.Time
	ErrorKind      string
	SentAt         *time.Time
}

// Destination is one verified address a provider delivers to: a Telegram
// chat id, later an email address, a phone or a push endpoint. A reconnect
// makes a new ID. SenderInstanceID is the sending identity it was verified
// with (Telegram: the bot id), "" for a provider without one.
type Destination struct {
	ID, UserID       vo.Id
	Provider         string
	Address          string
	SenderInstanceID string
	DisplayName      string
	Data             DestinationData
	ConnectedAt      time.Time
	// Corrupt: the stored data did not decode and Data is zero. Only a web
	// push row is read this way, so one bad device never fails a list.
	Corrupt bool
}

// DestinationData holds a provider's extras for one destination, stored as a
// JSON object and decoded strictly. Telegram has none. A web push device keeps
// its subscription keys (base64url), the access token row id of the session
// it is bound to, its consecutive 403 outcomes, whether the push service
// answered 404/410, and when it was first seen inactive.
type DestinationData struct {
	P256dh        string     `json:"p256dh,omitempty"`
	Auth          string     `json:"auth,omitempty"`
	SessionID     string     `json:"sessionId,omitempty"`
	Failures      int        `json:"failures,omitempty"`
	Expired       bool       `json:"expired,omitempty"`
	InactiveSince *time.Time `json:"inactiveSince,omitempty"`
}

type VerificationStage string

const (
	// VerificationToken waits for the deep link to be opened.
	VerificationToken VerificationStage = "token"
	// VerificationChallenge waits for the user to type the code into Econumo.
	VerificationChallenge VerificationStage = "challenge"
)

// Verification is a link attempt in progress. A user holds at most one per
// provider and stage. SecretHash is the token's hash at stage token and the
// challenge salted with ID at stage challenge.
type Verification struct {
	ID, UserID       vo.Id
	Provider         string
	Stage            VerificationStage
	SecretHash       string
	Address          string
	SenderInstanceID string
	DisplayName      string
	Attempts         int
	Generation       int64
	ExpiresAt        time.Time
}
