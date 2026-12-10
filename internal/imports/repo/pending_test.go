package repo_test

import (
	"context"
	"testing"
	"time"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

func pendingRow(linkID, externalID string, at time.Time) *model.ImportPendingTransaction {
	return &model.ImportPendingTransaction{
		ID: vo.NewId(), AccountLinkID: vo.MustParseId(linkID), ExternalID: externalID,
		Amount: "-1.00", Currency: "USD", FirstSeenAt: at, LastSeenAt: at,
	}
}

func mustUpsertPending(t *testing.T, repo *importsrepo.Repo, p *model.ImportPendingTransaction) {
	t.Helper()
	if err := repo.UpsertPendingTransaction(context.Background(), p); err != nil {
		t.Fatalf("UpsertPendingTransaction: %v", err)
	}
}

func listPending(t *testing.T, repo *importsrepo.Repo, linkID string) []model.ImportPendingTransaction {
	t.Helper()
	rows, err := repo.ListPendingByAccountLink(context.Background(), vo.MustParseId(linkID))
	if err != nil {
		t.Fatalf("ListPendingByAccountLink: %v", err)
	}
	return rows
}

func getAccountLink(t *testing.T, repo *importsrepo.Repo, linkID string) *model.ImportAccountLink {
	t.Helper()
	l, err := repo.GetAccountLink(context.Background(), vo.MustParseId(linkID))
	if err != nil {
		t.Fatalf("GetAccountLink: %v", err)
	}
	return l
}

func wantNotFound(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: want NotFound, got nil", what)
	}
	if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("%s: want NotFound, got %T %v", what, err, err)
	}
}

func seedPendingLink(t *testing.T, db *dbtest.DB) (sourceID, linkID string) {
	t.Helper()
	f := fixture.New(t, db)
	sourceID = f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:example", CredentialCiphertext: "cipher-1"})
	linkID = f.ImportAccountLink(fixture.ImportAccountLink{SourceID: sourceID, ExternalAccountID: "ACT-1", AccountID: acct1})
	return sourceID, linkID
}

func TestRepo_PendingUpsertKeepsIDAndFirstSeen(t *testing.T) {
	repo, db := setup(t)
	_, link := seedPendingLink(t, db)
	t0 := fixedTime
	t1 := fixedTime.Add(time.Hour)

	first := pendingRow(link, "P-1", t0)
	first.Amount = "-4.50"
	first.Description = "a"
	first.Currency = "EUR"
	at := fixedTime.Add(-time.Hour)
	first.TransactedAt = &at
	mustUpsertPending(t, repo, first)

	second := pendingRow(link, "P-1", t1)
	second.Amount = "-4.75"
	second.Payee = "Corner Coffee"
	second.Description = "b"
	second.Currency = "USD"
	second.TransactedAt = nil
	mustUpsertPending(t, repo, second)

	rows := listPending(t, repo, link)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	got := rows[0]
	if got.ID != first.ID {
		t.Errorf("ID = %s, want the first %s", got.ID, first.ID)
	}
	if got.Amount != "-4.75" || got.Payee != "Corner Coffee" {
		t.Errorf("Amount/Payee = %q/%q, want -4.75/Corner Coffee", got.Amount, got.Payee)
	}
	if got.Description != "b" || got.Currency != "USD" || got.TransactedAt != nil {
		t.Errorf("Description/Currency/TransactedAt = %q/%q/%v, want b/USD/nil", got.Description, got.Currency, got.TransactedAt)
	}
	if !got.FirstSeenAt.Equal(t0) || !got.LastSeenAt.Equal(t1) {
		t.Errorf("FirstSeenAt/LastSeenAt = %v/%v, want %v/%v", got.FirstSeenAt, got.LastSeenAt, t0, t1)
	}
}

func TestRepo_PendingAmountAndTimeRoundTrip(t *testing.T) {
	repo, db := setup(t)
	_, link := seedPendingLink(t, db)

	undated := pendingRow(link, "P-1", fixedTime)
	undated.Amount = "-4.50"
	undated.Description = "Hold"
	mustUpsertPending(t, repo, undated)

	at := fixedTime.Add(90 * time.Minute)
	dated := pendingRow(link, "P-2", fixedTime)
	dated.TransactedAt = &at
	mustUpsertPending(t, repo, dated)

	byExt := map[string]model.ImportPendingTransaction{}
	for _, r := range listPending(t, repo, link) {
		byExt[r.ExternalID] = r
	}
	if got := byExt["P-1"]; got.Amount != "-4.50" || got.TransactedAt != nil || got.Description != "Hold" || got.Currency != "USD" {
		t.Errorf("P-1 = %+v, want amount -4.50, no time", got)
	}
	got := byExt["P-2"]
	if got.TransactedAt == nil || !got.TransactedAt.Equal(at) || got.TransactedAt.Location() != time.UTC {
		t.Errorf("P-2 TransactedAt = %v, want %v in UTC", got.TransactedAt, at)
	}
	if got.AccountLinkID.String() != link {
		t.Errorf("AccountLinkID = %s, want %s", got.AccountLinkID, link)
	}
}

func TestRepo_PendingClearByLinkAndBySource(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	acct2 := f.Account(fixture.Account{UserID: userA, CurrencyID: usdID, Name: "Second"})
	srcA := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:a"})
	srcB := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:b"})
	l1 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcA, ExternalAccountID: "A-1", AccountID: acct1})
	l2 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcA, ExternalAccountID: "A-2", AccountID: acct2})
	l3 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: srcB, ExternalAccountID: "B-1", AccountID: acct1})
	checked := fixedTime.Add(time.Minute)
	for _, l := range []string{l1, l2, l3} {
		f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l, ExternalID: "X-1"})
		f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l, ExternalID: "X-2"})
		f.ImportAccountLinkPendingState(l, 7, &checked)
	}

	if err := repo.ClearPendingByAccountLink(ctx, vo.MustParseId(l1)); err != nil {
		t.Fatal(err)
	}
	if n := len(listPending(t, repo, l1)); n != 0 {
		t.Errorf("L1 rows = %d, want 0", n)
	}
	if got := getAccountLink(t, repo, l1); got.PendingCheckedAt != nil || got.PendingAppliedSeq != 7 {
		t.Errorf("L1 checked/seq = %v/%d, want nil/7", got.PendingCheckedAt, got.PendingAppliedSeq)
	}
	for _, l := range []string{l2, l3} {
		if n := len(listPending(t, repo, l)); n != 2 {
			t.Errorf("%s rows = %d, want 2", l, n)
		}
		if got := getAccountLink(t, repo, l); got.PendingCheckedAt == nil || !got.PendingCheckedAt.Equal(checked) {
			t.Errorf("%s checked = %v, want %v", l, got.PendingCheckedAt, checked)
		}
	}

	if err := repo.ClearPendingBySource(ctx, vo.MustParseId(srcA)); err != nil {
		t.Fatal(err)
	}
	if n := len(listPending(t, repo, l2)); n != 0 {
		t.Errorf("L2 rows = %d, want 0", n)
	}
	if got := getAccountLink(t, repo, l2); got.PendingCheckedAt != nil || got.PendingAppliedSeq != 7 {
		t.Errorf("L2 checked/seq = %v/%d, want nil/7", got.PendingCheckedAt, got.PendingAppliedSeq)
	}
	if n := len(listPending(t, repo, l3)); n != 2 {
		t.Errorf("L3 rows = %d, want 2", n)
	}
	if got := getAccountLink(t, repo, l3); got.PendingCheckedAt == nil {
		t.Error("L3 checked cleared, want kept")
	}
}

func TestRepo_PendingCascades(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	src := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:a"})

	l1 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "A-1", AccountID: acct1})
	f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l1, ExternalID: "X-1"})
	if err := repo.DeleteAccountLink(ctx, vo.MustParseId(l1)); err != nil {
		t.Fatal(err)
	}
	if n := len(listPending(t, repo, l1)); n != 0 {
		t.Errorf("after DeleteAccountLink rows = %d, want 0", n)
	}

	l2 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "A-2", AccountID: acct1})
	f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l2, ExternalID: "X-1"})
	if err := repo.DeleteSource(ctx, vo.MustParseId(src)); err != nil {
		t.Fatal(err)
	}
	if n := len(listPending(t, repo, l2)); n != 0 {
		t.Errorf("after DeleteSource rows = %d, want 0", n)
	}

	src2 := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:b"})
	l3 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src2, ExternalAccountID: "B-1", AccountID: acct1})
	f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l3, ExternalID: "X-1"})
	if _, err := db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM users WHERE id = ?"), userA); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	var n int
	if err := db.Raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM import_pending_transactions").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("after user delete rows = %d, want 0", n)
	}
}

func TestRepo_PendingListByAccount(t *testing.T) {
	repo, db := setup(t)
	f := fixture.New(t, db)
	acct2 := f.Account(fixture.Account{UserID: userA, CurrencyID: usdID, Name: "Second"})
	src := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:example"})
	l1 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "A-1", AccountID: acct1})
	l2 := f.ImportAccountLink(fixture.ImportAccountLink{SourceID: src, ExternalAccountID: "A-2", AccountID: acct2})
	checked := fixedTime.Add(time.Minute)
	f.ImportAccountLinkPendingState(l1, 3, &checked)
	r1 := f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l1, ExternalID: "X-1", Amount: "-2.00", Payee: "Shop"})
	r2 := f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l1, ExternalID: "X-2"})
	f.ImportPendingTransaction(fixture.ImportPendingTransaction{AccountLinkID: l2, ExternalID: "X-3"})

	rows, err := repo.ListPendingByAccount(context.Background(), vo.MustParseId(acct1))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.ID.String()] = true
		if r.AccountID.String() != acct1 || r.Mode != model.ImportAccountLinkModeImport || r.Provider != "bridge:example" ||
			r.SourceUserID.String() != userA || r.SourceID.String() != src || r.AccountLinkID.String() != l1 {
			t.Errorf("row = %+v", r)
		}
		if r.PendingCheckedAt == nil || !r.PendingCheckedAt.Equal(checked) {
			t.Errorf("PendingCheckedAt = %v, want %v", r.PendingCheckedAt, checked)
		}
		if r.ExternalID == "X-1" && (r.Amount != "-2.00" || r.Payee != "Shop") {
			t.Errorf("X-1 = %+v", r)
		}
	}
	if !seen[r1] || !seen[r2] {
		t.Errorf("rows %v, want %s and %s", seen, r1, r2)
	}
}

func TestRepo_NextPendingFetchSeq(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	src := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:a"})
	other := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:b"})
	for want := int64(1); want <= 3; want++ {
		got, err := repo.NextPendingFetchSeq(ctx, vo.MustParseId(src))
		if err != nil || got != want {
			t.Fatalf("NextPendingFetchSeq = %d, %v; want %d", got, err, want)
		}
	}
	if got, err := repo.NextPendingFetchSeq(ctx, vo.MustParseId(other)); err != nil || got != 1 {
		t.Fatalf("other source NextPendingFetchSeq = %d, %v; want 1", got, err)
	}
	if _, err := repo.GetSource(ctx, vo.MustParseId(src)); err != nil {
		t.Fatalf("GetSource: %v", err)
	}
	if _, err := repo.ListSourcesByUser(ctx, vo.MustParseId(userA)); err != nil {
		t.Fatalf("ListSourcesByUser: %v", err)
	}
	if _, err := repo.GetSourceByUserProvider(ctx, vo.MustParseId(userA), "bridge:a"); err != nil {
		t.Fatalf("GetSourceByUserProvider: %v", err)
	}
	_, err := repo.NextPendingFetchSeq(ctx, vo.NewId())
	wantNotFound(t, "NextPendingFetchSeq(unknown)", err)
}

func TestRepo_LockSourceForPending(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	f := fixture.New(t, db)
	src := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:a", CredentialCiphertext: "cipher-1"})
	bare := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "bridge:b"})
	for range 3 {
		if _, err := repo.NextPendingFetchSeq(ctx, vo.MustParseId(src)); err != nil {
			t.Fatal(err)
		}
	}

	cred, seq, err := repo.LockSourceForPending(ctx, vo.MustParseId(src))
	if err != nil {
		t.Fatal(err)
	}
	if cred == nil || *cred != "cipher-1" || seq != 3 {
		t.Errorf("LockSourceForPending = %v, %d; want cipher-1, 3", cred, seq)
	}
	cred, seq, err = repo.LockSourceForPending(ctx, vo.MustParseId(bare))
	if err != nil || cred != nil || seq != 0 {
		t.Errorf("bare source = %v, %d, %v; want nil, 0, nil", cred, seq, err)
	}
	_, _, err = repo.LockSourceForPending(ctx, vo.NewId())
	wantNotFound(t, "LockSourceForPending(unknown)", err)
}

func TestRepo_KeyShare(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	if err := repo.KeyShareUser(ctx, vo.MustParseId(userA)); err != nil {
		t.Errorf("KeyShareUser: %v", err)
	}
	if err := repo.KeyShareAccount(ctx, vo.MustParseId(acct1)); err != nil {
		t.Errorf("KeyShareAccount: %v", err)
	}
	wantNotFound(t, "KeyShareUser(unknown)", repo.KeyShareUser(ctx, vo.NewId()))
	wantNotFound(t, "KeyShareAccount(unknown)", repo.KeyShareAccount(ctx, vo.NewId()))
}

func TestRepo_LockAccountLink(t *testing.T) {
	repo, db := setup(t)
	ctx := context.Background()
	src, link := seedPendingLink(t, db)
	linkID := vo.MustParseId(link)

	got, err := repo.LockAccountLink(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	if got.PendingCheckedAt != nil || got.PendingAppliedSeq != 0 {
		t.Errorf("fresh link checked/seq = %v/%d, want nil/0", got.PendingCheckedAt, got.PendingAppliedSeq)
	}

	checked := fixedTime.Add(2 * time.Hour)
	if err := repo.SetAccountLinkPendingCheckedAt(ctx, linkID, checked); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetAccountLinkPendingAppliedSeq(ctx, linkID, 11); err != nil {
		t.Fatal(err)
	}

	got, err = repo.LockAccountLink(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != linkID || got.SourceID.String() != src || got.Mode != model.ImportAccountLinkModeImport ||
		got.AccountID == nil || got.AccountID.String() != acct1 || got.ExternalAccountID != "ACT-1" {
		t.Errorf("LockAccountLink = %+v", got)
	}
	check := func(what string, l *model.ImportAccountLink) {
		t.Helper()
		if l.PendingCheckedAt == nil || !l.PendingCheckedAt.Equal(checked) || l.PendingAppliedSeq != 11 {
			t.Errorf("%s checked/seq = %v/%d, want %v/11", what, l.PendingCheckedAt, l.PendingAppliedSeq, checked)
		}
	}
	check("LockAccountLink", got)
	check("GetAccountLink", getAccountLink(t, repo, link))
	links, err := repo.ListAccountLinksBySource(ctx, vo.MustParseId(src))
	if err != nil || len(links) != 1 {
		t.Fatalf("ListAccountLinksBySource = %d, %v", len(links), err)
	}
	check("ListAccountLinksBySource", &links[0])

	_, err = repo.LockAccountLink(ctx, vo.NewId())
	wantNotFound(t, "LockAccountLink(unknown)", err)
}
