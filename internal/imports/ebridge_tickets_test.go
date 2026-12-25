package imports_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const conn0 = ebSource + ".0"

type sentTicket struct{ provider, connection, ticket string }

func (h *harness) at(f *fakeEBridges, at time.Time) {
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, nil, h.db.TX, clock{at}, imports.DefaultMatcherConfig())
	h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
}

func ticketed(connection, ticket string) imports.EBridgeAnswer {
	a := bankAnswer(time.Time{})
	a.Connection, a.Ticket = connection, ticket
	return a
}

func (h *harness) tickets(t *testing.T) (n int) {
	t.Helper()
	if err := h.db.Raw.QueryRow("SELECT COUNT(*) FROM import_bridge_tickets").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ticketHarness has one connection with a ticket.
func ticketHarness(t *testing.T) (*harness, *fakeEBridges) {
	t.Helper()
	h, f := ebridgeHarness(t, "l1")
	if err := h.repo.UpsertEBridge(context.Background(), model.EBridge{ID: "example", Name: "Example", Address: "http://b:1", Secret: "s"}, now); err != nil {
		t.Fatal(err)
	}
	f.answers(ticketed("v1.one", "t1"))
	relay(t, h)
	return h, f
}

func (h *harness) pass(t *testing.T) {
	t.Helper()
	if err := h.svc.EndBridgeConnections(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBridgeTickets_EveryEndIsTold(t *testing.T) {
	ctx, user, id := context.Background(), vo.MustParseId(userA), vo.MustParseId(ebSource)
	for name, end := range map[string]func(*testing.T, *harness, *fakeEBridges){
		"sign out": func(t *testing.T, h *harness, _ *fakeEBridges) {
			must(h.svc.SignOutBridge(ctx, user, model.SignOutBridgeRequest{SourceId: ebSource}))
		},
		"disconnect": func(t *testing.T, h *harness, _ *fakeEBridges) {
			must(h.svc.DeleteSource(ctx, user, model.DeleteImportSourceRequest{Id: ebSource}))
		},
		"a new passphrase": func(t *testing.T, h *harness, _ *fakeEBridges) {
			one := int64(1)
			must(h.svc.SetCredentialKey(ctx, user, model.SetImportCredentialKeyRequest{WrappedDataKey: "new", Kdf: "{}", Replaces: &one}))
		},
		"sign_in_again": func(t *testing.T, h *harness, f *fakeEBridges) {
			f.answers(imports.EBridgeAnswer{Error: "sign_in_again"})
			relay(t, h)
		},
		"the user is deleted": func(t *testing.T, h *harness, _ *fakeEBridges) {
			if err := h.repo.DeleteSource(ctx, id); err != nil {
				t.Fatal(err)
			}
		},
		"the bridge is removed": func(t *testing.T, h *harness, _ *fakeEBridges) {
			must(h.repo.RemoveEBridge(ctx, "example", now))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, f := ticketHarness(t)
			h.pass(t)
			if len(f.ended) != 0 {
				t.Fatalf("a connection in use was ended: %v", f.ended)
			}
			end(t, h, f)
			h.pass(t)
			h.pass(t)
			if want := []sentTicket{{cityBank, conn0, "t1"}}; !reflect.DeepEqual(f.ended, want) || h.tickets(t) != 0 {
				t.Fatalf("ended %v, %d left", f.ended, h.tickets(t))
			}
		})
	}
}

func TestBridgeTickets_ANewOneReplacesTheOld(t *testing.T) {
	h, f := ticketHarness(t)
	f.answers(ticketed("v1.two", "t2"), ticketed("v1.three", ""))
	relay(t, h)
	relay(t, h)
	must(h.svc.SignOutBridge(context.Background(), vo.MustParseId(userA), model.SignOutBridgeRequest{SourceId: ebSource}))
	h.pass(t)
	if want := []sentTicket{{cityBank, conn0, "t2"}}; !reflect.DeepEqual(f.ended, want) {
		t.Fatalf("ended %v", f.ended)
	}
}

// The user signed out while the bridge was making a connection at the bank.
func TestBridgeTickets_ALateAnswerIsEnded(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		must(h.svc.SignOutBridge(context.Background(), vo.MustParseId(userA), model.SignOutBridgeRequest{SourceId: ebSource}))
		return ticketed("v1.late", "late"), nil
	}
	if _, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq()); err == nil {
		t.Fatal("the answer was used")
	}
	if c, _ := stored(t, h); c != "" {
		t.Fatalf("stored %q", c)
	}
	h.pass(t)
	if want := []sentTicket{{cityBank, conn0, "late"}}; !reflect.DeepEqual(f.ended, want) {
		t.Fatalf("ended %v", f.ended)
	}
}

func TestBridgeTickets_TriedUntilTheBridgeConfirms(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		pauses []time.Duration
	}{
		"down":       {errors.New("down"), []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour, 24 * time.Hour}},
		"unreadable": {imports.ErrTicketRefused, []time.Duration{24 * time.Hour, 24 * time.Hour}},
	} {
		t.Run(name, func(t *testing.T) {
			h, f := ticketHarness(t)
			must(h.svc.SignOutBridge(context.Background(), vo.MustParseId(userA), model.SignOutBridgeRequest{SourceId: ebSource}))
			f.disconnect = tc.err
			h.pass(t)
			at := now
			for i, pause := range tc.pauses {
				h.at(f, at.Add(pause-time.Second))
				h.pass(t)
				if len(f.ended) != i+1 {
					t.Fatalf("pause %d: sent %d times too early", i, len(f.ended))
				}
				at = at.Add(pause)
				h.at(f, at)
				h.pass(t)
				if len(f.ended) != i+2 {
					t.Fatalf("pause %d: sent %d times", i, len(f.ended))
				}
			}
			f.disconnect = nil
			h.at(f, at.Add(24*time.Hour))
			h.pass(t)
			if h.tickets(t) != 0 {
				t.Fatal("a confirmed ticket was kept")
			}
		})
	}
}

func TestBridgeTickets_TwoPassesSendOnce(t *testing.T) {
	h, f := ticketHarness(t)
	must(h.svc.SignOutBridge(context.Background(), vo.MustParseId(userA), model.SignOutBridgeRequest{SourceId: ebSource}))
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { h.pass(t) })
	}
	wg.Wait()
	if len(f.ended) != 1 {
		t.Fatalf("sent %d times", len(f.ended))
	}
}

func TestBridgeTickets_AnUnfinishedSignInIsForgottenAfterADay(t *testing.T) {
	h, f := ticketHarness(t)
	ctx, user := context.Background(), vo.MustParseId(userA)
	start := must(h.svc.StartBridgeConnection(ctx, user, model.StartBridgeConnectionRequest{Provider: cityBank}))
	f.answers(imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q", Text: "Wait"}, Connection: "v1.half", Ticket: "half"})
	relay(t, h, balances, func(r *model.CallBridgeRequest) { r.SourceId, r.ConnectionId = start.SourceId, start.ConnectionId })
	exists := func() bool {
		_, err := h.repo.GetSource(ctx, vo.MustParseId(start.SourceId))
		return err == nil
	}
	h.at(f, now.Add(24*time.Hour-time.Second))
	h.pass(t)
	if !exists() || len(f.ended) != 0 {
		t.Fatalf("within the day: %v, ended %v", exists(), f.ended)
	}
	h.at(f, now.Add(24*time.Hour+time.Second))
	h.pass(t)
	if want := []sentTicket{{cityBank, start.ConnectionId, "half"}}; exists() || !reflect.DeepEqual(f.ended, want) {
		t.Fatalf("after a day: %v, ended %v", exists(), f.ended)
	}
	if ebRow(t, h) == nil || h.tickets(t) != 1 {
		t.Fatal("the finished one is gone")
	}
}

func TestBridgeTickets_AnUnfinishedNewSignInIsEndedAfterADay(t *testing.T) {
	h, f := ticketHarness(t)
	ctx, user := context.Background(), vo.MustParseId(userA)
	must(h.svc.SignOutBridge(ctx, user, model.SignOutBridgeRequest{SourceId: ebSource}))
	h.pass(t)
	h.at(f, now.Add(48*time.Hour))
	h.pass(t)
	if ebRow(t, h).ConnectionNumber != 1 {
		t.Fatal("a signed out source has nothing to end")
	}
	start := must(h.svc.StartBridgeConnection(ctx, user, model.StartBridgeConnectionRequest{Provider: cityBank, SourceId: ebSource}))
	f.answers(imports.EBridgeAnswer{Ask: &model.EBridgeQuestion{ID: "q", Text: "Wait"}, Connection: "v1.half", Ticket: "half"})
	relay(t, h, balances, func(r *model.CallBridgeRequest) { r.ConnectionId = start.ConnectionId })
	f.ended = nil
	h.at(f, now.Add(72*time.Hour-time.Second))
	h.pass(t)
	if len(f.ended) != 0 {
		t.Fatalf("within the day: ended %v", f.ended)
	}
	h.at(f, now.Add(72*time.Hour+time.Second))
	h.pass(t)
	if want := []sentTicket{{cityBank, start.ConnectionId, "half"}}; !reflect.DeepEqual(f.ended, want) || !ebRow(t, h).Connected {
		t.Fatalf("after a day: ended %v, source %+v", f.ended, ebRow(t, h))
	}
}

func TestBridgeTickets_ARemovedBridgeKeepsItsSecretUntilTheLast(t *testing.T) {
	h, f := ticketHarness(t)
	ctx := context.Background()
	must(h.repo.RemoveEBridge(ctx, "example", now))
	f.disconnect = errors.New("down")
	secret := func() (s string) {
		t.Helper()
		if err := h.db.Raw.QueryRow("SELECT secret FROM import_bridges").Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	h.pass(t)
	if secret() != "s" || ebRow(t, h).ConnectionNumber != 1 {
		t.Fatalf("secret %q, source %+v", secret(), ebRow(t, h))
	}
	left := must(h.repo.ListEBridgeTicketCounts(ctx))
	if len(left) != 1 || left[0].Provider != cityBank || left[0].Count != 1 {
		t.Fatalf("left = %+v", left)
	}
	f.disconnect = nil
	h.at(f, now.Add(time.Hour))
	h.pass(t)
	if secret() != "" || h.tickets(t) != 0 {
		t.Fatalf("secret %q, %d tickets", secret(), h.tickets(t))
	}
}
