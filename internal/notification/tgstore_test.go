package notification_test

import (
	"context"
	"strconv"
	"time"

	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
)

// tgLink and tgPairing are a Telegram destination and challenge as the tests
// read them: chat and bot ids as numbers.
type tgLink struct {
	ID, UserID  vo.Id
	BotID       int64
	ChatID      int64
	DisplayName string
	ConnectedAt time.Time
}

type tgPairing struct {
	ID, UserID    vo.Id
	BotID, ChatID int64
	DisplayName   string
	ChallengeHash string
	Attempts      int
	Generation    int64
	ExpiresAt     time.Time
}

// tgStore reads and seeds the Telegram rows of the provider-neutral tables.
type tgStore struct {
	r *notificationrepo.DestinationRepo
}

func newTgStore(r *notificationrepo.DestinationRepo) tgStore { return tgStore{r: r} }

func num(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

func str(n int64) string { return strconv.FormatInt(n, 10) }

func (s tgStore) Link(ctx context.Context, userID vo.Id) (*tgLink, error) {
	ds, err := s.r.Destinations(ctx, userID, model.ProviderTelegram)
	if err != nil || len(ds) == 0 {
		return nil, err
	}
	d := ds[0]
	return &tgLink{ID: d.ID, UserID: d.UserID, BotID: num(d.SenderInstanceID), ChatID: num(d.Address), DisplayName: d.DisplayName, ConnectedAt: d.ConnectedAt}, nil
}

// SaveLink connects like a confirmation: it replaces the user's destination
// and any destination of the chat.
func (s tgStore) SaveLink(ctx context.Context, l tgLink) error {
	var displaced []vo.Id
	if cur, err := s.Link(ctx, l.UserID); err != nil {
		return err
	} else if cur != nil {
		displaced = append(displaced, cur.ID)
	}
	return s.r.ConnectDestination(ctx, model.Destination{
		ID: l.ID, UserID: l.UserID, Provider: model.ProviderTelegram, Address: str(l.ChatID),
		SenderInstanceID: str(l.BotID), DisplayName: l.DisplayName, ConnectedAt: l.ConnectedAt,
	}, displaced)
}

func (s tgStore) DeleteLink(ctx context.Context, id vo.Id) error {
	return s.r.RemoveDestination(ctx, id)
}

func (s tgStore) Pairing(ctx context.Context, userID vo.Id) (*tgPairing, error) {
	v, err := s.r.Verification(ctx, userID, model.ProviderTelegram, model.VerificationChallenge)
	if err != nil || v == nil {
		return nil, err
	}
	return &tgPairing{ID: v.ID, UserID: v.UserID, BotID: num(v.SenderInstanceID), ChatID: num(v.Address),
		DisplayName: v.DisplayName, ChallengeHash: v.SecretHash, Attempts: v.Attempts, Generation: v.Generation, ExpiresAt: v.ExpiresAt}, nil
}

func (s tgStore) Offset(ctx context.Context, botID int64) (int64, time.Time, error) {
	return s.r.Cursor(ctx, model.ProviderTelegram, str(botID))
}

func (s tgStore) SetOffset(ctx context.Context, botID, offset int64, now time.Time) error {
	return s.r.SetCursor(ctx, model.ProviderTelegram, str(botID), offset, now)
}
