package repo_test

import (
	"context"
	"reflect"
	"testing"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	userB = "0a000000-0000-0000-0000-000000000002"
	acct2 = "0a000000-0000-0000-0000-0000000000a2"
)

func setupTwoUsers(t *testing.T) (*importsrepo.Repo, *dbtest.DB, *fixture.Builder) {
	t.Helper()
	repo, db := setup(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userB, Email: "b@example.test", Name: "B"})
	f.Account(fixture.Account{ID: acct2, UserID: userB, CurrencyID: usdID, Name: "Card B"})
	return repo, db, f
}

func TestListBridgeConnections(t *testing.T) {
	repo, _, f := setupTwoUsers(t)
	ctx := context.Background()
	f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportSource(fixture.ImportSource{UserID: userB, Provider: "bridge:monobank", Name: "Monobank"})
	f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:citybank", Name: "Citybank"})
	f.ImportSource(fixture.ImportSource{UserID: userB, Provider: model.ImportProviderSimpleFIN, Name: "SimpleFIN"})

	got, err := repo.ListBridgeConnections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []importsrepo.BridgeConnections{{Provider: "bridge:citybank", Count: 1}, {Provider: "bridge:monobank", Count: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListBridgeConnections = %+v, want %+v", got, want)
	}
}

func TestListSourceIDsByProvider(t *testing.T) {
	repo, _, f := setupTwoUsers(t)
	ctx := context.Background()
	f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000009", UserID: userA, Provider: "bridge:monobank"})
	f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000003", UserID: userB, Provider: "bridge:monobank"})
	f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000001", UserID: userB, Provider: "bridge:citybank"})
	f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000002", UserID: userA, Provider: model.ImportProviderSimpleFIN})

	got, err := repo.ListSourceIDsByProvider(ctx, "bridge:monobank")
	if err != nil {
		t.Fatal(err)
	}
	want := []vo.Id{vo.MustParseId("0c000000-0000-0000-0000-000000000003"), vo.MustParseId("0c000000-0000-0000-0000-000000000009")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListSourceIDsByProvider = %v, want %v", got, want)
	}
	if none, err := repo.ListSourceIDsByProvider(ctx, "bridge:nobank"); err != nil || len(none) != 0 {
		t.Fatalf("ListSourceIDsByProvider(no rows) = %v, %v", none, err)
	}
}

type sourceSnapshot struct {
	ID, Provider, Name string
	Ciphertext         *string
}

func sourceRows(t *testing.T, db *dbtest.DB) []sourceSnapshot {
	t.Helper()
	rows, err := db.Raw.QueryContext(context.Background(), "SELECT id, provider, name, credential_ciphertext FROM import_sources ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []sourceSnapshot
	for rows.Next() {
		var s sourceSnapshot
		if err := rows.Scan(&s.ID, &s.Provider, &s.Name, &s.Ciphertext); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func stringRows(t *testing.T, db *dbtest.DB, query string) []string {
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

func TestRenameProvider_MovesSourcesRunsAndName(t *testing.T) {
	repo, db, f := setupTwoUsers(t)
	ctx := context.Background()
	srcA := f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000001", UserID: userA, Provider: "bridge:monobank", Name: "Monobank", CredentialCiphertext: "cipher-a"})
	srcB := f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000002", UserID: userB, Provider: "bridge:monobank", Name: "Monobank", CredentialCiphertext: "cipher-b"})
	fin := f.ImportSource(fixture.ImportSource{ID: "0c000000-0000-0000-0000-000000000003", UserID: userA, Provider: model.ImportProviderSimpleFIN, Name: "My bank", CredentialCiphertext: "cipher-s"})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcA, ExternalAccountID: "ext-a", AccountID: acct1})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcB, ExternalAccountID: "ext-b", AccountID: acct2})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: fin, ExternalAccountID: "ext-s", AccountID: acct1})
	runA1 := f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: srcA, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: srcA, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: userB, SourceID: srcB, Provider: "bridge:monobank"})
	f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: fin, Provider: model.ImportProviderSimpleFIN})
	tx := f.Transaction(fixture.Transaction{UserID: userA, AccountID: acct1, Amount: "5.00000000"})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: srcA, RunID: runA1, ExternalAccountID: "ext-a", ExternalTransactionID: "t1", TransactionID: tx})

	const accountLinksQ = "SELECT source_id || '|' || external_account_id || '|' || account_id || '|' || mode FROM import_account_links ORDER BY id"
	const txLinksQ = "SELECT id || '|' || source_id || '|' || run_id || '|' || external_transaction_id || '|' || transaction_id FROM import_transaction_links ORDER BY id"
	accountLinksBefore := stringRows(t, db, accountLinksQ)
	txLinksBefore := stringRows(t, db, txLinksQ)
	sourcesBefore := sourceRows(t, db)

	moved, err := repo.RenameSourcesProvider(ctx, "bridge:monobank", "bridge:mono", "Mono")
	if err != nil || moved != 2 {
		t.Fatalf("RenameSourcesProvider = %d, %v; want 2", moved, err)
	}
	if err := repo.RenameRunsProvider(ctx, "bridge:monobank", "bridge:mono"); err != nil {
		t.Fatal(err)
	}

	sourcesAfter := sourceRows(t, db)
	for i, s := range sourcesAfter {
		before := sourcesBefore[i]
		if s.ID == fin {
			if !reflect.DeepEqual(s, before) {
				t.Errorf("simplefin source changed: %+v -> %+v", before, s)
			}
			continue
		}
		if s.Provider != "bridge:mono" || s.Name != "Mono" {
			t.Errorf("source %s = %s %q, want bridge:mono \"Mono\"", s.ID, s.Provider, s.Name)
		}
		if s.Ciphertext == nil || before.Ciphertext == nil || *s.Ciphertext != *before.Ciphertext {
			t.Errorf("source %s ciphertext changed", s.ID)
		}
	}
	runs := stringRows(t, db, "SELECT provider FROM import_runs ORDER BY provider")
	if want := []string{"bridge:mono", "bridge:mono", "bridge:mono", model.ImportProviderSimpleFIN}; !reflect.DeepEqual(runs, want) {
		t.Errorf("run providers = %v, want %v", runs, want)
	}
	if got := stringRows(t, db, accountLinksQ); !reflect.DeepEqual(got, accountLinksBefore) {
		t.Errorf("account links changed: %v -> %v", accountLinksBefore, got)
	}
	if got := stringRows(t, db, txLinksQ); !reflect.DeepEqual(got, txLinksBefore) {
		t.Errorf("transaction links changed: %v -> %v", txLinksBefore, got)
	}
}
