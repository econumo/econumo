package server_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
)

func TestAppDataDeletionConfirm_ThrottledPerAddress(t *testing.T) {
	db := dbtest.New(t)
	cfg := baseTestConfig(db.Engine)
	cfg.AppURL = "https://econumo.confirm.test"
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(ts.Close)
	body := url.Values{"token": {"unknown"}, "client_id": {vo.NewId().String()}}.Encode()
	post := func() int {
		resp, err := ts.Client().Post(ts.URL+"/oauth/app-data-deletion", "application/x-www-form-urlencoded", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for i := range 60 {
		if status := post(); status != http.StatusBadRequest {
			t.Fatalf("call %d = %d", i+1, status)
		}
	}
	if status := post(); status != http.StatusTooManyRequests {
		t.Fatalf("61st call = %d, want 429", status)
	}
}
