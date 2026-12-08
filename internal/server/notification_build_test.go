package server_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
)

type countingTelegram struct {
	calls atomic.Int32
}

func (c *countingTelegram) GetMe(context.Context) (telegram.Bot, error) {
	c.calls.Add(1)
	return telegram.Bot{ID: 1, Username: "econumo_test_bot"}, nil
}

func (c *countingTelegram) GetUpdates(context.Context, *int64, time.Duration) ([]telegram.Update, error) {
	c.calls.Add(1)
	return nil, nil
}

func (c *countingTelegram) SendMessage(context.Context, int64, string) error {
	c.calls.Add(1)
	return nil
}

func TestBuild_NoTokenNoPoller(t *testing.T) {
	db := dbtest.New(t)
	_, _, workers, err := server.Build(baseTestConfig(db.Engine), db.Raw, server.Seams{})
	if err != nil {
		t.Fatal(err)
	}
	if workers.Notifications == nil || workers.Rates == nil {
		t.Fatalf("workers = %+v", workers)
	}
	if workers.Notifications.PollsTelegram() {
		t.Fatal("a worker without a bot token polls Telegram")
	}
}

func TestBuild_WorkerNotStarted(t *testing.T) {
	db := dbtest.New(t)
	client := &countingTelegram{}
	cfg := baseTestConfig(db.Engine)
	cfg.Notify = config.Notify{TelegramToken: "123:sentinel-token"}
	_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Telegram: client})
	if err != nil {
		t.Fatal(err)
	}
	if !workers.Notifications.PollsTelegram() {
		t.Fatal("a worker with a Telegram client does not poll")
	}
	_ = server.BuildAPI(cfg, db.Raw, server.Seams{Telegram: client})
	time.Sleep(100 * time.Millisecond)
	if n := client.calls.Load(); n != 0 {
		t.Fatalf("Build reached Telegram %d times before the worker was started", n)
	}
}

func TestBuild_WebPushSender(t *testing.T) {
	key, err := config.ParseWebPushKey(testWebPushKey(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*config.Config)
		want []string
	}{
		{"no key", func(*config.Config) {}, nil},
		{"key", func(c *config.Config) { c.Notify.WebPushKey = key }, []string{model.ProviderWebPush}},
		{"key and telegram", func(c *config.Config) {
			c.Notify = config.Notify{TelegramToken: "123:sentinel-token", WebPushKey: key}
		}, []string{model.ProviderWebPush, model.ProviderTelegram}},
		{"desktop", func(c *config.Config) { c.Notify.WebPushKey, c.Mode = key, config.ModeDesktop }, nil},
		{"no subject", func(c *config.Config) { c.Notify.WebPushKey, c.AppURL = key, "" }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.New(t)
			cfg := baseTestConfig(db.Engine)
			cfg.AppURL = "https://econumo.example"
			tc.edit(&cfg)
			_, _, workers, err := server.Build(cfg, db.Raw, server.Seams{})
			if err != nil {
				t.Fatal(err)
			}
			if got := workers.Notifications.Providers(); !slices.Equal(got, tc.want) {
				t.Fatalf("providers = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("seams", func(t *testing.T) {
		db := dbtest.New(t)
		_, _, workers, err := server.Build(baseTestConfig(db.Engine), db.Raw, server.Seams{WebPush: &webpush.Fake{}, WebPushKey: key})
		if err != nil {
			t.Fatal(err)
		}
		if got := workers.Notifications.Providers(); !slices.Equal(got, []string{model.ProviderWebPush}) {
			t.Fatalf("providers = %v", got)
		}
	})
}

func testWebPushKey(t *testing.T) string {
	t.Helper()
	priv, _, err := webpush.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return priv
}
