package authserver

import (
	"testing"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestGrantApp(t *testing.T) {
	n := newNotesFixture(t)
	client, origin, err := n.s.GrantApp(ctx, n.grant)
	if err != nil || !client.Equal(n.client) || origin != notesOrigin {
		t.Fatalf("embeddable grant = (%v, %q, %v)", client, origin, err)
	}

	plain, _, err := n.s.RegisterGlobalApp(ctx, "Plain", []string{appCallback}, true)
	if err != nil {
		t.Fatal(err)
	}
	plainGrant := insertGrant(t, n.s, n.user, plain.ID, n.clock.Now(), nil)
	client, origin, err = n.s.GrantApp(ctx, plainGrant)
	if err != nil || !client.Equal(plain.ID) || origin != "" {
		t.Fatalf("plain grant = (%v, %q, %v)", client, origin, err)
	}

	if _, _, err := n.s.GrantApp(ctx, vo.NewId()); err == nil {
		t.Fatal("an unknown grant must fail")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("want NotFound, got %v", err)
	}
}
