package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/config"
	appimports "github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
)

const claimPath = "/api/v1/import/claim-setup-token"

// Copied from the catalogues before {name} replaced the literal SimpleFIN:
// SimpleFIN's rendered messages must not change.
const (
	simpleFINRejectedEN = "SimpleFIN rejected this setup token. It may have been used already; create a new one in SimpleFIN Bridge."
	simpleFINRejectedDE = "SimpleFIN hat dieses Setup-Token abgelehnt. Möglicherweise wurde es bereits verwendet; erstellen Sie ein neues in SimpleFIN Bridge."
)

type claimStubs struct {
	simpleFIN, monobank, citybank *stubPull
}

func (c claimStubs) total() int { return c.simpleFIN.claims + c.monobank.claims + c.citybank.claims }

func newClaimServer(t *testing.T, simpleFIN bool) (importServer, claimStubs) {
	t.Helper()
	stubs := claimStubs{simpleFIN: &stubPull{}, monobank: &stubPull{}, citybank: &stubPull{}}
	mono := testImportBridge(t, "Monobank", "http://bridge-a.test:8192")
	city := testImportBridge(t, "Citybank", "http://bridge-b.test:8193")
	s := newImportServerWith(t, func(c *config.Config) {
		c.SimpleFINDisabled = !simpleFIN
		c.ImportBridges = []model.ImportBridge{mono, city}
	}, server.Seams{ImportProviders: map[string]appimports.Provider{
		model.ImportProviderSimpleFIN: stubs.simpleFIN,
		mono.Provider():               stubs.monobank,
		city.Provider():               stubs.citybank,
	}})
	return s, stubs
}

type claimEnvelope struct {
	Message string            `json:"message"`
	Data    map[string]string `json:"data"`
	Errors  json.RawMessage   `json:"errors"`
}

func (e claimEnvelope) fieldErrors(t *testing.T) map[string][]string {
	t.Helper()
	var out map[string][]string
	if err := json.Unmarshal(e.Errors, &out); err != nil {
		t.Fatalf("errors %s: %v", e.Errors, err)
	}
	return out
}

func decodeClaim(t *testing.T, body string) claimEnvelope {
	t.Helper()
	var env claimEnvelope
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return env
}

func claimBody(t *testing.T, fields map[string]string) string {
	t.Helper()
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestClaim_RefusedProviderSendsNothing(t *testing.T) {
	const unsupported = "This import provider is not supported."
	t.Run("simplefin on", func(t *testing.T) {
		s, stubs := newClaimServer(t, true)
		for _, provider := range []string{"bridge:", "bridge:UPPER", "apple-wallet"} {
			status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok", "provider": provider}))
			fields := decodeClaim(t, body).fieldErrors(t)
			if status != http.StatusBadRequest || len(fields["provider"]) != 1 || fields["provider"][0] != unsupported {
				t.Errorf("provider %q: %d %s", provider, status, body)
			}
		}
		status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok", "provider": "bridge:nope"}))
		if env := decodeClaim(t, body); status != http.StatusBadRequest || env.Message != unsupported || string(env.Errors) != "{}" {
			t.Errorf("bridge:nope: %d %s", status, body)
		}
		if n := stubs.total(); n != 0 {
			t.Fatalf("a refused provider reached a claimer %d times", n)
		}
	})
	t.Run("simplefin off", func(t *testing.T) {
		s, stubs := newClaimServer(t, false)
		status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok"}))
		if env := decodeClaim(t, body); status != http.StatusBadRequest || env.Message != unsupported || string(env.Errors) != "{}" {
			t.Errorf("no provider with SimpleFIN off: %d %s", status, body)
		}
		if n := stubs.total(); n != 0 {
			t.Fatalf("a refused provider reached a claimer %d times", n)
		}
	})
}

func TestClaim_MessageNamesTheProvider(t *testing.T) {
	s, stubs := newClaimServer(t, true)
	stubs.simpleFIN.err = appimports.ErrSetupTokenRejected
	stubs.monobank.err = appimports.ErrSetupTokenRejected

	status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok"}))
	if status != http.StatusForbidden || decodeClaim(t, body).Message != simpleFINRejectedEN {
		t.Errorf("simplefin: %d %s", status, body)
	}
	status, body = s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok", "provider": "bridge:monobank"}))
	want := "Monobank rejected this setup token. It may have been used already; create a new one in Monobank Bridge."
	if status != http.StatusForbidden || decodeClaim(t, body).Message != want {
		t.Errorf("monobank: %d %s", status, body)
	}
	status, body = s.doAs(s.token, http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "tok"}), "Accept-Language", "de")
	if status != http.StatusForbidden || decodeClaim(t, body).Message != simpleFINRejectedDE {
		t.Errorf("simplefin de: %d %s", status, body)
	}
	if stubs.citybank.claims != 0 {
		t.Errorf("citybank was claimed %d times", stubs.citybank.claims)
	}
}

func TestClaim_RealClientRoundTrip(t *testing.T) {
	var (
		mu    sync.Mutex
		path  string
		query string
	)
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		path, query = r.URL.EscapedPath(), r.URL.RawQuery
		mu.Unlock()
		segments := strings.Split(r.URL.Path, "/")
		if r.Method == http.MethodPost && len(segments) == 3 && segments[1] == "claim" && claimTokens[segments[2]] {
			_, _ = w.Write([]byte("http://bridge:pw@" + r.Host))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer bridge.Close()
	host := strings.TrimPrefix(bridge.URL, "http://")

	s := newImportServerWith(t, func(c *config.Config) {
		c.SimpleFINDisabled = true
		c.ImportBridges = []model.ImportBridge{testImportBridge(t, "Example", bridge.URL)}
	}, server.Seams{})
	recorded := func() string {
		mu.Lock()
		defer mu.Unlock()
		if query != "" {
			return path + "?" + query
		}
		return path
	}

	for tok := range claimTokens {
		status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": "  " + tok + "  ", "provider": "bridge:example"}))
		if env := decodeClaim(t, body); status != http.StatusOK || env.Data["accessUrl"] != "http://bridge:pw@"+host {
			t.Errorf("token %q: %d %s", tok, status, body)
		}
		if got := recorded(); got != "/claim/"+tok {
			t.Errorf("token %q: bridge saw path %q", tok, got)
		}
	}

	const pasted = "a/b+c=d?e#f g"
	status, body := s.do(http.MethodPost, claimPath, claimBody(t, map[string]string{"setupToken": pasted, "provider": "bridge:example"}))
	want := "Example rejected this setup token. It may have been used already; create a new one in Example Bridge."
	if status != http.StatusForbidden || decodeClaim(t, body).Message != want {
		t.Errorf("pasted %q: %d %s", pasted, status, body)
	}
	if got := recorded(); got != "/claim/"+url.PathEscape(pasted) {
		t.Errorf("pasted %q: bridge saw path %q", pasted, got)
	}
}

var claimTokens = map[string]bool{
	// 32 hex characters decode as Base64, yet a bridge token is always claimed bare.
	"0123456789abcdef0123456789abcdef":    true,
	"Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-": true,
}
