package repo_test

import (
	"context"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func limitOf(s string) *vo.DecimalNumber {
	d := vo.NewDecimal(s)
	return &d
}

func kindAccount(name string, kind model.AccountKind, limit *vo.DecimalNumber) *model.Account {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	return &model.Account{
		ID: vo.MustParseId(acctCash), UserID: vo.MustParseId(userA), CurrencyID: vo.MustParseId(usdID),
		Name: name, Kind: kind, NegativeLimit: limit, Icon: "wallet", CreatedAt: now, UpdatedAt: now,
	}
}

func wantKind(t *testing.T, label string, a *model.Account, kind model.AccountKind, limit string) {
	t.Helper()
	if a.Kind != kind {
		t.Errorf("%s: kind = %q, want %q", label, a.Kind, kind)
	}
	switch {
	case limit == "" && a.NegativeLimit != nil:
		t.Errorf("%s: limit = %s, want none", label, a.NegativeLimit)
	case limit != "" && a.NegativeLimit == nil:
		t.Errorf("%s: limit = none, want %s", label, limit)
	case limit != "" && a.NegativeLimit.String() != limit:
		t.Errorf("%s: limit = %s, want %s", label, a.NegativeLimit, limit)
	}
}

func getAccount(t *testing.T, repo *accountrepo.Repo) *model.Account {
	t.Helper()
	a, err := repo.GetByID(context.Background(), vo.MustParseId(acctCash))
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return a
}

func TestAccountKindRoundTrip(t *testing.T) {
	repo, db, f := newAccountRepo(t)
	ctx := context.Background()
	seedUser(t, f, userA, "A")

	if err := repo.Save(ctx, kindAccount("Card", model.KindCreditCard, limitOf("1000.125"))); err != nil {
		t.Fatalf("Save: %v", err)
	}
	wantKind(t, "GetByID", getAccount(t, repo), model.KindCreditCard, "1000.125")

	watched, err := repo.ListWatched(ctx, vo.MustParseId(userA))
	if err != nil || len(watched) != 1 {
		t.Fatalf("ListWatched = %d accounts, err %v; want 1", len(watched), err)
	}
	wantKind(t, "ListWatched", watched[0], model.KindCreditCard, "1000.125")

	var typ int
	if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT type FROM accounts WHERE id = ?`), acctCash).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	if typ != 0 {
		t.Fatalf("type = %d, want 0", typ)
	}
}

// Save is the account's general write; a copy loaded before a kind change
// must not bring the old kind back.
func TestUpsertDoesNotOverwriteKind(t *testing.T) {
	repo, _, f := newAccountRepo(t)
	ctx := context.Background()
	seedUser(t, f, userA, "A")

	if err := repo.Save(ctx, kindAccount("Card", model.KindCreditCard, limitOf("500"))); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := repo.SaveKind(ctx, kindAccount("Card", model.KindChecking, limitOf("50"))); err != nil {
		t.Fatalf("SaveKind: %v", err)
	}
	if err := repo.Save(ctx, kindAccount("Renamed", model.KindCreditCard, limitOf("500"))); err != nil {
		t.Fatalf("Save stale copy: %v", err)
	}
	got := getAccount(t, repo)
	if got.Name != "Renamed" {
		t.Errorf("name = %q, want Renamed", got.Name)
	}
	wantKind(t, "after stale Save", got, model.KindChecking, "50")
}

func TestSaveKindClears(t *testing.T) {
	repo, db, f := newAccountRepo(t)
	ctx := context.Background()
	seedUser(t, f, userA, "A")

	if err := repo.Save(ctx, kindAccount("Card", model.KindCreditCard, limitOf("500"))); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := repo.SaveKind(ctx, kindAccount("Card", model.KindSavings, nil)); err != nil {
		t.Fatalf("SaveKind: %v", err)
	}
	wantKind(t, "after clearing", getAccount(t, repo), model.KindSavings, "")

	var n int
	if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT COUNT(*) FROM accounts WHERE id = ? AND negative_limit IS NULL`), acctCash).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatal("negative_limit is not NULL")
	}
}
