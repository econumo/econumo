package model

import (
	"testing"
	"time"
)

var (
	ta0 = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	ta1 = time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)
)

func newAcct(t *testing.T) *Account {
	return NewAccount(
		mustID(t, "11111111-1111-1111-1111-111111111111"),
		mustID(t, "22222222-2222-2222-2222-222222222222"),
		mustID(t, "33333333-3333-3333-3333-333333333333"),
		"Cash", "wallet", ta0)
}

func TestNewAccount_KindNone(t *testing.T) {
	a := newAcct(t)
	if a.Kind != KindNone {
		t.Fatalf("new account kind=%q want none", a.Kind)
	}
	if a.IsDeleted {
		t.Fatal("new account must not be deleted")
	}
}

func TestAccount_Delete_OnlyBumpsOnChange(t *testing.T) {
	a := newAcct(t)
	a.Delete(ta1)
	if !a.IsDeleted || !a.UpdatedAt.Equal(ta1) {
		t.Fatalf("delete: deleted=%v updatedAt=%v", a.IsDeleted, a.UpdatedAt)
	}
	// second delete is a no-op.
	a.Delete(time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC))
	if !a.UpdatedAt.Equal(ta1) {
		t.Fatalf("re-delete bumped updatedAt to %v", a.UpdatedAt)
	}
}

func TestAccount_UpdateCurrency_OnlyBumpsOnChange(t *testing.T) {
	a := newAcct(t)
	same := mustID(t, "33333333-3333-3333-3333-333333333333")
	other := mustID(t, "44444444-4444-4444-4444-444444444444")
	a.UpdateCurrency(same, ta1)
	if !a.UpdatedAt.Equal(ta0) {
		t.Fatal("same-currency update bumped updatedAt")
	}
	a.UpdateCurrency(other, ta1)
	if !a.CurrencyID.Equal(other) || !a.UpdatedAt.Equal(ta1) {
		t.Fatalf("currency change: %v / %v", a.CurrencyID, a.UpdatedAt)
	}
}

func TestAccount_UpdateIcon_OnlyBumpsOnChange(t *testing.T) {
	a := newAcct(t)
	a.UpdateIcon("wallet", ta1)
	if !a.UpdatedAt.Equal(ta0) {
		t.Fatal("same-icon update bumped updatedAt")
	}
	a.UpdateIcon("bank", ta1)
	if a.Icon != "bank" || !a.UpdatedAt.Equal(ta1) {
		t.Fatalf("icon change: %q / %v", a.Icon, a.UpdatedAt)
	}
}
