package authserver

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	checklistsOrigin  = "https://checklists.example"
	checklistsAddress = checklistsOrigin + "/mcp"
)

func checklistsClient() *model.OAuthClient {
	hash := "hash"
	m := notesManifest("Checklists", false, false)
	m.MCP = "/mcp"
	return &model.OAuthClient{ID: vo.NewId(), SecretHash: &hash, IsGlobal: true,
		App: &model.OAuthClientApp{Origin: checklistsOrigin, Manifest: m}}
}

func TestAppResource(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(c *model.OAuthClient)
		want   string
	}{
		"official":             {func(*model.OAuthClient) {}, checklistsAddress},
		"http on loopback":     {func(c *model.OAuthClient) { c.App.Origin = "http://localhost:9100" }, "http://localhost:9100/mcp"},
		"http on a local host": {func(c *model.OAuthClient) { c.App.Origin = "http://192.168.1.20" }, ""},
		"public":               {func(c *model.OAuthClient) { c.SecretHash = nil }, ""},
		"installed by a user":  {func(c *model.OAuthClient) { c.IsGlobal = false }, ""},
		"no mcp":               {func(c *model.OAuthClient) { c.App.Manifest.MCP = "" }, ""},
		"not embeddable":       {func(c *model.OAuthClient) { c.App = nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := newTestServiceDB(t)
			// An http app on the local network has no address even then.
			s.SetAppsAllowHTTP(true)
			c := checklistsClient()
			tc.change(c)
			if got := appAddress(c); got != tc.want {
				t.Errorf("appAddress = %q, want %q", got, tc.want)
			}
			if got := s.appResource(c); got != tc.want {
				t.Errorf("appResource = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppResource_Unavailable(t *testing.T) {
	for name, change := range map[string]func(s *Service, c *model.OAuthClient){
		"apps off":            func(s *Service, _ *model.OAuthClient) { s.SetAppsEnabled(false) },
		"another server's":    func(_ *Service, c *model.OAuthClient) { c.App.Manifest.Issuers = []string{otherServer} },
		"OAuth server is off": func(s *Service, _ *model.OAuthClient) { s.issuer, s.issuerKey = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := newTestServiceDB(t)
			c := checklistsClient()
			change(s, c)
			if got := appAddress(c); got != checklistsAddress {
				t.Errorf("appAddress = %q, want %q", got, checklistsAddress)
			}
			if got := s.appResource(c); got != "" {
				t.Errorf("appResource = %q, want none", got)
			}
		})
	}
}

func TestListUserApps_MCPURL(t *testing.T) {
	a := newAppsFixture(t)
	m := notesManifest("Notes", false, false)
	m.MCP = "/mcp"
	a.f.serve(notesOrigin, m, nil)
	official, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	a.f.serve(calendarOrigin, m, nil)
	byAddress := a.installCalendar(t, a.user)

	if v := a.viewOf(t, a.user, official.ID); v == nil || v.MCPURL != notesOrigin+"/mcp" {
		t.Errorf("official app: %+v", v)
	}
	if v := a.viewOf(t, a.user, byAddress); v == nil || v.MCPURL != "" {
		t.Errorf("app installed by address: %+v", v)
	}
}
