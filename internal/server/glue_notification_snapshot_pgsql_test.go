//go:build enginecompare

package server_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	categoryrepo "github.com/econumo/econumo/internal/category/repo"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	payeerepo "github.com/econumo/econumo/internal/payee/repo"
	recurringrepo "github.com/econumo/econumo/internal/recurring/repo"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// commitOnWindowRead commits a change from another connection right before
// the projection reads the window, after it read the opening balance.
type commitOnWindowRead struct {
	appnotification.TransactionFacts
	armed  bool
	commit func()
}

func (c *commitOnWindowRead) InWindow(ctx context.Context, accountID vo.Id, from, until time.Time) ([]appnotification.RealTx, error) {
	if c.armed {
		c.armed = false
		c.commit()
	}
	return c.TransactionFacts.InWindow(ctx, accountID, from, until)
}

// TestNotificationDispatch_ProjectsFromOneSnapshot redates a top-up from
// yesterday into today between the dispatcher's opening-balance read and its
// window read. Read in one snapshot, the top-up is counted once (in the
// opening balance) and the payment still needs 10; read in separate
// snapshots it would be counted twice and the warning resolved.
func TestNotificationDispatch_ProjectsFromOneSnapshot(t *testing.T) {
	e := newReconcileEnv(t)
	if e.db.Engine != "postgresql" {
		t.Skipf("engine is %q (run with DBTEST_ENGINE=pgsql)", e.db.Engine)
	}
	ctx := context.Background()
	user := vo.MustParseId(e.user)
	savings := e.f.Account(fixture.Account{UserID: e.user, Name: "Savings"})
	e.f.Transaction(fixture.Transaction{UserID: e.user, AccountID: e.acct, Type: 1, Amount: "50", SpentAt: "2026-12-01 09:00:00"})
	topUp := e.f.Transaction(fixture.Transaction{UserID: e.user, AccountID: e.acct, Type: 1, Amount: "20", SpentAt: "2026-12-04 09:00:00"})
	e.f.At(time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)).Transaction(fixture.Transaction{
		UserID: e.user, AccountID: e.acct, Type: 2, Amount: "80", SpentAt: "2026-12-07 00:00:00",
		AccountRecipientID: savings, AmountRecipient: "80",
	})
	bot := telegram.Bot{ID: 7, Username: "econumo_test_bot"}
	tg := notificationrepo.NewDestinationRepo(e.db.Engine, e.db.TX)
	if err := tg.ConnectDestination(ctx, model.Destination{ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, SenderInstanceID: strconv.FormatInt(bot.ID, 10), Address: strconv.FormatInt(501, 10), DisplayName: "me", ConnectedAt: storedDay(2026, 12, 1)}, nil); err != nil {
		t.Fatal(err)
	}
	e.reconcile(t, 10, 0)
	rows := e.reconcile(t, 10, 5)
	if len(rows) != 1 || rows[0].State != model.NotificationActive || rows[0].Needed.String() != "10" {
		t.Fatalf("rows = %+v", rows)
	}

	var schema string
	if err := e.db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	other, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	other.SetMaxOpenConns(1)
	if _, err := other.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatal(err)
	}

	accounts := accountrepo.NewRepo(e.db.Engine, e.db.TX)
	visible := visibleAccounts{e.acct: true, savings: true}
	names := server.NewNotificationNames(payeerepo.NewRepo(e.db.Engine, e.db.TX), categoryrepo.NewRepo(e.db.Engine, e.db.TX), accounts, visible)
	txs := &commitOnWindowRead{
		TransactionFacts: server.NewNotificationTransactions(transactionrepo.NewRepo(e.db.Engine, e.db.TX), names),
		armed:            true,
		commit: func() {
			if _, err := other.ExecContext(ctx, "UPDATE transactions SET spent_at = '2026-12-05 09:00:00' WHERE id = $1", topUp); err != nil {
				t.Errorf("redate: %v", err)
			}
		},
	}
	client := telegram.NewFake(bot)
	svc := appnotification.NewService(appnotification.Deps{
		Repo: e.repo, Destinations: tg,
		Users:        server.NewNotificationUsers(noSettings{}, userrepo.NewRepo(e.db.Engine, e.db.TX)),
		Accounts:     server.NewNotificationAccounts(accounts, visible, currencyrepo.New(e.db.Engine, e.db.TX)),
		Transactions: txs,
		Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(e.db.Engine, e.db.TX), accounts, names),
		Tx:           e.db.TX, TelegramAvailable: true, TelegramClient: client,
	})
	svc.SetBot(bot)
	if err := svc.DispatchOnce(ctx, model.ProviderTelegram, time.Date(2026, 12, 5, 10, 6, 0, 0, e.loc), appnotification.LeaseHold{Generation: 1, Fence: e.fence}); err != nil {
		t.Fatal(err)
	}
	if txs.armed {
		t.Fatal("the dispatcher never read the window")
	}
	sent := client.Sent()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "Add 10.00 USD") {
		t.Fatalf("sent = %+v, want one message needing 10.00", sent)
	}
}
