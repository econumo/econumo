package apiparity

import (
	"bytes"
	"context"
	"testing"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	authserverrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	AppGlobalClientID = "e1000000-0000-0000-0000-000000000003"
	AppNotesOrigin    = "https://notes.example.test"
	AppCalendarOrigin = "https://calendar.example.test"
	AppDownOrigin     = "https://down.example.test"
	AppBrokenOrigin   = "https://broken.example.test"

	AppOwnerApprovalID    = "e3000000-0000-0000-0000-000000000001"
	AppReadonlyApprovalID = "e3000000-0000-0000-0000-000000000002"
)

var appNotesLogo = &model.AppLogo{Type: model.AppLogoPNG, Data: append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 59)...)}

// stubManifestFetcher serves the Calendar app, fails the down address as
// unreachable and the broken one as invalid, and knows no other address.
type stubManifestFetcher struct{}

func (stubManifestFetcher) FetchManifest(_ context.Context, origin string, _ bool) (model.FetchedApp, error) {
	switch origin {
	case AppCalendarOrigin:
		return model.FetchedApp{Origin: origin, Manifest: model.AppManifest{Version: 1, Name: "Calendar",
			Description: "Bills by date", Access: model.TokenScopeRead, Page: "/"}}, nil
	case AppBrokenOrigin:
		return model.FetchedApp{}, appauthserver.ErrManifestInvalid
	}
	return model.FetchedApp{}, appauthserver.ErrManifestUnavailable
}

// SeedEmbeddedApp adds the operator's global Notes app. Only the apps
// scenarios seed it, so no other golden lists an app.
func SeedEmbeddedApp(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id := vo.MustParseId(AppGlobalClientID)
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Notes", RedirectURIs: []string{AppNotesOrigin},
		CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppNotesOrigin, HasLogo: true, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Notes", Names: map[string]string{"ru": "Заметки"},
			Description: "Shared notes", Access: model.TokenScopeWrite, Page: "/", Settings: "/settings"}}
	if _, err := repo.SetClientApp(ctx, id, app, appNotesLogo, false); err != nil {
		t.Fatal(err)
	}
}

// SeedApprovedEmbeddedApp adds the Notes app approved by the owner and by the
// readonly user, each under a fixed approval id.
func SeedApprovedEmbeddedApp(t *testing.T, h *Harness) {
	t.Helper()
	SeedEmbeddedApp(t, h)
	f := fixture.New(t, h.db)
	for _, in := range [][2]string{{OwnerID, AppOwnerApprovalID}, {ReadonlyID, AppReadonlyApprovalID}} {
		f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: in[0], ClientID: AppGlobalClientID, Origin: AppNotesOrigin,
			Access: string(model.TokenScopeWrite), ApprovalID: in[1]})
	}
}
