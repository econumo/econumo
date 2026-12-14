package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/audit"
	handleraudit "github.com/econumo/econumo/internal/audit/api"
	auditrepo "github.com/econumo/econumo/internal/audit/repo"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/internal/web/router"
)

type liveSessions struct{}

func (liveSessions) IsLiveSession(context.Context, vo.Id, vo.Id) (bool, error) { return true, nil }

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

type noAccounts struct{}

func (noAccounts) AvailableAccountIDs(context.Context, vo.Id) ([]vo.Id, error) { return nil, nil }

func TestGetAuditEventList_Timezone(t *testing.T) {
	db := dbtest.NewSQLite(t)
	user := fixture.New(t, db).User(fixture.User{})
	repo := auditrepo.NewRepo(db.Engine, db.TX)
	svc := audit.NewService(repo, liveSessions{}, noAccounts{}, realClock{})
	srv := httptest.NewServer(router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"*"}},
		RegisterAPI: handleraudit.RegisterAPI(handleraudit.NewHandlers(svc), authstub.Authenticator{}),
	}))
	t.Cleanup(srv.Close)
	if err := repo.WriteEvents(context.Background(), []model.AuditEventRow{{
		ID: vo.NewId(), UserID: vo.MustParseId(user), ClientID: vo.NewId(), GrantID: vo.NewId(), AppName: "Notes", Source: "app",
		Subject: "transaction", Verb: "added", Kind: "write", Outcome: "ok", Count: 1, OccurredAt: time.Now().UTC().Truncate(time.Second),
	}}); err != nil {
		t.Fatal(err)
	}
	for header, want := range map[string]string{"": "UTC", "Not/A_Zone": "UTC", "Europe/Berlin": "Europe/Berlin"} {
		req, err := http.NewRequest("GET", srv.URL+"/api/v1/audit/get-audit-event-list", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+user)
		if header != "" {
			req.Header.Set("X-Timezone", header)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var env struct {
			Data struct {
				Items    []map[string]any `json:"items"`
				Timezone string           `json:"timezone"`
			} `json:"data"`
		}
		err = json.NewDecoder(resp.Body).Decode(&env)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || env.Data.Timezone != want || len(env.Data.Items) != 1 {
			t.Fatalf("X-Timezone %q: %d %+v %v, want timezone %s", header, resp.StatusCode, env.Data, err, want)
		}
	}
}
