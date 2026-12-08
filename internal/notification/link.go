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
	"unicode"
	"unicode/utf8"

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

func channelUnsupported() error {
	return &errs.ValidationError{Msg: "This notification channel is not supported.", MsgCode: errs.CodeNotificationChannelUnsupported}
}

// linkerFor resolves a link channel's provider before any transaction: the
// Inbox, device providers and unknown names are refused. A known provider resolves even when the
// installation no longer offers it, so a stored destination can always be
// revoked.
func (s *Service) linkerFor(provider string) (channelLinker, error) {
	l, ok := s.linkers[provider]
	if !ok {
		return nil, channelUnsupported()
	}
	return l, nil
}

// StartChannelLink issues the secret that starts a connection. It is bound
// to the credentials generation and to a live session of the caller, both
// read under the user row lock, so a request queued behind a reclaim writes
// nothing.
func (s *Service) StartChannelLink(ctx context.Context, userID, tokenID vo.Id, req model.StartChannelLinkRequest) (*model.StartChannelLinkResult, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	l, err := s.linkerFor(req.Provider)
	if err != nil {
		return nil, err
	}
	start, err := l.begin()
	if err != nil {
		return nil, err
	}
	var expiresAt time.Time
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.lockedSessionGeneration(ctx, userID, tokenID, sessionRequired)
		if err != nil {
			return err
		}
		// after the lock: time spent waiting on it must not shorten the code
		expiresAt = s.clock.Now().Add(linkCodeTTL)
		// replaces only an earlier token: a challenge already shown stays usable
		return s.destinations.PutVerification(ctx, model.Verification{
			ID: vo.NewId(), UserID: userID, Provider: req.Provider, Stage: model.VerificationToken,
			SecretHash: hashSecret(start.secret), Generation: gen, ExpiresAt: expiresAt,
		})
	}); err != nil {
		return nil, err
	}
	return &model.StartChannelLinkResult{
		Provider:  req.Provider,
		Url:       start.url,
		ExpiresAt: expiresAt.UTC().Format(datetime.Layout),
	}, nil
}

// ConfirmChannelLink turns the user's pending challenge into a destination
// once the code the provider delivered matches. A wrong code is counted (and
// the fifth one drops the challenge) in a committed transaction, so retries
// cannot reset it.
func (s *Service) ConfirmChannelLink(ctx context.Context, userID, tokenID vo.Id, req model.ConfirmChannelLinkRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	l, err := s.linkerFor(req.Provider)
	if err != nil {
		return nil, err
	}
	verificationID, err := vo.ParseId(req.VerificationId)
	if err != nil {
		return nil, pairingNotFound()
	}
	code := strings.Join(strings.Fields(req.Code), "")
	var refused error
	var linked *model.Destination
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		refused, linked = nil, nil
		gen, err := s.lockedSessionGeneration(ctx, userID, tokenID, sessionRequired)
		if err != nil {
			return err
		}
		// after the lock: a challenge that expired while waiting is refused
		now := s.clock.Now()
		p, err := s.destinations.Verification(ctx, userID, req.Provider, model.VerificationChallenge)
		if err != nil {
			return err
		}
		if p == nil || !p.ID.Equal(verificationID) {
			refused = pairingNotFound()
			return nil
		}
		if !now.Before(p.ExpiresAt) || p.Generation != gen {
			refused = pairingNotFound()
			return s.destinations.DeleteVerification(ctx, *p)
		}
		if subtle.ConstantTimeCompare([]byte(hashChallenge(p.ID, code)), []byte(p.SecretHash)) != 1 {
			refused = pairingCodeInvalid()
			tries, err := s.destinations.BumpChallengeAttempts(ctx, *p)
			if err != nil {
				return err
			}
			if tries >= maxPairingTries {
				return s.destinations.DeleteVerification(ctx, *p)
			}
			return nil
		}
		var displaced []vo.Id
		if singleDestinationProviders[p.Provider] {
			current, err := s.destinations.Destinations(ctx, userID, p.Provider)
			if err != nil {
				return err
			}
			for _, d := range current {
				displaced = append(displaced, d.ID)
			}
		}
		d := model.Destination{
			ID: vo.NewId(), UserID: userID, Provider: p.Provider, Address: p.Address,
			SenderInstanceID: p.SenderInstanceID, DisplayName: p.DisplayName, ConnectedAt: now,
		}
		if err := s.destinations.ConnectDestination(ctx, d, displaced); err != nil {
			return err
		}
		linked = &d
		return s.destinations.DeleteVerification(ctx, *p)
	}); err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refused
	}
	l.confirmed(ctx, userID, *linked)
	return &struct{}{}, nil
}

// CancelChannelLink drops the challenge only while it is still the one the
// caller saw; an expired or replaced challenge leaves nothing to cancel.
func (s *Service) CancelChannelLink(ctx context.Context, userID vo.Id, req model.CancelChannelLinkRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if _, err := s.linkerFor(req.Provider); err != nil {
		return nil, err
	}
	verificationID, err := vo.ParseId(req.VerificationId)
	if err != nil {
		return &struct{}{}, nil
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		p, err := s.destinations.Verification(ctx, userID, req.Provider, model.VerificationChallenge)
		if err != nil || p == nil || !p.ID.Equal(verificationID) {
			return err
		}
		return s.destinations.DeleteVerification(ctx, *p)
	}); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

// DisconnectChannel works whether or not the installation still offers the
// provider, so a stored destination can always be revoked. Push devices are
// removed without decoding their data.
func (s *Service) DisconnectChannel(ctx context.Context, userID vo.Id, req model.DisconnectChannelRequest) (*struct{}, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if req.Provider == model.ProviderWebPush {
		if err := s.disconnectDevices(ctx, userID, req.Provider); err != nil {
			return nil, err
		}
		return &struct{}{}, nil
	}
	if _, err := s.linkerFor(req.Provider); err != nil {
		return nil, err
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.users.LockRow(ctx, userID); err != nil {
			return err
		}
		dests, err := s.destinations.Destinations(ctx, userID, req.Provider)
		if err != nil {
			return err
		}
		for _, d := range dests {
			if err := s.destinations.RemoveDestination(ctx, d.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}

// lockedSessionGeneration takes the user row lock, then reads the generation
// and checks the presenting token, in that order: a reclaim holds the same
// lock while it bumps the generation and revokes the sessions. A token that is
// not a live session of the user answers notSession's error.
func (s *Service) lockedSessionGeneration(ctx context.Context, userID, tokenID vo.Id, notSession func() error) (int64, error) {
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
		return 0, notSession()
	}
	return gen, nil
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

// hashChallenge salts the six digits with the verification id, so a stored hash
// is not one lookup in a million-entry table.
func hashChallenge(pairingID vo.Id, code string) string {
	return hashSecret(pairingID.String() + ":" + code)
}

// cleanDisplayName drops control characters (a NUL would make the database
// refuse the pairing on every retry and wedge the poller) and cuts the rest
// to n runes.
func cleanDisplayName(s string, n int) string {
	r := make([]rune, 0, len(s))
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || c == utf8.RuneError {
			continue
		}
		r = append(r, c)
	}
	if len(r) > n {
		r = r[:n]
	}
	return strings.TrimSpace(string(r))
}
