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
		if err := svc.UpdateNotifySettings(ctx, uid, want); err != nil {
			t.Fatal(err)
		}
		if got, err = svc.NotifySettings(ctx, uid); err != nil || got != want {
			t.Fatalf("after update = %+v, want %+v, err %v", got, want, err)
		}
	}
}
