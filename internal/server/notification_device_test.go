package server_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	addDevicePath    = "/api/v1/notification/add-channel-device"
	removeDevicePath = "/api/v1/notification/remove-channel-device"
	devicePassword   = "correct-horse-battery"
)

type pushServer struct {
	t    *testing.T
	db   *dbtest.DB
	f    *fixture.Builder
	ts   *httptest.Server
	pub  string
	push *webpush.Fake
}

func newPushServer(t *testing.T, wrap func(appnotification.DestinationRepository) appnotification.DestinationRepository) pushServer {
	t.Helper()
	db := dbtest.New(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DatabaseDriver:  db.Engine,
		CurrencyBase:    "USD",
		RateLimitWindow: 15 * time.Minute,
		AppURL:          "https://app.example.test",
	}
	push := &webpush.Fake{}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{
		Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		WebPush: push, WebPushKey: key,
		NotificationDestinations: wrap,
	}))
	t.Cleanup(ts.Close)
	return pushServer{t: t, db: db, f: fixture.New(t, db).WithCrypto(""), ts: ts, pub: webpush.PublicKeyB64(key), push: push}
}

func (h pushServer) do(method, path, token, idemKey string, body any) (int, map[string]any, string) {
	h.t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, h.ts.URL+path, rdr)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		h.t.Fatalf("%s %s: response is not JSON: %q", method, path, raw)
	}
	return resp.StatusCode, parsed, string(raw)
}

// login signs the user in with a real login-user session.
func (h pushServer) login(email string) string {
	h.t.Helper()
	status, out, raw := h.do("POST", "/api/v1/user/login-user", "", "", map[string]any{"username": email, "password": devicePassword})
	token, _ := out["token"].(string)
	if status != http.StatusOK || token == "" {
		h.t.Fatalf("login-user: %d %s", status, raw)
	}
	return token
}

func (h pushServer) user(email string) string {
	h.t.Helper()
	id := h.f.User(fixture.User{Email: email, Password: devicePassword})
	h.f.DefaultOptions(id)
	return id
}

type pushSub struct{ endpoint, p256dh, auth string }

func newPushSub(t *testing.T, endpoint string) pushSub {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	if _, err := rand.Read(auth); err != nil {
		t.Fatal(err)
	}
	return pushSub{endpoint: endpoint, p256dh: base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), auth: base64.RawURLEncoding.EncodeToString(auth)}
}

func (h pushServer) addBody(s pushSub, label string) map[string]any {
	return map[string]any{
		"provider": model.ProviderWebPush, "publicKey": h.pub, "label": label,
		"subscription": map[string]any{"endpoint": s.endpoint, "keys": map[string]any{"p256dh": s.p256dh, "auth": s.auth}},
	}
}

func pushDevices(t *testing.T, settings map[string]any) []map[string]any {
	t.Helper()
	data, _ := settings["data"].(map[string]any)
	channels, _ := data["channels"].([]any)
	for _, c := range channels {
		ch, _ := c.(map[string]any)
		if ch["provider"] == model.ProviderWebPush {
			var out []map[string]any
			for _, d := range ch["devices"].([]any) {
				out = append(out, d.(map[string]any))
			}
			return out
		}
	}
	t.Fatalf("no webpush channel in %v", settings)
	return nil
}

func addedDeviceID(t *testing.T, out map[string]any) string {
	t.Helper()
	data, _ := out["data"].(map[string]any)
	device, _ := data["device"].(map[string]any)
	id, _ := device["id"].(string)
	if data["result"] != model.AddDeviceOK || id == "" {
		t.Fatalf("add = %v, want ok with a device", out)
	}
	return id
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &logs
}

// thisSession follows the session making each request, on both routes that
// return the settings.
func TestPushDevice_ThisSessionFollowsTheCaller(t *testing.T) {
	h := newPushServer(t, nil)
	h.user("push@example.test")
	one, two := h.login("push@example.test"), h.login("push@example.test")
	status, out, raw := h.do("POST", addDevicePath, one, "", h.addBody(newPushSub(t, "https://fcm.googleapis.com/fcm/send/this-session"), "iPhone"))
	if status != http.StatusOK {
		t.Fatalf("add: %d %s", status, raw)
	}
	id := addedDeviceID(t, out)
	update := map[string]any{"from": 9, "to": 22, "lowBalance": true, "inbox": true}
	for _, c := range []struct {
		token string
		want  bool
	}{{one, true}, {two, false}} {
		_, got, _ := h.do("GET", "/api/v1/notification/get-settings", c.token, "", nil)
		_, updated, _ := h.do("POST", "/api/v1/notification/update-settings", c.token, "", update)
		for label, settings := range map[string]map[string]any{"get-settings": got, "update-settings": updated} {
			devices := pushDevices(t, settings)
			if len(devices) != 1 || devices[0]["id"] != id || devices[0]["thisSession"] != c.want || devices[0]["state"] != model.PushDeviceActive {
				t.Fatalf("%s: devices = %v, want thisSession %v", label, devices, c.want)
			}
		}
	}
}

func TestPushDevice_ValidationLogCarriesNoSubmittedValues(t *testing.T) {
	h := newPushServer(t, nil)
	h.user("push@example.test")
	token := h.login("push@example.test")
	logs := captureLogs(t)
	const (
		sentinelEndpoint = "https://sentinel-endpoint-91c2.example/push"
		sentinelP256dh   = "sentinelp256dh91c2"
		sentinelAuth     = "sentinelauth91c2"
		sentinelLabel    = "sentinel-label-91c2"
	)
	body := h.addBody(pushSub{endpoint: sentinelEndpoint, p256dh: sentinelP256dh, auth: sentinelAuth}, sentinelLabel)
	status, _, raw := h.do("POST", addDevicePath, token, newKey(t), body)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", status, raw)
	}
	if !strings.Contains(logs.String(), "add-channel-device") && !strings.Contains(logs.String(), addDevicePath) {
		t.Fatalf("no access-log line for the request:\n%s", logs.String())
	}
	for _, s := range []string{"sentinel-endpoint-91c2", sentinelP256dh, sentinelAuth, sentinelLabel} {
		if strings.Contains(logs.String(), s) || strings.Contains(raw, s) {
			t.Fatalf("%q reached the log or the response:\nlog: %s\nresponse: %s", s, logs.String(), raw)
		}
	}
}

// leakyLookup fails the endpoint lookup with an error quoting the endpoint,
// as a driver error could.
type leakyLookup struct {
	appnotification.DestinationRepository
}

func (leakyLookup) PushDestinationByAddress(_ context.Context, address string) (*model.Destination, error) {
	return nil, errors.New("lookup failed for " + address)
}

func TestPushDevice_StorageErrorTextStaysOutOfTheLog(t *testing.T) {
	h := newPushServer(t, func(r appnotification.DestinationRepository) appnotification.DestinationRepository {
		return leakyLookup{r}
	})
	h.user("push@example.test")
	token := h.login("push@example.test")
	logs := captureLogs(t)
	const sentinel = "sentinel-storage-4d1e"
	status, _, raw := h.do("POST", addDevicePath, token, newKey(t), h.addBody(newPushSub(t, "https://fcm.googleapis.com/fcm/send/"+sentinel), "iPhone"))
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d: %s", status, raw)
	}
	if !strings.Contains(logs.String(), "notification device storage") {
		t.Fatalf("no storage error in the log:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), sentinel) || strings.Contains(raw, sentinel) {
		t.Fatalf("the endpoint reached the log or the response:\nlog: %s\nresponse: %s", logs.String(), raw)
	}
}

// leakyList fails the device list read with an error quoting an endpoint, as
// a driver error could.
type leakyList struct {
	appnotification.DestinationRepository
}

const listSentinel = "https://fcm.googleapis.com/fcm/send/sentinel-list-7b3a"

func (r leakyList) Destinations(ctx context.Context, userID vo.Id, provider string) ([]model.Destination, error) {
	if provider == model.ProviderWebPush {
		return nil, errors.New("list failed for " + listSentinel)
	}
	return r.DestinationRepository.Destinations(ctx, userID, provider)
}

func TestPushDevice_SettingsListErrorTextStaysOutOfTheLog(t *testing.T) {
	h := newPushServer(t, func(r appnotification.DestinationRepository) appnotification.DestinationRepository {
		return leakyList{r}
	})
	h.user("push@example.test")
	token := h.login("push@example.test")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/v1/notification/get-settings", nil},
		{"POST", "/api/v1/notification/update-settings", map[string]any{"from": 9, "to": 22, "lowBalance": true, "inbox": true}},
	} {
		logs := captureLogs(t)
		status, _, raw := h.do(c.method, c.path, token, newKey(t), c.body)
		if status != http.StatusInternalServerError {
			t.Fatalf("%s: status = %d: %s", c.path, status, raw)
		}
		if !strings.Contains(logs.String(), "notification device storage") {
			t.Fatalf("%s: no storage error in the log:\n%s", c.path, logs.String())
		}
		if strings.Contains(logs.String(), "sentinel-list-7b3a") || strings.Contains(raw, "sentinel-list-7b3a") {
			t.Fatalf("%s: the endpoint reached the log or the response:\nlog: %s\nresponse: %s", c.path, logs.String(), raw)
		}
	}
}
