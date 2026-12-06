package transaction_test

import (
	"context"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func requireTooLong(t *testing.T, err error) {
	t.Helper()
	ve, ok := errs.AsValidation(err)
	if !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != "description" || ve.Fields[0].Code != errs.CodeTooLong {
		t.Fatalf("want a single description too_long error, got %v", err)
	}
}

func TestDescriptionCap_CreateRefusesLongerNote(t *testing.T) {
	h := newHandEditFixture(t)
	long := strings.Repeat("я", model.DescriptionMaxRunes+1)
	_, err := h.svc.CreateTransaction(context.Background(), h.uid, model.CreateTransactionRequest{
		Id: vo.NewId().String(), Type: "expense", Amount: vo.NewFlexString("1"), AccountId: h.account,
		Date: "2024-04-01 00:00:00", Description: &long,
	})
	requireTooLong(t, err)
}

// A note stored before the cap (SQLite never limited it) must not lock the row:
// an edit that leaves the note alone saves, one that changes it is held to the cap.
func TestDescriptionCap_UpdateKeepsUnchangedLegacyNote(t *testing.T) {
	h := newHandEditFixture(t)
	req := h.create(t)
	legacy := strings.Repeat("n", model.DescriptionMaxRunes+500)
	if _, err := h.db.Raw.ExecContext(context.Background(),
		h.db.Rebind(`UPDATE transactions SET description = ? WHERE id = ?`), legacy, req.Id); err != nil {
		t.Fatalf("seed legacy note: %v", err)
	}

	req.Description = &legacy
	req.Amount = vo.NewFlexString("12.00")
	if _, err := h.svc.UpdateTransaction(context.Background(), h.uid, req); err != nil {
		t.Fatalf("an edit leaving the legacy note alone must save, got %v", err)
	}

	changed := legacy + "!"
	req.Description = &changed
	_, err := h.svc.UpdateTransaction(context.Background(), h.uid, req)
	requireTooLong(t, err)
}
