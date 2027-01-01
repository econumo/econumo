package user_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

func TestGetAppOrder(t *testing.T) {
	db := dbtest.New(t)
	svc, _ := newChangeEmailSvc(t, db, userrepo.NewRepo(db.Engine, db.TX), userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX),
		auth.NewEncodeService(""), &captureMailer{}, &testClock{now: authT0})
	f := fixture.New(t, db)
	// The longest order that could be saved.
	long := make([]string, model.AppOrderRequestMax)
	for i := range long {
		long[i] = vo.NewId().String()
	}
	joined, empty := strings.Join(long, ","), ""
	for name, c := range map[string]struct {
		value *string
		set   bool
		want  []string
	}{
		"never saved": {},
		"null":        {set: true},
		"emptied":     {value: &empty, set: true},
		"saved":       {value: &joined, set: true, want: long},
	} {
		id := vo.NewId().String()
		uid := f.User(fixture.User{ID: id, Email: id + "@example.test"})
		if c.set {
			f.Option(uid, model.OptionAppsOrder, c.value)
		}
		got, err := svc.GetAppOrder(context.Background(), vo.MustParseId(uid))
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v, err %v", name, got, c.want, err)
		}
	}
}
