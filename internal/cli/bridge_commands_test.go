package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/config"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	bridgeUserA = "0b000000-0000-0000-0000-000000000001"
	bridgeUserB = "0b000000-0000-0000-0000-000000000002"
	bridgeAcctA = "0b000000-0000-0000-0000-0000000000a1"
	bridgeAcctB = "0b000000-0000-0000-0000-0000000000a2"
	bridgeAcctC = "0b000000-0000-0000-0000-0000000000a3"

	renameOrderLine = "Order: stop the server, run this command, change the name in ECONUMO_IMPORT_BRIDGES, start the server.\n"
	deleteOrderLine = "Order: stop the server, remove the entry from ECONUMO_IMPORT_BRIDGES, run this command, start the server.\n"
)

func bridgeEnv(t *testing.T, names ...string) (*container, *dbtest.DB, *fixture.Builder) {
	t.Helper()
	var bridges []model.ImportBridge
	for _, name := range names {
		id, ok := model.ImportBridgeID(name)
		if !ok {
			t.Fatalf("bad bridge name %q", name)
		}
		bridges = append(bridges, model.ImportBridge{ID: id, Name: name})
	}
	db := dbtest.New(t)
	c := newContainerFor(config.Config{DatabaseDriver: db.Engine, ImportBridges: bridges}, db.Raw)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: bridgeUserA, Email: "bridge-a@example.test", Name: "A"})
	f.User(fixture.User{ID: bridgeUserB, Email: "bridge-b@example.test", Name: "B"})
	return c, db, f
}

func bridgeRows(t *testing.T, db *dbtest.DB, query string) []string {
	t.Helper()
	rows, err := db.Raw.QueryContext(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

const (
	bridgeSourcesQ = "SELECT id || '|' || provider || '|' || name FROM import_sources ORDER BY id"
	bridgeRunsQ    = "SELECT id || '|' || provider FROM import_runs ORDER BY id"
)

type bridgeSnapshot struct{ sources, runs []string }

func snapshotBridges(t *testing.T, db *dbtest.DB) bridgeSnapshot {
	t.Helper()
	return bridgeSnapshot{sources: bridgeRows(t, db, bridgeSourcesQ), runs: bridgeRows(t, db, bridgeRunsQ)}
}

func bridgeLine(name, state string, n int) string {
	return protocolLine(name, "simplefin", state, n)
}

func protocolLine(name, protocol, state string, n int) string {
	return fmt.Sprintf("%-32s  %-9s  %-14s  %d connection(s)\n", name, protocol, state, n)
}

func TestBridgeList_ConfiguredAndNotConfigured(t *testing.T) {
	c, _, f := bridgeEnv(t, "Monobank", "Citybank")
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: model.ImportProviderSimpleFIN, Name: "SimpleFIN"})

	var out bytes.Buffer
	if err := bridgeList(context.Background(), c, &out); err != nil {
		t.Fatal(err)
	}
	want := bridgeLine("Monobank", "configured", 2) + bridgeLine("Citybank", "configured", 0) + bridgeLine("oldbank", "not configured", 1)
	if out.String() != want {
		t.Fatalf("bridge:list output\n%s\nwant\n%s", out.String(), want)
	}
}

// A non-C PostgreSQL collation ignores the hyphen and would put citybank first;
// SQLite compares bytes, and both engines must print the same list.
func TestBridgeList_NotConfiguredInByteOrder(t *testing.T) {
	c, _, f := bridgeEnv(t)
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:citybank", Name: "Citybank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:city-zank", Name: "City Zank"})

	var out bytes.Buffer
	if err := bridgeList(context.Background(), c, &out); err != nil {
		t.Fatal(err)
	}
	want := bridgeLine("city-zank", "not configured", 1) + bridgeLine("citybank", "not configured", 1)
	if out.String() != want {
		t.Fatalf("bridge:list output\n%s\nwant\n%s", out.String(), want)
	}
}

func TestBridgeList_Empty(t *testing.T) {
	c, _, f := bridgeEnv(t)
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: model.ImportProviderSimpleFIN, Name: "SimpleFIN"})
	var out bytes.Buffer
	if err := bridgeList(context.Background(), c, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "No bridges.\n" {
		t.Fatalf("bridge:list output %q, want \"No bridges.\\n\"", out.String())
	}
}

func TestBridgeRename_MovesEveryUsersConnections(t *testing.T) {
	c, db, f := bridgeEnv(t)
	a := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
	b := f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:monobank", Name: "Monobank"})
	fin := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: model.ImportProviderSimpleFIN, Name: "My bank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: a, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserB, SourceID: b, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: fin, Provider: model.ImportProviderSimpleFIN})

	var out bytes.Buffer
	if err := bridgeRename(context.Background(), c, &out, "Monobank", "Mono Bank"); err != nil {
		t.Fatal(err)
	}
	want := "Moved 2 connection(s) from bridge:monobank to bridge:mono-bank.\n" + renameOrderLine
	if out.String() != want {
		t.Fatalf("bridge:rename output %q, want %q", out.String(), want)
	}
	sources := bridgeRows(t, db, "SELECT provider || '|' || name FROM import_sources ORDER BY provider, id")
	if w := []string{"bridge:mono-bank|Mono Bank", "bridge:mono-bank|Mono Bank", "simplefin|My bank"}; !reflect.DeepEqual(sources, w) {
		t.Errorf("sources = %v, want %v", sources, w)
	}
	runs := bridgeRows(t, db, "SELECT provider FROM import_runs ORDER BY provider")
	if w := []string{"bridge:mono-bank", "bridge:mono-bank", "simplefin"}; !reflect.DeepEqual(runs, w) {
		t.Errorf("runs = %v, want %v", runs, w)
	}
}

func TestBridgeRename_Refusals(t *testing.T) {
	c, db, f := bridgeEnv(t)
	mono := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
	city := f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:citybank", Name: "Citybank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: mono, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserB, SourceID: city, Provider: "bridge:citybank"})
	before := snapshotBridges(t, db)

	cases := []struct{ old, new, want string }{
		{"Monobank", "-mono", `"-mono" is not a valid bridge name`},
		{"Mono_bank", "Mono", `"Mono_bank" is not a valid bridge name`},
		{"City Bank", "City-Bank", `both names have the id "city-bank": only the setting needs changing`},
		{"Nobank", "Mono", "no connection uses bridge:nobank"},
		{"Monobank", "Citybank", "bridge:citybank already has connections"},
	}
	for _, tc := range cases {
		var out bytes.Buffer
		err := bridgeRename(context.Background(), c, &out, tc.old, tc.new)
		if err == nil || err.Error() != tc.want {
			t.Errorf("rename %q -> %q = %v, want %q", tc.old, tc.new, err, tc.want)
		}
		if out.Len() != 0 {
			t.Errorf("rename %q -> %q printed %q", tc.old, tc.new, out.String())
		}
		if after := snapshotBridges(t, db); !reflect.DeepEqual(after, before) {
			t.Errorf("rename %q -> %q changed rows: %+v -> %+v", tc.old, tc.new, before, after)
		}
	}
}

type failingRunsStore struct {
	bridgeStore
	err error
}

func (s failingRunsStore) RenameRunsProvider(context.Context, string, string) error { return s.err }

func TestBridgeRename_RollsBackWhenTheRunsWriteFails(t *testing.T) {
	c, db, f := bridgeEnv(t)
	a := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: a, Provider: "bridge:monobank"})
	before := snapshotBridges(t, db)

	boom := errors.New("runs write failed")
	c.bridges = failingRunsStore{bridgeStore: c.bridges, err: boom}
	var out bytes.Buffer
	if err := bridgeRename(context.Background(), c, &out, "Monobank", "Mono"); !errors.Is(err, boom) {
		t.Fatalf("rename = %v, want %v", err, boom)
	}
	if after := snapshotBridges(t, db); !reflect.DeepEqual(after, before) {
		t.Fatalf("rows changed after a failed rename: %+v -> %+v", before, after)
	}
}

func TestBridgeCommands_TrimNames(t *testing.T) {
	t.Run("rename", func(t *testing.T) {
		c, db, f := bridgeEnv(t)
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
		var out bytes.Buffer
		if err := bridgeRename(context.Background(), c, &out, "  Monobank ", " Mono Bank  "); err != nil {
			t.Fatal(err)
		}
		if want := "Moved 1 connection(s) from bridge:monobank to bridge:mono-bank.\n" + renameOrderLine; out.String() != want {
			t.Fatalf("output %q, want %q", out.String(), want)
		}
		if got := bridgeRows(t, db, "SELECT provider || '|' || name FROM import_sources"); !reflect.DeepEqual(got, []string{"bridge:mono-bank|Mono Bank"}) {
			t.Fatalf("sources = %v", got)
		}
	})
	t.Run("delete", func(t *testing.T) {
		c, db, f := bridgeEnv(t, "City Bank")
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:city-bank", Name: "City Bank"})
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank"})
		var out bytes.Buffer
		err := bridgeDelete(context.Background(), c, &out, " City Bank ", true)
		if want := `"City Bank" is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first`; err == nil || err.Error() != want {
			t.Fatalf("delete = %v, want %q", err, want)
		}
		out.Reset()
		if err := bridgeDelete(context.Background(), c, &out, "\toldbank  ", true); err != nil {
			t.Fatal(err)
		}
		if want := "1 connection(s) to bridge:oldbank will be deleted: mappings, queue and import history go, imported transactions stay.\n" +
			deleteOrderLine + "Deleted 1 connection(s).\n"; out.String() != want {
			t.Fatalf("output %q, want %q", out.String(), want)
		}
		if got := bridgeRows(t, db, "SELECT provider FROM import_sources"); !reflect.DeepEqual(got, []string{"bridge:city-bank"}) {
			t.Fatalf("sources = %v", got)
		}
	})
}

func TestBridgeDelete_RefusedWhileConfigured(t *testing.T) {
	c, db, f := bridgeEnv(t, "City Bank")
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:city-bank", Name: "City Bank"})
	before := snapshotBridges(t, db)
	for _, name := range []string{"City Bank", "City-Bank", "city-bank"} {
		for _, force := range []bool{false, true} {
			var out bytes.Buffer
			err := bridgeDelete(context.Background(), c, &out, name, force)
			want := fmt.Sprintf("%q is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first", name)
			if err == nil || err.Error() != want {
				t.Errorf("delete %q force=%v = %v, want %q", name, force, err, want)
			}
			if out.Len() != 0 {
				t.Errorf("delete %q force=%v printed %q", name, force, out.String())
			}
		}
	}
	if after := snapshotBridges(t, db); !reflect.DeepEqual(after, before) {
		t.Fatalf("rows changed: %+v -> %+v", before, after)
	}
}

func TestBridgeDelete_DryPrintWithoutForce(t *testing.T) {
	c, db, f := bridgeEnv(t)
	a := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:oldbank", Name: "Oldbank"})
	f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: a, Provider: "bridge:oldbank"})
	before := snapshotBridges(t, db)

	var out bytes.Buffer
	if err := bridgeDelete(context.Background(), c, &out, "Oldbank", false); err != nil {
		t.Fatal(err)
	}
	want := "2 connection(s) to bridge:oldbank will be deleted: mappings, queue and import history go, imported transactions stay.\n" +
		deleteOrderLine + "Run again with --force.\n"
	if out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
	if after := snapshotBridges(t, db); !reflect.DeepEqual(after, before) {
		t.Fatalf("rows changed without --force: %+v -> %+v", before, after)
	}
}

type failingSecondDeleteStore struct {
	bridgeStore
	calls *int
	err   error
}

func (s failingSecondDeleteStore) DeleteSource(ctx context.Context, id vo.Id) error {
	*s.calls++
	if *s.calls == 2 {
		return s.err
	}
	return s.bridgeStore.DeleteSource(ctx, id)
}

func TestBridgeDelete_ForcePrintsThePlanThenDeletes(t *testing.T) {
	seed := func(t *testing.T) (*container, *dbtest.DB) {
		c, db, f := bridgeEnv(t, "Monobank")
		a := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank"})
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "bridge:oldbank", Name: "Oldbank"})
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:monobank", Name: "Monobank"})
		f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: a, Provider: "bridge:oldbank"})
		return c, db
	}
	t.Run("deletes", func(t *testing.T) {
		c, db := seed(t)
		var out bytes.Buffer
		if err := bridgeDelete(context.Background(), c, &out, "Oldbank", true); err != nil {
			t.Fatal(err)
		}
		want := "2 connection(s) to bridge:oldbank will be deleted: mappings, queue and import history go, imported transactions stay.\n" +
			deleteOrderLine + "Deleted 2 connection(s).\n"
		if out.String() != want {
			t.Fatalf("output %q, want %q", out.String(), want)
		}
		if got := bridgeRows(t, db, "SELECT provider FROM import_sources"); !reflect.DeepEqual(got, []string{"bridge:monobank"}) {
			t.Fatalf("sources left = %v", got)
		}
		if got := bridgeRows(t, db, "SELECT provider FROM import_runs"); len(got) != 0 {
			t.Fatalf("runs left = %v", got)
		}
	})
	t.Run("second delete fails", func(t *testing.T) {
		c, db := seed(t)
		before := snapshotBridges(t, db)
		boom := errors.New("delete failed")
		calls := 0
		c.bridges = failingSecondDeleteStore{bridgeStore: c.bridges, calls: &calls, err: boom}
		var out bytes.Buffer
		if err := bridgeDelete(context.Background(), c, &out, "Oldbank", true); !errors.Is(err, boom) {
			t.Fatalf("delete = %v, want %v", err, boom)
		}
		if calls != 2 {
			t.Fatalf("DeleteSource calls = %d, want 2", calls)
		}
		if after := snapshotBridges(t, db); !reflect.DeepEqual(after, before) {
			t.Fatalf("rows changed after a failed delete: %+v -> %+v", before, after)
		}
	})
	t.Run("a connection made after the plan is deleted and counted", func(t *testing.T) {
		c, db, f := bridgeEnv(t, "Monobank")
		f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank"})
		late := func() {
			f.User(fixture.User{ID: "0b000000-0000-0000-0000-000000000003", Email: "bridge-c@example.test", Name: "C"})
			f.ImportSource(fixture.ImportSource{UserID: "0b000000-0000-0000-0000-000000000003", Provider: "bridge:oldbank", Name: "Oldbank"})
		}
		c.bridges = &afterFirstListStore{bridgeStore: c.bridges, hook: late}
		var out bytes.Buffer
		if err := bridgeDelete(context.Background(), c, &out, "Oldbank", true); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(out.String(), "Deleted 2 connection(s).\n") {
			t.Fatalf("output %q, want it to end with the 2 deleted", out.String())
		}
		if got := bridgeRows(t, db, "SELECT provider FROM import_sources"); len(got) != 0 {
			t.Fatalf("sources left = %v", got)
		}
	})
}

type afterFirstListStore struct {
	bridgeStore
	hook func()
}

func (s *afterFirstListStore) ListSourceIDsByProvider(ctx context.Context, provider string) ([]vo.Id, error) {
	ids, err := s.bridgeStore.ListSourceIDsByProvider(ctx, provider)
	if s.hook != nil {
		s.hook()
		s.hook = nil
	}
	return ids, err
}

type disconnectOutcome struct {
	counts map[string]int
}

var disconnectTables = []string{
	"import_sources", "import_account_links", "import_events", "import_runs", "import_transaction_links", "transactions", "accounts",
}

func revisionOf(t *testing.T, db *dbtest.DB, accountID string) int64 {
	t.Helper()
	var n int64
	if err := db.Raw.QueryRowContext(context.Background(), db.Rebind("SELECT transactions_revision FROM accounts WHERE id = ?"), accountID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const transactionOrderQ = "SELECT id || '|' || sort_key || '|' || COALESCE(recipient_sort_key, '-') FROM transactions ORDER BY id"

func runDisconnectCase(t *testing.T, remove func(ctx context.Context, c *container, sourceID string) error) disconnectOutcome {
	t.Helper()
	ctx := context.Background()
	c, db, f := bridgeEnv(t)
	f.Account(fixture.Account{ID: bridgeAcctA, UserID: bridgeUserA, Name: "A"})
	f.Account(fixture.Account{ID: bridgeAcctB, UserID: bridgeUserA, Name: "B"})
	f.Account(fixture.Account{ID: bridgeAcctC, UserID: bridgeUserA, Name: "C"})
	src := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "bridge:oldbank", Name: "Oldbank", CredentialCiphertext: "cipher"})
	fin := f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: model.ImportProviderSimpleFIN, Name: "My bank", CredentialCiphertext: "cipher-s"})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "ext-a", AccountID: bridgeAcctA})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: fin, ExternalAccountID: "ext-c", AccountID: bridgeAcctC})
	run := f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: src, Provider: "bridge:oldbank"})
	finRun := f.ImportRun(fixture.ImportRun{UserID: bridgeUserA, SourceID: fin, Provider: model.ImportProviderSimpleFIN})
	ev := f.ImportEvent(fixture.ImportEvent{SourceID: src, Payload: "event-1"})
	f.ImportEvent(fixture.ImportEvent{SourceID: fin, Payload: "event-s"})
	expense := f.Transaction(fixture.Transaction{UserID: bridgeUserA, AccountID: bridgeAcctA, Amount: "5.00000000"})
	transfer := f.Transaction(fixture.Transaction{UserID: bridgeUserA, AccountID: bridgeAcctA, Type: 2, Amount: "10.00000000",
		AccountRecipientID: bridgeAcctB, AmountRecipient: "10.00000000"})
	other := f.Transaction(fixture.Transaction{UserID: bridgeUserA, AccountID: bridgeAcctC, Amount: "7.00000000"})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, RunID: run, EventID: ev, ExternalAccountID: "ext-a", ExternalTransactionID: "t1", TransactionID: expense})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, RunID: run, ExternalAccountID: "ext-a", ExternalTransactionID: "t2", TransactionID: transfer})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: fin, RunID: finRun, ExternalAccountID: "ext-c", ExternalTransactionID: "t3", TransactionID: other})

	revA, revB, revC := revisionOf(t, db, bridgeAcctA), revisionOf(t, db, bridgeAcctB), revisionOf(t, db, bridgeAcctC)
	order := bridgeRows(t, db, transactionOrderQ)
	finRows := bridgeRows(t, db, "SELECT id || '|' || provider || '|' || name || '|' || credential_ciphertext FROM import_sources WHERE id = '"+fin+"'")

	if err := remove(ctx, c, src); err != nil {
		t.Fatal(err)
	}

	if got := revisionOf(t, db, bridgeAcctA); got != revA+1 {
		t.Errorf("account A revision %d -> %d, want +1", revA, got)
	}
	if got := revisionOf(t, db, bridgeAcctB); got != revB+1 {
		t.Errorf("account B revision %d -> %d, want +1", revB, got)
	}
	if got := revisionOf(t, db, bridgeAcctC); got != revC {
		t.Errorf("account C revision %d -> %d, want unchanged", revC, got)
	}
	if got := bridgeRows(t, db, transactionOrderQ); !reflect.DeepEqual(got, order) {
		t.Errorf("transactions changed: %v -> %v", order, got)
	}
	for _, q := range []string{
		"SELECT id FROM import_sources WHERE id = '" + src + "'",
		"SELECT id FROM import_account_links WHERE source_id = '" + src + "'",
		"SELECT id FROM import_events WHERE source_id = '" + src + "'",
		"SELECT id FROM import_runs WHERE source_id = '" + src + "'",
		"SELECT id FROM import_transaction_links WHERE source_id = '" + src + "'",
	} {
		if got := bridgeRows(t, db, q); len(got) != 0 {
			t.Errorf("%s left %v", q, got)
		}
	}
	if got := bridgeRows(t, db, "SELECT id || '|' || provider || '|' || name || '|' || credential_ciphertext FROM import_sources WHERE id = '"+fin+"'"); !reflect.DeepEqual(got, finRows) {
		t.Errorf("simplefin source changed: %v -> %v", finRows, got)
	}

	counts := map[string]int{}
	for _, table := range disconnectTables {
		var n int
		if err := db.Raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		counts[table] = n
	}
	return disconnectOutcome{counts: counts}
}

func TestBridgeDelete_EqualsDisconnect(t *testing.T) {
	var viaCLI, viaDisconnect disconnectOutcome
	t.Run("cli", func(t *testing.T) {
		viaCLI = runDisconnectCase(t, func(ctx context.Context, c *container, _ string) error {
			var out bytes.Buffer
			return bridgeDelete(ctx, c, &out, "Oldbank", true)
		})
	})
	t.Run("disconnect", func(t *testing.T) {
		viaDisconnect = runDisconnectCase(t, func(ctx context.Context, c *container, sourceID string) error {
			repo := importsrepo.NewRepo(c.cfg.DatabaseDriver, c.tx)
			return c.tx.WithTx(ctx, func(ctx context.Context) error {
				return repo.DeleteSource(ctx, vo.MustParseId(sourceID))
			})
		})
	})
	if t.Failed() {
		return
	}
	if !reflect.DeepEqual(viaCLI.counts, viaDisconnect.counts) {
		t.Fatalf("row counts differ: cli %v, disconnect %v", viaCLI.counts, viaDisconnect.counts)
	}
}

func TestBridgeDelete_ParsesForceOnEitherSide(t *testing.T) {
	for _, args := range [][]string{{"--force", "City Bank"}, {"City Bank", "--force"}} {
		name, force, err := parseBridgeDeleteArgs(args)
		if err != nil || name != "City Bank" || !force {
			t.Errorf("parse %q = %q, %v, %v", args, name, force, err)
		}
	}
	if name, force, err := parseBridgeDeleteArgs([]string{"Oldbank"}); err != nil || name != "Oldbank" || force {
		t.Errorf("parse without --force = %q, %v, %v", name, force, err)
	}
	for _, args := range [][]string{nil, {"--force"}, {"a", "b"}, {"a", "--force", "--force"}} {
		if _, _, err := parseBridgeDeleteArgs(args); err == nil || !strings.HasPrefix(err.Error(), "usage: econumo bridge:delete") {
			t.Errorf("parse %q = %v, want a usage error", args, err)
		}
	}
}

func TestBridgeRename_UsageError(t *testing.T) {
	cmd := index(commandList())["bridge:rename"]
	for _, args := range [][]string{nil, {"a"}, {"a", "b", "c"}} {
		err := cmd.run(context.Background(), nil, args)
		if err == nil || err.Error() != "usage: econumo bridge:rename <old name> <new name>" {
			t.Errorf("bridge:rename %q = %v", args, err)
		}
	}
}

func TestBridgeCommands_Registered(t *testing.T) {
	cmds := index(commandList())
	for _, name := range []string{"bridge:list", "bridge:rename", "bridge:delete"} {
		if _, ok := cmds[name]; !ok {
			t.Errorf("%s is not registered", name)
		}
	}
}
