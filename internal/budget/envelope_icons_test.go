package budget_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

type createdEnvelope struct{ owner, budget, id vo.Id }

type recordingEnvelopeIcons struct{ got []createdEnvelope }

func (r *recordingEnvelopeIcons) EnvelopeCreated(_ context.Context, ownerID, budgetID, id vo.Id) {
	r.got = append(r.got, createdEnvelope{ownerID, budgetID, id})
}

func TestCreateEnvelope_ReportsOnlyThePlaceholder(t *testing.T) {
	h := newReportHarness(t)
	partner := h.f.User(fixture.User{Name: "Partner", Email: "partner@networth.test"})
	b := h.budget(t, "2026-01-01 00:00:00", h.acct)
	h.f.BudgetAccess(b, partner, int(model.BudgetRoleAdmin), true)
	rec := &recordingEnvelopeIcons{}
	h.svc.SetCreatedIcons(rec)

	placeholder := "019a0000-0000-7000-8000-0000000000e1"
	picked := "019a0000-0000-7000-8000-0000000000e2"
	for id, icon := range map[string]string{placeholder: model.PlaceholderIcon, picked: "home"} {
		if _, err := h.svc.CreateEnvelope(h.ctx, vo.MustParseId(partner), model.CreateEnvelopeRequest{
			BudgetId: b, Id: id, Name: "Envelope " + icon, Icon: icon, CurrencyId: fixture.USD,
		}); err != nil {
			t.Fatal(err)
		}
	}
	want := createdEnvelope{vo.MustParseId(h.user), vo.MustParseId(b), vo.MustParseId(placeholder)}
	if len(rec.got) != 1 || rec.got[0] != want {
		t.Fatalf("reported %+v, want only %+v (the budget owner)", rec.got, want)
	}
}

func TestReplaceEnvelopeIcon_OnlyWhileStillFrom(t *testing.T) {
	h := newReportHarness(t)
	b := h.budget(t, "2026-01-01 00:00:00", h.acct)
	env := h.f.BudgetEnvelope(fixture.BudgetEnvelope{BudgetID: b, Name: "Food", Icon: model.PlaceholderIcon})
	other := h.f.User(fixture.User{Name: "Stranger", Email: "stranger@networth.test"})
	me, bid, eid := vo.MustParseId(h.user), vo.MustParseId(b), vo.MustParseId(env)

	list, err := h.svc.EnvelopeIcons(h.ctx, me, bid)
	if err != nil || len(list) != 1 || list[0].ID != eid || list[0].Icon != model.PlaceholderIcon || list[0].Name != "Food" {
		t.Fatalf("list = %+v, err = %v", list, err)
	}
	if _, err := h.svc.EnvelopeIcons(h.ctx, vo.MustParseId(other), bid); err == nil {
		t.Fatal("a stranger must not read the envelopes")
	}
	if ok, err := h.svc.ReplaceEnvelopeIcon(h.ctx, me, bid, eid, "star", "restaurant"); err != nil || ok {
		t.Fatalf("stale from: ok = %v, err = %v", ok, err)
	}
	if ok, err := h.svc.ReplaceEnvelopeIcon(h.ctx, vo.MustParseId(other), bid, eid, model.PlaceholderIcon, "restaurant"); err == nil || ok {
		t.Fatalf("stranger: ok = %v, err = %v", ok, err)
	}
	if ok, err := h.svc.ReplaceEnvelopeIcon(h.ctx, me, bid, eid, model.PlaceholderIcon, "restaurant"); err != nil || !ok {
		t.Fatalf("replace: ok = %v, err = %v", ok, err)
	}
	var icon string
	if err := h.tdb.Raw.QueryRowContext(h.ctx, h.tdb.Rebind("SELECT icon FROM budgets_envelopes WHERE id = ?"), env).Scan(&icon); err != nil || icon != "restaurant" {
		t.Fatalf("icon = %q, err = %v", icon, err)
	}
}
