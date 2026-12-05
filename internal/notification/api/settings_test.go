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
	enabled    bool
	days, hour int
}

func (f *fakeUsers) NotifySettings(context.Context, vo.Id) (bool, int, int, error) {
	return f.enabled, f.days, f.hour, nil
}

func (f *fakeUsers) UpdateNotifySettings(_ context.Context, _ vo.Id, enabled bool, days, hour int) error {
	f.enabled, f.days, f.hour = enabled, days, hour
	return nil
}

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
	users := &fakeUsers{enabled: true, days: model.NotifyDaysDef, hour: model.NotifyHourDef}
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
	status, env := call(t, srv, "POST", "/api/v1/notification/update-settings", `{"enabled":false,"days":5,"hour":10}`)
	if status != http.StatusOK {
		t.Fatalf("status = %d, body %v", status, env)
	}
	if users.enabled || users.days != 5 || users.hour != 10 {
		t.Fatalf("stored = %+v", users)
	}
}

func TestSettings_OutOfRangeIs400(t *testing.T) {
	srv, users := newServer(t, model.AccessLevelFull, true)
	status, env := call(t, srv, "POST", "/api/v1/notification/update-settings", `{"enabled":true,"days":15,"hour":4}`)
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, body %v", status, env)
	}
	errsMap, _ := env["errors"].(map[string]any)
	if _, ok := errsMap["days"]; !ok {
		t.Fatalf("errors = %v", env["errors"])
	}
	if _, ok := errsMap["hour"]; !ok {
		t.Fatalf("errors = %v", env["errors"])
	}
	if users.days != model.NotifyDaysDef {
		t.Fatalf("invalid request was stored: %+v", users)
	}
}

func TestSettings_GetShowsTelegramUnavailableWithoutToken(t *testing.T) {
	srv, _ := newServer(t, model.AccessLevelFull, false)
	status, env := call(t, srv, "GET", "/api/v1/notification/get-settings", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body %v", status, env)
	}
	data := env["data"].(map[string]any)
	tg := data["telegram"].(map[string]any)
	if tg["available"] != false || tg["connected"] != false || tg["pending"] != nil {
		t.Fatalf("telegram = %v", tg)
	}
	lb := data["lowBalance"].(map[string]any)
	if lb["enabled"] != true || lb["days"] != float64(3) || lb["hour"] != float64(9) {
		t.Fatalf("lowBalance = %v", lb)
	}
}
