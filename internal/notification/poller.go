package notification

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	pollTimeout = 30 * time.Second
	// pollGrace keeps the request deadline past Telegram's own long-poll
	// timeout, so an empty poll ends with an answer, not a cancelled request.
	pollGrace = 10 * time.Second
	// Telegram picks update ids at random after a week without updates, so
	// an offset this old may skip the next real update.
	staleOffset = 6 * 24 * time.Hour
	// maxUpdateAttempts: an update whose handling failed this many times in a
	// row is confirmed without effect, so it cannot block every later one.
	maxUpdateAttempts = 3
)

// ErrBotUnknown: getMe has not answered yet, so there is no bot to poll for.
var ErrBotUnknown = errors.New("telegram bot not known yet")

// Poller long-polls the bot's updates. Run it only while holding the worker
// lease: every write it makes runs in a transaction that first calls fence.
type Poller struct {
	s *Service
	// failedID and failures count consecutive handling failures of one update.
	failedID int64
	failures int
}

func NewPoller(s *Service) *Poller { return &Poller{s: s} }

type botReply struct {
	chatID int64
	lang   string
	key    string
	params map[string]any
}

// RunOnce polls once and handles each update in its own fenced transaction
// together with the new offset, so an update's effect and its confirmation
// commit or roll back as one. Replies are sent after each commit.
func (p *Poller) RunOnce(ctx context.Context, fence func(context.Context) error) error {
	s := p.s
	bot, ok := s.currentBot()
	if !ok || s.client == nil {
		return ErrBotUnknown
	}
	instance := telegramInstance(bot.ID)
	offset, updatedAt, err := s.destinations.Cursor(ctx, model.ProviderTelegram, instance)
	if err != nil {
		return err
	}
	var from *int64
	if !updatedAt.IsZero() {
		if s.clock.Now().Sub(updatedAt) > staleOffset {
			if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
				if err := fence(ctx); err != nil {
					return err
				}
				return s.destinations.ClearCursor(ctx, model.ProviderTelegram, instance)
			}); err != nil {
				return err
			}
		} else {
			from = &offset
		}
	}

	pollCtx, cancel := context.WithTimeout(ctx, pollTimeout+pollGrace)
	updates, err := s.client.GetUpdates(pollCtx, from, pollTimeout)
	cancel()
	if err != nil {
		if errors.Is(err, telegram.ErrConflict) {
			s.setPollConflict(true)
		}
		return err
	}
	s.setPollConflict(false)

	for _, u := range updates {
		var replies []botReply
		skip := p.failedID == u.ID && p.failures >= maxUpdateAttempts
		handleFailed := false
		if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			replies = nil
			handleFailed = false
			if err := fence(ctx); err != nil {
				return err
			}
			stored, at, err := s.destinations.Cursor(ctx, model.ProviderTelegram, instance)
			if err != nil {
				return err
			}
			if !at.IsZero() && u.ID < stored {
				return nil
			}
			if !skip {
				if replies, err = s.handleUpdate(ctx, bot, u); err != nil {
					handleFailed = true
					return err
				}
			}
			return s.destinations.SetCursor(ctx, model.ProviderTelegram, instance, u.ID+1, s.clock.Now())
		}); err != nil {
			if handleFailed && ctx.Err() == nil && !errors.Is(err, ErrLeaseLost) {
				p.countFailure(u.ID)
			}
			return err
		}
		if skip {
			slog.Warn("telegram update skipped after repeated failures", "update_id", u.ID)
		}
		if p.failedID == u.ID {
			p.failedID, p.failures = 0, 0
		}
		for _, r := range replies {
			s.reply(ctx, r.chatID, r.lang, r.key, r.params)
		}
	}
	return nil
}

func (p *Poller) countFailure(id int64) {
	if p.failedID != id {
		p.failedID, p.failures = id, 0
	}
	p.failures++
}

func (s *Service) handleUpdate(ctx context.Context, bot telegram.Bot, u telegram.Update) ([]botReply, error) {
	if u.ChatType != "private" || strings.TrimSpace(u.Text) == "" {
		return nil, nil
	}
	cmd, arg := parseCommand(u.Text)
	switch {
	case cmd == "/start" && arg != "":
		return s.startPairing(ctx, bot, u, arg)
	case cmd == "/stop":
		return s.stopChat(ctx, bot, u.ChatID)
	}
	lang, err := s.chatLanguage(ctx, bot, u.ChatID)
	if err != nil {
		return nil, err
	}
	return []botReply{{chatID: u.ChatID, lang: lang, key: "notifications.telegram.help"}}, nil
}

// startPairing consumes the deep-link code and asks the chat for a challenge
// it can only answer in Econumo. The generation read here is not fenced: the
// confirmation compares it again under the user row lock.
func (s *Service) startPairing(ctx context.Context, bot telegram.Bot, u telegram.Update, code string) ([]botReply, error) {
	now := s.clock.Now()
	expired := []botReply{{chatID: u.ChatID, key: "notifications.telegram.expired"}}
	userID, gen, ok, err := s.destinations.ConsumeToken(ctx, model.ProviderTelegram, hashSecret(code), now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return expired, nil
	}
	expired[0].lang = s.language(ctx, userID)
	current, err := s.users.Generation(ctx, userID)
	if err != nil {
		return nil, err
	}
	active, err := s.users.IsActive(ctx, userID)
	if err != nil {
		return nil, err
	}
	if current != gen || !active {
		return expired, nil
	}
	challenge, err := randomChallenge()
	if err != nil {
		return nil, err
	}
	id := vo.NewId()
	if err := s.destinations.PutVerification(ctx, model.Verification{
		ID: id, UserID: userID, Provider: model.ProviderTelegram, Stage: model.VerificationChallenge,
		Address: telegramAddress(u.ChatID), SenderInstanceID: telegramInstance(bot.ID),
		DisplayName: cleanDisplayName(u.FromName, displayNameRunes),
		SecretHash:  hashChallenge(id, challenge),
		Generation:  gen,
		ExpiresAt:   now.Add(pairingTTL),
	}); err != nil {
		return nil, err
	}
	return []botReply{{chatID: u.ChatID, lang: expired[0].lang, key: "notifications.telegram.challenge",
		params: map[string]any{"code": challenge}}}, nil
}

// stopChat removes this bot's destination for the chat and every challenge
// waiting for it, whoever asked for them.
func (s *Service) stopChat(ctx context.Context, bot telegram.Bot, chatID int64) ([]botReply, error) {
	lang := ""
	instance, address := telegramInstance(bot.ID), telegramAddress(chatID)
	d, err := s.destinations.DestinationByAddress(ctx, model.ProviderTelegram, instance, address)
	if err != nil {
		return nil, err
	}
	if d != nil {
		lang = s.language(ctx, d.UserID)
		if err := s.destinations.RemoveDestination(ctx, d.ID); err != nil {
			return nil, err
		}
	}
	if err := s.destinations.DeleteChallengesForAddress(ctx, model.ProviderTelegram, instance, address); err != nil {
		return nil, err
	}
	return []botReply{{chatID: chatID, lang: lang, key: "notifications.telegram.stopped"}}, nil
}

func (s *Service) chatLanguage(ctx context.Context, bot telegram.Bot, chatID int64) (string, error) {
	d, err := s.destinations.DestinationByAddress(ctx, model.ProviderTelegram, telegramInstance(bot.ID), telegramAddress(chatID))
	if err != nil || d == nil {
		return "", err
	}
	return s.language(ctx, d.UserID), nil
}

// parseCommand splits "/start@bot payload" into "/start" and "payload".
func parseCommand(text string) (cmd, arg string) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", ""
	}
	cmd = strings.ToLower(fields[0])
	if i := strings.IndexByte(cmd, '@'); i >= 0 {
		cmd = cmd[:i]
	}
	if len(fields) > 1 {
		arg = fields[1]
	}
	return cmd, arg
}
