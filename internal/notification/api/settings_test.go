package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	handlernotification "github.com/econumo/econumo/internal/notification/api"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/web/router"
)

const userID = "01900000-0000-7000-8000-0000000000e1"

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type fakeUsers struct {
	appnotification.UserFacts
	s model.NotifySettings
}

func (f *fakeUsers) NotifySettings(context.Context, vo.Id) (model.NotifySettings, error) {
	return f.s, nil
}

func (f *fakeUsers) UpdateNotifySettings(_ context.Context, _ vo.Id, apply func(model.NotifySettings) model.NotifySettings) (model.NotifySettings, model.NotifySettings, error) {
	before := f.s
	f.s = apply(before)
	return before, f.s, nil
}

func (f *fakeUsers) WriteAccess(context.Context, vo.Id, time.Time) (bool, error) { return true, nil }

func (f *fakeUsers) HasWritableAccount(context.Context, vo.Id) (bool, error) { return true, nil }

type fakeDestinations struct {
	appnotification.DestinationRepository
}

func (fakeDestinations) Destinations(context.Context, vo.Id, string) ([]model.Destination, error) {
	return nil, nil
}

func (fakeDestinations) Verification(context.Context, vo.Id, string, model.VerificationStage) (*model.Verification, error) {
	return nil, nil
}

func newServer(t *testing.T, level model.AccessLevel, available bool) (*httptest.Server, *fakeUsers) {
	t.Helper()
	users := &fakeUsers{s: model.DefaultNotifySettings()}
	svc := appnotification.NewService(appnotification.Deps{
		Destinations: fakeDestinations{}, Users: users, Clock: fixedClock{time.Now()}, TelegramAvailable: available,
	})
	h := router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"*"}},
		RegisterAPI: handlernotification.RegisterAPI(handlernotification.NewHandlers(svc), authstub.Authenticator{Level: level}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, users
}

func call(t *testing.T, srv *httptest.Server, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+userID)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var env map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, env
}

func TestSettings_ReadonlyAllowed(t *testing.T) {
	srv, users := newServer(t, model.AccessLevelReadonly, true)
	status, env := call(t, srv, "POST", "/api/v1/notification/update-settings", `{"from":7,"to":20,"lowBalance":false,"inbox":false}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body %v", status, env)
	}
	want := model.NotifySettings{LowBalance: false, Inbox: false, From: 7, To: 20, ReminderHour: 19}
	if users.s != want {
		t.Fatalf("stored = %+v", users.s)
	}
}

func TestSettings_OutOfRangeIs400(t *testing.T) {
	cases := map[string]struct {
		body string
		keys []string
	}{
		"both out of range": {`{"from":4,"to":24,"lowBalance":true,"inbox":true}`, []string{"from", "to"}},
		"from too late":     {`{"from":23,"to":23,"lowBalance":true,"inbox":true}`, []string{"from"}},
		"to too early":      {`{"from":5,"to":5,"lowBalance":true,"inbox":true}`, []string{"to"}},
		"from equals to":    {`{"from":12,"to":12,"lowBalance":true,"inbox":true}`, []string{"to"}},
		"from after to":     {`{"from":20,"to":10,"lowBalance":true,"inbox":true}`, []string{"to"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv, users := newServer(t, model.AccessLevelFull, true)
			status, env := call(t, srv, "POST", "/api/v1/notification/update-settings", c.body)
			if status != http.StatusBadRequest {
				t.Fatalf("status = %d, body %v", status, env)
			}
			errsMap, _ := env["errors"].(map[string]any)
			if len(errsMap) != len(c.keys) {
				t.Fatalf("errors = %v, want keys %v", errsMap, c.keys)
			}
			for _, k := range c.keys {
				if _, ok := errsMap[k]; !ok {
					t.Fatalf("errors = %v, want key %s", errsMap, k)
				}
			}
			if users.s != model.DefaultNotifySettings() {
				t.Fatalf("invalid request was stored: %+v", users.s)
			}
		})
	}
}

func TestSettings_RangeBoundsAccepted(t *testing.T) {
	for _, body := range []string{
		`{"from":5,"to":6,"lowBalance":true,"inbox":true}`,
		`{"from":22,"to":23,"lowBalance":true,"inbox":true}`,
	} {
		srv, _ := newServer(t, model.AccessLevelFull, true)
		if status, env := call(t, srv, "POST", "/api/v1/notification/update-settings", body); status != http.StatusOK {
			t.Fatalf("%s: status = %d, body %v", body, status, env)
		}
	}
}

// Without a configured provider the list holds the Inbox alone: a channel the
// installation does not offer is omitted, not shown as unavailable.
func TestSettings_GetListsOnlyTheInboxWithoutAProvider(t *testing.T) {
	srv, _ := newServer(t, model.AccessLevelFull, false)
	status, env := call(t, srv, "GET", "/api/v1/notification/get-settings", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body %v", status, env)
	}
	data := env["data"].(map[string]any)
	if _, ok := data["telegram"]; ok {
		t.Fatalf("data = %v, want no telegram field", data)
	}
	channels := data["channels"].([]any)
	if len(channels) != 1 {
		t.Fatalf("channels = %v, want the Inbox only", channels)
	}
	ib := channels[0].(map[string]any)
	if ib["provider"] != "inbox" || ib["kind"] != "toggle" || ib["toggleable"] != true || ib["enabled"] != true || len(ib) != 4 {
		t.Fatalf("inbox = %v", ib)
	}
	rng := data["range"].(map[string]any)
	if rng["from"] != float64(9) || rng["to"] != float64(22) {
		t.Fatalf("range = %v", rng)
	}
	if lb := data["lowBalance"].(map[string]any); lb["enabled"] != true || len(lb) != 1 {
		t.Fatalf("lowBalance = %v", lb)
	}
}

func TestChannelRoutes_UnknownProviderIsACataloguedRefusal(t *testing.T) {
	srv, _ := newServer(t, model.AccessLevelFull, false)
	for path, body := range map[string]string{
		"start-channel-link":   `{"provider":"carrier-pigeon"}`,
		"confirm-channel-link": `{"provider":"carrier-pigeon","verificationId":"01900000-0000-7000-8000-00000000a001","code":"123456"}`,
		"cancel-channel-link":  `{"provider":"inbox","verificationId":"01900000-0000-7000-8000-00000000a001"}`,
		"disconnect-channel":   `{"provider":"inbox"}`,
	} {
		status, env := call(t, srv, "POST", "/api/v1/notification/"+path, body)
		if status != http.StatusBadRequest || env["message"] != "This notification channel is not supported." {
			t.Fatalf("%s: status = %d, body %v", path, status, env)
		}
	}
}
