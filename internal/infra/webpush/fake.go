package webpush

import (
	"context"
	"sync"
)

// Fake is a Client for tests: it records every message and answers with
// Result (nil Result = accepted).
type Fake struct {
	Result func(Message) error

	mu   sync.Mutex
	sent []Message
}

func (f *Fake) Send(_ context.Context, m Message) error {
	f.mu.Lock()
	f.sent = append(f.sent, m)
	result := f.Result
	f.mu.Unlock()
	if result == nil {
		return nil
	}
	return result(m)
}

func (f *Fake) Messages() []Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Message(nil), f.sent...)
}
