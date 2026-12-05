package user_test

import (
	"context"
	"testing"
)

func TestNotifySettings_DefaultsThenUpdatePersists(t *testing.T) {
	svc, _, _, _, _, _, _ := newChangeEmailEnv(t)
	ctx := context.Background()
	uid := createChangeEmailUser(t, svc, "Me", "me@econumo.test", "secretpass1")

	enabled, days, hour, err := svc.NotifySettings(ctx, uid)
	if err != nil || !enabled || days != 3 || hour != 9 {
		t.Fatalf("defaults = %v %d %d, err %v", enabled, days, hour, err)
	}
	if err := svc.UpdateNotifySettings(ctx, uid, false, 7, 20); err != nil {
		t.Fatal(err)
	}
	if enabled, days, hour, err = svc.NotifySettings(ctx, uid); err != nil || enabled || days != 7 || hour != 20 {
		t.Fatalf("after first update = %v %d %d, err %v", enabled, days, hour, err)
	}
	if err := svc.UpdateNotifySettings(ctx, uid, true, 14, 5); err != nil {
		t.Fatal(err)
	}
	if enabled, days, hour, err = svc.NotifySettings(ctx, uid); err != nil || !enabled || days != 14 || hour != 5 {
		t.Fatalf("after second update = %v %d %d, err %v", enabled, days, hour, err)
	}
}
