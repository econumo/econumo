package repo_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestUserRepo_ListActiveIDsWithWritableAccounts(t *testing.T) {
	repo, _, db := newRepos(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA})
	f.User(fixture.User{ID: userB, Inactive: true})
	f.User(fixture.User{ID: userC})
	f.User(fixture.User{ID: "44444444-4444-4444-4444-444444444444"})
	onlyDeleted := f.User(fixture.User{ID: "55555555-5555-5555-5555-555555555555"})
	writer := f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"})
	guest := f.User(fixture.User{ID: "77777777-7777-7777-7777-777777777777"})
	pending := f.User(fixture.User{ID: "88888888-8888-8888-8888-888888888888"})
	deletedShare := f.User(fixture.User{ID: "99999999-9999-9999-9999-999999999999"})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userA})
	f.Account(fixture.Account{UserID: userB})
	shared := f.Account(fixture.Account{UserID: userC})
	gone := f.Account(fixture.Account{UserID: onlyDeleted, Deleted: true})
	f.AccountAccess(shared, writer, 1)
	f.AccountAccess(shared, guest, 2)
	f.AccountAccessPending(shared, pending, 0)
	f.AccountAccess(gone, deletedShare, 0)
	optedOut := f.User(fixture.User{ID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"})
	optedIn := f.User(fixture.User{ID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"})
	f.Account(fixture.Account{UserID: optedOut})
	f.Account(fixture.Account{UserID: optedIn})
	off, on := "0", "1"
	f.Option(optedOut, model.OptionNotifyLowBalance, &off)
	f.Option(optedIn, model.OptionNotifyLowBalance, &on)
	f.Option(userA, "analytics", &off)

	got, err := repo.ListActiveIDsWithWritableAccounts(context.Background())
	if err != nil {
		t.Fatalf("ListActiveIDsWithWritableAccounts: %v", err)
	}
	want := []vo.Id{vo.MustParseId(userA), vo.MustParseId(userC), vo.MustParseId(writer), vo.MustParseId(optedIn)}
	if !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
}

func TestUserRepo_ReminderCandidates(t *testing.T) {
	repo, _, db := newRepos(t)
	f := fixture.New(t, db)
	on, off, hour, from, to := "1", "0", "21", "8", "23"
	opted := f.User(fixture.User{ID: userA})
	f.Option(opted, model.OptionNotifyReminder, &on)
	f.Option(opted, model.OptionNotifyReminderHour, &hour)
	f.Option(opted, model.OptionNotifyFrom, &from)
	f.Option(opted, model.OptionNotifyTo, &to)
	f.Option(opted, model.OptionNotifyInbox, &off)
	plain := f.User(fixture.User{ID: userC})
	f.Option(plain, model.OptionNotifyReminder, &on)
	optedOut := f.User(fixture.User{ID: "44444444-4444-4444-4444-444444444444"})
	f.Option(optedOut, model.OptionNotifyReminder, &off)
	f.User(fixture.User{ID: "55555555-5555-5555-5555-555555555555"})
	marked := f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"})
	f.Option(marked, model.OptionNotifyReminder, &on)
	if _, err := db.Raw.ExecContext(context.Background(), db.Rebind("UPDATE users SET deletion_marked_at = ? WHERE id = ?"), time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), marked); err != nil {
		t.Fatal(err)
	}
	inactive := f.User(fixture.User{ID: userB, Inactive: true})
	f.Option(inactive, model.OptionNotifyReminder, &on)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, key := range []string{"2026-12-08", "2026-12-09"} {
		if _, err := db.Raw.ExecContext(context.Background(), db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, due_at_key, first_seen_at, activated_at, updated_at, expires_at)
			VALUES (?, ?, 'daily_reminder', 'resolved', ?, ?, ?, ?, ?)`), vo.NewId().String(), opted, key, now, now, now, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}

	got, err := repo.ReminderCandidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("candidates = %+v, want 2", got)
	}
	a, c := got[0], got[1]
	if a.UserID.String() != opted || a.LatestReminderDate != "2026-12-09" ||
		a.Settings != (model.NotifySettings{LowBalance: true, Inbox: false, From: 8, To: 23, Reminder: true, ReminderHour: 21}) {
		t.Fatalf("opted = %+v", a)
	}
	if c.UserID.String() != plain || c.LatestReminderDate != "" ||
		c.Settings != (model.NotifySettings{LowBalance: true, Inbox: true, From: model.NotifyFromDef, To: model.NotifyToDef, Reminder: true, ReminderHour: model.NotifyReminderHourDef}) {
		t.Fatalf("plain = %+v", c)
	}
}

func TestUserRepo_HasWritableAccount(t *testing.T) {
	repo, _, db := newRepos(t)
	f := fixture.New(t, db)
	owner := f.User(fixture.User{ID: userA})
	userGrant := f.User(fixture.User{ID: userB})
	adminGrant := f.User(fixture.User{ID: userC})
	readOnly := f.User(fixture.User{ID: "44444444-4444-4444-4444-444444444444"})
	pending := f.User(fixture.User{ID: "55555555-5555-5555-5555-555555555555"})
	onlyDeleted := f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"})
	deletedShare := f.User(fixture.User{ID: "77777777-7777-7777-7777-777777777777"})
	nobody := f.User(fixture.User{ID: "88888888-8888-8888-8888-888888888888"})
	shared := f.Account(fixture.Account{UserID: owner})
	gone := f.Account(fixture.Account{UserID: onlyDeleted, Deleted: true})
	f.AccountAccess(shared, userGrant, 1)
	f.AccountAccess(shared, adminGrant, 0)
	f.AccountAccess(shared, readOnly, 2)
	f.AccountAccessPending(shared, pending, 0)
	f.AccountAccess(gone, deletedShare, 0)

	for id, want := range map[string]bool{
		owner: true, userGrant: true, adminGrant: true,
		readOnly: false, pending: false, onlyDeleted: false, deletedShare: false, nobody: false,
	} {
		got, err := repo.HasWritableAccount(context.Background(), vo.MustParseId(id))
		if err != nil || got != want {
			t.Fatalf("%s: got %v, err %v, want %v", id, got, err, want)
		}
	}
}
