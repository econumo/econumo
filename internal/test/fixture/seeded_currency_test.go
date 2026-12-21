package fixture_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type fatalRecorder struct {
	testing.TB
	msg string
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.msg = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func TestBuilder_RefusesToReplaceAReferencedSeededCurrency(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	var eur string
	if err := db.Raw.QueryRowContext(context.Background(),
		`SELECT CAST(id AS TEXT) FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&eur); err != nil {
		t.Fatal(err)
	}
	user := f.User(fixture.User{})
	f.Account(fixture.Account{UserID: user, CurrencyID: eur})

	rec := &fatalRecorder{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.New(rec, db).Currency(fixture.Currency{Code: "EUR", Symbol: "E"})
	}()
	<-done
	if !strings.Contains(rec.msg, eur) || !strings.Contains(rec.msg, "accounts.currency_id") {
		t.Fatalf("fatal message %q, want the seeded id and accounts.currency_id", rec.msg)
	}
	var n int
	if err := db.Raw.QueryRowContext(context.Background(), db.Rebind(`SELECT COUNT(*) FROM accounts WHERE currency_id = ?`), eur).Scan(&n); err != nil || n != 1 {
		t.Fatalf("account on the seeded EUR: %d rows, %v", n, err)
	}
}
