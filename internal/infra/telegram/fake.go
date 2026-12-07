package telegram

import (
	"context"
	"sync"
	"time"
)

type SentMessage struct {
	ChatID int64
	Text   string
}

// Fake is an in-memory Client for other packages' tests. Errors are consumed
// one per call, in order, per method; a nil entry means that call succeeds.
type Fake struct {
	mu       sync.Mutex
	bot      Bot
	meErrs   []error
	updErrs  []error
	sendErrs []error
	updates  []Update
	sent     []SentMessage
	offsets  []*int64
}

func NewFake(bot Bot) *Fake { return &Fake{bot: bot} }

func (f *Fake) SetBot(bot Bot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bot = bot
}

func (f *Fake) QueueGetMeError(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.meErrs = append(f.meErrs, errs...)
}

func (f *Fake) QueueGetUpdatesError(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updErrs = append(f.updErrs, errs...)
}

func (f *Fake) QueueSendError(errs ...error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sendErrs = append(f.sendErrs, errs...)
}

func (f *Fake) QueueUpdates(updates ...Update) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, updates...)
}

func (f *Fake) Sent() []SentMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SentMessage(nil), f.sent...)
}

// Offsets returns the offset argument of every GetUpdates call (nil when
// the caller passed none).
func (f *Fake) Offsets() []*int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*int64(nil), f.offsets...)
}

func pop(errs *[]error) error {
	if len(*errs) == 0 {
		return nil
	}
	err := (*errs)[0]
	*errs = (*errs)[1:]
	return err
}

func (f *Fake) GetMe(context.Context) (Bot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := pop(&f.meErrs); err != nil {
		return Bot{}, err
	}
	return f.bot, nil
}

// GetUpdates returns the queued updates with ID >= offset and drops those
// below it, like Telegram confirming them.
func (f *Fake) GetUpdates(_ context.Context, offset *int64, _ time.Duration) ([]Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var stored *int64
	if offset != nil {
		v := *offset
		stored = &v
	}
	f.offsets = append(f.offsets, stored)
	if err := pop(&f.updErrs); err != nil {
		return nil, err
	}
	var out []Update
	for _, u := range f.updates {
		if offset == nil || u.ID >= *offset {
			out = append(out, u)
		}
	}
	f.updates = out
	return append([]Update(nil), out...), nil
}

func (f *Fake) SendMessage(_ context.Context, chatID int64, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := pop(&f.sendErrs); err != nil {
		return err
	}
	f.sent = append(f.sent, SentMessage{ChatID: chatID, Text: text})
	return nil
}

var _ Client = (*Fake)(nil)
