package user_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Fifty ids are 1849 characters, past the VARCHAR(256) users_options.value
// had on PostgreSQL before the apps migration.
func TestAppOrderRoundTrip(t *testing.T) {
	svc, _, _, _, _, _, _ := newChangeEmailEnv(t)
	ctx := context.Background()
	uid := createChangeEmailUser(t, svc, "Me", "me@econumo.test", "secretpass1")

	if got, err := svc.GetAppOrder(ctx, uid); err != nil || len(got) != 0 {
		t.Fatalf("unset = %v, %v", got, err)
	}
	ids := make([]string, model.AppOrderRequestMax)
	for i := range ids {
		ids[i] = vo.NewId().String()
	}
	if n := len(strings.Join(ids, ",")); n != 7399 {
		t.Fatalf("joined length %d", n)
	}
	for _, want := range [][]string{ids, ids[:2], nil} {
		if err := svc.SetAppOrder(ctx, uid, want); err != nil {
			t.Fatal(err)
		}
		got, err := svc.GetAppOrder(ctx, uid)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v, err %v", got, want, err)
		}
	}
}
