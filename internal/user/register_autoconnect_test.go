package user_test

import (
	"context"
	"errors"
	"testing"
	"time"

	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

func autoConnectHarness(t *testing.T, enable bool) (*appuser.Service, *registerHarness, *connectionrepo.Repo) {
	t.Helper()
	h := newRegisterHarness(t)
	if enable {
		h.svc.EnableAutoConnect(server.NewUserAutoConnector(h.db.Engine, h.db.TX))
	}
	return h.svc, h, connectionrepo.NewRepo(h.db.Engine, h.db.TX)
}

func connectedTo(t *testing.T, links *connectionrepo.Repo, id vo.Id) map[string]bool {
	t.Helper()
	ids, err := links.ConnectedUserIDs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, o := range ids {
		out[o.String()] = true
	}
	return out
}

func TestPersistNewUser_AutoConnectsActiveUsers(t *testing.T) {
	svc, h, links := autoConnectHarness(t, false)
	ctx := context.Background()
	a := h.registerUser(t, "a@example.test")
	b := h.registerUser(t, "b@example.test")
	gone := h.registerUser(t, "gone@example.test")
	gone.Deactivate(time.Now())
	if err := h.db.TX.WithTx(ctx, func(ctx context.Context) error { return h.repo.Save(ctx, gone) }); err != nil {
		t.Fatal(err)
	}
	svc.EnableAutoConnect(server.NewUserAutoConnector(h.db.Engine, h.db.TX))

	d := h.registerUser(t, "d@example.test")
	got := connectedTo(t, links, d.ID)
	if len(got) != 2 || !got[a.ID.String()] || !got[b.ID.String()] || got[gone.ID.String()] {
		t.Fatalf("connections of new user = %v", got)
	}
	if !connectedTo(t, links, a.ID)[d.ID.String()] {
		t.Fatal("link must be symmetric")
	}
}

func TestPersistNewUser_AutoConnectOffConnectsNobody(t *testing.T) {
	_, h, links := autoConnectHarness(t, false)
	h.registerUser(t, "a@example.test")
	b := h.registerUser(t, "b@example.test")
	if got := connectedTo(t, links, b.ID); len(got) != 0 {
		t.Fatalf("connections = %v", got)
	}
}

func TestPersistNewUser_AutoConnectEveryPath(t *testing.T) {
	svc, h, links := autoConnectHarness(t, true)
	ctx := context.Background()
	first := h.registerUser(t, "first@example.test")

	id, err := svc.AdminCreateUser(ctx, "Admin Made", "admin@example.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	ext, err := svc.ProvisionExternalUser(ctx, "Ext", "ext@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got := connectedTo(t, links, id); len(got) != 2 || !got[first.ID.String()] || !got[ext.ID.String()] {
		t.Fatalf("admin-created user connections = %v", got)
	}
	if got := connectedTo(t, links, ext.ID); len(got) != 2 || !got[first.ID.String()] || !got[id.String()] {
		t.Fatalf("external user connections = %v", got)
	}
}

func TestPersistNewUser_DuplicateEmailConnectsNobody(t *testing.T) {
	svc, h, links := autoConnectHarness(t, true)
	a := h.registerUser(t, "a@example.test")
	h.registerUser(t, "b@example.test")
	before := connectedTo(t, links, a.ID)
	if _, err := svc.Register(context.Background(), model.RegisterRequest{Name: "Dup", Email: "B@example.test", Password: "secretpass"}); err == nil {
		t.Fatal("duplicate email must fail")
	}
	if after := connectedTo(t, links, a.ID); len(after) != len(before) {
		t.Fatalf("connections changed: %v -> %v", before, after)
	}
}

type failingConnector struct{ calls int }

func (f *failingConnector) ConnectUsers(context.Context, vo.Id, vo.Id) error {
	f.calls++
	return errors.New("connect failed")
}

func TestPersistNewUser_ConnectFailureRollsBackTheUser(t *testing.T) {
	svc, h, _ := autoConnectHarness(t, false)
	ctx := context.Background()
	h.registerUser(t, "first@example.test")
	stub := &failingConnector{}
	svc.EnableAutoConnect(stub)

	if _, err := svc.Register(ctx, model.RegisterRequest{Name: "Reg", Email: "reg@example.test", Password: "secretpass"}); err == nil {
		t.Fatal("Register must fail when connecting fails")
	}
	if _, err := svc.AdminCreateUser(ctx, "Admin Made", "admin@example.test", "secretpass"); err == nil {
		t.Fatal("AdminCreateUser must fail when connecting fails")
	}
	if stub.calls < 2 {
		t.Fatalf("connector calls = %d, want one per creation", stub.calls)
	}
	for _, email := range []string{"reg@example.test", "admin@example.test"} {
		exists, err := h.repo.ExistsByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatalf("%s was saved although connecting failed", email)
		}
	}
}
