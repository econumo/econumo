//go:build enginecompare

package wipetest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "40P01" {
		return true
	}
	return err != nil && strings.Contains(err.Error(), "deadlock")
}

// The dispatcher claims a delivery, then locks its notification. A wipe that
// reaches the warning while the claim is open must wait for it, never lock
// the notification first: then the dispatcher's notification lock would wait
// on the wipe, and PostgreSQL would abort one of the two as a deadlock.
func TestWipe_DispatcherClaimDoesNotDeadlock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partner bool
	}{
		{"U's own warning", false},
		{"P's warning about U's account", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLockRig(t)
			s := seedPair(t, r.db)
			ctx := context.Background()
			if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
				t.Fatalf("AdminMarkDeleted: %v", err)
			}
			recipient := s.u
			if tc.partner {
				recipient = s.p
			}
			w := seedWarning(t, r.db, recipient, s.uCash)
			nid, dest := vo.MustParseId(w.id), vo.MustParseId(w.destination)

			claimed := make(chan struct{})
			proceed, releaseDispatcher := gate(t)
			dispatcher := make(chan error, 1)
			go func() {
				dctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				repo := notificationrepo.NewRepo(r.db.Engine, r.tx2)
				dispatcher <- r.tx2.WithTx(dctx, func(ctx context.Context) error {
					claimID := vo.NewId().String()
					ok, err := repo.ClaimDelivery(ctx, nid, dest, claimID, Today, Today.Add(time.Minute))
					if err != nil {
						return err
					}
					if !ok {
						return errors.New("the claim matched no delivery")
					}
					close(claimed)
					proceed()
					if err := repo.LockRow(ctx, nid); err != nil {
						return err
					}
					sent := Today
					return repo.FinishDelivery(ctx, model.Delivery{NotificationID: nid, DestinationID: dest, Provider: model.ProviderTelegram,
						Status: model.DeliverySent, Attempts: 1, NextAttemptAt: Today, ClaimID: claimID, SentAt: &sent})
				})
			}()
			select {
			case <-claimed:
			case err := <-dispatcher:
				t.Fatalf("the dispatcher ended before its claim: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("the dispatcher never claimed")
			}

			wipe := make(chan wipeResult, 1)
			go func() {
				o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(s.u), nil)
				wipe <- wipeResult{o, err}
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				var blocked bool
				if err := r.monitor.QueryRow(`SELECT $2 = ANY(pg_blocking_pids($1))`, r.pid1, r.pid2).Scan(&blocked); err != nil {
					t.Fatalf("pg_blocking_pids: %v", err)
				}
				if blocked {
					break
				}
				select {
				case res := <-wipe:
					t.Fatalf("the wipe finished (%q, %v) while the delivery was claimed", res.outcome, res.err)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("the wipe never waited on the claimed delivery")
				}
				time.Sleep(20 * time.Millisecond)
			}

			releaseDispatcher()
			var derr error
			select {
			case derr = <-dispatcher:
			case <-time.After(15 * time.Second):
				t.Fatal("the dispatcher hung")
			}
			var res wipeResult
			select {
			case res = <-wipe:
			case <-time.After(15 * time.Second):
				t.Fatal("the wipe hung")
			}
			if isDeadlock(derr) || isDeadlock(res.err) {
				t.Fatalf("deadlock: dispatcher err = %v, wipe err = %v", derr, res.err)
			}
			if derr != nil {
				t.Fatalf("dispatcher: %v", derr)
			}
			if res.err != nil || res.outcome != appuser.WipeDone {
				t.Fatalf("wipe = %q, %v; want %q", res.outcome, res.err, appuser.WipeDone)
			}
			if count(t, r.db, `SELECT COUNT(*) FROM notifications WHERE id = ?`, w.id) != 0 ||
				count(t, r.db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, w.id) != 0 {
				t.Fatal("the warning or its delivery survived the wipe")
			}
		})
	}
}
