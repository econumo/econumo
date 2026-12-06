package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/vo"
)

// channelLinker is what differs per external provider. The service keeps the
// rules every provider shares: session only, the user row lock before the
// clock, the generation binding, counted attempts and the exact verification
// id.
type channelLinker interface {
	// offered: the installation is configured for this provider, so its
	// channel is listed even before the user connects it.
	offered() bool
	// begin refuses when connecting would not work right now; otherwise it
	// returns the secret the new link carries and what the user opens.
	begin() (linkStart, error)
	// confirmed runs after the destination committed, outside the transaction.
	confirmed(ctx context.Context, userID vo.Id, d model.Destination)
	// describe is the provider's get-settings entry; pending is an unexpired
	// challenge or nil.
	describe(dests []model.Destination, pending *model.Verification) any
}

type linkStart struct {
	secret string
	url    string
}

// linkProviders fixes the order of the external entries in get-settings.
var linkProviders = []string{model.ProviderTelegram}

func pendingLink(p *model.Verification) *model.ChannelPendingLink {
	if p == nil {
		return nil
	}
	return &model.ChannelPendingLink{
		ID:          p.ID.String(),
		DisplayName: p.DisplayName,
		ExpiresAt:   p.ExpiresAt.UTC().Format(datetime.Layout),
	}
}

type telegramLinker struct{ s *Service }

func (l telegramLinker) offered() bool {
	return l.s.telegramAvailable && l.s.client != nil
}

func (l telegramLinker) begin() (linkStart, error) {
	bot, ok := l.s.connectableBot()
	if !ok {
		return linkStart{}, telegramUnavailable()
	}
	code, err := randomToken()
	if err != nil {
		return linkStart{}, err
	}
	return linkStart{secret: code, url: "https://t.me/" + bot.Username + "?start=" + code}, nil
}

func (l telegramLinker) confirmed(ctx context.Context, userID vo.Id, d model.Destination) {
	chatID, err := parseTelegramAddress(d.Address)
	if err != nil {
		return
	}
	lang := l.s.language(ctx, userID)
	// The response does not wait on Telegram, and the reply outlives a client
	// that disconnects right after the confirmation.
	replyCtx := context.WithoutCancel(ctx)
	l.s.background(func() { l.s.reply(replyCtx, chatID, lang, "notifications.telegram.connected", nil) })
}

// describe reports a stored destination even when the server has no token,
// so the user can still disconnect it. Available is whether connecting would
// work right now, the same check begin makes.
func (l telegramLinker) describe(dests []model.Destination, pending *model.Verification) any {
	_, connectable := l.s.connectableBot()
	ch := model.TelegramChannel{
		NotificationChannel: model.NotificationChannel{Provider: model.ProviderTelegram, Kind: model.ChannelKindLink},
		Available:           connectable,
		Checking:            l.s.botChecking(),
		Pending:             pendingLink(pending),
	}
	if len(dests) > 0 {
		d := dests[0]
		ch.Connected = true
		ch.DisplayName = d.DisplayName
		ch.ConnectedAt = d.ConnectedAt.UTC().Format(datetime.Layout)
		// while checking (a 409 included) the bot is not settled, so neither is this
		if bot, known := l.s.currentBot(); !ch.Checking && known && telegramInstance(bot.ID) != d.SenderInstanceID {
			ch.ReconnectNeeded = true
		}
	}
	return ch
}
