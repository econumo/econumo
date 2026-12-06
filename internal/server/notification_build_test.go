package server_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/telegram"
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
	cfg.Notify = config.Notify{Provider: config.NotifyTelegram, TelegramToken: "123:sentinel-token"}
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
