package model

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

func TestAccountKindsOrder(t *testing.T) {
	var got []AccountKind
	for _, k := range AccountKinds() {
		got = append(got, k.Key)
	}
	want := []AccountKind{KindNone, KindChecking, KindSavings, KindCreditCard}
	if len(got) != len(want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", got, want)
		}
	}
}

func TestLookupAccountKind(t *testing.T) {
	cases := []struct {
		kind  AccountKind
		rule  BalanceRule
		limit bool
		warns bool
	}{
		{KindNone, RuleFloor, false, true},
		{KindChecking, RuleFloor, true, true},
		{KindSavings, RuleNonNegative, false, true},
		{KindCreditCard, RuleFloor, true, false},
	}
	for _, c := range cases {
		info, ok := LookupAccountKind(c.kind)
		if !ok {
			t.Fatalf("%s not found", c.kind)
		}
		if info.Rule != c.rule || info.TakesLimit != c.limit || info.WarnsWithoutLimit != c.warns {
			t.Errorf("%s = %+v", c.kind, info)
		}
	}
	if _, ok := LookupAccountKind("tfsa"); ok {
		t.Error("tfsa must not be found")
	}
	if KindOrNone("tfsa").Key != KindNone {
		t.Error("unknown kind must fall back to none")
	}
}

func TestSetKindClearsLimitForKindWithoutLimit(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := &Account{Kind: KindCreditCard}
	limit := vo.NewDecimal("2000")
	if !a.SetKind(KindCreditCard, &limit, now) || a.NegativeLimit == nil {
		t.Fatal("limit not stored for credit_card")
	}
	if !a.SetKind(KindSavings, &limit, now) {
		t.Fatal("changed = false")
	}
	if a.NegativeLimit != nil {
		t.Fatalf("limit = %v, want nil", a.NegativeLimit)
	}
}

func TestSetKindNoChange(t *testing.T) {
	then := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := &Account{Kind: KindChecking, UpdatedAt: then}
	l1 := vo.NewDecimal("2000")
	a.SetKind(KindChecking, &l1, then)
	l2 := vo.NewDecimal("2000.00")
	if a.SetKind(KindChecking, &l2, then.Add(time.Hour)) {
		t.Fatal("changed = true for equal decimals")
	}
	if !a.UpdatedAt.Equal(then) {
		t.Fatal("UpdatedAt moved")
	}
}
