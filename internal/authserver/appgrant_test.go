package authserver

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestGrantApp(t *testing.T) {
	n := newNotesFixture(t)
	g, err := n.s.GrantApp(ctx, n.grant)
	if err != nil || !g.ClientID.Equal(n.client) || g.AppOrigin != notesOrigin || g.Name != "Notes" ||
		!g.UserID.Equal(n.user) || g.Scope != model.TokenScopeMCP || !g.Live || g.Current || g.Granted != "" {
		t.Fatalf("embeddable grant = (%+v, %v)", g, err)
	}

	const padOrigin = "https://pad.example.test"
	n.f.serve(padOrigin, notesManifest("Pad", false, false), nil)
	pad, _, err := n.s.RegisterEmbeddableApp(ctx, "Pad client", padOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	padGrant := insertGrant(t, n.s, n.user, pad.ID, n.clock.Now(), nil)
	if g, err = n.s.GrantApp(ctx, padGrant); err != nil || g.Name != "Pad" {
		t.Fatalf("an embeddable app is named by its manifest: (%+v, %v)", g, err)
	}

	plain, _, err := n.s.RegisterGlobalApp(ctx, "Plain", []string{appCallback}, true)
	if err != nil {
		t.Fatal(err)
	}
	plainGrant := insertGrant(t, n.s, n.user, plain.ID, n.clock.Now(), nil)
	g, err = n.s.GrantApp(ctx, plainGrant)
	if err != nil || !g.ClientID.Equal(plain.ID) || g.AppOrigin != "" || g.Name != "Plain" {
		t.Fatalf("plain grant = (%+v, %v)", g, err)
	}

	if _, err := n.s.GrantApp(ctx, vo.NewId()); err == nil {
		t.Fatal("an unknown grant must fail")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("want NotFound, got %v", err)
	}
}

func TestGrantApp_CurrentOnlyUnderTheInstallsApproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	current := insertAppGrant(t, a.s, a.user, notes)
	g, err := a.s.GrantApp(ctx, current)
	if err != nil || g.Scope != model.TokenScopeApp || !g.Live || !g.Current || g.Granted != "import read write" ||
		!g.UserID.Equal(a.user) {
		t.Fatalf("a grant of the current approval = (%+v, %v)", g, err)
	}
	stale := insertAppGrantUnder(t, a.s, a.user, notes, vo.NewId())
	if g, err := a.s.GrantApp(ctx, stale); err != nil || g.Current || g.Granted != "" || !g.Live {
		t.Fatalf("a grant of another approval = (%+v, %v)", g, err)
	}
	if _, err := a.s.repo.RevokeGrant(ctx, current, a.s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if g, err := a.s.GrantApp(ctx, current); err != nil || g.Live {
		t.Fatalf("a revoked grant = (%+v, %v)", g, err)
	}
	other := newUser(t, a.db, fixture.User{})
	if g, err := a.s.GrantApp(ctx, insertAppGrant(t, a.s, other, notes)); err != nil || g.Current {
		t.Fatalf("a grant of a user with no approval = (%+v, %v)", g, err)
	}
	live := insertAppGrant(t, a.s, a.user, notes)
	if _, err := a.db.Raw.ExecContext(ctx, a.db.Rebind(`UPDATE oauth_app_installs SET state = 'consent_required', approved_origin = NULL,
		requested_permissions = NULL, granted_permissions = NULL, approval_id = NULL, approved_at = NULL, launcher_text = ''
		WHERE user_id = ? AND client_id = ?`), a.user.String(), notes.String()); err != nil {
		t.Fatal(err)
	}
	if g, err := a.s.GrantApp(ctx, live); err != nil || g.Current || g.Granted != "" || !g.Live {
		t.Fatalf("a grant of an install that requires consent = (%+v, %v)", g, err)
	}
}
