package user_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
)

func TestNotifySettings_DefaultsThenUpdatePersists(t *testing.T) {
	svc, _, _, _, _, _, _ := newChangeEmailEnv(t)
	ctx := context.Background()
	uid := createChangeEmailUser(t, svc, "Me", "me@econumo.test", "secretpass1")

	got, err := svc.NotifySettings(ctx, uid)
	if err != nil || got != model.DefaultNotifySettings() {
		t.Fatalf("defaults = %+v, err %v", got, err)
	}
	for _, want := range []model.NotifySettings{
		{LowBalance: false, Inbox: false, From: 7, To: 20, ReminderHour: 7},
		{LowBalance: true, Inbox: true, From: 22, To: 23, ReminderHour: 22},
	} {
		if _, _, err := svc.UpdateNotifySettings(ctx, uid, func(model.NotifySettings) model.NotifySettings { return want }); err != nil {
			t.Fatal(err)
		}
		if got, err = svc.NotifySettings(ctx, uid); err != nil || got != want {
			t.Fatalf("after update = %+v, want %+v, err %v", got, want, err)
		}
	}
}

func TestNotifySettings_UpdateApplyUnderLock(t *testing.T) {
	svc, _, _, _, _, _, _ := newChangeEmailEnv(t)
	ctx := context.Background()
	uid := createChangeEmailUser(t, svc, "Me", "me@econumo.test", "secretpass1")

	stored := model.NotifySettings{LowBalance: true, Inbox: true, From: 8, To: 22, Reminder: true, ReminderHour: 21}
	if _, _, err := svc.UpdateNotifySettings(ctx, uid, func(model.NotifySettings) model.NotifySettings { return stored }); err != nil {
		t.Fatal(err)
	}
	var seen model.NotifySettings
	before, after, err := svc.UpdateNotifySettings(ctx, uid, func(cur model.NotifySettings) model.NotifySettings {
		seen = cur
		cur.From, cur.To = 9, 10
		cur.ReminderHour = model.ClampReminderHour(cur.ReminderHour, cur.From, cur.To)
		return cur
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != stored || before != stored {
		t.Fatalf("apply saw %+v, before %+v, want %+v", seen, before, stored)
	}
	want := model.NotifySettings{LowBalance: true, Inbox: true, From: 9, To: 10, Reminder: true, ReminderHour: 9}
	if after != want {
		t.Fatalf("after = %+v, want %+v", after, want)
	}
	if got, err := svc.NotifySettings(ctx, uid); err != nil || got != want {
		t.Fatalf("stored = %+v, want %+v, err %v", got, want, err)
	}
}
