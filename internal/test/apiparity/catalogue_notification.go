package apiparity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
)

// notification_settings: defaults, an update read back, out-of-range and
// inverted-range refusals, and a readonly caller allowed to change the settings (the route is
// on the read-only allowlist). The harness has no bot token, so the channels
// list holds the Inbox alone.
func init() {
	register(Scenario{Name: "notification_settings", Calls: func() []Call {
		return []Call{
			{Label: "get-settings-defaults", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "update-settings", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"from": 7, "to": 20, "lowBalance": false, "inbox": false}},
			{Label: "get-settings-after-update", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "err:update-settings-out-of-range", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"from": 4, "to": 24, "lowBalance": true, "inbox": true}},
			{Label: "err:update-settings-start-not-before-end", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"from": 12, "to": 12, "lowBalance": true, "inbox": true}},
			{Label: "update-settings-readonly", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "readonly",
				Body: map[string]any{"from": 5, "to": 6, "lowBalance": true, "inbox": true}},
		}
	}})
}

// notification_channels: without a bot token connecting is unavailable, but
// confirm, cancel and disconnect still answer (a stored link can always be
// revoked); the Inbox and unknown providers are refused on every route; a
// readonly caller is allowed through on every route.
func init() {
	register(Scenario{Name: "notification_channels", Calls: func() []Call {
		const verificationID = "01900000-0000-7000-8000-00000000a001"
		tg := func(extra map[string]any) map[string]any {
			body := map[string]any{"provider": "telegram"}
			for k, v := range extra {
				body[k] = v
			}
			return body
		}
		return []Call{
			{Label: "err:start-channel-link-unavailable", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "owner", Body: tg(nil)},
			{Label: "err:start-channel-link-blank", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:start-channel-link-inbox", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "owner",
				Body: map[string]any{"provider": "inbox"}},
			{Label: "err:start-channel-link-unknown", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "owner",
				Body: map[string]any{"provider": "carrier-pigeon"}},
			{Label: "err:confirm-channel-link-blank", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-channel-link-unknown-provider", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner",
				Body: map[string]any{"provider": "carrier-pigeon", "verificationId": verificationID, "code": "123456"}},
			{Label: "err:confirm-channel-link-unknown-verification", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner",
				Body: tg(map[string]any{"verificationId": verificationID, "code": "123456"})},
			{Label: "err:cancel-channel-link-blank", Method: "POST", Path: "/api/v1/notification/cancel-channel-link", Auth: "owner", Body: map[string]any{}},
			{Label: "err:cancel-channel-link-unknown-provider", Method: "POST", Path: "/api/v1/notification/cancel-channel-link", Auth: "owner",
				Body: map[string]any{"provider": "carrier-pigeon", "verificationId": verificationID}},
			{Label: "cancel-channel-link-none", Method: "POST", Path: "/api/v1/notification/cancel-channel-link", Auth: "owner",
				Body: tg(map[string]any{"verificationId": verificationID})},
			{Label: "err:disconnect-channel-blank", Method: "POST", Path: "/api/v1/notification/disconnect-channel", Auth: "owner", Body: map[string]any{}},
			{Label: "err:disconnect-channel-unknown-provider", Method: "POST", Path: "/api/v1/notification/disconnect-channel", Auth: "owner",
				Body: map[string]any{"provider": "carrier-pigeon"}},
			{Label: "disconnect-channel-none", Method: "POST", Path: "/api/v1/notification/disconnect-channel", Auth: "owner", Body: tg(nil)},
			{Label: "err:start-channel-link-readonly", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "readonly", Body: tg(nil)},
			{Label: "err:confirm-channel-link-readonly", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "readonly",
				Body: tg(map[string]any{"verificationId": verificationID, "code": "123456"})},
			{Label: "cancel-channel-link-readonly", Method: "POST", Path: "/api/v1/notification/cancel-channel-link", Auth: "readonly",
				Body: tg(map[string]any{"verificationId": verificationID})},
			{Label: "disconnect-channel-readonly", Method: "POST", Path: "/api/v1/notification/disconnect-channel", Auth: "readonly", Body: tg(nil)},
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
	if _, err := h.db.Raw.ExecContext(ctx, h.db.Rebind(`INSERT INTO notification_verifications
		(id, user_id, provider, stage, secret_hash, address, sender_instance_id, display_name, attempts, credentials_generation, expires_at)
		VALUES (?, ?, 'telegram', 'challenge', ?, '5001', ?, 'Parity Chat', 0, ?, ?)`),
		parityPairingID, OwnerID, hex.EncodeToString(sum[:]), strconv.FormatInt(ParityBot.ID, 10), gen, ClockTime.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
}

// notification_channel_link: with a known bot, telegram is listed and
// connecting is available; start-channel-link returns the deep link (its start
// code redacted); a wrong challenge is refused and counted, the right one
// connects the chat, the spent verification is gone, and disconnect removes
// the link again.
func init() {
	register(Scenario{Name: "notification_channel_link", Telegram: true, Calls: func() []Call {
		confirm := func(code string) map[string]any {
			return map[string]any{"provider": "telegram", "verificationId": parityPairingID, "code": code}
		}
		return []Call{
			{Label: "get-settings-available", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "start-channel-link", Method: "POST", Path: "/api/v1/notification/start-channel-link", Auth: "owner",
				Body: map[string]any{"provider": "telegram"}},
			{Label: "get-settings-pending", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{},
				Setup: seedOwnerPairing},
			{Label: "err:confirm-channel-link-wrong-code", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner",
				Body: confirm("000000")},
			{Label: "confirm-channel-link", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner",
				Body: confirm(parityChallenge)},
			{Label: "get-settings-connected", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
			{Label: "err:confirm-channel-link-spent", Method: "POST", Path: "/api/v1/notification/confirm-channel-link", Auth: "owner",
				Body: confirm(parityChallenge)},
			{Label: "disconnect-channel", Method: "POST", Path: "/api/v1/notification/disconnect-channel", Auth: "owner",
				Body: map[string]any{"provider": "telegram"}},
			{Label: "get-settings-disconnected", Method: "GET", Path: "/api/v1/notification/get-settings", Auth: "owner", Body: map[string]any{}},
		}
	}})
}

const (
	parityOwnerWarningID = "40000000-0000-4000-8000-00000000b001"
	parityGuestWarningID = "40000000-0000-4000-8000-00000000b002"
)

// seedWarnings stands in for the reconciler: an active warning on the owner's
// Txn1 (an expense from Cash) and one belonging to the guest. The list
// projects the account again, so Txn1 is made a real uncovered payment:
// entered two days ago, dated tomorrow, larger than the balance.
func seedWarnings(t *testing.T, h *Harness) {
	t.Helper()
	repo := notificationrepo.NewRepo(h.db.Engine, h.db.TX)
	day := ClockTime.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
	activated := ClockTime.Add(-time.Hour)
	if _, err := h.db.Raw.ExecContext(context.Background(),
		h.db.Rebind(`UPDATE transactions SET amount = ?, spent_at = ?, created_at = ? WHERE id = ?`),
		"1012.50000000", day.Format(time.DateTime), ClockTime.Add(-48*time.Hour).Format(time.DateTime), Txn1); err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct{ id, user, account, payment string }{
		{parityOwnerWarningID, OwnerID, OwnerAccount, Txn1},
		{parityGuestWarningID, GuestID, SharedAccount, Txn2},
	} {
		amount, needed := vo.NewDecimal("12.5"), vo.NewDecimal("2.345")
		if err := repo.Insert(context.Background(), &model.Notification{
			ID: vo.MustParseId(w.id), UserID: vo.MustParseId(w.user), AccountID: vo.MustParseId(w.account),
			Kind: model.NotificationKindLowBalance, State: model.NotificationActive,
			PaymentKind: model.PaymentKindTransaction, PaymentID: vo.MustParseId(w.payment),
			PaymentDate: &day, Amount: &amount, Needed: &needed,
			FirstSeenAt: activated.Add(-5 * time.Minute), ActivatedAt: &activated, UpdatedAt: activated,
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// notification_list: the owner's active warning is listed with its account,
// currency and payee name, and the amounts the projection finds now (not the
// stored ones) at the currency's precision; with the Inbox switch off the
// list is empty and turning it back on lists the warning again; another
// user's warning cannot be dismissed; a dismissal is final and repeatable;
// a readonly caller reaches dismiss (not found here, never 402).
func init() {
	register(Scenario{Name: "notification_list", Calls: func() []Call {
		return []Call{
			{Label: "get-notification-list", Method: "GET", Path: "/api/v1/notification/get-notification-list", Auth: "owner", Body: map[string]any{},
				Setup: seedWarnings},
			{Label: "update-settings-inbox-off", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"from": 9, "to": 22, "lowBalance": true, "inbox": false}},
			{Label: "get-notification-list-inbox-off", Method: "GET", Path: "/api/v1/notification/get-notification-list", Auth: "owner", Body: map[string]any{}},
			{Label: "update-settings-inbox-on", Method: "POST", Path: "/api/v1/notification/update-settings", Auth: "owner",
				Body: map[string]any{"from": 9, "to": 22, "lowBalance": true, "inbox": true}},
			{Label: "get-notification-list-inbox-on", Method: "GET", Path: "/api/v1/notification/get-notification-list", Auth: "owner", Body: map[string]any{}},
			{Label: "err:dismiss-notification-blank", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "owner", Body: map[string]any{}},
			{Label: "err:dismiss-notification-foreign", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "owner",
				Body: map[string]any{"id": parityGuestWarningID}},
			{Label: "dismiss-notification", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "owner",
				Body: map[string]any{"id": parityOwnerWarningID}},
			{Label: "dismiss-notification-again", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "owner",
				Body: map[string]any{"id": parityOwnerWarningID}},
			{Label: "get-notification-list-after-dismiss", Method: "GET", Path: "/api/v1/notification/get-notification-list", Auth: "owner", Body: map[string]any{}},
			{Label: "err:dismiss-notification-readonly-unknown", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "readonly",
				Body: map[string]any{"id": parityOwnerWarningID}},
		}
	}})
}

// Fixed subscription keys of the parity browsers: a P-256 point and a 16-byte
// auth secret, so the device rows are the same on every run.
const (
	parityP256dh      = "BK_TSrrd5Zc9pqHjDD7ytjeN8RroFNGiqTJO2Y61Iw648MHhwhbmhaqRo0UU_J21O4_VUk0FRFUoh5SYQG9MbSg"
	parityP256dhOther = "BBLRdbP-qP74B6xbGIk1cgfjLVYwOIabTDRZmmlfMgnEIoUNAojlF_eF-tjn2Ms_QOCZvbu0QZ7ypxHKwVEI-Hk"
	parityPushAuth    = "Z2w-SBmGd4xMnOL2WqmbFw"
	parityEndpoint    = "https://fcm.googleapis.com/fcm/send/apiparity-"
)

// notification_push_devices: with web push offered, get-settings lists the
// webpush entry with the VAPID public key; a device enrolled from one session
// is listed as not this session's from another; a stale public key answers
// keyChanged, another user's endpoint taken, and a replaced device that is
// not the caller's replacedGone; another user's device id is removed as a
// no-op; the owner's removal drops it from the list; a readonly user enrols
// and removes (allowlisted, never 402); a PAT cannot enrol but can remove.
func init() {
	register(Scenario{Name: "notification_push_devices", WebPush: true, Calls: func() []Call {
		key, err := config.ParseWebPushKey(ParityVAPIDKey)
		if err != nil {
			panic(err)
		}
		pub := webpush.PublicKeyB64(key)
		add := func(n, label, publicKey, p256dh string, replaces *string) map[string]any {
			body := map[string]any{
				"provider": model.ProviderWebPush, "publicKey": publicKey, "label": label,
				"subscription": map[string]any{"endpoint": parityEndpoint + n,
					"keys": map[string]any{"p256dh": p256dh, "auth": parityPushAuth}},
			}
			if replaces != nil {
				body["replaces"] = replaces
			}
			return body
		}
		remove := func(id *string) map[string]any {
			return map[string]any{"provider": model.ProviderWebPush, "deviceId": id}
		}
		const (
			addPath    = "/api/v1/notification/add-channel-device"
			removePath = "/api/v1/notification/remove-channel-device"
			settings   = "/api/v1/notification/get-settings"
		)
		var ownerDevice, guestDevice, readonlyDevice, patDevice string
		return []Call{
			{Label: "get-settings-push-on", Method: "GET", Path: settings, Auth: "owner", Body: map[string]any{}},
			{Label: "add-channel-device", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("1", "Firefox on Linux", pub, parityP256dh, nil), CaptureIDInto: &ownerDevice, CapturePath: "data.device.id"},
			{Label: "get-settings-this-session", Method: "GET", Path: settings, Auth: "owner", Body: map[string]any{}},
			{Label: "get-settings-other-session", Method: "GET", Path: settings, Auth: "owner2", Body: map[string]any{}},
			{Label: "add-channel-device-repeat", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("1", "Firefox on Linux", pub, parityP256dh, nil)},
			{Label: "add-channel-device-key-changed", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("1", "Firefox on Linux", "BOldKeyOldKeyOldKey", parityP256dh, nil)},
			{Label: "add-channel-device-guest", Method: "POST", Path: addPath, Auth: "guest",
				Body: add("2", "Safari on iPhone", pub, parityP256dhOther, nil), CaptureIDInto: &guestDevice, CapturePath: "data.device.id"},
			{Label: "add-channel-device-taken", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("2", "Chrome on Android", pub, parityP256dh, nil)},
			{Label: "add-channel-device-replaced-gone", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("3", "Chrome on Android", pub, parityP256dh, &guestDevice)},
			{Label: "remove-channel-device-foreign", Method: "POST", Path: removePath, Auth: "guest", Body: remove(&ownerDevice)},
			{Label: "get-settings-after-foreign-remove", Method: "GET", Path: settings, Auth: "owner", Body: map[string]any{}},
			{Label: "remove-channel-device", Method: "POST", Path: removePath, Auth: "owner", Body: remove(&ownerDevice)},
			{Label: "get-settings-after-remove", Method: "GET", Path: settings, Auth: "owner", Body: map[string]any{}},
			{Label: "err:add-channel-device-blank", Method: "POST", Path: addPath, Auth: "owner", Body: map[string]any{}},
			{Label: "err:remove-channel-device-blank", Method: "POST", Path: removePath, Auth: "owner", Body: map[string]any{}},
			{Label: "add-channel-device-readonly", Method: "POST", Path: addPath, Auth: "readonly",
				Body: add("4", "Edge on Windows", pub, parityP256dh, nil), CaptureIDInto: &readonlyDevice, CapturePath: "data.device.id"},
			{Label: "remove-channel-device-readonly", Method: "POST", Path: removePath, Auth: "readonly", Body: remove(&readonlyDevice)},
			{Label: "err:add-channel-device-pat", Method: "POST", Path: addPath, Auth: "pat",
				Body: add("5", "Script", pub, parityP256dh, nil)},
			{Label: "add-channel-device-for-pat", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("5", "Firefox on Linux", pub, parityP256dh, nil), CaptureIDInto: &patDevice, CapturePath: "data.device.id"},
			{Label: "remove-channel-device-pat", Method: "POST", Path: removePath, Auth: "pat", Body: remove(&patDevice)},
			{Label: "get-settings-after-pat-remove", Method: "GET", Path: settings, Auth: "owner", Body: map[string]any{}},
		}
	}})
}

// seedTelegramChats stands in for confirmed links: the owner's and the
// readonly user's chats under the parity bot.
func seedTelegramChats(t *testing.T, h *Harness) {
	t.Helper()
	repo := notificationrepo.NewDestinationRepo(h.db.Engine, h.db.TX)
	for _, c := range []struct{ id, user, chat string }{
		{"40000000-0000-4000-8000-00000000c001", OwnerID, "5001"},
		{"40000000-0000-4000-8000-00000000c003", ReadonlyID, "5003"},
	} {
		if err := repo.ConnectDestination(context.Background(), model.Destination{
			ID: vo.MustParseId(c.id), UserID: vo.MustParseId(c.user), Provider: model.ProviderTelegram,
			Address: c.chat, SenderInstanceID: strconv.FormatInt(ParityBot.ID, 10), DisplayName: "Parity Chat", ConnectedAt: ClockTime,
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
}

// notification_test_send: a test to the owner's Telegram chat and to a push
// device is sent; a second test to the same chat at once is refused with the
// frozen 429 (the harness clock does not move); a full-scope PAT tests a
// device; a device the caller cannot test, the Inbox, an unknown provider and
// malformed bodies are refused; a readonly caller tests their chat (the route
// is on the read-only allowlist) and a read-scoped token is refused.
func init() {
	register(Scenario{Name: "notification_test_send", Telegram: true, WebPush: true, Calls: func() []Call {
		key, err := config.ParseWebPushKey(ParityVAPIDKey)
		if err != nil {
			panic(err)
		}
		pub := webpush.PublicKeyB64(key)
		add := func(n, label string) map[string]any {
			return map[string]any{
				"provider": model.ProviderWebPush, "publicKey": pub, "label": label,
				"subscription": map[string]any{"endpoint": parityEndpoint + "test-" + n,
					"keys": map[string]any{"p256dh": parityP256dh, "auth": parityPushAuth}},
			}
		}
		push := func(id *string) map[string]any {
			return map[string]any{"provider": model.ProviderWebPush, "deviceId": id}
		}
		tg := map[string]any{"provider": model.ProviderTelegram}
		const (
			path    = "/api/v1/notification/send-test-notification"
			addPath = "/api/v1/notification/add-channel-device"
		)
		var ownerDevice, secondDevice string
		missing := "01900000-0000-7000-8000-00000000c002"
		return []Call{
			{Label: "send-test-notification-telegram", Method: "POST", Path: path, Auth: "owner", Body: tg, Setup: seedTelegramChats},
			{Label: "err:send-test-notification-too-soon", Method: "POST", Path: path, Auth: "owner", Body: tg},
			{Label: "add-channel-device", Method: "POST", Path: addPath, Auth: "owner",
				Body: add("1", "Firefox on Linux"), CaptureIDInto: &ownerDevice, CapturePath: "data.device.id"},
			{Label: "send-test-notification-webpush", Method: "POST", Path: path, Auth: "owner", Body: push(&ownerDevice)},
			{Label: "add-channel-device-second-session", Method: "POST", Path: addPath, Auth: "owner2",
				Body: add("2", "Safari on iPhone"), CaptureIDInto: &secondDevice, CapturePath: "data.device.id"},
			{Label: "send-test-notification-pat", Method: "POST", Path: path, Auth: "pat", Body: push(&secondDevice)},
			{Label: "err:send-test-notification-not-connected", Method: "POST", Path: path, Auth: "owner", Body: push(&missing)},
			{Label: "err:send-test-notification-inbox", Method: "POST", Path: path, Auth: "owner", Body: map[string]any{"provider": "inbox"}},
			{Label: "err:send-test-notification-unknown", Method: "POST", Path: path, Auth: "owner", Body: map[string]any{"provider": "carrier-pigeon"}},
			{Label: "err:send-test-notification-blank", Method: "POST", Path: path, Auth: "owner", Body: map[string]any{}},
			{Label: "err:send-test-notification-device-blank", Method: "POST", Path: path, Auth: "owner",
				Body: map[string]any{"provider": model.ProviderWebPush}},
			{Label: "err:send-test-notification-device-invalid", Method: "POST", Path: path, Auth: "owner",
				Body: map[string]any{"provider": model.ProviderWebPush, "deviceId": "not-a-uuid"}},
			{Label: "send-test-notification-readonly", Method: "POST", Path: path, Auth: "readonly", Body: tg},
			{Label: "err:send-test-notification-read-scope", Method: "POST", Path: path, Auth: "read", Body: tg},
		}
	}})
}

const parityReminderID = "40000000-0000-4000-8000-00000000d001"

// parityReminderClock is 20:30 UTC (the owner's zone) on ClockTime's day:
// past the default 20:00 reminder hour, before the 22:00 range end, on a day
// the fixture logged nothing for the owner, and before seedWarnings' payment.
var parityReminderClock = time.Date(ClockTime.Year(), ClockTime.Month(), ClockTime.Day(), 20, 30, 0, 0, time.UTC)

// seedReminder stands in for the reminder pass: today's active reminder for
// the owner, ending at 22:00.
func seedReminder(t *testing.T, h *Harness) {
	t.Helper()
	repo := notificationrepo.NewRepo(h.db.Engine, h.db.TX)
	now := parityReminderClock
	expires := time.Date(now.Year(), now.Month(), now.Day(), 22, 0, 0, 0, time.UTC)
	activated := now.Add(-30 * time.Minute)
	ok, err := repo.InsertReminder(context.Background(), &model.Notification{
		ID: vo.MustParseId(parityReminderID), UserID: vo.MustParseId(OwnerID),
		Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: now.Format(time.DateOnly), FirstSeenAt: activated, ActivatedAt: &activated, UpdatedAt: activated,
		ExpiresAt: &expires,
	})
	if err != nil || !ok {
		t.Fatalf("seed reminder: inserted %v, err %v", ok, err)
	}
}

// seedWarningsAndReminder lists the owner's warning next to the reminder.
func seedWarningsAndReminder(t *testing.T, h *Harness) {
	t.Helper()
	seedWarnings(t, h)
	seedReminder(t, h)
}

// checkListReminder asserts the list's reminder id (or its absence) and that
// the owner's warning is listed among the items, never as the reminder.
func checkListReminder(want string) func(t *testing.T, body []byte) {
	return func(t *testing.T, body []byte) {
		t.Helper()
		var env struct {
			Data struct {
				Items    []json.RawMessage `json:"items"`
				Reminder *struct {
					Id        string `json:"id"`
					Date      string `json:"date"`
					ExpiresAt string `json:"expiresAt"`
				} `json:"reminder"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatal(err)
		}
		if len(env.Data.Items) != 1 || !strings.Contains(string(env.Data.Items[0]), `"id":"`+parityOwnerWarningID+`"`) {
			t.Fatalf("items = %s, want the owner's warning alone", env.Data.Items)
		}
		r := env.Data.Reminder
		switch {
		case want == "" && r != nil:
			t.Fatalf("reminder = %+v, want null", *r)
		case want != "" && r == nil:
			t.Fatalf("reminder = null, want %s", want)
		case want != "" && (r.Id != want || r.Date != parityReminderClock.Format(time.DateOnly) ||
			r.ExpiresAt != parityReminderClock.Format(time.DateOnly)+" 22:00:00"):
			t.Fatalf("reminder = %+v, want %s ending at 22:00 that day", *r, want)
		}
	}
}

// notification_reminder: with the clock pinned inside the owner's reminder
// window, switching the reminder on answers the settings; today's active row
// is listed apart from the owner's warning and, once dismissed, is gone from
// the list while the warning stays; an hour past the range is moved to its last hour, an hour outside 5-22
// is refused, and a readonly caller is refused with 402 (the route is not on
// the read-only allowlist).
func init() {
	register(Scenario{Name: "notification_reminder", Clock: parityReminderClock, Calls: func() []Call {
		const (
			update = "/api/v1/notification/update-reminder"
			list   = "/api/v1/notification/get-notification-list"
		)
		return []Call{
			{Label: "update-reminder-on", Method: "POST", Path: update, Auth: "owner", Body: map[string]any{"reminder": true}},
			{Label: "get-notification-list-reminder", Method: "GET", Path: list, Auth: "owner", Body: map[string]any{},
				Setup: seedWarningsAndReminder, Check: checkListReminder(parityReminderID)},
			{Label: "dismiss-notification-reminder", Method: "POST", Path: "/api/v1/notification/dismiss-notification", Auth: "owner",
				Body: map[string]any{"id": parityReminderID}},
			{Label: "get-notification-list-reminder-dismissed", Method: "GET", Path: list, Auth: "owner", Body: map[string]any{},
				Check: checkListReminder("")},
			{Label: "update-reminder-hour-clamped", Method: "POST", Path: update, Auth: "owner", Body: map[string]any{"reminderHour": 22}},
			{Label: "err:update-reminder-hour-range", Method: "POST", Path: update, Auth: "owner", Body: map[string]any{"reminderHour": 4}},
			{Label: "err:update-reminder-readonly", Method: "POST", Path: update, Auth: "readonly", Body: map[string]any{"reminder": true},
				ExpectStatus: 402},
		}
	}})
}
