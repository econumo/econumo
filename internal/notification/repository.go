package notification

import (
	"context"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const LeaseDuration = 2 * time.Minute

type Repository interface {
	ListForUser(ctx context.Context, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error)
	Get(ctx context.Context, id vo.Id) (*model.Notification, error)
	Insert(ctx context.Context, n *model.Notification) error
	Save(ctx context.Context, n *model.Notification) error
	// DeleteCandidate removes the row only while it is still a candidate.
	DeleteCandidate(ctx context.Context, id vo.Id) error
	// UsersWithOpenRows lists the users holding candidate or active rows.
	UsersWithOpenRows(ctx context.Context) ([]vo.Id, error)
	LockRow(ctx context.Context, id vo.Id) error
	Rekey(ctx context.Context, templateID vo.Id, dueAtKey string, txID vo.Id, now time.Time) error
	Purge(ctx context.Context, now time.Time) error
	InsertDelivery(ctx context.Context, d model.Delivery) error
	Deliveries(ctx context.Context, notificationID vo.Id) ([]model.Delivery, error)
	ClaimDelivery(ctx context.Context, notificationID vo.Id, channel, claimID string, now, until time.Time) (bool, error)
	FinishDelivery(ctx context.Context, d model.Delivery) error
	DueDeliveries(ctx context.Context, now time.Time, limit int) ([]model.Delivery, error)
	ExpireClaims(ctx context.Context, now time.Time) error
	SkipPendingForLink(ctx context.Context, linkID vo.Id) error
}

type TelegramRepository interface {
	Link(ctx context.Context, userID vo.Id) (*model.TelegramLink, error)
	LinkByChat(ctx context.Context, botID, chatID int64) (*model.TelegramLink, error)
	// SaveLink replaces the user's link and any link of the chat (whatever its
	// bot), skipping the pending deliveries of every link it removes.
	SaveLink(ctx context.Context, l model.TelegramLink) error
	DeleteLink(ctx context.Context, id vo.Id) error
	PutCode(ctx context.Context, userID vo.Id, codeHash string, generation int64, expiresAt time.Time) error
	ConsumeCode(ctx context.Context, codeHash string, now time.Time) (userID vo.Id, generation int64, ok bool, err error)
	PutPairing(ctx context.Context, p model.TelegramPairing) error
	Pairing(ctx context.Context, userID vo.Id) (*model.TelegramPairing, error)
	DeletePairing(ctx context.Context, id vo.Id) error
	DeletePairingsForChat(ctx context.Context, botID, chatID int64) error
	BumpPairingAttempts(ctx context.Context, id vo.Id) (int, error)
	Offset(ctx context.Context, botID int64) (offset int64, updatedAt time.Time, err error)
	SetOffset(ctx context.Context, botID int64, offset int64, now time.Time) error
	ClearOffset(ctx context.Context, botID int64) error
	DeleteAllForUser(ctx context.Context, userID vo.Id) error
}

type Lease interface {
	Acquire(ctx context.Context, owner string, now time.Time) (generation int64, ok bool, err error)
	Renew(ctx context.Context, owner string, generation int64, now time.Time) (bool, error)
	// Fence runs inside the caller's write transaction and holds the lease row
	// until COMMIT, so a takeover cannot land between the check and the writes.
	Fence(ctx context.Context, owner string, generation int64, now time.Time) error
}

var ErrLeaseLost = errors.New("notification worker lease lost")

// ErrClaimLost: the delivery was re-claimed after this claim expired, so this
// sender's outcome is not recorded.
var ErrClaimLost = errors.New("notification delivery claim lost")
