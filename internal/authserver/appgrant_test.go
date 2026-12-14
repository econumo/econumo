package authserver

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestGrantApp(t *testing.T) {
	n := newNotesFixture(t)
	g, err := n.s.GrantApp(ctx, n.grant)
	if err != nil || !g.ClientID.Equal(n.client) || g.AppOrigin != notesOrigin || g.Name != "Notes" {
		t.Fatalf("embeddable grant = (%+v, %v)", g, err)
	}

	const padOrigin = "https://pad.example.test"
	n.f.serve(padOrigin, notesManifest("Pad", model.TokenScopeRead, false), nil)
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
