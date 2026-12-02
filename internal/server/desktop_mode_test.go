package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

func ingestStatus(t *testing.T, desktop bool) int {
	t.Helper()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	exp := time.Now().UTC().Add(24 * time.Hour)
	ingest := "eco_pat_desktop-mode-test-ingest-0000000000000"
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "personal", Scope: "ingest", TokenHash: appuser.HashAccessToken(ingest), ExpiresAt: &exp})

	cfg := baseTestConfig(db.Engine)
	if desktop {
		if err := config.ApplyDesktopMode(&cfg); err != nil {
			t.Fatal(err)
		}
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/import/ingest-apple-wallet-event", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+ingest)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestDesktopMode_AppleWalletIngestNotRouted(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		if got := ingestStatus(t, true); got != http.StatusNotFound {
			t.Fatalf("ingest status = %d, want 404", got)
		}
	})
	t.Run("server", func(t *testing.T) {
		if got := ingestStatus(t, false); got == http.StatusNotFound {
			t.Fatal("ingest must stay routed in server mode, got 404")
		}
	})
}

func TestDesktopMode_CopiedAppleWalletEventRetryRefused(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	exp := time.Now().UTC().Add(24 * time.Hour)
	token := "eco_ses_desktop-mode-test-retry-000000000000"
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "session", TokenHash: appuser.HashAccessToken(token), ExpiresAt: &exp})
	srcID := f.ImportSource(fixture.ImportSource{UserID: userID})
	evID := f.ImportEvent(fixture.ImportEvent{SourceID: srcID, Payload: "{}", Status: "failed", ParseError: "boom"})

	cfg := baseTestConfig(db.Engine)
	if err := config.ApplyDesktopMode(&cfg); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/import/retry-event", strings.NewReader(`{"eventId":"`+evID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"success":false`) {
		t.Fatalf("status = %d body = %s, want handled 400", resp.StatusCode, body)
	}
	var status string
	if err := db.Raw.QueryRow(db.Rebind("SELECT status FROM import_events WHERE id = ?"), evID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "failed" {
		t.Fatalf("event status = %q, want it untouched", status)
	}
}
