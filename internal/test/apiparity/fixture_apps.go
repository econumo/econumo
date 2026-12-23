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

	// The owner's app grant on the approved Notes app (read write import) and
	// its access token.
	AppGrantID = "e2000000-0000-0000-0000-000000000002"
	AppToken   = "eco_oat_owner-app-write-token-000000000000000000000"
	AppTokenID = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"

	// The same for the readonly user, whose writes still get the 402.
	AppReadonlyGrantID = "e2000000-0000-0000-0000-000000000003"
	AppReadonlyToken   = "eco_oat_readonly-app-write-token-000000000000000000"
	AppReadonlyTokenID = "cccccccc-cccc-cccc-cccc-cccccccccccc"

	// An mcp-scope OAuth access token of the owner on the base seed's grant
	// (client "Claude"), for the scenarios that record MCP tool calls.
	MCPToken   = "eco_oat_owner-mcp-token-000000000000000000000000000"
	MCPTokenID = "dddddddd-dddd-dddd-dddd-dddddddddddd"

	// The owner's approval of Alerts granting notifications, its app grant and access token.
	AppAlertsOwnerApprovalID = "e3000000-0000-0000-0000-000000000003"
	AppNotifyGrantID         = "e2000000-0000-0000-0000-000000000004"
	AppNotifyToken           = "eco_oat_owner-app-notify-token-00000000000000000000"
	AppNotifyTokenID         = "eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee"

	// An owner account in no budget: the account an app would add to share it.
	AppOwnerPrivateAccount = "a0000000-0000-0000-0000-000000000003"

	// The operator's Reader app, whose manifest asks for read only: the owner's
	// approval, app grant and access token.
	AppReaderClientID   = "e1000000-0000-0000-0000-000000000005"
	AppReaderOrigin     = "https://reader.example.test"
	AppReaderApprovalID = "e3000000-0000-0000-0000-000000000004"
	AppReadGrantID      = "e2000000-0000-0000-0000-000000000005"
	AppReadToken        = "eco_oat_owner-app-read-token-0000000000000000000000"
	AppReadTokenID      = "e5000000-0000-0000-0000-000000000001"

	// The operator's Lists app, whose manifest asks for users alone: the
	// owner's approval, its app grant and access token.
	AppUsersClientID   = "e1000000-0000-0000-0000-000000000007"
	AppUsersOrigin     = "https://lists.example.test"
	AppUsersApprovalID = "e3000000-0000-0000-0000-000000000006"
	AppUsersGrantID    = "e2000000-0000-0000-0000-000000000008"
	AppUsersToken      = "eco_oat_owner-app-users-token-000000000000000000000"
	AppUsersTokenID    = "e5000000-0000-0000-0000-000000000004"

	// The operator's Assistant app, whose manifest asks for read and ai: the
	// owner's approval granting both, its app grant and access token.
	AppAIClientID   = "e1000000-0000-0000-0000-000000000006"
	AppAIOrigin     = "https://assistant.example.test"
	AppAIApprovalID = "e3000000-0000-0000-0000-000000000005"
	AppAIGrantID    = "e2000000-0000-0000-0000-000000000007"
	AppAIToken      = "eco_oat_owner-app-ai-token-000000000000000000000000"
	AppAITokenID    = "e5000000-0000-0000-0000-000000000003"

	// The operator's Checklists app with an MCP server, approved by the owner,
	// who opened it, and by the readonly user, who did not.
	AppChecklistsClientID           = "e1000000-0000-0000-0000-000000000008"
	AppChecklistsOrigin             = "https://checklists.example.test"
	AppChecklistsApprovalID         = "e3000000-0000-0000-0000-000000000007"
	AppChecklistsReadonlyApprovalID = "e3000000-0000-0000-0000-000000000008"
	// Installed by the owner from its address, under the official app's name.
	AppOwnChecklistsClientID   = "e1000000-0000-0000-0000-000000000009"
	AppOwnChecklistsOrigin     = "https://lists.example.test"
	AppOwnChecklistsApprovalID = "e3000000-0000-0000-0000-000000000009"

	// A redirect-flow read grant of the owner on the embeddable Notes client
	// (no approval) and its access token.
	AppRedirectReadGrantID = "e2000000-0000-0000-0000-000000000006"
	AppRedirectReadToken   = "eco_oat_owner-notes-redirect-read-token-00000000000"
	AppRedirectReadTokenID = "e5000000-0000-0000-0000-000000000002"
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
			Description: "Shared notes", Permissions: []string{"read", "write", "import"}, Page: "/", Offline: true}}
	if _, err := repo.SetClientApp(ctx, id, app, appNotesLogo, false); err != nil {
		t.Fatal(err)
	}
}

// installedBy returns a Setup that installs the official app for the users, as
// their Install would: official apps are opt-in.
func installedBy(clientID string, users ...string) func(t *testing.T, h *Harness) {
	return func(t *testing.T, h *Harness) {
		t.Helper()
		repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
		for _, u := range users {
			if _, err := repo.Reinstall(context.Background(), vo.MustParseId(u), vo.MustParseId(clientID), ClockTime); err != nil {
				t.Fatal(err)
			}
		}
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

// SeedApprovedNotifyingApp adds the Alerts app approved by the owner with
// notifications granted, an unrevoked app grant of that approval and
// AppNotifyToken.
func SeedApprovedNotifyingApp(t *testing.T, h *Harness) {
	t.Helper()
	SeedNotifyingApp(t, h)
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppAlertsClientID, Origin: AppAlertsOrigin,
		Requested: "notifications read", ApprovalID: AppAlertsOwnerApprovalID})
	f.OAuthGrant(fixture.OAuthGrant{ID: AppNotifyGrantID, UserID: OwnerID, ClientID: AppAlertsClientID,
		RefreshHash: "seeded-refresh-" + AppNotifyGrantID, Scope: string(model.TokenScopeApp), ApprovalID: AppAlertsOwnerApprovalID})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppNotifyTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppNotifyToken), Name: "Alerts", Scope: string(model.TokenScopeApp),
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

// SeedExcludedAppTokens is SeedAppTokens after a refresh made the
// Notes manifest list only another Econumo server.
func SeedExcludedAppTokens(t *testing.T, h *Harness) {
	t.Helper()
	SeedAppTokens(t, h)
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

// SeedAppTokens adds the approved Notes app, an app grant of each approval and
// its token for the owner and for the readonly user, and an owner account in no
// budget.
func SeedAppTokens(t *testing.T, h *Harness) {
	t.Helper()
	SeedApprovedEmbeddedApp(t, h)
	f := fixture.New(t, h.db)
	exp := ClockTime.AddDate(1, 0, 0)
	for _, g := range []struct{ user, approval, grant, token, tokenID string }{
		{OwnerID, AppOwnerApprovalID, AppGrantID, AppToken, AppTokenID},
		{ReadonlyID, AppReadonlyApprovalID, AppReadonlyGrantID, AppReadonlyToken, AppReadonlyTokenID},
	} {
		f.OAuthGrant(fixture.OAuthGrant{ID: g.grant, UserID: g.user, ClientID: AppGlobalClientID,
			RefreshHash: "seeded-refresh-" + g.grant, Scope: string(model.TokenScopeApp), ApprovalID: g.approval})
		f.AccessToken(fixture.AccessToken{ID: g.tokenID, UserID: g.user, Kind: model.TokenKindOAuth,
			TokenHash: appuser.HashAccessToken(g.token), Name: "Notes", Scope: string(model.TokenScopeApp),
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

// SeedAppReadToken adds the operator's Reader app (read only), approved by the
// owner, with AppReadToken on an app grant of that approval.
func SeedAppReadToken(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id := vo.MustParseId(AppReaderClientID)
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Reader", RedirectURIs: []string{AppReaderOrigin},
		CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppReaderOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Reader", Description: "Monthly digest", Permissions: []string{"read"}, Page: "/"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppReaderClientID, Origin: AppReaderOrigin,
		Requested: "read", ApprovalID: AppReaderApprovalID})
	f.OAuthGrant(fixture.OAuthGrant{ID: AppReadGrantID, UserID: OwnerID, ClientID: AppReaderClientID,
		RefreshHash: "seeded-refresh-" + AppReadGrantID, Scope: string(model.TokenScopeApp), ApprovalID: AppReaderApprovalID})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppReadTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppReadToken), Name: "Reader", Scope: string(model.TokenScopeApp),
		ExpiresAt: &exp, GrantID: AppReadGrantID})
}

// SeedAppUsersToken adds the operator's Lists app (users only), approved by the
// owner, with AppUsersToken on an app grant of that approval.
func SeedAppUsersToken(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id := vo.MustParseId(AppUsersClientID)
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Lists", RedirectURIs: []string{AppUsersOrigin},
		CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppUsersOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Lists", Description: "Shared lists", Permissions: []string{"users"}, Page: "/"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppUsersClientID, Origin: AppUsersOrigin,
		Requested: "users", ApprovalID: AppUsersApprovalID})
	f.OAuthGrant(fixture.OAuthGrant{ID: AppUsersGrantID, UserID: OwnerID, ClientID: AppUsersClientID,
		RefreshHash: "seeded-refresh-" + AppUsersGrantID, Scope: string(model.TokenScopeApp), ApprovalID: AppUsersApprovalID})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppUsersTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppUsersToken), Name: "Lists", Scope: string(model.TokenScopeApp),
		ExpiresAt: &exp, GrantID: AppUsersGrantID})
}

// SeedChecklistsApp adds the operator's confidential Checklists app.
func SeedChecklistsApp(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id, secret := vo.MustParseId(AppChecklistsClientID), "seeded-secret-hash"
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Checklists", RedirectURIs: []string{AppChecklistsOrigin},
		SecretHash: &secret, CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppChecklistsOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Checklists", Permissions: []string{"read"}, Page: "/", MCP: "/mcp"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppChecklistsClientID, Origin: AppChecklistsOrigin,
		ApprovalID: AppChecklistsApprovalID, ConnectedOrigin: AppChecklistsOrigin})
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: ReadonlyID, ClientID: AppChecklistsClientID, Origin: AppChecklistsOrigin,
		ApprovalID: AppChecklistsReadonlyApprovalID})
}

// SeedOwnChecklistsApp adds an app the owner installed by address and opened,
// without a secret.
func SeedOwnChecklistsApp(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id, owner, checked := vo.MustParseId(AppOwnChecklistsClientID), vo.MustParseId(OwnerID), ClockTime
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Checklists", RedirectURIs: []string{AppOwnChecklistsOrigin},
		CreatedAt: ClockTime, LastUsedAt: &checked, OwnerUserID: &owner}); err != nil {
		t.Fatal(err)
	}
	app := model.OAuthClientApp{Origin: AppOwnChecklistsOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Checklists", Permissions: []string{"read"}, Page: "/", MCP: "/mcp"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
	fixture.New(t, h.db).OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppOwnChecklistsClientID, Origin: AppOwnChecklistsOrigin,
		ApprovalID: AppOwnChecklistsApprovalID, ConnectedOrigin: AppOwnChecklistsOrigin})
}

// SeedAppRedirectReadToken is SeedAppTokens plus AppRedirectReadToken: a
// redirect-flow read grant of the owner on the same embeddable Notes client.
func SeedAppRedirectReadToken(t *testing.T, h *Harness) {
	t.Helper()
	SeedAppTokens(t, h)
	f := fixture.New(t, h.db)
	f.OAuthGrant(fixture.OAuthGrant{ID: AppRedirectReadGrantID, UserID: OwnerID, ClientID: AppGlobalClientID,
		RefreshHash: "seeded-refresh-" + AppRedirectReadGrantID, Scope: string(model.TokenScopeRead)})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppRedirectReadTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppRedirectReadToken), Name: "Notes", Scope: string(model.TokenScopeRead),
		ExpiresAt: &exp, GrantID: AppRedirectReadGrantID})
}

// SeedApprovedAIApp adds the operator's global Assistant app (read, ai),
// approved by the owner with ai granted, with AppAIToken on an app grant of
// that approval.
func SeedApprovedAIApp(t *testing.T, h *Harness) {
	t.Helper()
	ctx := context.Background()
	repo := authserverrepo.NewRepo(h.db.Engine, h.db.TX)
	id := vo.MustParseId(AppAIClientID)
	if err := repo.InsertClient(ctx, &model.OAuthClient{ID: id, Name: "Assistant", RedirectURIs: []string{AppAIOrigin},
		CreatedAt: ClockTime, IsGlobal: true}); err != nil {
		t.Fatal(err)
	}
	checked := ClockTime
	app := model.OAuthClientApp{Origin: AppAIOrigin, FetchedAt: ClockTime, CheckedAt: &checked,
		Manifest: model.AppManifest{Version: 1, Name: "Assistant", Description: "Answers about spending", Permissions: []string{"read", "ai"}, Page: "/"}}
	if _, err := repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, h.db)
	f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: OwnerID, ClientID: AppAIClientID, Origin: AppAIOrigin,
		Requested: "ai read", ApprovalID: AppAIApprovalID})
	f.OAuthGrant(fixture.OAuthGrant{ID: AppAIGrantID, UserID: OwnerID, ClientID: AppAIClientID,
		RefreshHash: "seeded-refresh-" + AppAIGrantID, Scope: string(model.TokenScopeApp), ApprovalID: AppAIApprovalID})
	exp := ClockTime.AddDate(1, 0, 0)
	f.AccessToken(fixture.AccessToken{ID: AppAITokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(AppAIToken), Name: "Assistant", Scope: string(model.TokenScopeApp),
		ExpiresAt: &exp, GrantID: AppAIGrantID})
}
