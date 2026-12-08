package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
)

const noticeAdminToken = "notice-admin-token-0123456789abcdef"

// noticeMailer records every message and refuses one address the way an SMTP
// server would, quoting it.
type noticeMailer struct {
	mu       sync.Mutex
	attempts []mailer.Message
	msgs     []mailer.Message
	refuse   string
}

func (m *noticeMailer) Send(_ context.Context, msg mailer.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempts = append(m.attempts, msg)
	if msg.To == m.refuse {
		return fmt.Errorf("550 mailbox %s unavailable", msg.To)
	}
	m.msgs = append(m.msgs, msg)
	return nil
}

// noticeAttempts counts deleted-notice sends per address, refused ones included.
func (m *noticeMailer) noticeAttempts() map[string]int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := map[string]int{}
	for _, msg := range m.attempts {
		if msg.Subject == "Your Econumo account was deleted" {
			n[msg.To]++
		}
	}
	return n
}

func (m *noticeMailer) deletedNotices() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var to []string
	for _, msg := range m.msgs {
		if msg.Subject == "Your Econumo account was deleted" {
			to = append(to, msg.To)
		}
	}
	return to
}

type noticeServer struct {
	built *server.Built
	mail  *noticeMailer
	clk   *settableClock
}

func newNoticeServer(t *testing.T) *noticeServer {
	t.Helper()
	db := dbtest.New(t)
	e := &noticeServer{mail: &noticeMailer{}, clk: &settableClock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
	cfg := config.Config{
		DatabaseDriver:   db.Engine,
		CurrencyBase:     "USD",
		RateLimitWindow:  15 * time.Minute,
		UserDeletionDays: 30,
		AdminToken:       noticeAdminToken,
		MailFrom:         "noreply@econumo.test",
		AppURL:           "https://app.econumo.test",
	}
	built, err := server.BuildWithServices(cfg, db.Raw, server.Seams{
		Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar), Mailer: e.mail, Clock: e.clk})
	if err != nil {
		t.Fatalf("BuildWithServices: %v", err)
	}
	e.built = built
	return e
}

func (e *noticeServer) markedUser(t *testing.T, email string) string {
	t.Helper()
	ctx := context.Background()
	id, err := e.built.Users.AdminCreateUser(ctx, "Name", email, "secret-password")
	if err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	if err := e.built.Users.AdminMarkDeleted(ctx, email); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}
	return id.String()
}

func (e *noticeServer) deletedPage(t *testing.T, query string) []model.AdminDeletedUser {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/admin/deleted-users?"+query, nil)
	req.Header.Set("Authorization", "Bearer "+noticeAdminToken)
	rec := httptest.NewRecorder()
	e.built.Admin.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("deleted-users %s: %d %s", query, rec.Code, rec.Body.String())
	}
	var env struct {
		Data []model.AdminDeletedUser `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func TestDeletedNotice_AdminDeleteThroughTheBuiltServices(t *testing.T) {
	e := newNoticeServer(t)
	e.markedUser(t, "gone@notice.test")
	out, err := e.built.Users.AdminDelete(context.Background(), "gone@notice.test")
	if err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}
	if got := e.mail.deletedNotices(); len(got) != 1 || got[0] != "gone@notice.test" {
		t.Fatalf("deleted notices = %v, want one to gone@notice.test", got)
	}
	for _, m := range e.mail.msgs {
		if m.Subject == "Your Econumo account was deleted" && (strings.Contains(m.Text, "app.econumo.test") || strings.Contains(m.HTML, "app.econumo.test")) {
			t.Fatal("the deleted notice must carry no app link")
		}
	}
}

func TestDeletedNotice_SendFailureDuringThePass(t *testing.T) {
	e := newNoticeServer(t)
	first := e.markedUser(t, "first@notice.test")
	e.clk.t = e.clk.t.Add(time.Second)
	second := e.markedUser(t, "second@notice.test")
	e.mail.refuse = "first@notice.test"
	e.clk.t = e.clk.t.Add(31 * 24 * time.Hour)

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	res := e.built.Users.PurgeDeleted(context.Background())
	slog.SetDefault(prev)

	if res.Err != nil || res.Wiped != 2 || len(res.Failed) != 0 {
		t.Fatalf("PurgeDeleted = %+v, want both wiped", res)
	}
	if got := e.mail.deletedNotices(); len(got) != 1 || got[0] != "second@notice.test" {
		t.Fatalf("deleted notices = %v, want one to second@notice.test", got)
	}
	if got := e.mail.noticeAttempts(); len(got) != 2 || got["first@notice.test"] != 1 || got["second@notice.test"] != 1 {
		t.Fatalf("notice attempts = %v, want exactly one per address", got)
	}
	var line string
	for l := range strings.Lines(logs.String()) {
		if strings.Contains(l, "deletion: deleted notice failed") {
			line = l
		}
	}
	if line == "" || !strings.Contains(line, "user_id="+first) || !strings.Contains(line, "err_type=") {
		t.Fatalf("log = %s; want the failure with the user id and an error type", logs.String())
	}
	if strings.Contains(logs.String(), "first@notice.test") || strings.Contains(logs.String(), "mailbox") {
		t.Fatalf("log leaks the address or the error text: %s", logs.String())
	}

	since := url.QueryEscape("2026-01-01 00:00:00")
	page1 := e.deletedPage(t, "since="+since+"&limit=1")
	if len(page1) != 1 {
		t.Fatalf("page 1 = %+v, want one row", page1)
	}
	page2 := e.deletedPage(t, "since="+url.QueryEscape(page1[0].DeletedAt)+"&afterId="+page1[0].Id+"&limit=1")
	if len(page2) != 1 {
		t.Fatalf("page 2 = %+v, want one row", page2)
	}
	page3 := e.deletedPage(t, "since="+url.QueryEscape(page2[0].DeletedAt)+"&afterId="+page2[0].Id+"&limit=1")
	if len(page3) != 0 {
		t.Fatalf("page 3 = %+v, want none", page3)
	}
	seen := map[string]int{}
	for _, r := range append(page1, page2...) {
		seen[r.UserId]++
		if r.Id == "" || r.DeletedAt != e.clk.t.Format("2006-01-02 15:04:05") || r.Reason != "cli" || !r.LifetimeAccess {
			t.Fatalf("row = %+v; want an ordinary cli deletion with lifetime access at the pass time", r)
		}
	}
	if seen[first] != 1 || seen[second] != 1 {
		t.Fatalf("rows per user = %v, want one each for %s and %s", seen, first, second)
	}
}
