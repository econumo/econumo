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
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	AppGlobalClientID = "e1000000-0000-0000-0000-000000000003"
	AppNotesOrigin    = "https://notes.example.test"
	AppCalendarOrigin = "https://calendar.example.test"
	AppDownOrigin     = "https://down.example.test"
	AppBrokenOrigin   = "https://broken.example.test"
	// An app whose manifest lists only another Econumo server.
	AppForeignOrigin = "https://foreign.example.test"
	AppOtherIssuer   = "https://other-econumo.example.test"

	// The operator's Alerts app, whose manifest asks for notifications.
	AppAlertsClientID = "e1000000-0000-0000-0000-000000000004"
	AppAlertsOrigin   = "https://alerts.example.test"

	AppOwnerApprovalID    = "e3000000-0000-0000-0000-000000000001"
	AppReadonlyApprovalID = "e3000000-0000-0000-0000-000000000002"

	// The owner's write grant on the approved Notes app and its access token.
	AppWriteGrantID = "e2000000-0000-0000-0000-000000000002"
	AppWriteToken   = "eco_oat_owner-app-write-token-000000000000000000000"
	AppWriteTokenID = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"

	// The same for the readonly user, whose writes still get the 402.
	AppReadonlyWriteGrantID = "e2000000-0000-0000-0000-000000000003"
	AppReadonlyWriteToken   = "eco_oat_readonly-app-write-token-000000000000000000"
	AppReadonlyWriteTokenID = "cccccccc-cccc-cccc-cccc-cccccccccccc"

	// An mcp-scope OAuth access token of the owner on the base seed's grant
	// (client "Claude"), for the scenarios that record MCP tool calls.
	MCPToken   = "eco_oat_owner-mcp-token-000000000000000000000000000"
	MCPTokenID = "dddddddd-dddd-dddd-dddd-dddddddddddd"

	// The owner's acknowledged approval of Alerts, its read grant and access token.
	AppAlertsOwnerApprovalID = "e3000000-0000-0000-0000-000000000003"
	AppNotifyGrantID         = "e2000000-0000-0000-0000-000000000004"
	AppNotifyToken           = "eco_oat_owner-app-notify-token-00000000000000000000"
	AppNotifyTokenID         = "eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"

	// An owner account in no budget: the account an app would add to share it.
	AppOwnerPrivateAccount = "a0000000-0000-0000-0000-000000000003"
)

var appNotesLogo = &model.AppLogo{Type: model.AppLogoPNG, Data: append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 59)...)}

// stubManifestFetcher serves the Calendar app, fails the down address as
// unreachable and the broken one as invalid, and knows no other address.
type stubManifestFetcher struct{}

func (stubManifestFetcher) FetchManifest(_ context.Context, origin string, _ appauthserver.FetchPolicy) (model.FetchedApp, error) {
	switch origin {
	case AppCalendarOrigin:
		return model.FetchedApp{Origin: origin, Manifest: model.AppManifest{Version: 1, Name: "Calendar",
			Description: "Bills by date", Permissions: []string{"read"}, Page: "/"}}, nil
	case AppBrokenOrigin:
		return model.FetchedApp{}, appauthserver.ErrManifestInvalid
	case AppForeignOrigin:
		return model.FetchedApp{Origin: origin, Manifest: model.AppManifest{Version: 1, Name: "Foreign",
			Permissions: []string{"read"}, Page: "/", Issuers: []string{AppOtherIssuer}}}, nil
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
			Description: "Shared notes", Permissions: []string{"read", "write", "import"}, Page: "/"}}
	if _, err := repo.SetClientApp(ctx, id, app, appNotesLogo, false); err != nil {
		t.Fatal(err)
	}
}

// SeedNotifyingApp adds the operator's global Alerts app (access read, asks
// for notifications), installed by nobody.
func SeedNotifyingApp(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id := vo.MustParseId(AppAlertsClientID)
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Alerts", RedirectURIs: []string{AppAlertsOrigin},
		CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppAlertsOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Alerts", Description: "Bill reminders", Permissions: []string{"read", "notifications"},
			Page: "/"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
}

// SeedApprovedNotifyingApp adds the Alerts app approved by the owner with the
// acknowledgement, an unrevoked read grant of it and AppNotifyToken.
func SeedApprovedNotifyingApp(t *testing.T, h *Harness) {
	t.Helper()
	SeedNotifyingApp(t, h)
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppAlertsClientID, Origin: AppAlertsOrigin,
		Requested: "notifications read", ApprovalID: AppAlertsOwnerApprovalID})
	f.OAuthGrant(fixture.OAuthGrant{ID: AppNotifyGrantID, UserID: OwnerID, ClientID: AppAlertsClientID,
		RefreshHash: "seeded-refresh-" + AppNotifyGrantID, Scope: string(model.TokenScopeRead)})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppNotifyTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppNotifyToken), Name: "Alerts", Scope: string(model.TokenScopeRead),
		ExpiresAt: &exp, GrantID: AppNotifyGrantID})
}

// seedAlertsNotice is SeedApprovedNotifyingApp with one waiting notification
// of the owner's current approval.
func seedAlertsNotice(t *testing.T, h *Harness) {
	t.Helper()
	SeedApprovedNotifyingApp(t, h)
	fixture.New(t, h.db).AppNotification(fixture.AppNotification{UserID: OwnerID, ClientID: AppAlertsClientID,
		ApprovalID: AppAlertsOwnerApprovalID, FirstSeenAt: ClockTime, ExpiresAt: ClockTime.AddDate(0, 0, 7)})
}

// SeedExcludedAppWriteTokens is SeedAppWriteTokens after a refresh made the
// Notes manifest list only another Econumo server.
func SeedExcludedAppWriteTokens(t *testing.T, h *Harness) {
	t.Helper()
	SeedAppWriteTokens(t, h)
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppNotesOrigin, HasLogo: true, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Notes", Description: "Shared notes", Permissions: []string{"read", "write", "import"},
			Page: "/", Issuers: []string{AppOtherIssuer}}}
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	if _, err := repo.SetClientApp(context.Background(), vo.MustParseId(AppGlobalClientID), app, nil, true); err != nil {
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
			Requested: "import read write", ApprovalID: in[1]})
	}
}

// SeedAppWriteTokens adds the approved Notes app, a write grant and token on it
// for the owner and for the readonly user, and an owner account in no budget.
func SeedAppWriteTokens(t *testing.T, h *Harness) {
	t.Helper()
	SeedApprovedEmbeddedApp(t, h)
	f := fixture.New(t, h.db)
	exp := ClockTime.AddDate(1, 0, 0)
	for _, g := range []struct{ user, grant, token, tokenID string }{
		{OwnerID, AppWriteGrantID, AppWriteToken, AppWriteTokenID},
		{ReadonlyID, AppReadonlyWriteGrantID, AppReadonlyWriteToken, AppReadonlyWriteTokenID},
	} {
		f.OAuthGrant(fixture.OAuthGrant{ID: g.grant, UserID: g.user, ClientID: AppGlobalClientID,
			RefreshHash: "seeded-refresh-" + g.grant, Scope: string(model.TokenScopeWrite)})
		f.AccessToken(fixture.AccessToken{ID: g.tokenID, UserID: g.user, Kind: model.TokenKindOAuth,
			TokenHash: appuser.HashAccessToken(g.token), Name: "Notes", Scope: string(model.TokenScopeWrite),
			ExpiresAt: &exp, GrantID: g.grant})
	}
	f.Account(fixture.Account{ID: AppOwnerPrivateAccount, UserID: OwnerID, CurrencyID: USD, Name: "Private"})
	f.AccountInFolder(OwnerFolder, AppOwnerPrivateAccount)
	f.AccountOption(AppOwnerPrivateAccount, OwnerID, 1)
}

// SeedMCPToken adds MCPToken: an mcp-scope access token of the owner on
// OAuthGrantID.
func SeedMCPToken(t *testing.T, h *Harness) {
	t.Helper()
	exp := ClockTime.AddDate(1, 0, 0)
	fixture.New(t, h.db).AccessToken(fixture.AccessToken{ID: MCPTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(MCPToken), Name: "Claude", Scope: string(model.TokenScopeMCP),
		ExpiresAt: &exp, GrantID: OAuthGrantID})
}
