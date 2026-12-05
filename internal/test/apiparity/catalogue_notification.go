package apiparity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

// notification_settings: defaults, an update read back, an out-of-range
// refusal, and a readonly caller allowed to change the settings (the route is
// on the read-only allowlist). The harness has no bot token, so telegram reads
// as unavailable.
func init() {
	register(Scenario{Name: "notification_settings", Calls: func() []Call {
		return []Call{
			{Label: "get-settings-defaults", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "update-settings", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"enabled": false, "days": 7, "hour": 20}},
			{Label: "get-settings-after-update", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "err:update-settings-out-of-range", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"enabled": true, "days": 15, "hour": 4}},
			{Label: "update-settings-readonly", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "readonly",
				Body: map[string]any{"enabled": true, "days": 1, "hour": 5}},
		}
	}})
}

// notification_telegram: without a bot token connecting is unavailable, but
// confirm, cancel and disconnect still answer (a stored link can always be
// revoked); a readonly caller is allowed through on every route.
func init() {
	register(Scenario{Name: "notification_telegram", Calls: func() []Call {
		const pairingID = "01900000-0000-7000-8000-00000000a001"
		return []Call{
			{Label: "err:create-telegram-link-unavailable", Method: "POST", Path: "/api/v1/notification/create-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-blank", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-unknown-pairing", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": pairingID, "code": "123456"}},
			{Label: "err:cancel-telegram-link-blank", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "cancel-telegram-link-none", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": pairingID}},
			{Label: "disconnect-telegram-none", Method: "POST", Path: "/api/v1/notification/disconnect-telegram", Auth: "owner", Body: map[string]any{}},
			{Label: "err:create-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/create-telegram-link", Auth: "readonly", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "readonly",
				Body: map[string]any{"pairingId": pairingID, "code": "123456"}},
			{Label: "cancel-telegram-link-readonly", Method: "POST", Path: "/api/v1/notification/cancel-telegram-link", Auth: "readonly",
				Body: map[string]any{"pairingId": pairingID}},
			{Label: "disconnect-telegram-readonly", Method: "POST", Path: "/api/v1/notification/disconnect-telegram", Auth: "readonly", Body: map[string]any{}},
		}
	}})
}

const (
	parityPairingID = "40000000-0000-4000-8000-00000000a001"
	parityChallenge = "246810"
)

// seedOwnerPairing stands in for the bot's /start: the owner's pending pairing
// with a known challenge, hashed the way the notification feature stores it.
func seedOwnerPairing(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	var gen int64
	if err := h.db.Raw.QueryRowContext(ctx, h.db.Rebind(`SELECT credentials_generation FROM users WHERE id = ?`), OwnerID).Scan(&gen); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(parityPairingID + ":" + parityChallenge))
	if _, err := h.db.Raw.ExecContext(ctx, h.db.Rebind(`INSERT INTO telegram_pairings
		(id, user_id, bot_id, chat_id, display_name, challenge_hash, attempts, credentials_generation, expires_at)
		VALUES (?, ?, ?, 5001, 'Parity Chat', ?, 0, ?, ?)`),
		parityPairingID, OwnerID, ParityBot.ID, hex.EncodeToString(sum[:]), gen, ClockTime.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
}

// notification_telegram_link: with a known bot, connecting is available and
// create-telegram-link returns the deep link (its start code redacted); a
// wrong challenge is refused and counted, the right one connects the chat,
// the spent pairing is gone, and disconnect removes the link again.
func init() {
	register(Scenario{Name: "notification_telegram_link", Telegram: true, Calls: func() []Call {
		return []Call{
			{Label: "get-settings-available", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "create-telegram-link", Method: "POST", Path: "/api/v1/notification/create-telegram-link", Auth: "owner", Body: map[string]any{}},
			{Label: "get-settings-pending", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{},
				Setup: seedOwnerPairing},
			{Label: "err:confirm-telegram-link-wrong-code", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": parityPairingID, "code": "000000"}},
			{Label: "confirm-telegram-link", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": parityPairingID, "code": parityChallenge}},
			{Label: "get-settings-connected", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-telegram-link-spent", Method: "POST", Path: "/api/v1/notification/confirm-telegram-link", Auth: "owner",
				Body: map[string]any{"pairingId": parityPairingID, "code": parityChallenge}},
			{Label: "disconnect-telegram", Method: "POST", Path: "/api/v1/notification/disconnect-telegram", Auth: "owner", Body: map[string]any{}},
			{Label: "get-settings-disconnected", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
		}
	}})
}
