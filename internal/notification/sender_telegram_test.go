package notification_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
)

func TestTelegramSender_MapsErrors(t *testing.T) {
	bot := telegram.Bot{ID: testBotID, Username: "econumo_test_bot"}
	recipient := notification.Recipient{Provider: model.ProviderTelegram, Address: "1001"}
	for _, tc := range []struct {
		name    string
		sendErr error
		address string
		want    error
		// original is kept in the chain for the Telegram WARN line.
		original error
	}{
		{name: "retry after", sendErr: &telegram.RetryAfterError{After: 2 * time.Hour}, want: notification.ErrSendTemporary, original: telegram.ErrTemporary},
		{name: "blocked", sendErr: telegram.ErrBlocked, want: notification.ErrSendGone, original: telegram.ErrBlocked},
		{name: "permanent", sendErr: fmt.Errorf("%w: bad request", telegram.ErrPermanent), want: notification.ErrSendPermanent, original: telegram.ErrPermanent},
		{name: "temporary", sendErr: telegram.ErrTemporary, want: notification.ErrSendTemporary, original: telegram.ErrTemporary},
		{name: "unknown", sendErr: telegram.ErrUnknown, want: notification.ErrSendUnknown, original: telegram.ErrUnknown},
		{name: "unclassified", sendErr: errors.New("boom"), want: notification.ErrSendUnknown},
		{name: "address not a chat id", address: "not-a-chat", want: notification.ErrSendPermanent, original: telegram.ErrPermanent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := telegram.NewFake(bot)
			if tc.sendErr != nil {
				client.QueueSendError(tc.sendErr)
			}
			snd := notification.NewTelegramSenderForTest(client, func() (telegram.Bot, bool) { return bot, true })
			r := recipient
			if tc.address != "" {
				r.Address = tc.address
			}
			err := snd.Send(context.Background(), r, notification.Message{Text: "hi"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			for _, other := range []error{notification.ErrSendGone, notification.ErrSendPermanent, notification.ErrSendTemporary, notification.ErrSendUnknown, notification.ErrSendForbidden, notification.ErrSendNotAttempted} {
				if other != tc.want && errors.Is(err, other) {
					t.Fatalf("err = %v is also %v", err, other)
				}
			}
			if tc.original != nil && !errors.Is(err, tc.original) {
				t.Fatalf("err = %v lost %v", err, tc.original)
			}
			var ra notification.SendRetryAfter
			if isRA := errors.As(err, &ra); isRA != (tc.name == "retry after") || (isRA && ra.After != 2*time.Hour) {
				t.Fatalf("retry after = %v (%+v)", isRA, ra)
			}
		})
	}
	snd := notification.NewTelegramSenderForTest(telegram.NewFake(bot), func() (telegram.Bot, bool) { return bot, true })
	if err := snd.Send(context.Background(), recipient, notification.Message{Text: "hi"}); err != nil {
		t.Fatalf("success: %v", err)
	}
}

// The adapter gives up at the send context's deadline, which dispatch sets to
// a reminder's expiry: a Telegram that hangs never delivers after it.
func TestTelegramSender_HonoursContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	bot := telegram.Bot{ID: testBotID, Username: "econumo_test_bot"}
	snd := notification.NewTelegramSenderForTest(telegram.New("token", nil, srv.URL), func() (telegram.Bot, bool) { return bot, true })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := snd.Send(ctx, notification.Recipient{Provider: model.ProviderTelegram, Address: "1001"}, notification.Message{Text: "hi"})
	if err == nil {
		t.Fatal("send succeeded past its deadline")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("send took %s, past its 50ms deadline", elapsed)
	}
}
