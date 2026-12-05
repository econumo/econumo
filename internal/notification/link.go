package notification

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	linkCodeTTL      = 10 * time.Minute
	pairingTTL       = 10 * time.Minute
	maxPairingTries  = 5
	sendTimeout      = 15 * time.Second
	displayNameRunes = 64
)

func telegramUnavailable() error {
	return &errs.ValidationError{Msg: "Telegram is not available right now. Try again later.", MsgCode: errs.CodeNotificationTelegramUnavailable}
}

func sessionRequired() error {
	return &errs.ValidationError{Msg: "Connect Telegram from the Econumo app you are signed in to.", MsgCode: errs.CodeNotificationSessionRequired}
}

func pairingNotFound() error {
	return &errs.ValidationError{Msg: "This connection request has expired. Connect Telegram again.", MsgCode: errs.CodeNotificationPairingNotFound}
}

func pairingCodeInvalid() error {
	return errs.NewValidation("Validation failed", errs.FieldError{Key: "code", Message: "The code is incorrect.", Code: errs.CodeNotificationPairingCodeInvalid})
}

// CreateTelegramLink issues the deep link that starts a connection. The code
// is bound to the credentials generation and to a live session of the caller,
// both read under the user row lock, so a request queued behind a reclaim
// writes nothing.
func (s *Service) CreateTelegramLink(ctx context.Context, userID, tokenID vo.Id) (*model.CreateTelegramLinkResult, error) {
	bot, ok := s.connectableBot()
	if !ok {
		return nil, telegramUnavailable()
	}
	code, err := randomToken()
	if err != nil {
		return nil, err
	}
	expiresAt := s.clock.Now().Add(linkCodeTTL)
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.lockedSessionGeneration(ctx, userID, tokenID)
		if err != nil {
			return err
		}
		return s.telegram.PutCode(ctx, userID, hashSecret(code), gen, expiresAt)
	}); err != nil {
		return nil, err
	}
	return &model.CreateTelegramLinkResult{
		Url:       "https://t.me/" + bot.Username + "?start=" + code,
		ExpiresAt: expiresAt.UTC().Format(datetime.Layout),
	}, nil
}

// ConfirmTelegramLink turns the user's pending pairing into the link once the
// challenge the bot sent matches. A wrong code is counted (and the fifth one
// drops the pairing) in a committed transaction, so retries cannot reset it.
func (s *Service) ConfirmTelegramLink(ctx context.Context, userID, tokenID vo.Id, req model.ConfirmTelegramLinkRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	pairingID, err := vo.ParseId(req.PairingId)
	if err != nil {
		return nil, pairingNotFound()
	}
	code := strings.Join(strings.Fields(req.Code), "")
	now := s.clock.Now()
	var refused error
	var linked *model.TelegramLink
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.lockedSessionGeneration(ctx, userID, tokenID)
		if err != nil {
			return err
		}
		p, err := s.telegram.Pairing(ctx, userID)
		if err != nil {
			return err
		}
		if p == nil || !p.ID.Equal(pairingID) {
			refused = pairingNotFound()
			return nil
		}
		if !now.Before(p.ExpiresAt) || p.Generation != gen {
			refused = pairingNotFound()
			return s.telegram.DeletePairing(ctx, p.ID)
		}
		if subtle.ConstantTimeCompare([]byte(hashChallenge(p.ID, code)), []byte(p.ChallengeHash)) != 1 {
			refused = pairingCodeInvalid()
			tries, err := s.telegram.BumpPairingAttempts(ctx, p.ID)
			if err != nil {
				return err
			}
			if tries >= maxPairingTries {
				return s.telegram.DeletePairing(ctx, p.ID)
			}
			return nil
		}
		l := model.TelegramLink{
			ID: vo.NewId(), UserID: userID, BotID: p.BotID, ChatID: p.ChatID,
			DisplayName: p.DisplayName, ConnectedAt: now,
		}
		if err := s.dropLinkOf(ctx, userID, p.BotID, p.ChatID); err != nil {
			return err
		}
		if err := s.telegram.SaveLink(ctx, l); err != nil {
			return err
		}
		linked = &l
		return s.telegram.DeletePairing(ctx, p.ID)
	}); err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	s.reply(ctx, linked.ChatID, s.language(ctx, userID), "notifications.telegram.connected", nil)
	return &struct{}{}, nil
}

// CancelTelegramLink drops the pairing only while it is still the one the
// caller saw; an expired or replaced pairing leaves nothing to cancel.
func (s *Service) CancelTelegramLink(ctx context.Context, userID vo.Id, req model.CancelTelegramLinkRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	pairingID, err := vo.ParseId(req.PairingId)
	if err != nil {
		return &struct{}{}, nil
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		p, err := s.telegram.Pairing(ctx, userID)
		if err != nil || p == nil || !p.ID.Equal(pairingID) {
			return err
		}
		return s.telegram.DeletePairing(ctx, p.ID)
	}); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

// DisconnectTelegram works without a bot token, so a stored link can always
// be revoked.
func (s *Service) DisconnectTelegram(ctx context.Context, userID vo.Id) (*struct{}, error) {
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		link, err := s.telegram.Link(ctx, userID)
		if err != nil || link == nil {
			return err
		}
		if err := s.repo.SkipPendingForLink(ctx, link.ID); err != nil {
			return err
		}
		return s.telegram.DeleteLink(ctx, link.ID)
	}); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

// lockedSessionGeneration takes the user row lock, then reads the generation
// and checks the presenting token, in that order: a reclaim holds the same
// lock while it bumps the generation and revokes the sessions.
func (s *Service) lockedSessionGeneration(ctx context.Context, userID, tokenID vo.Id) (int64, error) {
	if err := s.users.LockRow(ctx, userID); err != nil {
		return 0, err
	}
	gen, err := s.users.Generation(ctx, userID)
	if err != nil {
		return 0, err
	}
	live, err := s.users.PresenterIsLiveSession(ctx, userID, tokenID)
	if err != nil {
		return 0, err
	}
	if !live {
		return 0, sessionRequired()
	}
	return gen, nil
}

// dropLinkOf skips the unsent deliveries of the links SaveLink is about to
// replace: the user's own previous link and the chat's link to another user.
func (s *Service) dropLinkOf(ctx context.Context, userID vo.Id, botID, chatID int64) error {
	own, err := s.telegram.Link(ctx, userID)
	if err != nil {
		return err
	}
	if own != nil {
		if err := s.repo.SkipPendingForLink(ctx, own.ID); err != nil {
			return err
		}
	}
	other, err := s.telegram.LinkByChat(ctx, botID, chatID)
	if err != nil {
		return err
	}
	if other != nil && (own == nil || !other.ID.Equal(own.ID)) {
		return s.repo.SkipPendingForLink(ctx, other.ID)
	}
	return nil
}

func (s *Service) language(ctx context.Context, userID vo.Id) string {
	lang, err := s.users.Language(ctx, userID)
	if err != nil {
		return ""
	}
	return lang
}

// reply sends a bot message best-effort, outside any transaction. These
// replies answer something the person just did, so they ignore the
// notification window, and they never carry financial data.
func (s *Service) reply(ctx context.Context, chatID int64, lang, key string, params map[string]any) {
	if s.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := s.client.SendMessage(ctx, chatID, i18n.T(lang, key, params)); err != nil {
		slog.Warn("telegram reply failed", "reply", key, "err_type", telegramErrType(err))
	}
}

func telegramErrType(err error) string {
	switch {
	case errors.Is(err, telegram.ErrBlocked):
		return "blocked"
	case errors.Is(err, telegram.ErrConflict):
		return "conflict"
	case errors.Is(err, telegram.ErrPermanent):
		return "permanent"
	case errors.Is(err, telegram.ErrTemporary):
		return "temporary"
	case errors.Is(err, telegram.ErrUnknown):
		return "unknown"
	}
	return fmt.Sprintf("%T", err)
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomChallenge() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// hashChallenge salts the six digits with the pairing id, so a stored hash
// is not one lookup in a million-entry table.
func hashChallenge(pairingID vo.Id, code string) string {
	return hashSecret(pairingID.String() + ":" + code)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
