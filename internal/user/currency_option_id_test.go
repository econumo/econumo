package user_test

// The profile currency option STORES a currency id; the wire keeps showing
// the code (frozen contract) and currency_id is the stored truth.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const currencyOptUSD = "dffc2a06-6f29-4704-8575-31709adee926"

func storedCurrencyOption(t *testing.T, db *dbtest.DB, userID string) string {
	t.Helper()
	var v string
	if err := db.Raw.QueryRow(db.Rebind(`SELECT value FROM users_options WHERE user_id = ? AND name = 'currency'`), userID).Scan(&v); err != nil {
		t.Fatalf("read stored currency option: %v", err)
	}
	return v
}

func optionValue(t *testing.T, opts []model.OptionResult, name string) string {
	t.Helper()
	for _, o := range opts {
		if o.Name == name {
			if o.Value == nil {
				return ""
			}
			return *o.Value
		}
	}
	t.Fatalf("option %q missing", name)
	return ""
}

func TestProfileCurrency_StoredAsID_WireShowsCode(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newTrialSvc(t, db, 0)
	ctx := context.Background()

	res, err := svc.Register(ctx, model.RegisterRequest{
		Name: "Ida", Email: "ida@econumo.test", Password: "secretpass",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	// Registration seeds the RESOLVED default id, not the code.
	if got := storedCurrencyOption(t, db, res.User.Id); got != currencyOptUSD {
		t.Fatalf("stored option = %q, want the USD id %s", got, currencyOptUSD)
	}
	// The wire is frozen: code in the option + deprecated field; id separately.
	if res.User.Currency != "USD" {
		t.Fatalf("wire currency = %q, want USD", res.User.Currency)
	}
	if got := optionValue(t, res.User.Options, model.OptionCurrency); got != "USD" {
		t.Fatalf("wire option value = %q, want the CODE USD", got)
	}
	if got := optionValue(t, res.User.Options, model.OptionCurrencyID); got != currencyOptUSD {
		t.Fatalf("wire currency_id = %q, want %s", got, currencyOptUSD)
	}

	uid, err := vo.ParseId(res.User.Id)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, db)
	pts := f.Currency(fixture.Currency{Code: "PTS", Symbol: "p", UserID: res.User.Id, Rate: "10.00000000"})

	upd, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: "PTS"})
	if err != nil {
		t.Fatalf("UpdateCurrency: %v", err)
	}
	if got := storedCurrencyOption(t, db, res.User.Id); got != pts {
		t.Fatalf("stored option = %q, want the custom's id %s", got, pts)
	}
	if upd.User.Currency != "PTS" {
		t.Fatalf("wire currency = %q, want PTS", upd.User.Currency)
	}
	if got := optionValue(t, upd.User.Options, model.OptionCurrency); got != "PTS" {
		t.Fatalf("wire option value = %q, want the CODE PTS", got)
	}
	if got := optionValue(t, upd.User.Options, model.OptionCurrencyID); got != pts {
		t.Fatalf("wire currency_id = %q, want %s", got, pts)
	}
}

// Strict reads: a violated invariant (dangling stored id) is an ERROR, not a
// silent USD substitution — the migration guarantees the invariant, so a
// violation means real corruption that must surface.
func TestProfileCurrency_DanglingID_Errors(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newTrialSvc(t, db, 0)
	ctx := context.Background()

	res, err := svc.Register(ctx, model.RegisterRequest{
		Name: "Dan", Email: "dan@econumo.test", Password: "secretpass",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := db.Raw.Exec(db.Rebind(`UPDATE users_options SET value = 'ffffffff-0000-7000-8000-000000000bad' WHERE user_id = ? AND name = 'currency'`), res.User.Id); err != nil {
		t.Fatal(err)
	}
	uid, err := vo.ParseId(res.User.Id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateName(ctx, uid, model.UpdateNameRequest{Name: "Dan2"}); err == nil {
		t.Fatal("a dangling currency option id must surface as an error, not fall back to USD")
	}
}

// A global digital currency may carry a 4-letter code (DOGE), so it must be
// selectable as the display currency; 2 and 5 letters stay invalid.
func TestProfileCurrency_FourLetterGlobal(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newTrialSvc(t, db, 0)
	ctx := context.Background()

	res, err := svc.Register(ctx, model.RegisterRequest{
		Name: "Dora", Email: "dora@econumo.test", Password: "secretpass",
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	uid, err := vo.ParseId(res.User.Id)
	if err != nil {
		t.Fatal(err)
	}
	doge := fixture.New(t, db).Currency(fixture.Currency{Code: "DOGE", Symbol: "DOGE"})

	upd, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: "doge"})
	if err != nil {
		t.Fatalf("UpdateCurrency(doge): %v", err)
	}
	if upd.User.Currency != "DOGE" {
		t.Fatalf("wire currency = %q, want DOGE", upd.User.Currency)
	}
	if got := storedCurrencyOption(t, db, res.User.Id); got != doge {
		t.Fatalf("stored option = %q, want the DOGE id %s", got, doge)
	}

	for _, code := range []string{"US", "DOGEX"} {
		if _, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: code}); err == nil {
			t.Errorf("UpdateCurrency(%s): want a validation error", code)
		}
	}
}

// An upgraded user may hold a custom EUR next to the seeded global EUR. The code alone resolves to
// the custom, so a client that means the global sends its id, which wins over the code.
func TestUpdateCurrency_ByID(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newTrialSvc(t, db, 0)
	ctx := context.Background()
	reg := func(name, email string) (string, vo.Id) {
		res, err := svc.Register(ctx, model.RegisterRequest{Name: name, Email: email, Password: "secretpass"})
		if err != nil {
			t.Fatalf("Register: %v", err)
		}
		uid, err := vo.ParseId(res.User.Id)
		if err != nil {
			t.Fatal(err)
		}
		return res.User.Id, uid
	}
	id, uid := reg("Eva", "eva@econumo.test")
	otherID, _ := reg("Olaf", "olaf@econumo.test")
	f := fixture.New(t, db)
	ownEUR := f.Currency(fixture.Currency{Code: "EUR", Symbol: "e", UserID: id, Rate: "1.00000000"})
	foreign := f.Currency(fixture.Currency{Code: "PTS", Symbol: "p", UserID: otherID, Rate: "1.00000000"})
	var globalEUR string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&globalEUR); err != nil {
		t.Fatalf("global EUR: %v", err)
	}

	if _, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: "EUR"}); err != nil {
		t.Fatalf("UpdateCurrency(code): %v", err)
	}
	if got := storedCurrencyOption(t, db, id); got != ownEUR {
		t.Fatalf("code only: stored %q, want the own EUR %s", got, ownEUR)
	}

	upd, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: "EUR", CurrencyID: globalEUR})
	if err != nil {
		t.Fatalf("UpdateCurrency(id): %v", err)
	}
	if got := storedCurrencyOption(t, db, id); got != globalEUR {
		t.Fatalf("by id: stored %q, want the global EUR %s", got, globalEUR)
	}
	if upd.User.Currency != "EUR" {
		t.Fatalf("wire currency = %q, want EUR", upd.User.Currency)
	}

	if _, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{CurrencyID: strings.ToUpper(ownEUR)}); err != nil {
		t.Fatalf("UpdateCurrency(uppercase id): %v", err)
	}
	if got := storedCurrencyOption(t, db, id); got != ownEUR {
		t.Fatalf("uppercase id: stored %q, want the canonical %s", got, ownEUR)
	}
	if _, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{CurrencyID: globalEUR}); err != nil {
		t.Fatalf("UpdateCurrency(id): %v", err)
	}

	for _, bad := range []string{foreign, "ffffffff-0000-7000-8000-000000000bad", "not-an-id"} {
		_, err := svc.UpdateCurrency(ctx, uid, model.UpdateCurrencyRequest{Currency: "PTS", CurrencyID: bad})
		var ve *errs.ValidationError
		if !errors.As(err, &ve) || len(ve.Fields) != 1 || ve.Fields[0].Key != "currencyId" {
			t.Errorf("UpdateCurrency(%s) err = %v, want a currencyId field error", bad, err)
		}
	}
	if got := storedCurrencyOption(t, db, id); got != globalEUR {
		t.Fatalf("a refused id changed the stored option to %q", got)
	}
}
