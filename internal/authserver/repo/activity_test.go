package repo_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

var _ authserver.ActivityRepository = (*authrepo.ActivityRepo)(nil)

const (
	activityUserB  = "22222222-2222-2222-2222-222222222222"
	activityClient = "0190a0aa-0000-7000-8000-00000000c001"
	activityGrant  = "0190a0aa-0000-7000-8000-00000000a001"
)

var activityAt = time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)

func activityID(n int) vo.Id {
	return vo.MustParseId("0190a0aa-0000-7000-8000-" + padHex(n))
}

func padHex(n int) string {
	const digits = "0123456789abcdef"
	b := []byte("000000000000")
	for i := len(b) - 1; n > 0 && i >= 0; i-- {
		b[i] = digits[n%16]
		n /= 16
	}
	return string(b)
}

func activityRow(id vo.Id, user string) model.AppActivityRow {
	return model.AppActivityRow{
		ID: id, UserID: vo.MustParseId(user), ClientID: vo.MustParseId(activityClient), GrantID: vo.MustParseId(activityGrant),
		AppName: "Notes", Source: activity.SourceApp, Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite,
		Outcome: activity.OutcomeOK, Count: 1, OccurredAt: activityAt,
	}
}

func newActivityRepo(t *testing.T) (*dbtest.DB, *authrepo.ActivityRepo) {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "a"})
	f.User(fixture.User{ID: activityUserB, Name: "b"})
	return db, authrepo.NewActivityRepo(db.Engine, db.TX)
}

func countActivity(t *testing.T, db *dbtest.DB, where string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Raw.QueryRowContext(context.Background(), db.Rebind(`SELECT COUNT(*) FROM app_activity WHERE `+where), args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestActivityRepo_WriteAndClients(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	const otherClient = "0190a0aa-0000-7000-8000-00000000c002"
	first := activityRow(activityID(1), userA)
	first.AppName = "Old name"
	renamed := activityRow(activityID(2), userA)
	renamed.AppName = "New name"
	other := activityRow(activityID(3), userA)
	other.ClientID = vo.MustParseId(otherClient)
	other.AppName = "Claude"
	other.Kind = activity.KindRead
	other.Verb = activity.VerbRead
	other.Outcome = activity.OutcomeRefused
	other.ResourceType = activity.SubjectAccount
	other.ResourceID = "0190a0aa-0000-7000-8000-00000000d001"
	foreign := activityRow(activityID(4), activityUserB)
	foreign.ClientID = vo.MustParseId("0190a0aa-0000-7000-8000-00000000c003")
	foreign.AppName = "Foreign"
	if err := r.WriteActivity(ctx, []model.AppActivityRow{first, renamed, other, foreign}); err != nil {
		t.Fatal(err)
	}
	if n := countActivity(t, db, "user_id = ?", userA); n != 3 {
		t.Fatalf("rows of A = %d, want 3", n)
	}
	if n := countActivity(t, db, "id = ? AND resource_type IS NULL AND resource_id IS NULL AND fold_key IS NULL", first.ID.String()); n != 1 {
		t.Fatalf("empty resource and fold key not stored as NULL")
	}
	var resType, resID string
	var fold *string
	if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT resource_type, resource_id, fold_key FROM app_activity WHERE id = ?`), other.ID.String()).
		Scan(&resType, &resID, &fold); err != nil || resType != "account" || resID != other.ResourceID || fold != nil {
		t.Fatalf("resource = %q %q, fold %v, err %v", resType, resID, fold, err)
	}

	apps, err := r.ActivityClients(ctx, vo.MustParseId(userA))
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(apps, func(a, b model.AppActivityApp) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	want := []model.AppActivityApp{
		{ID: vo.MustParseId(activityClient), Name: "New name", Source: activity.SourceApp},
		{ID: vo.MustParseId(otherClient), Name: "Claude", Source: activity.SourceApp},
	}
	if !slices.Equal(apps, want) {
		t.Fatalf("clients = %+v, want %+v", apps, want)
	}
}

func TestActivityRepo_ClientsEveryClientOnceNewestName(t *testing.T) {
	_, r := newActivityRepo(t)
	ctx := context.Background()
	if apps, err := r.ActivityClients(ctx, vo.MustParseId(userA)); err != nil || len(apps) != 0 {
		t.Fatalf("no history: clients = %+v, err %v", apps, err)
	}
	clients := []string{
		"0190a0aa-0000-7000-8000-00000000c00a",
		"0190a0aa-0000-7000-8000-00000000c003",
		"ffffffff-ffff-7fff-bfff-ffffffffffff",
		"00000000-0000-7000-8000-000000000001",
		"0190a0aa-0000-7000-8000-00000000c007",
	}
	var rows []model.AppActivityRow
	n := 0
	for round := range 3 {
		for i, c := range clients {
			n++
			row := activityRow(activityID(n), userA)
			row.ClientID = vo.MustParseId(c)
			row.AppName = "app" + padHex(i) + "-" + padHex(round)
			// The newest row by id wins, whatever its time says.
			row.OccurredAt = activityAt.Add(-time.Duration(round) * time.Hour)
			if i == 1 && round == 2 {
				row.Source, row.GrantID = activity.SourceToken, row.ClientID
			}
			rows = append(rows, row)
		}
	}
	foreign := activityRow(activityID(n+1), activityUserB)
	foreign.ClientID = vo.MustParseId("0190a0aa-0000-7000-8000-00000000c00b")
	rows = append(rows, foreign)
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatal(err)
	}
	apps, err := r.ActivityClients(ctx, vo.MustParseId(userA))
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(apps, func(a, b model.AppActivityApp) int { return strings.Compare(a.Name, b.Name) })
	var want []model.AppActivityApp
	for i, c := range clients {
		source := activity.SourceApp
		if i == 1 {
			source = activity.SourceToken
		}
		want = append(want, model.AppActivityApp{ID: vo.MustParseId(c), Name: "app" + padHex(i) + "-" + padHex(2), Source: source})
	}
	if !slices.Equal(apps, want) {
		t.Fatalf("clients = %+v, want %+v", apps, want)
	}
}

func TestActivityRepo_FoldAddsCountKeepsIDAndTime(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	const key = activityGrant + "@2026-12-07 10:30"
	folded := func(id vo.Id, count int, at time.Time) model.AppActivityRow {
		row := activityRow(id, userA)
		row.Subject, row.Verb, row.Kind, row.Outcome = activity.SubjectRequest, activity.VerbDenied, activity.KindRead, activity.OutcomeRefused
		row.Count, row.FoldKey, row.OccurredAt = count, key, at
		return row
	}
	if err := r.WriteActivity(ctx, []model.AppActivityRow{folded(activityID(1), 1, activityAt)}); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteActivity(ctx, []model.AppActivityRow{folded(activityID(2), 3, activityAt.Add(time.Minute))}); err != nil {
		t.Fatal(err)
	}
	var id string
	var count int
	var at time.Time
	if err := db.Raw.QueryRowContext(ctx, db.Rebind(`SELECT id, count, occurred_at FROM app_activity WHERE fold_key = ?`), key).Scan(&id, &count, &at); err != nil {
		t.Fatal(err)
	}
	if id != activityID(1).String() || count != 4 || !at.Equal(activityAt) {
		t.Fatalf("folded row = %s count %d at %s", id, count, at)
	}
	if n := countActivity(t, db, "user_id = ?", userA); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestActivityRepo_DeletedUserRowSkippedOthersKept(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	db.Exec(t, db.Rebind(`DELETE FROM users WHERE id = ?`), activityUserB)
	foldedB := activityRow(activityID(3), activityUserB)
	foldedB.FoldKey = activityGrant + "@2026-12-07 10:30"
	rows := []model.AppActivityRow{activityRow(activityID(1), userA), activityRow(activityID(2), activityUserB), foldedB, activityRow(activityID(4), userA)}
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatalf("WriteActivity: %v", err)
	}
	if n := countActivity(t, db, "user_id = ?", userA); n != 2 {
		t.Fatalf("rows of A = %d, want 2", n)
	}
	if n := countActivity(t, db, "user_id = ?", activityUserB); n != 0 {
		t.Fatalf("rows of the deleted user = %d, want 0", n)
	}
	if err := r.WriteActivityRow(ctx, activityRow(activityID(5), activityUserB)); err != nil {
		t.Fatalf("WriteActivityRow: %v", err)
	}
	if n := countActivity(t, db, "user_id = ?", activityUserB); n != 0 {
		t.Fatalf("rows of the deleted user after a single write = %d, want 0", n)
	}
}

func TestActivityRepo_UserDeletionCascades(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	if err := r.WriteActivity(ctx, []model.AppActivityRow{activityRow(activityID(1), userA), activityRow(activityID(2), activityUserB)}); err != nil {
		t.Fatal(err)
	}
	db.Exec(t, db.Rebind(`DELETE FROM users WHERE id = ?`), userA)
	if n := countActivity(t, db, "user_id = ?", userA); n != 0 {
		t.Fatalf("rows of the deleted user = %d, want 0", n)
	}
	if n := countActivity(t, db, "user_id = ?", activityUserB); n != 1 {
		t.Fatalf("rows of B = %d, want 1", n)
	}
}

func TestActivityRepo_NoClientForeignKey(t *testing.T) {
	db, r := newActivityRepo(t)
	row := activityRow(activityID(1), userA)
	row.ClientID, row.GrantID = vo.NewId(), vo.NewId()
	if err := r.WriteActivityRow(context.Background(), row); err != nil {
		t.Fatalf("WriteActivityRow: %v", err)
	}
	if n := countActivity(t, db, "client_id = ? AND grant_id = ?", row.ClientID.String(), row.GrantID.String()); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

func TestActivityRepo_PurgeInBatches(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	cutoff := activityAt.Add(-model.AppActivityRetention)
	var rows []model.AppActivityRow
	for i := 1; i <= 5; i++ {
		row := activityRow(activityID(i), userA)
		row.OccurredAt = cutoff.Add(-time.Duration(i) * time.Hour)
		rows = append(rows, row)
	}
	edge := activityRow(activityID(6), userA)
	edge.OccurredAt = cutoff
	rows = append(rows, edge, activityRow(activityID(7), activityUserB))
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatal(err)
	}
	var got []int64
	for range 4 {
		n, err := r.PurgeActivity(ctx, cutoff, 2)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if !slices.Equal(got, []int64{2, 2, 1, 0}) {
		t.Fatalf("purged per call = %v, want [2 2 1 0]", got)
	}
	if n := countActivity(t, db, "id IN (?, ?)", edge.ID.String(), activityID(7).String()); n != 2 {
		t.Fatalf("new rows left = %d, want 2", n)
	}
	if n := countActivity(t, db, "1 = 1"); n != 2 {
		t.Fatalf("rows left = %d, want 2", n)
	}
}

func TestActivityRepo_Watermark(t *testing.T) {
	_, r := newActivityRepo(t)
	ctx := context.Background()
	a := vo.MustParseId(userA)
	if _, ok, err := r.ActivityWatermark(ctx, a); err != nil || ok {
		t.Fatalf("empty watermark: ok %v, err %v", ok, err)
	}
	rows := []model.AppActivityRow{activityRow(activityID(3), userA), activityRow(activityID(9), userA), activityRow(activityID(5), userA), activityRow(activityID(20), activityUserB)}
	if err := r.WriteActivity(ctx, rows); err != nil {
		t.Fatal(err)
	}
	id, ok, err := r.ActivityWatermark(ctx, a)
	if err != nil || !ok || id != activityID(9) {
		t.Fatalf("watermark = %s %v %v, want %s", id, ok, err, activityID(9))
	}
}

func TestActivityRepo_PurgeCutoffWholeSeconds(t *testing.T) {
	db, r := newActivityRepo(t)
	ctx := context.Background()
	if err := r.WriteActivityRow(ctx, activityRow(activityID(1), userA)); err != nil {
		t.Fatal(err)
	}
	n, err := r.PurgeActivity(ctx, activityAt.Add(500*time.Millisecond), 10)
	if err != nil || n != 0 {
		t.Fatalf("purged %d, err %v; a row at the cutoff's whole second stays", n, err)
	}
	if c := countActivity(t, db, "1 = 1"); c != 1 {
		t.Fatalf("rows left = %d, want 1", c)
	}
}
