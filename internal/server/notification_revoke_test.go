package server_test

import (
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
)

// A password reset is the account reclaim, so the HTTP server must wire the
// notification feature into it: a chat linked by whoever held the account
// must not keep receiving its warnings.
func TestReclaim_RevokesTelegram(t *testing.T) {
	h := newEmailHarness(t)
	const email = "owner@example.test"
	h.mustRegister(email)
	var uid string
	if err := h.db.Raw.QueryRow(`SELECT id FROM users`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Raw.Exec(h.db.Rebind(`INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, connected_at)
		VALUES (?, ?, 'telegram', '1001', '777', 'Chat', '2026-12-01 00:00:00')`), vo.NewId().String(), uid); err != nil {
		t.Fatal(err)
	}
	if got, body := h.post("/api/v1/user/remind-password", map[string]string{"username": email}); got != http.StatusOK {
		t.Fatalf("remind = %d: %s", got, body)
	}
	msgs := h.mail.take()
	if len(msgs) != 1 {
		t.Fatalf("mails = %d", len(msgs))
	}
	if got, body := h.post("/api/v1/user/reset-password", map[string]string{
		"username": email, "code": resetCode.FindString(msgs[0].Text), "password": "a-brand-new-password",
	}); got != http.StatusOK {
		t.Fatalf("reset = %d: %s", got, body)
	}
	var n int
	if err := h.db.Raw.QueryRow(h.db.Rebind(`SELECT COUNT(*) FROM notification_destinations WHERE user_id = ?`), uid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("the Telegram link survived the reset")
	}
}
