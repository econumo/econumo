package user_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

const deletedSubjectEN = "Your Econumo account was deleted"

// newNoticeEnv is the pass env with the transaction boundary wired, so a
// top-level wipe may send the deleted notice.
func newNoticeEnv(t *testing.T, cfg appuser.DeletionConfig) *passEnv {
	t.Helper()
	e := newPassEnv(t, cfg)
	e.svc.SetTxState(e.db.TX)
	return e
}

func (e *passEnv) setLanguage(t *testing.T, id vo.Id, lang string) {
	t.Helper()
	e.db.Exec(t, e.db.Rebind(`UPDATE users SET language = ? WHERE id = ?`), lang, id.String())
}

func (e *passEnv) setUnverified(t *testing.T, id vo.Id) {
	t.Helper()
	e.db.Exec(t, e.db.Rebind(`UPDATE users SET email_verified = ? WHERE id = ?`), false, id.String())
}

// committedView reads through the pool, outside any transaction. Both test
// engines pin a single connection, so a read while the wipe's transaction is
// still open waits for it and fails on the short deadline.
type committedView struct {
	userRows, deletedRows int
	err                   error
}

func (e *passEnv) watchCommit(id vo.Id) *[]committedView {
	var seen []committedView
	e.mail.hook = func(mailer.Message) {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		var v committedView
		v.err = e.db.Raw.QueryRowContext(ctx, e.db.Rebind(`SELECT COUNT(*) FROM users WHERE id = ?`), id.String()).Scan(&v.userRows)
		if v.err == nil {
			v.err = e.db.Raw.QueryRowContext(ctx, e.db.Rebind(`SELECT COUNT(*) FROM users_audit WHERE user_id = ? AND event = ?`),
				id.String(), model.AuditDeleted).Scan(&v.deletedRows)
		}
		seen = append(seen, v)
	}
	return &seen
}

func wantCommittedBeforeSend(t *testing.T, seen []committedView) {
	t.Helper()
	if len(seen) != 1 {
		t.Fatalf("transport called %d times, want once", len(seen))
	}
	v := seen[0]
	if v.err != nil || v.userRows != 0 || v.deletedRows != 1 {
		t.Fatalf("at send time: %+v; want the wipe committed (no user row, one deleted audit row)", v)
	}
}

func (e *passEnv) wantNotices(t *testing.T, to ...string) {
	t.Helper()
	got := make([]string, 0, len(e.mail.msgs))
	for _, m := range e.mail.msgs {
		got = append(got, m.To)
	}
	if strings.Join(got, ",") != strings.Join(to, ",") {
		t.Fatalf("notices to %v, want %v", got, to)
	}
}

// controlWipe proves the env does send: a negative case is only meaningful
// next to a top-level wipe that notifies.
func (e *passEnv) controlWipe(t *testing.T, email string) {
	t.Helper()
	u := e.user(t, email, time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	if out, err := e.svc.Wipe(context.Background(), u, nil); err != nil || out != appuser.WipeDone {
		t.Fatalf("control Wipe = %q, %v", out, err)
	}
}

func TestDeletedNotice_WipeExpired(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	u := e.user(t, "gone@pass.test", 40*day)
	e.setLanguage(t, u, "de")
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
	seen := e.watchCommit(u)

	wiped, _, failed, err := e.svc.WipeExpired(context.Background())
	if err != nil || wiped != 1 || len(failed) != 0 {
		t.Fatalf("WipeExpired = %d, %v, %v", wiped, failed, err)
	}
	e.wantNotices(t, "gone@pass.test")
	m := e.mail.msgs[0]
	if m.Subject != "Ihr Econumo-Konto wurde gelöscht" || len(m.Cc) != 0 {
		t.Fatalf("notice = subject %q cc %v; want the German one, uncopied", m.Subject, m.Cc)
	}
	wantCommittedBeforeSend(t, *seen)
}

func TestDeletedNotice_AdminDelete(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.setLanguage(t, u, "ru")
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	seen := e.watchCommit(u)

	if out, err := e.svc.AdminDelete(context.Background(), "gone@pass.test"); err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}
	e.wantNotices(t, "gone@pass.test")
	if s := e.mail.msgs[0].Subject; s != "Ваш аккаунт Econumo удалён" {
		t.Fatalf("subject = %q, want the Russian one", s)
	}
	wantCommittedBeforeSend(t, *seen)
}

func TestDeletedNotice_UnverifiedAddressGetsNone(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	unverified := e.user(t, "unverified@pass.test", 40*day)
	verified := e.user(t, "verified@pass.test", 40*day)
	e.setUnverified(t, unverified)
	e.mark(t, unverified, model.DeletionReasonCLI, e.clk.now.Add(-32*day))
	e.mark(t, verified, model.DeletionReasonCLI, e.clk.now.Add(-31*day))

	wiped, _, failed, err := e.svc.WipeExpired(context.Background())
	if err != nil || wiped != 2 || len(failed) != 0 {
		t.Fatalf("WipeExpired = %d, %v, %v; want both wiped", wiped, failed, err)
	}
	if e.exists(t, unverified) {
		t.Fatal("the unverified user must still be wiped")
	}
	e.wantNotices(t, "verified@pass.test")
}

func TestDeletedNotice_NoneWithoutAWipe(t *testing.T) {
	ctx := context.Background()
	t.Run("not marked any more", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "cancelled@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		if _, err := e.store.Unmark(ctx, u); err != nil {
			t.Fatal(err)
		}
		if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeNotMarked {
			t.Fatalf("Wipe = %q, %v; want not marked", out, err)
		}
		e.wantNotices(t)
		e.controlWipe(t, "control@pass.test")
		e.wantNotices(t, "control@pass.test")
	})
	t.Run("a stale selected mark", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "remarked@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		stale := e.clk.now.Add(-day)
		if out, err := e.svc.Wipe(ctx, u, &stale); err != nil || out != appuser.WipeNotMarked {
			t.Fatalf("Wipe = %q, %v; want not marked", out, err)
		}
		if !e.exists(t, u) {
			t.Fatal("the user must stay")
		}
		e.wantNotices(t)
		// Control: the same env does send once the mark matches.
		if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeDone {
			t.Fatalf("Wipe = %q, %v", out, err)
		}
		e.wantNotices(t, "remarked@pass.test")
	})
	t.Run("released by the household rule inside the wipe", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "idle@pass.test", 40*day)
		p := e.user(t, "partner@pass.test", time.Hour)
		e.connect(t, u, p)
		e.mark(t, u, model.DeletionReasonInactive, e.clk.now)
		if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeReleased {
			t.Fatalf("Wipe = %q, %v; want released", out, err)
		}
		e.wantNotices(t)
		e.controlWipe(t, "control@pass.test")
		e.wantNotices(t, "control@pass.test")
	})
	t.Run("released by the pass's pre-step", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "idle@pass.test", 40*day)
		p := e.user(t, "partner@pass.test", time.Hour)
		other := e.user(t, "other@pass.test", 40*day)
		e.connect(t, u, p)
		// Below the deletion age: only the pre-step can release this mark, the
		// wipe loop never selects it.
		e.mark(t, u, model.DeletionReasonInactive, e.clk.now.Add(-day))
		e.mark(t, other, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
		res := e.svc.PurgeDeleted(ctx)
		if res.Err != nil || res.Released != 1 || res.Wiped != 1 {
			t.Fatalf("PurgeDeleted = %+v; want one released, one wiped", res)
		}
		e.wantNotices(t, "other@pass.test")
	})
}

type failingAudit struct{ appuser.AuditLog }

func (failingAudit) Insert(context.Context, model.UserAuditEvent) (bool, error) {
	return false, errors.New("audit insert failed")
}

func TestDeletedNotice_NoneWhenTheWipeFails(t *testing.T) {
	ctx := context.Background()
	t.Run("erase fails", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		first := e.user(t, "first@pass.test", 40*day)
		second := e.user(t, "second@pass.test", 40*day)
		e.mark(t, first, model.DeletionReasonCLI, e.clk.now.Add(-32*day))
		e.mark(t, second, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
		e.svc.SetDataWiper(failingFirstWiper{fail: first})
		wiped, _, failed, err := e.svc.WipeExpired(ctx)
		if err != nil || wiped != 1 || len(failed) != 1 {
			t.Fatalf("WipeExpired = %d, %v, %v", wiped, failed, err)
		}
		e.wantNotices(t, "second@pass.test")
	})
	t.Run("the audit insert fails", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		e.svc.SetDeletion(e.store, failingAudit{e.audit}, userrepo.NewDeletionRequestRepo(e.db.Engine, e.db.TX), inactive30)
		if _, err := e.svc.AdminDelete(ctx, "gone@pass.test"); err == nil {
			t.Fatal("AdminDelete must fail")
		}
		if !e.exists(t, u) {
			t.Fatal("the user must survive a failed audit insert")
		}
		e.wantNotices(t)
		e.svc.SetDeletion(e.store, e.audit, userrepo.NewDeletionRequestRepo(e.db.Engine, e.db.TX), inactive30)
		e.controlWipe(t, "control@pass.test")
		e.wantNotices(t, "control@pass.test")
	})
	t.Run("the commit fails late", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		errCommitRefused := errors.New("commit refused")
		late := backend.WithCommitHook(ctx, func(context.Context) error { return errCommitRefused })
		if _, err := e.svc.Wipe(late, u, nil); !errors.Is(err, errCommitRefused) {
			t.Fatalf("Wipe = %v; want the refused commit", err)
		}
		if !e.exists(t, u) {
			t.Fatal("the marked user must survive")
		}
		if rows := e.auditRows(t, model.AuditDeleted); len(rows) != 0 {
			t.Fatalf("deleted rows = %+v, want none committed", rows)
		}
		e.wantNotices(t)
		// Control: without the failing hook the same env sends.
		if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeDone {
			t.Fatalf("Wipe = %q, %v", out, err)
		}
		e.wantNotices(t, "gone@pass.test")
	})
}

func TestDeletedNotice_NestedWipeNeverSends(t *testing.T) {
	ctx := context.Background()
	errRollback := errors.New("outer rolls back")
	for _, tc := range []struct {
		name     string
		outerErr error
		gone     bool
	}{
		{"outer rolls back", errRollback, false},
		{"outer commits", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newNoticeEnv(t, inactive30)
			u := e.user(t, "nested@pass.test", time.Hour)
			e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
			err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
				if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeDone {
					return fmt.Errorf("Wipe = %q, %v", out, err)
				}
				return tc.outerErr
			})
			if !errors.Is(err, tc.outerErr) {
				t.Fatalf("outer = %v, want %v", err, tc.outerErr)
			}
			if e.exists(t, u) == tc.gone {
				t.Fatalf("user exists = %v, want %v", !tc.gone, !tc.gone)
			}
			e.wantNotices(t)
			e.controlWipe(t, "control@pass.test")
			e.wantNotices(t, "control@pass.test")
		})
	}
}

func TestDeletedNotice_SecondWipeSendsNothingMore(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	u := e.user(t, "once@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	ctx := context.Background()
	if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeDone {
		t.Fatalf("first Wipe = %q, %v", out, err)
	}
	if out, err := e.svc.Wipe(ctx, u, nil); err != nil || out != appuser.WipeNotMarked {
		t.Fatalf("second Wipe = %q, %v; want not marked", out, err)
	}
	e.wantNotices(t, "once@pass.test")
}

func TestDeletedNotice_PortNotWired(t *testing.T) {
	e := newPassEnv(t, inactive30)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	if out, err := e.svc.Wipe(context.Background(), u, nil); err != nil || out != appuser.WipeDone {
		t.Fatalf("Wipe = %q, %v", out, err)
	}
	if e.exists(t, u) {
		t.Fatal("the user must be wiped")
	}
	e.wantNotices(t)
	e.svc.SetTxState(e.db.TX)
	e.controlWipe(t, "control@pass.test")
	e.wantNotices(t, "control@pass.test")
}

func TestDeletedNotice_DesktopSendsNothing(t *testing.T) {
	ctx := context.Background()
	desktop := appuser.DeletionConfig{Desktop: true}

	control := newNoticeEnv(t, inactive30)
	cu := control.user(t, "server@pass.test", time.Hour)
	control.mark(t, cu, model.DeletionReasonCLI, control.clk.now)
	if _, err := control.svc.AdminDelete(ctx, "server@pass.test"); err != nil {
		t.Fatal(err)
	}
	control.wantNotices(t, "server@pass.test")

	t.Run("user:delete", func(t *testing.T) {
		e := newNoticeEnv(t, desktop)
		u := e.user(t, "desk@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		if out, err := e.svc.AdminDelete(ctx, "desk@pass.test"); err != nil || out != appuser.WipeDone {
			t.Fatalf("AdminDelete = %q, %v", out, err)
		}
		e.wantNotices(t)
	})
	t.Run("schedule", func(t *testing.T) {
		e := newNoticeEnv(t, desktop)
		u := e.user(t, "desk@pass.test", time.Hour)
		tokens := userrepo.NewAccessTokenRepo(e.db.Engine, e.db.TX)
		exp := e.clk.now.Add(appuser.SessionTTL)
		tok := seedToken(t, tokens, u, model.TokenKindSession, "eco_ses_"+vo.NewId().String(), &exp)
		res, err := e.svc.RequestUserDeletion(ctx, u, model.RequestUserDeletionRequest{Password: passPassword, TokenID: tok})
		if err != nil {
			t.Fatalf("RequestUserDeletion: %v", err)
		}
		if _, err := e.svc.ScheduleUserDeletion(ctx, u, model.ScheduleUserDeletionRequest{Code: res.Code}); err != nil {
			t.Fatalf("ScheduleUserDeletion: %v", err)
		}
		if e.exists(t, u) {
			t.Fatal("desktop schedule must wipe")
		}
		e.wantNotices(t)
	})
}

// addressRefusingMailer fails like an SMTP server would, quoting the address.
type addressRefusingMailer struct {
	next   mailer.Mailer
	refuse string
}

func (a addressRefusingMailer) Send(ctx context.Context, m mailer.Message) error {
	if m.To == a.refuse {
		return fmt.Errorf("550 mailbox %s unavailable", m.To)
	}
	return a.next.Send(ctx, m)
}

func TestDeletedNotice_SendFailureChangesNothing(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	first := e.user(t, "first@pass.test", 40*day)
	second := e.user(t, "second@pass.test", 40*day)
	e.mark(t, first, model.DeletionReasonCLI, e.clk.now.Add(-32*day))
	e.mark(t, second, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
	e.svc.SetDeletionSender(mailer.NewDeletionSender(addressRefusingMailer{e.mail, "first@pass.test"}, "noreply@econumo.test", "", ""))
	logs := captureLog(t)

	wiped, _, failed, err := e.svc.WipeExpired(context.Background())
	if err != nil || wiped != 2 || len(failed) != 0 {
		t.Fatalf("WipeExpired = %d, %v, %v; want both wiped", wiped, failed, err)
	}
	if e.exists(t, first) || e.exists(t, second) {
		t.Fatal("both users must be wiped")
	}
	if rows := e.auditRows(t, model.AuditDeleted); len(rows) != 2 {
		t.Fatalf("deleted rows = %d, want 2", len(rows))
	}
	e.wantNotices(t, "second@pass.test")
	out := logs.String()
	if !strings.Contains(out, "deletion: deleted notice failed") || !strings.Contains(out, "user_id="+first.String()) ||
		!strings.Contains(out, "err_type=") {
		t.Fatalf("log = %s; want the failure with the user id and an error type", out)
	}
	if strings.Contains(out, "first@pass.test") || strings.Contains(out, "mailbox") {
		t.Fatalf("log leaks the address or the error text: %s", out)
	}
}

func TestDeletedNotice_LanguageFallsBackToEnglish(t *testing.T) {
	for _, lang := range []string{"", "xx"} {
		t.Run("lang="+lang, func(t *testing.T) {
			e := newNoticeEnv(t, inactive30)
			u := e.user(t, "gone@pass.test", time.Hour)
			e.setLanguage(t, u, lang)
			e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
			if out, err := e.svc.Wipe(context.Background(), u, nil); err != nil || out != appuser.WipeDone {
				t.Fatalf("Wipe = %q, %v", out, err)
			}
			e.wantNotices(t, "gone@pass.test")
			m := e.mail.msgs[0]
			if m.Subject != deletedSubjectEN || !strings.Contains(m.HTML, `<html lang="en">`) {
				t.Fatalf("subject %q; want English text and <html lang=\"en\">", m.Subject)
			}
		})
	}
}

func TestDeletedNotice_FollowsAnOperatorsEmailChange(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	u := e.user(t, "old@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	ctx := context.Background()
	if err := e.svc.AdminChangeEmail(ctx, "old@pass.test", "new@pass.test"); err != nil {
		t.Fatalf("AdminChangeEmail: %v", err)
	}
	if out, err := e.svc.AdminDelete(ctx, "new@pass.test"); err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}
	e.wantNotices(t, "new@pass.test")
}

// panickingMailer panics like a broken transport would, with the address in
// the panic value.
type panickingMailer struct {
	next  mailer.Mailer
	panic string
}

func (p panickingMailer) Send(ctx context.Context, m mailer.Message) error {
	if m.To == p.panic {
		panic(fmt.Errorf("transport broke on %s", m.To))
	}
	return p.next.Send(ctx, m)
}

func wantPanicLogged(t *testing.T, out string, userID vo.Id, address string) {
	t.Helper()
	if !strings.Contains(out, "deletion: deleted notice failed") || !strings.Contains(out, "user_id="+userID.String()) ||
		!strings.Contains(out, "err_type=panic:*errors.errorString") {
		t.Fatalf("log = %s; want the failure with the user id and the panic's type", out)
	}
	if strings.Contains(out, address) || strings.Contains(out, "transport broke") {
		t.Fatalf("log leaks the panic value: %s", out)
	}
}

func TestDeletedNotice_PanickingTransportChangesNothing(t *testing.T) {
	ctx := context.Background()
	t.Run("the daily pass", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		first := e.user(t, "first@pass.test", 40*day)
		second := e.user(t, "second@pass.test", 40*day)
		e.mark(t, first, model.DeletionReasonCLI, e.clk.now.Add(-32*day))
		e.mark(t, second, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
		e.svc.SetDeletionSender(mailer.NewDeletionSender(panickingMailer{e.mail, "first@pass.test"}, "noreply@econumo.test", "", ""))
		logs := captureLog(t)

		wiped, _, failed, err := e.svc.WipeExpired(ctx)
		if err != nil || wiped != 2 || len(failed) != 0 {
			t.Fatalf("WipeExpired = %d, %v, %v; want both wiped, no failure", wiped, failed, err)
		}
		if e.exists(t, first) || e.exists(t, second) {
			t.Fatal("both users must be wiped")
		}
		e.wantNotices(t, "second@pass.test")
		wantPanicLogged(t, logs.String(), first, "first@pass.test")
	})
	t.Run("user:delete", func(t *testing.T) {
		e := newNoticeEnv(t, inactive30)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		e.svc.SetDeletionSender(mailer.NewDeletionSender(panickingMailer{e.mail, "gone@pass.test"}, "noreply@econumo.test", "", ""))
		logs := captureLog(t)

		if out, err := e.svc.AdminDelete(ctx, "gone@pass.test"); err != nil || out != appuser.WipeDone {
			t.Fatalf("AdminDelete = %q, %v; want deleted", out, err)
		}
		if e.exists(t, u) {
			t.Fatal("the user must be wiped")
		}
		wantPanicLogged(t, logs.String(), u, "gone@pass.test")
	})
}
