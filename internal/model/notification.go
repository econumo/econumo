package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

type NotificationKind string

const NotificationKindLowBalance NotificationKind = "low_balance"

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
	NotifyDaysMin   = 1
	NotifyDaysMax   = 14
	NotifyDaysDef   = 3
	NotifyHourMin   = 5
	NotifyHourMax   = 21
	NotifyHourDef   = 9
	ChannelTelegram = "telegram"
)

// Notification is one warning identity. DueAtKey is the recurring template's
// due date (Y-m-d) and "" for a transaction, so the identity is never NULL.
// Amount, Needed and PaymentDate are cleared by retention while the identity
// row stays.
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
}

type Delivery struct {
	NotificationID vo.Id
	Channel        string
	LinkID         vo.Id
	Status         DeliveryStatus
	Attempts       int
	NextAttemptAt  time.Time
	ClaimID        string
	ClaimUntil     *time.Time
	ErrorKind      string
	SentAt         *time.Time
}

type TelegramLink struct {
	ID, UserID  vo.Id
	BotID       int64
	ChatID      int64
	DisplayName string
	ConnectedAt time.Time
}

type TelegramPairing struct {
	ID, UserID    vo.Id
	BotID, ChatID int64
	DisplayName   string
	ChallengeHash string
	Attempts      int
	Generation    int64
	ExpiresAt     time.Time
}
