package repo_test

import (
	"context"
	"math"
	"strconv"
	"testing"
	"time"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	usdID = "dffc2a06-6f29-4704-8575-31709adee926" // seeded by the baseline migration
	userA = "0a000000-0000-0000-0000-000000000001"
	acct1 = "0a000000-0000-0000-0000-0000000000a1"
)

var fixedTime = time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)

func setup(t *testing.T) (*importsrepo.Repo, *dbtest.DB) {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Email: "a@example.test", Name: "A"})
	f.Account(fixture.Account{ID: acct1, UserID: userA, CurrencyID: usdID, Name: "Card"})
	return importsrepo.NewRepo(db.Engine, db.TX), db
}

func newSource(id string) *model.ImportSource {
	return &model.ImportSource{
		ID: vo.MustParseId(id), UserID: vo.MustParseId(userA), Provider: model.ImportProviderAppleWallet,
		Name: "iPhone", Status: model.ImportSourceStatusActive, CreatedAt: fixedTime, UpdatedAt: fixedTime,
	}
}

func TestRepo_SourceRoundTrip(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatalf("InsertSource: %v", err)
	}
	got, err := repo.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if got.Provider != model.ImportProviderAppleWallet || got.Name != "iPhone" || got.CredentialCiphertext != nil || got.LastSyncedAt != nil || !got.CreatedAt.Equal(fixedTime) {
		t.Errorf("round-trip mismatch: %+v", got)
	}
	if _, err := repo.GetSource(ctx, vo.NewId()); err == nil {
		t.Fatal("GetSource(miss) must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("GetSource(miss) = %T, want NotFound", err)
	}
}

func TestRepo_EventInboxDedupes(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	ev := &model.ImportEvent{
		ID: vo.NewId(), SourceID: src.ID, Payload: `{"amount":"4.50"}`, PayloadHash: "h1",
		Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime,
	}
	if inserted, err := repo.InsertEvent(ctx, ev); err != nil || !inserted {
		t.Fatalf("first InsertEvent = %v, %v; want inserted", inserted, err)
	}
	dup := &model.ImportEvent{
		ID: vo.NewId(), SourceID: src.ID, Payload: `{"amount":"4.50"}`, PayloadHash: "h1",
		Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime.Add(time.Minute),
	}
	if inserted, err := repo.InsertEvent(ctx, dup); err != nil || inserted {
		t.Fatalf("duplicate InsertEvent = %v, %v; want not inserted, no error", inserted, err)
	}
	// Same hash on ANOTHER source is a different inbox.
	src2 := newSource("0c000000-0000-0000-0000-000000000002")
	if err := repo.InsertSource(ctx, src2); err != nil {
		t.Fatal(err)
	}
	other := &model.ImportEvent{ID: vo.NewId(), SourceID: src2.ID, Payload: "x", PayloadHash: "h1",
		Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime}
	if inserted, err := repo.InsertEvent(ctx, other); err != nil || !inserted {
		t.Fatalf("other-source InsertEvent = %v, %v; want inserted", inserted, err)
	}

	msg := "bad json"
	if err := repo.UpdateEventStatus(ctx, ev.ID, model.ImportEventStatusFailed, &msg); err != nil {
		t.Fatalf("UpdateEventStatus: %v", err)
	}
	got, err := repo.GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if got.Status != model.ImportEventStatusFailed || got.ParseError == nil || *got.ParseError != msg || got.RunID != nil {
		t.Errorf("event after update: %+v", got)
	}
}

func TestRepo_SourceDeleteCascadesEvents(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	ev := &model.ImportEvent{ID: vo.NewId(), SourceID: src.ID, Payload: "p", PayloadHash: "h",
		Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime}
	if _, err := repo.InsertEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM import_sources WHERE id = ?"), src.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetEvent(ctx, ev.ID); err == nil {
		t.Fatal("event must cascade with its source")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("cascaded GetEvent = %T, want NotFound", err)
	}
}

// external_amount is NUMERIC(19,8) NOT NULL; omitting ExternalAmount must not
// leave the column empty (SQLite would accept "" but PostgreSQL rejects it as
// invalid numeric input).
func TestFixture_ImportTransactionLinkDefaultsExternalAmount(t *testing.T) {
	_, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA})
	linkID := f.ImportTransactionLink(fixture.ImportTransactionLink{
		SourceID:              srcID,
		ExternalAccountID:     "ext-acct-1",
		ExternalTransactionID: "ext-txn-1",
	})

	var amount string
	row := db.Raw.QueryRowContext(ctx, db.Rebind("SELECT external_amount FROM import_transaction_links WHERE id = ?"), linkID)
	if err := row.Scan(&amount); err != nil {
		t.Fatalf("scan external_amount: %v", err)
	}
	if vo.NewDecimal(amount).String() != vo.NewDecimal("0").String() {
		t.Errorf("external_amount default = %q, want normalized 0", amount)
	}
}

func newLink(srcID string, extTx string, txID *vo.Id, status string) *model.ImportTransactionLink {
	return &model.ImportTransactionLink{
		ID: vo.NewId(), SourceID: vo.MustParseId(srcID), ExternalAccountID: "card-1", ExternalTransactionID: extTx,
		TransactionID: txID, Status: status, ExternalPayee: "COFFEE SHOP", ExternalDescription: "coffee",
		ExternalAmount: "4.50000000", ExternalPostedAt: fixedTime, ImportedAt: fixedTime,
	}
}

func TestRepo_SourceHistoryLargeOffsetsDoNotWrap(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("offsets above int32 require a 64-bit int")
	}
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertLink(ctx, newLink(src.ID.String(), "ext-1", nil, model.ImportLinkStatusQueued)); err != nil {
		t.Fatal(err)
	}
	rows, err := repo.ListLinksBySourcePage(ctx, src.ID, 51, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("offset 0: got %d rows, %v; want 1 row", len(rows), err)
	}
	for _, offset := range []int64{math.MaxInt32, math.MaxInt32 + 1, 1 << 32, math.MaxInt64} {
		t.Run(strconv.FormatInt(offset, 10), func(t *testing.T) {
			rows, err := repo.ListLinksBySourcePage(ctx, src.ID, 51, int(offset))
			if err != nil || len(rows) != 0 {
				t.Fatalf("offset %d: got %d rows, %v; want an empty page", offset, len(rows), err)
			}
		})
	}
}

func TestRepo_RunRoundTrip(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	run := &model.ImportRun{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), SourceID: src.ID, Provider: model.ImportProviderAppleWallet,
		Params: "{}", Status: model.ImportRunStatusRunning, StartedAt: fixedTime,
	}
	if err := repo.InsertRun(ctx, run); err != nil {
		t.Fatalf("InsertRun: %v", err)
	}
	fin := fixedTime.Add(2 * time.Second)
	run.Status, run.ImportedCount, run.MatchedCount, run.SkippedCount, run.FailedCount, run.FinishedAt = model.ImportRunStatusCompleted, 3, 1, 2, 0, &fin
	if err := repo.UpdateRun(ctx, run); err != nil {
		t.Fatalf("UpdateRun: %v", err)
	}
	got, err := repo.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.Status != model.ImportRunStatusCompleted || got.ImportedCount != 3 || got.MatchedCount != 1 || got.SkippedCount != 2 || got.FailedCount != 0 ||
		got.FinishedAt == nil || !got.FinishedAt.Equal(fin) || got.Params != "{}" {
		t.Errorf("run after update: %+v", got)
	}
	if _, err := repo.GetRun(ctx, vo.NewId()); err == nil {
		t.Fatal("GetRun(miss) must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("GetRun(miss) = %T, want NotFound", err)
	}
}

func TestRepo_RunRoundTripStage3Columns(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000031")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	run := &model.ImportRun{
		ID: vo.NewId(), UserID: src.UserID, SourceID: src.ID, Provider: src.Provider, Params: `{"startDate":"2026-08-01","endDate":"2026-08-20"}`,
		Status: model.ImportRunStatusRunning, StartedAt: fixedTime,
	}
	if err := repo.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	// an unset Trigger persists as the manual default and errors read back as an empty, non-nil slice
	if got.Trigger != model.ImportRunTriggerManual || got.Errors == nil || len(got.Errors) != 0 {
		t.Fatalf("fresh run: trigger=%q errors=%#v", got.Trigger, got.Errors)
	}
	run.Status = model.ImportRunStatusPartial
	run.QueuedCount, run.AmountsUpdatedCount = 2, 1
	run.Errors = []model.ImportRunError{{ExternalAccountId: "acc-1", Message: "boom"}}
	finished := fixedTime.Add(time.Minute)
	run.FinishedAt = &finished
	if err := repo.UpdateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	got, err = repo.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != model.ImportRunStatusPartial || got.QueuedCount != 2 || got.AmountsUpdatedCount != 1 ||
		len(got.Errors) != 1 || got.Errors[0].ExternalAccountId != "acc-1" || got.Errors[0].Message != "boom" {
		t.Fatalf("round trip lost data: %+v", got)
	}
}

func TestRepo_LinkLedger(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	txID := vo.MustParseId(f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Type: 0, Amount: "4.50000000", Description: "coffee"}))

	l := newLink(srcID, "ext-1", &txID, model.ImportLinkStatusLinked)
	if err := repo.InsertLink(ctx, l); err != nil {
		t.Fatalf("InsertLink: %v", err)
	}
	// Same external key twice is a ledger bug, not an upsert.
	if err := repo.InsertLink(ctx, newLink(srcID, "ext-1", &txID, model.ImportLinkStatusLinked)); err == nil {
		t.Fatal("duplicate external key must fail")
	}

	got, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-1")
	if err != nil {
		t.Fatalf("GetLinkByExternalKey: %v", err)
	}
	if got.TransactionID == nil || !got.TransactionID.Equal(txID) || vo.NewDecimal(got.ExternalAmount).String() != vo.NewDecimal("4.5").String() || !got.ExternalPostedAt.Equal(fixedTime) || !got.IsSeen() {
		t.Errorf("link mismatch: %+v", got)
	}
	if _, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-nope"); err == nil {
		t.Fatal("miss must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("miss = %T, want NotFound", err)
	}

	byTx, err := repo.ListLinksByTransaction(ctx, txID)
	if err != nil || len(byTx) != 1 || !byTx[0].ID.Equal(l.ID) {
		t.Fatalf("ListLinksByTransaction = %+v, %v; want the one link", byTx, err)
	}
}

// The regression this feature exists to prevent: deleting an imported
// transaction must NOT make the next sync re-create it. The FK is SET NULL,
// so the ledger row survives as a tombstone that still counts as seen.
func TestRepo_DeletedTransactionLeavesTombstone(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	txID := vo.MustParseId(f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Type: 0, Amount: "4.50000000", Description: "coffee"}))
	if err := repo.InsertLink(ctx, newLink(srcID, "ext-1", &txID, model.ImportLinkStatusLinked)); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM transactions WHERE id = ?"), txID.String()); err != nil {
		t.Fatalf("delete transaction: %v", err)
	}

	got, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-1")
	if err != nil {
		t.Fatalf("ledger row must survive the transaction delete: %v", err)
	}
	if got.TransactionID != nil || got.Status != model.ImportLinkStatusLinked || !got.IsTombstone() || !got.IsSeen() {
		t.Errorf("tombstone mismatch: %+v", got)
	}
	if rows, err := repo.ListLinksByTransaction(ctx, txID); err != nil || len(rows) != 0 {
		t.Errorf("ListLinksByTransaction(deleted) = %d rows, %v; want none", len(rows), err)
	}
}

func TestRepo_QueuedLinkIsNotSeen(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	if err := repo.InsertLink(ctx, newLink(srcID, "ext-q", nil, model.ImportLinkStatusQueued)); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-q")
	if err != nil {
		t.Fatal(err)
	}
	if got.IsSeen() {
		t.Error("a queued link must not count as seen")
	}
}

func TestRepo_SourceDeleteCascadesRunsAndLinks(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	run := &model.ImportRun{ID: vo.NewId(), UserID: vo.MustParseId(userA), SourceID: vo.MustParseId(srcID),
		Provider: model.ImportProviderAppleWallet, Params: "{}", Status: model.ImportRunStatusRunning, StartedAt: fixedTime}
	if err := repo.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	l := newLink(srcID, "ext-1", nil, model.ImportLinkStatusSkipped)
	l.RunID = &run.ID
	if err := repo.InsertLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM import_sources WHERE id = ?"), srcID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetRun(ctx, run.ID); err == nil {
		t.Error("run must cascade with its source")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("cascaded GetRun = %T, want NotFound", err)
	}
	if _, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-1"); err == nil {
		t.Error("link must cascade with its source")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("cascaded GetLinkByExternalKey = %T, want NotFound", err)
	}
}

// Deleting a run must not delete its ledger rows (SET NULL), or the history
// of what was imported would vanish with a cleanup.
func TestRepo_RunDeleteDetachesLinks(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	run := &model.ImportRun{ID: vo.NewId(), UserID: vo.MustParseId(userA), SourceID: vo.MustParseId(srcID),
		Provider: model.ImportProviderAppleWallet, Params: "{}", Status: model.ImportRunStatusCompleted, StartedAt: fixedTime}
	if err := repo.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	l := newLink(srcID, "ext-1", nil, model.ImportLinkStatusSkipped)
	l.RunID = &run.ID
	if err := repo.InsertLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM import_runs WHERE id = ?"), run.ID.String()); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetLinkByExternalKey(ctx, vo.MustParseId(srcID), "card-1", "ext-1")
	if err != nil {
		t.Fatalf("link must survive run delete: %v", err)
	}
	if got.RunID != nil {
		t.Errorf("run_id must be NULL after run delete, got %v", got.RunID)
	}
}

// A nullable FK round-trip with a real, non-nil value. UpdateEventStatus
// always writes run_id back (even unchanged), so this pins that a genuine
// run id survives the round trip, not just NULL.
func TestRepo_EventStatusUpdatePreservesRunID(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	run := &model.ImportRun{ID: vo.NewId(), UserID: vo.MustParseId(userA), SourceID: src.ID,
		Provider: model.ImportProviderAppleWallet, Params: "{}", Status: model.ImportRunStatusRunning, StartedAt: fixedTime}
	if err := repo.InsertRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	ev := &model.ImportEvent{
		ID: vo.NewId(), SourceID: src.ID, RunID: &run.ID, Payload: `{"amount":"4.50"}`, PayloadHash: "h-run",
		Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime,
	}
	if inserted, err := repo.InsertEvent(ctx, ev); err != nil || !inserted {
		t.Fatalf("InsertEvent = %v, %v; want inserted", inserted, err)
	}
	if err := repo.UpdateEventStatus(ctx, ev.ID, model.ImportEventStatusProcessed, nil); err != nil {
		t.Fatalf("UpdateEventStatus: %v", err)
	}
	got, err := repo.GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if got.RunID == nil || !got.RunID.Equal(run.ID) {
		t.Errorf("RunID = %v, want %v", got.RunID, run.ID)
	}
}

func TestRepo_SourceByUserProviderListDelete(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	if _, err := repo.GetSourceByUserProvider(ctx, vo.MustParseId(userA), model.ImportProviderAppleWallet); err == nil {
		t.Fatal("GetSourceByUserProvider(miss) must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("miss = %T, want NotFound", err)
	}
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSourceByUserProvider(ctx, src.UserID, model.ImportProviderAppleWallet)
	if err != nil || got.ID != src.ID {
		t.Fatalf("GetSourceByUserProvider = %+v, %v", got, err)
	}
	list, err := repo.ListSourcesByUser(ctx, src.UserID)
	if err != nil || len(list) != 1 || list[0].ID != src.ID {
		t.Fatalf("ListSourcesByUser = %+v, %v", list, err)
	}
	if err := repo.DeleteSource(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := repo.ListSourcesByUser(ctx, src.UserID); len(list) != 0 {
		t.Fatalf("after delete: %+v", list)
	}
}

func TestRepo_AccountLinkRoundTrip(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	acct := vo.MustParseId(acct1)
	l := &model.ImportAccountLink{
		ID: vo.NewId(), SourceID: src.ID, ExternalAccountID: "Apple Card", ExternalName: "Apple Card",
		Mode: model.ImportAccountLinkModeIgnore, CreatedAt: fixedTime, UpdatedAt: fixedTime,
	}
	if err := repo.InsertAccountLink(ctx, l); err != nil {
		t.Fatalf("InsertAccountLink: %v", err)
	}
	got, err := repo.GetAccountLink(ctx, l.ID)
	if err != nil || got.Mode != model.ImportAccountLinkModeIgnore || got.AccountID != nil || got.ExternalCurrency != nil {
		t.Fatalf("GetAccountLink = %+v, %v", got, err)
	}
	usd := "USD"
	l.Mode, l.AccountID, l.ExternalCurrency = model.ImportAccountLinkModeImport, &acct, &usd
	if err := repo.UpdateAccountLink(ctx, l); err != nil {
		t.Fatalf("UpdateAccountLink: %v", err)
	}
	list, err := repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil || len(list) != 1 || list[0].AccountID == nil || *list[0].AccountID != acct || *list[0].ExternalCurrency != "USD" {
		t.Fatalf("ListAccountLinksBySource = %+v, %v", list, err)
	}
	// (source_id, external_account_id) is unique
	dup := *l
	dup.ID = vo.NewId()
	if err := repo.InsertAccountLink(ctx, &dup); err == nil {
		t.Fatal("duplicate external account must fail")
	}
	if err := repo.DeleteAccountLink(ctx, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetAccountLink(ctx, l.ID); err == nil {
		t.Fatal("GetAccountLink after delete must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("= %T, want NotFound", err)
	}
}

func TestRepo_EventListDelete(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	perr := "bad amount"
	failed := &model.ImportEvent{ID: vo.NewId(), SourceID: src.ID, Payload: `{"a":1}`, PayloadHash: "h1", Status: model.ImportEventStatusFailed, ParseError: &perr, ReceivedAt: fixedTime}
	ok := &model.ImportEvent{ID: vo.NewId(), SourceID: src.ID, Payload: `{"a":2}`, PayloadHash: "h2", Status: model.ImportEventStatusProcessed, ReceivedAt: fixedTime}
	for _, e := range []*model.ImportEvent{failed, ok} {
		if _, err := repo.InsertEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListEventsBySourceStatus(ctx, src.ID, model.ImportEventStatusFailed)
	if err != nil || len(list) != 1 || list[0].ID != failed.ID || *list[0].ParseError != "bad amount" {
		t.Fatalf("ListEventsBySourceStatus = %+v, %v", list, err)
	}
	if err := repo.DeleteEvent(ctx, failed.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetEvent(ctx, failed.ID); err == nil {
		t.Fatal("GetEvent after delete must error")
	}
}

func TestRepo_LinkGetUpdateListPurge(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := newSource("0c000000-0000-0000-0000-000000000001")
	if err := repo.InsertSource(ctx, src); err != nil {
		t.Fatal(err)
	}
	mk := func(ext string, status string, posted time.Time) *model.ImportTransactionLink {
		return &model.ImportTransactionLink{
			ID: vo.NewId(), SourceID: src.ID, ExternalAccountID: "Apple Card", ExternalTransactionID: ext, Status: status,
			ExternalPayee: "Shop", ExternalAmount: "12.50000000", ExternalPostedAt: posted, ImportedAt: fixedTime,
		}
	}
	q1 := mk("t1", model.ImportLinkStatusQueued, fixedTime)
	q2 := mk("t2", model.ImportLinkStatusQueued, fixedTime.Add(time.Hour))
	seen := mk("t3", model.ImportLinkStatusSkipped, fixedTime.Add(2*time.Hour))
	for _, l := range []*model.ImportTransactionLink{q1, q2, seen} {
		if err := repo.InsertLink(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.GetLink(ctx, q1.ID)
	if err != nil || got.ExternalTransactionID != "t1" {
		t.Fatalf("GetLink = %+v, %v", got, err)
	}
	list, err := repo.ListLinksBySource(ctx, src.ID)
	if err != nil || len(list) != 3 || list[0].ID != seen.ID || list[2].ID != q1.ID {
		t.Fatalf("ListLinksBySource order = %+v, %v", list, err)
	}
	eur := "EUR"
	q1.Status, q1.ExternalAmount, q1.ExternalCurrency = model.ImportLinkStatusSkipped, "11.00000000", &eur
	if err := repo.UpdateLink(ctx, q1); err != nil {
		t.Fatalf("UpdateLink: %v", err)
	}
	if got, _ := repo.GetLink(ctx, q1.ID); got.Status != model.ImportLinkStatusSkipped || got.ExternalAmount != vo.NewDecimal("11.00000000").String() || *got.ExternalCurrency != "EUR" {
		t.Fatalf("after UpdateLink = %+v", got)
	}
	if err := repo.DeleteQueuedLinksByExternalAccount(ctx, src.ID, "Apple Card"); err != nil {
		t.Fatal(err)
	}
	list, _ = repo.ListLinksBySource(ctx, src.ID)
	if len(list) != 2 { // q2 (queued) purged; q1 (now skipped) and seen survive
		t.Fatalf("after purge = %+v", list)
	}
	if _, err := repo.GetLink(ctx, vo.NewId()); err == nil {
		t.Fatal("GetLink(miss) must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("= %T, want NotFound", err)
	}
}

func TestRepo_CredentialKeyUpsert(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	uid := vo.MustParseId(userA)
	got, err := repo.GetCredentialKey(ctx, uid)
	if err != nil || got != nil {
		t.Fatalf("no key yet: got %+v, err %v", got, err)
	}
	k := &model.ImportCredentialKey{UserID: uid, WrappedDataKey: "v1:iv:ct", KDF: `{"alg":"PBKDF2-SHA256"}`, CreatedAt: fixedTime, UpdatedAt: fixedTime}
	if err := repo.UpsertCredentialKey(ctx, k); err != nil {
		t.Fatal(err)
	}
	k.WrappedDataKey, k.UpdatedAt = "v1:iv2:ct2", fixedTime.Add(time.Hour)
	if err := repo.UpsertCredentialKey(ctx, k); err != nil {
		t.Fatalf("second upsert must update in place: %v", err)
	}
	got, err = repo.GetCredentialKey(ctx, uid)
	if err != nil || got == nil || got.WrappedDataKey != "v1:iv2:ct2" || !got.CreatedAt.Equal(fixedTime) || !got.UpdatedAt.Equal(fixedTime.Add(time.Hour)) {
		t.Fatalf("after upsert: %+v, err %v", got, err)
	}
	if err := repo.DeleteCredentialKey(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetCredentialKey(ctx, uid); got != nil {
		t.Fatal("key must be gone after delete")
	}
	if err := repo.DeleteCredentialKey(ctx, uid); err != nil {
		t.Fatalf("deleting a missing key is a no-op: %v", err)
	}
}

// seedSyncedSource stores a pull source written at fixedTime: name A,
// ciphertext v1:a, last synced and updated at fixedTime.
func seedSyncedSource(t *testing.T, repo *importsrepo.Repo, id string) *model.ImportSource {
	t.Helper()
	src := newSource(id)
	ct, synced := "v1:a", fixedTime
	src.Provider, src.Name, src.CredentialCiphertext, src.LastSyncedAt = model.ImportProviderSimpleFIN, "A", &ct, &synced
	if err := repo.InsertSource(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestRepo_MarkSourceSynced_LeavesNameAndCredential(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := seedSyncedSource(t, repo, "0c000000-0000-0000-0000-000000000032")
	at := fixedTime.Add(time.Hour)
	if err := repo.MarkSourceSynced(ctx, src.ID, at); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(at) || !got.UpdatedAt.Equal(at) {
		t.Errorf("timestamps = last_synced_at %v, updated_at %v; want both %v", got.LastSyncedAt, got.UpdatedAt, at)
	}
	if got.Name != "A" || got.CredentialCiphertext == nil || *got.CredentialCiphertext != "v1:a" || got.Status != model.ImportSourceStatusActive {
		t.Errorf("mark-synced touched other columns: %+v", got)
	}
}

func TestRepo_TouchSource_WritesOnlyUpdatedAt(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := seedSyncedSource(t, repo, "0c000000-0000-0000-0000-000000000033")
	at := fixedTime.Add(time.Hour)
	if err := repo.TouchSource(ctx, src.ID, at); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Equal(at) {
		t.Errorf("updated_at = %v, want %v", got.UpdatedAt, at)
	}
	if got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(fixedTime) || got.Name != "A" || got.CredentialCiphertext == nil || *got.CredentialCiphertext != "v1:a" {
		t.Errorf("touch changed other columns: %+v", got)
	}
}

func TestRepo_ReconnectSource_LeavesLastSyncedAt(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	src := seedSyncedSource(t, repo, "0c000000-0000-0000-0000-000000000034")
	at := fixedTime.Add(time.Hour)
	if err := repo.ReconnectSource(ctx, src.ID, "B", "v1:b", at); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetSource(ctx, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "B" || got.CredentialCiphertext == nil || *got.CredentialCiphertext != "v1:b" || !got.UpdatedAt.Equal(at) {
		t.Errorf("reconnect = %+v, want name B, ciphertext v1:b, updated_at %v", got, at)
	}
	if got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(fixedTime) || got.Status != model.ImportSourceStatusActive {
		t.Errorf("reconnect changed last_synced_at or status: %+v", got)
	}
}

func TestRepo_ListRunsByUserAndLinksByRun(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcA := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "Bank"})
	srcB := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: model.ImportProviderAppleWallet, Name: "iPhone"})
	old := f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: srcA, Provider: model.ImportProviderSimpleFIN, StartedAt: fixedTime})
	newer := f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: srcA, Provider: model.ImportProviderSimpleFIN, StartedAt: fixedTime.Add(time.Hour)})
	other := f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: srcB, Provider: model.ImportProviderAppleWallet, StartedAt: fixedTime.Add(2 * time.Hour)})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: srcA, RunID: newer, ExternalAccountID: "acc-1", ExternalTransactionID: "t-1", Status: "queued"})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: srcA, RunID: old, ExternalAccountID: "acc-1", ExternalTransactionID: "t-0", Status: "queued"})

	all, err := repo.ListRunsByUser(ctx, vo.MustParseId(userA), nil, 50)
	if err != nil || len(all) != 3 || all[0].ID.String() != other || all[1].ID.String() != newer || all[2].ID.String() != old {
		t.Fatalf("all runs newest first: %v (%d) err %v", all, len(all), err)
	}
	sid := vo.MustParseId(srcA)
	bySource, err := repo.ListRunsByUser(ctx, vo.MustParseId(userA), &sid, 1)
	if err != nil || len(bySource) != 1 || bySource[0].ID.String() != newer {
		t.Fatalf("by source, limit 1: %v err %v", bySource, err)
	}
	links, err := repo.ListLinksByRun(ctx, vo.MustParseId(newer))
	if err != nil || len(links) != 1 || links[0].ExternalTransactionID != "t-1" {
		t.Fatalf("links by run: %v err %v", links, err)
	}
}

func TestSuggestionRepoRoundTrip(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	l1, l2, l3 := newLink(srcID, "ext-1", nil, model.ImportLinkStatusQueued), newLink(srcID, "ext-2", nil, model.ImportLinkStatusQueued), newLink(srcID, "ext-3", nil, model.ImportLinkStatusQueued)
	for _, l := range []*model.ImportTransactionLink{l1, l2, l3} {
		if err := repo.InsertLink(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	catID := vo.NewId()
	s := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee,
		MatchText: "coffee shop", CategoryID: &catID, Type: model.TransactionTypeIncome, Status: model.ImportSuggestionStatusOpen,
		LinkIDs: []vo.Id{l1.ID, l2.ID}, CreatedAt: fixedTime, UpdatedAt: fixedTime,
	}
	if err := repo.InsertSuggestion(ctx, s); err != nil {
		t.Fatalf("InsertSuggestion: %v", err)
	}
	list, err := repo.ListOpenSuggestionsByUser(ctx, s.UserID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if got := list[0]; len(got.LinkIDs) != 2 || got.MatchText != "coffee shop" || got.CategoryID == nil || *got.CategoryID != catID || got.PayeeID != nil || got.PayeeName != nil || got.Type != model.TransactionTypeIncome || !got.CreatedAt.Equal(fixedTime) {
		t.Errorf("mismatch: %+v", got)
	}
	name := "Whole Foods"
	named := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee,
		MatchText: "wholefds", PayeeName: &name, Type: model.TransactionTypeExpense, Status: model.ImportSuggestionStatusOpen,
		CreatedAt: fixedTime.Add(time.Second), UpdatedAt: fixedTime,
	}
	if err := repo.InsertSuggestion(ctx, named); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetSuggestion(ctx, named.ID); err != nil || got.PayeeName == nil || *got.PayeeName != name || got.PayeeID != nil {
		t.Fatalf("payee name round trip = %+v, %v", got, err)
	}
	if list, err := repo.ListOpenSuggestionsByUser(ctx, s.UserID); err != nil || len(list) != 2 || list[1].PayeeName == nil || *list[1].PayeeName != name {
		t.Fatalf("list with a payee name = %+v, %v", list, err)
	}
	if err := repo.DeleteSuggestion(ctx, named.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := repo.AddSuggestionLinks(ctx, s.ID, []vo.Id{l2.ID, l3.ID}, fixedTime); err != nil || !ok {
		t.Fatalf("AddSuggestionLinks: %v, %v", ok, err)
	}
	got, err := repo.GetSuggestion(ctx, s.ID)
	if err != nil || len(got.LinkIDs) != 3 {
		t.Fatalf("get = %+v, %v", got, err)
	}
	if _, err := repo.GetSuggestion(ctx, vo.NewId()); err == nil {
		t.Fatal("GetSuggestion(miss) must error")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Errorf("miss = %T, want NotFound", err)
	}
	countLinks := func() int {
		var n int
		if err := db.Raw.QueryRow(db.Rebind(`SELECT COUNT(*) FROM import_suggestion_links WHERE suggestion_id = ?`), s.ID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	db.Exec(t, db.Rebind(`DELETE FROM import_transaction_links WHERE id = ?`), l3.ID.String())
	if n := countLinks(); n != 2 {
		t.Errorf("link rows after ledger delete = %d, want 2", n)
	}
	if err := repo.DeleteSuggestion(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetSuggestion(ctx, s.ID); err == nil {
		t.Error("deleted suggestion still readable")
	}
	if ok, err := repo.AddSuggestionLinks(ctx, s.ID, []vo.Id{l1.ID}, fixedTime); err != nil || ok {
		t.Errorf("AddSuggestionLinks on a deleted suggestion = %v, %v; want false, nil", ok, err)
	}
	if n := countLinks(); n != 0 {
		t.Errorf("link rows after delete = %d", n)
	}
}

// seedSuggestionWithLinks stores an open suggestion holding the first link,
// and returns it with every link inserted.
func seedSuggestionWithLinks(t *testing.T, repo *importsrepo.Repo, db *dbtest.DB, n int) (*model.ImportSuggestion, []*model.ImportTransactionLink) {
	t.Helper()
	ctx := context.Background()
	srcID := fixture.New(t, db).ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	var links []*model.ImportTransactionLink
	for i := 0; i < n; i++ {
		l := newLink(srcID, "ext-"+strconv.Itoa(i), nil, model.ImportLinkStatusQueued)
		if err := repo.InsertLink(ctx, l); err != nil {
			t.Fatal(err)
		}
		links = append(links, l)
	}
	catID := vo.NewId()
	s := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "shop",
		CategoryID: &catID, Status: model.ImportSuggestionStatusOpen, LinkIDs: []vo.Id{links[0].ID}, CreatedAt: fixedTime, UpdatedAt: fixedTime,
	}
	if err := repo.InsertSuggestion(ctx, s); err != nil {
		t.Fatal(err)
	}
	return s, links
}

func TestReleaseSuggestionLinks(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	s, links := seedSuggestionWithLinks(t, repo, db, 3)
	if ok, err := repo.AddSuggestionLinks(ctx, s.ID, []vo.Id{links[1].ID}, fixedTime); err != nil || !ok {
		t.Fatal(ok, err)
	}
	var gone bool
	err := db.TX.WithTx(ctx, func(ctx context.Context) error {
		var err error
		gone, err = repo.ReleaseSuggestionLinks(ctx, s.ID, []vo.Id{links[0].ID})
		return err
	})
	if err != nil || gone {
		t.Fatalf("a link outside the released set keeps the suggestion: gone = %v, %v", gone, err)
	}
	got, err := repo.GetSuggestion(ctx, s.ID)
	if err != nil || len(got.LinkIDs) != 1 || got.LinkIDs[0] != links[1].ID {
		t.Fatalf("suggestion = %+v, %v", got, err)
	}
	err = db.TX.WithTx(ctx, func(ctx context.Context) error {
		var err error
		gone, err = repo.ReleaseSuggestionLinks(ctx, s.ID, []vo.Id{links[1].ID})
		return err
	})
	if err != nil || !gone {
		t.Fatalf("the last link released deletes it: gone = %v, %v", gone, err)
	}
	if _, err := repo.GetSuggestion(ctx, s.ID); err == nil {
		t.Fatal("suggestion still there")
	}
	err = db.TX.WithTx(ctx, func(ctx context.Context) error {
		var err error
		gone, err = repo.ReleaseSuggestionLinks(ctx, s.ID, nil)
		return err
	})
	if err != nil || !gone {
		t.Fatalf("an already deleted suggestion reads as gone: %v, %v", gone, err)
	}
}

// The two orders of a job's join racing a release, each in its own open
// transaction: whichever comes second waits for the first to commit (a row
// lock on PostgreSQL, the single connection on SQLite) and then sees its
// outcome. A join that wins keeps the suggestion; a release that wins makes
// the join a miss, never a foreign-key failure.
func TestReleaseAndJoinRace(t *testing.T) {
	for _, joinFirst := range []bool{true, false} {
		name := "release first"
		if joinFirst {
			name = "join first"
		}
		t.Run(name, func(t *testing.T) {
			repo, db := setup(t)
			ctx := context.Background()
			s, links := seedSuggestionWithLinks(t, repo, db, 2)
			join := func(ctx context.Context) (bool, error) {
				return repo.AddSuggestionLinks(ctx, s.ID, []vo.Id{links[1].ID}, fixedTime)
			}
			release := func(ctx context.Context) (bool, error) {
				return repo.ReleaseSuggestionLinks(ctx, s.ID, []vo.Id{links[0].ID})
			}
			first, second := join, release
			if !joinFirst {
				first, second = release, join
			}
			held, letGo := make(chan struct{}), make(chan struct{})
			firstDone := make(chan error, 1)
			var firstOK bool
			go func() {
				firstDone <- db.TX.WithTx(ctx, func(ctx context.Context) error {
					var err error
					firstOK, err = first(ctx)
					close(held)
					<-letGo
					return err
				})
			}()
			<-held
			secondDone := make(chan error, 1)
			var secondOK bool
			go func() {
				secondDone <- db.TX.WithTx(ctx, func(ctx context.Context) error {
					var err error
					secondOK, err = second(ctx)
					return err
				})
			}()
			select {
			case err := <-secondDone:
				t.Fatalf("the second writer did not wait for the first: %v", err)
			case <-time.After(150 * time.Millisecond):
			}
			close(letGo)
			if err := <-firstDone; err != nil {
				t.Fatal(err)
			}
			if err := <-secondDone; err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetSuggestion(ctx, s.ID)
			if joinFirst {
				// join: added; release: kept, the joined link still there
				if !firstOK || secondOK || err != nil || len(got.LinkIDs) != 1 || got.LinkIDs[0] != links[1].ID {
					t.Fatalf("join=%v release gone=%v suggestion=%+v err=%v", firstOK, secondOK, got, err)
				}
			} else {
				// release: deleted; join: a miss
				if !firstOK || secondOK || err == nil {
					t.Fatalf("release gone=%v join=%v suggestion=%+v", firstOK, secondOK, got)
				}
			}
		})
	}
}

func TestExistingLinkIDs(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	_, links := seedSuggestionWithLinks(t, repo, db, 3)
	db.Exec(t, db.Rebind(`DELETE FROM import_transaction_links WHERE id = ?`), links[1].ID.String())
	got, err := repo.ExistingLinkIDs(ctx, []vo.Id{links[2].ID, links[1].ID, vo.NewId(), links[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != links[2].ID || got[1] != links[0].ID {
		t.Fatalf("got = %v", got)
	}
	if got, err := repo.ExistingLinkIDs(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
}

func TestLinkAssignedByRoundTrip(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	_, links := seedSuggestionWithLinks(t, repo, db, 2)
	read := func(id vo.Id) model.ImportAssignedBy {
		t.Helper()
		l, err := repo.GetLink(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return l.AssignedBy
	}
	if got := read(links[0].ID); got != model.ImportAssignedByNone {
		t.Fatalf("new link = %q, want none", got)
	}
	ruled := newLink(links[0].SourceID.String(), "ruled", nil, model.ImportLinkStatusQueued)
	ruled.AssignedBy = model.ImportAssignedByRule
	if err := repo.InsertLink(ctx, ruled); err != nil {
		t.Fatal(err)
	}
	if got := read(ruled.ID); got != model.ImportAssignedByRule {
		t.Fatalf("inserted = %q, want rule", got)
	}
	links[1].AssignedBy = model.ImportAssignedByAI
	if err := repo.UpdateLink(ctx, links[1]); err != nil {
		t.Fatal(err)
	}
	if got := read(links[1].ID); got != model.ImportAssignedByAI {
		t.Fatalf("updated = %q, want ai", got)
	}
	listed, err := repo.ListLinksBySource(ctx, links[1].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listed {
		if l.ID == links[1].ID && l.AssignedBy != model.ImportAssignedByAI {
			t.Fatalf("listed = %q, want ai", l.AssignedBy)
		}
	}
	links[1].AssignedBy = model.ImportAssignedByNone
	if err := repo.UpdateLink(ctx, links[1]); err != nil {
		t.Fatal(err)
	}
	var raw *string
	if err := db.Raw.QueryRow(db.Rebind(`SELECT assigned_by FROM import_transaction_links WHERE id = ?`), links[1].ID.String()).Scan(&raw); err != nil || raw != nil {
		t.Fatalf("cleared = %v, %v, want NULL", raw, err)
	}
}

// Every link of the hand-edited transaction loses its marker; another
// transaction's link keeps its own.
func TestClearAssignedByTransaction(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	edited := vo.MustParseId(f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Type: 0, Amount: "4.50000000", Description: "coffee"}))
	other := vo.MustParseId(f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Type: 0, Amount: "3.00000000", Description: "tea"}))
	byAI := newLink(srcID, "tap", &edited, model.ImportLinkStatusLinked)
	byAI.AssignedBy = model.ImportAssignedByAI
	byRule := newLink(srcID, "bank", &edited, model.ImportLinkStatusLinked)
	byRule.AssignedBy = model.ImportAssignedByRule
	untouched := newLink(srcID, "elsewhere", &other, model.ImportLinkStatusLinked)
	untouched.AssignedBy = model.ImportAssignedByAI
	for _, l := range []*model.ImportTransactionLink{byAI, byRule, untouched} {
		if err := repo.InsertLink(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.ClearAssignedByTransaction(ctx, edited); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[vo.Id]model.ImportAssignedBy{byAI.ID: model.ImportAssignedByNone, byRule.ID: model.ImportAssignedByNone, untouched.ID: model.ImportAssignedByAI} {
		l, err := repo.GetLink(ctx, id)
		if err != nil || l.AssignedBy != want {
			t.Fatalf("link %s assigned by = %v, %v; want %q", id, l, err, want)
		}
	}
}

// isAiAssigned rides on the downloaded transaction list, so a link write that
// flips it moves the account's revision even when the transaction is untouched;
// one that only swaps 'rule' for nothing changes nothing visible and does not.
func TestLinkAssignedByFlipBumpsRevision(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	srcID := f.ImportSource(fixture.ImportSource{UserID: userA, Name: "iPhone"})
	txID := vo.MustParseId(f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Type: 0, Amount: "4.50000000", Description: "coffee"}))
	rev := func() int64 {
		t.Helper()
		var n int64
		if err := db.Raw.QueryRow(db.Rebind(`SELECT transactions_revision FROM accounts WHERE id = ?`), acct1).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	l := newLink(srcID, "tap", &txID, model.ImportLinkStatusLinked)
	l.AssignedBy = model.ImportAssignedByAI
	if err := repo.InsertLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		do   func() error
		bump int64
	}{
		{"ai to rule", func() error { l.AssignedBy = model.ImportAssignedByRule; return repo.UpdateLink(ctx, l) }, 1},
		{"rule to none", func() error { l.AssignedBy = model.ImportAssignedByNone; return repo.UpdateLink(ctx, l) }, 0},
		{"none to ai", func() error { l.AssignedBy = model.ImportAssignedByAI; return repo.UpdateLink(ctx, l) }, 1},
		{"ai kept", func() error { return repo.UpdateLink(ctx, l) }, 0},
		{"hand edit clears ai", func() error { return repo.ClearAssignedByTransaction(ctx, txID) }, 1},
		{"none to rule", func() error { l.AssignedBy = model.ImportAssignedByRule; return repo.UpdateLink(ctx, l) }, 0},
		{"hand edit clears rule", func() error { return repo.ClearAssignedByTransaction(ctx, txID) }, 0},
	}
	for _, s := range steps {
		before := rev()
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got := rev() - before; got != s.bump {
			t.Fatalf("%s: revision moved by %d, want %d", s.name, got, s.bump)
		}
	}
}
