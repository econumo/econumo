package notification_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// installedApp approves one more app for the env's user, so its rows can be stored.
func (e *sendEnv) installedApp() (client, approval vo.Id) {
	e.t.Helper()
	client = vo.MustParseId(e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: e.user.String()}))
	approval = vo.NewId()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.user.String(), ClientID: client.String(), Origin: "https://" + client.String() + ".example",
		Access: "read", Notifications: true, ApprovalID: approval.String()})
	return client, approval
}

func (e *sendEnv) session(user vo.Id) vo.Id {
	id := vo.NewId()
	e.users.sessions[id] = user
	return id
}

func (e *sendEnv) otherUser() vo.Id {
	id := vo.NewId().String()
	return vo.MustParseId(e.f.User(fixture.User{ID: id, Email: id + "@example.test"}))
}

func (e *sendEnv) appList(user, token vo.Id) *model.GetAppNotificationListResult {
	e.t.Helper()
	res, err := e.svc.ListAppNotifications(e.ctx, user, token)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func wantInvalidToken(t *testing.T, label string, err error) {
	t.Helper()
	if u, ok := errs.AsUnauthorized(err); !ok || u.Msg != "Invalid access token" {
		t.Fatalf("%s: %v, want the frozen 401", label, err)
	}
}

func wantJSON(t *testing.T, label string, v any, want string) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("%s: %s, want %s", label, b, want)
	}
}

func TestListAppNotifications(t *testing.T) {
	e := newSendEnv(t)
	session := e.session(e.user)
	bills, billsApproval := e.installedApp()
	muted, mutedApproval := e.installedApp()
	unlisted, unlistedApproval := e.installedApp()
	e.apps.notifying = []model.AppNotifyFacts{
		{ClientID: e.app, ApprovalID: e.approval, Name: "Notes", Logo: "data:image/png;base64,AAAA", Icon: "extension", Send: true, Dot: true},
		{ClientID: bills, ApprovalID: billsApproval, Name: "Bills", Icon: "receipt", Send: true},
		{ClientID: muted, ApprovalID: mutedApproval, Name: "Muted", Icon: "extension", Dot: true},
	}

	// Activated long before anything else: the list does not read when Send
	// was last turned on, only whether it is on.
	oldest := e.store("old", stored{firstSeen: e.now.AddDate(0, 0, -20)})
	billsRow := e.store("bill", stored{client: bills, approval: billsApproval, firstSeen: e.now.Add(-time.Hour)})
	newest := e.store("new", stored{firstSeen: e.now.Add(-30 * time.Minute)})
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notifications SET app_path = NULL WHERE id = ?"), newest.String()); err != nil {
		t.Fatal(err)
	}
	e.store("dismissed", stored{dismissed: true})
	e.store("expired", stored{firstSeen: e.now.AddDate(0, 0, -2), expires: e.now.Add(-time.Minute)})
	e.store("other-approval", stored{approval: vo.NewId()})
	e.store("muted", stored{client: muted, approval: mutedApproval})
	e.store("unlisted", stored{client: unlisted, approval: unlistedApproval})

	res, err := e.svc.ListAppNotifications(reqctx.WithLanguage(e.ctx, "de"), e.user, session)
	if err != nil {
		t.Fatal(err)
	}
	if e.apps.notifyingLang != "de" {
		t.Fatalf("NotifyingApps language = %q, want the request's", e.apps.notifyingLang)
	}
	expires := e.now.AddDate(0, 0, 7).Format(datetime.Layout)
	want := fmt.Sprintf(`{"items":[`+
		`{"id":%q,"appId":%q,"text":"old new","path":"","expiresAt":%q},`+
		`{"id":%q,"appId":%q,"text":"old bill","path":"/old","expiresAt":%q},`+
		`{"id":%q,"appId":%q,"text":"old old","path":"/old","expiresAt":%q}],`+
		`"apps":{%q:{"name":"Bills","logo":"","icon":"receipt"},%q:{"name":"Notes","logo":"data:image/png;base64,AAAA","icon":"extension"}}}`,
		newest, e.app, expires, billsRow, bills, expires, oldest, e.app, expires, bills, e.app)
	if bills.String() > e.app.String() {
		want = fmt.Sprintf(`{"items":[`+
			`{"id":%q,"appId":%q,"text":"old new","path":"","expiresAt":%q},`+
			`{"id":%q,"appId":%q,"text":"old bill","path":"/old","expiresAt":%q},`+
			`{"id":%q,"appId":%q,"text":"old old","path":"/old","expiresAt":%q}],`+
			`"apps":{%q:{"name":"Notes","logo":"data:image/png;base64,AAAA","icon":"extension"},%q:{"name":"Bills","logo":"","icon":"receipt"}}}`,
			newest, e.app, expires, billsRow, bills, expires, oldest, e.app, expires, e.app, bills)
	}
	wantJSON(t, "list", res, want)

	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: false, From: model.NotifyFromDef, To: model.NotifyToDef}
	wantJSON(t, "Inbox off", e.appList(e.user, session), `{"items":[],"apps":{}}`)

	other := e.otherUser()
	wantJSON(t, "no row", e.appList(other, e.session(other)), `{"items":[],"apps":{}}`)

	for label, token := range map[string]vo.Id{"personal token": vo.NewId(), "app token": e.token, "another user's session": e.session(other)} {
		_, err := e.svc.ListAppNotifications(e.ctx, e.user, token)
		wantInvalidToken(t, label, err)
	}
}

// rowWithout drops the state and updated_at lines of an appRowText dump.
func rowWithout(text string) string {
	var keep []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "state=") && !strings.HasPrefix(line, "updated_at=") {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

func TestDismiss_AppRow(t *testing.T) {
	e := newSendEnv(t)
	session := e.session(e.user)
	id := e.store("k1", stored{delivery: true})
	before := appRowText(e.harness, id)
	deliveries := fmt.Sprint(e.deliveries(id))
	dismiss := func(user, token vo.Id) error {
		_, err := e.svc.Dismiss(e.ctx, user, token, model.DismissNotificationRequest{Id: id.String()})
		return err
	}
	wantActive := func(label string) {
		t.Helper()
		if got := appRowText(e.harness, id); got != before {
			t.Fatalf("%s changed the row:\n%s\nwant\n%s", label, got, before)
		}
	}

	wantInvalidToken(t, "personal token", dismiss(e.user, vo.NewId()))
	wantInvalidToken(t, "app token", dismiss(e.user, e.token))
	wantActive("a refused dismissal")

	other := e.otherUser()
	requireCode(t, dismiss(other, e.session(other)), errs.CodeNotificationNotFound)
	requireCode(t, dismiss(other, vo.NewId()), errs.CodeNotificationNotFound)
	wantActive("another user's dismissal")

	e.apps.dismissErr = errs.NewNotFound("OAuth app not found")
	requireCode(t, dismiss(e.user, session), errs.CodeNotificationNotFound)
	wantActive("a dismissal of a gone app's row")
	e.apps.dismissErr = nil

	var locks []string
	e.users.onLock = func() { locks = append(locks, "user") }
	e.apps.onDismissLock = func() { locks = append(locks, "client") }
	e.clock.t = e.now.Add(time.Hour)
	if err := dismiss(e.user, session); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(locks) != "[user client]" {
		t.Fatalf("locks = %v, want the user row, then the client", locks)
	}
	n, err := e.repo.Get(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if n.State != model.NotificationDismissed || !n.UpdatedAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("row = %s updated %s, want dismissed at %s", n.State, n.UpdatedAt, e.now.Add(time.Hour))
	}
	dismissed := appRowText(e.harness, id)
	if rowWithout(dismissed) != rowWithout(before) {
		t.Fatalf("dismissal wrote more than the state and its time:\n%s\nwant\n%s", dismissed, before)
	}
	if got := fmt.Sprint(e.deliveries(id)); got != deliveries {
		t.Fatalf("deliveries = %s, want untouched %s", got, deliveries)
	}

	e.clock.t = e.now.Add(2 * time.Hour)
	if err := dismiss(e.user, session); err != nil {
		t.Fatalf("second dismissal: %v", err)
	}
	if got := appRowText(e.harness, id); got != dismissed {
		t.Fatalf("second dismissal changed the row:\n%s\nwant\n%s", got, dismissed)
	}
}

func TestDismiss_LowBalanceRowUnchanged(t *testing.T) {
	e := newListEnv(t)
	n := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	locks := 0
	e.users.onLock = func() { locks++ }
	if _, err := e.svc.Dismiss(e.ctx, e.user, vo.NewId(), model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
		t.Fatal(err)
	}
	if got := e.state(n.ID); got != model.NotificationDismissed {
		t.Fatalf("state = %s", got)
	}
	if locks != 0 {
		t.Fatalf("the user row was locked %d times", locks)
	}
}

func TestGetNotificationList_NeverReturnsAppRows(t *testing.T) {
	e := newSendEnv(t)
	e.store("k1", stored{})
	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON(t, "get-notification-list", res, `{"items":[],"reminder":null,"numberFormat":null}`)
}
