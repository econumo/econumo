// Package notification warns a user before an upcoming payment would take an
// account below zero, and reminds an opted-in user who logged nothing today,
// in the Inbox, over Telegram and as web push.
package notification

import (
	"context"
	"crypto/ecdsa"
	"slices"
	"sync"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
)

// TxManager runs the reconciler's two phases: the inputs are read in one
// consistent snapshot, the outcome is written in a separate transaction.
type TxManager interface {
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
	WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error
}

type Deps struct {
	Repo         Repository
	Destinations DestinationRepository
	Users        UserFacts
	Accounts     AccountFacts
	Transactions TransactionFacts
	Recurring    RecurringFacts
	Tx           TxManager
	Clock        port.Clock
	// TelegramAvailable is whether the server has a bot token configured.
	TelegramAvailable bool
	// TelegramClient is nil when no token is configured.
	TelegramClient telegram.Client
	// WebPush and WebPushKey are nil when no VAPID key is configured.
	WebPush    webpush.Client
	WebPushKey *ecdsa.PrivateKey
	// Desktop: the desktop app, which never offers web push.
	Desktop bool
	// Background runs work the request does not wait for; nil = a goroutine.
	Background func(func())
	// AppURL is ECONUMO_URL; messages link to its Inbox, or to the app, when it is set.
	AppURL  string
	Limiter AttemptLimiter
	// AppLimiter counts an app's send and clear requests per user and app; nil
	// disables the limits (bare test services).
	AppLimiter AttemptLimiter
	// Apps is nil when no app may notify (bare test services).
	Apps AppFacts
}

type Service struct {
	repo              Repository
	destinations      DestinationRepository
	users             UserFacts
	accounts          AccountFacts
	transactions      TransactionFacts
	recurring         RecurringFacts
	tx                TxManager
	clock             port.Clock
	telegramAvailable bool
	client            telegram.Client
	bot               *botState
	background        func(func())
	// senders are the offered delivery providers: a warning gets one
	// delivery per destination of each.
	senders    map[string]Sender
	linkers    map[string]channelLinker
	inboxURL   string
	appBaseURL string
	appURL     string
	unrecorded *unrecordedOutcomes
	// pushKey is the VAPID key while push is offered, nil otherwise; devices
	// stored under another pushInstance need repair.
	pushKey      *ecdsa.PrivateKey
	pushInstance string
	desktop      bool
	limiter      AttemptLimiter
	appLimiter   AttemptLimiter
	apps         AppFacts
	tests        *testGate
	kinds        map[model.NotificationKind]kindHandler
	unhandled    unhandledWarnings
}

// botState is what getMe and getUpdates last reported. The worker writes it,
// request handlers and the poller read it.
type botState struct {
	mu       sync.Mutex
	bot      telegram.Bot
	known    bool
	conflict bool
}

func NewService(d Deps) *Service {
	s := &Service{
		repo:              d.Repo,
		destinations:      d.Destinations,
		users:             d.Users,
		accounts:          d.Accounts,
		transactions:      d.Transactions,
		recurring:         d.Recurring,
		tx:                d.Tx,
		clock:             d.Clock,
		telegramAvailable: d.TelegramAvailable,
		client:            d.TelegramClient,
		bot:               &botState{},
		background:        d.Background,
		senders:           map[string]Sender{},
		inboxURL:          InboxURL(d.AppURL),
		appBaseURL:        AppBaseURL(d.AppURL),
		appURL:            d.AppURL,
		unrecorded:        &unrecordedOutcomes{},
		desktop:           d.Desktop,
		limiter:           d.Limiter,
		appLimiter:        d.AppLimiter,
		apps:              d.Apps,
		tests:             newTestGate(),
	}
	s.linkers = map[string]channelLinker{model.ProviderTelegram: telegramLinker{s}}
	s.kinds = map[model.NotificationKind]kindHandler{
		model.NotificationKindLowBalance:    lowBalanceKind{s},
		model.NotificationKindDailyReminder: dailyReminderKind{s},
		model.NotificationKindApp:           appKind{s},
	}
	if d.TelegramClient != nil {
		s.senders[model.ProviderTelegram] = newTelegramSender(d.TelegramClient, s.currentBot)
	}
	if d.WebPush != nil && d.WebPushKey != nil && !d.Desktop {
		s.senders[model.ProviderWebPush] = newWebpushSender(d.WebPush, d.WebPushKey)
		s.pushKey, s.pushInstance = d.WebPushKey, webpush.SenderInstance(d.WebPushKey)
	}
	if s.background == nil {
		s.background = func(f func()) { go f() }
	}
	return s
}

// providerOrder fixes the order of the dispatch loops and of promotion.
var providerOrder = []string{model.ProviderWebPush, model.ProviderTelegram}

func (s *Service) Providers() []string {
	out := make([]string, 0, len(s.senders))
	for _, p := range providerOrder {
		if s.senders[p] != nil {
			out = append(out, p)
		}
	}
	var rest []string
	for p := range s.senders {
		if !slices.Contains(providerOrder, p) {
			rest = append(rest, p)
		}
	}
	slices.Sort(rest)
	return append(out, rest...)
}

// SetBot records the bot getMe reported; until then connecting is unavailable.
func (s *Service) SetBot(b telegram.Bot) {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	s.bot.bot, s.bot.known = b, true
}

func (s *Service) currentBot() (telegram.Bot, bool) {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	return s.bot.bot, s.bot.known
}

// setPollConflict records whether getUpdates answers 409: a webhook is set or
// another process polls the same bot, so a new link could never be confirmed.
func (s *Service) setPollConflict(on bool) {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	s.bot.conflict = on
}

// botChecking is whether a configured bot is not reachable yet: getMe has
// not answered, or getUpdates answers 409.
func (s *Service) botChecking() bool {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	return s.telegramAvailable && s.client != nil && (!s.bot.known || s.bot.conflict)
}

// connectableBot is the bot new links are made with, when one can be.
func (s *Service) connectableBot() (telegram.Bot, bool) {
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	ok := s.telegramAvailable && s.client != nil && s.bot.known && !s.bot.conflict && s.bot.bot.Username != ""
	return s.bot.bot, ok
}
