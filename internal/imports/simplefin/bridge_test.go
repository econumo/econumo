package simplefin_test

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
)

type seenRequest struct {
	Method, EscapedPath, RawQuery, Host, ContentLengthHeader string
	ContentLength                                            int64
	BodyLen                                                  int
	ForceQuery                                               bool
}

type recordingServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []seenRequest
}

func newRecordingServer(t *testing.T, h http.HandlerFunc) *recordingServer {
	t.Helper()
	rs := &recordingServer{}
	rs.Server = httptest.NewServer(rs.wrap(h))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *recordingServer) wrap(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rs.mu.Lock()
		rs.reqs = append(rs.reqs, seenRequest{
			Method: r.Method, EscapedPath: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery, Host: r.Host,
			ContentLengthHeader: r.Header.Get("Content-Length"), ContentLength: r.ContentLength, BodyLen: len(body),
			ForceQuery: r.URL.ForceQuery,
		})
		rs.mu.Unlock()
		if h != nil {
			h(w, r)
		}
	}
}

func (rs *recordingServer) requests() []seenRequest {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return append([]seenRequest(nil), rs.reqs...)
}

func (rs *recordingServer) addr() string {
	return rs.Listener.Addr().String()
}

// recordingDial counts every connection the client opens, per requested
// address, and connects all of them to one target.
type recordingDial struct {
	mu     sync.Mutex
	counts map[string]int
	target string
}

func newDial(target string) *recordingDial {
	return &recordingDial{counts: map[string]int{}, target: target}
}

func (d *recordingDial) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.counts[addr]++
	d.mu.Unlock()
	var nd net.Dialer
	return nd.DialContext(ctx, network, d.target)
}

func (d *recordingDial) count(addr string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.counts[addr]
}

func (d *recordingDial) total() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.counts {
		n += c
	}
	return n
}

func (d *recordingDial) addrs() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]int{}
	for k, v := range d.counts {
		out[k] = v
	}
	return out
}

func newPinned(t *testing.T, origin string, dial *recordingDial) *simplefin.Client {
	t.Helper()
	o, err := model.ParseBridgeOrigin(origin)
	if err != nil {
		t.Fatalf("origin %q: %v", origin, err)
	}
	opts := simplefin.Options{Origin: &o}
	if dial != nil {
		opts.Dial = dial.dial
	}
	return simplefin.New(opts)
}

func b64(s string) string {
	return base64.StdEncoding.EncodeToString([]byte(s))
}

const bridgeOrigin = "http://bridge-a.test:8192"
const bridgeAddr = "bridge-a.test:8192"

func assertNothingSent(t *testing.T, label string, d *recordingDial, rs *recordingServer) {
	t.Helper()
	if n := d.total(); n != 0 {
		t.Errorf("%s: %d dials (%v), want none", label, n, d.addrs())
	}
	if n := len(rs.requests()); n != 0 {
		t.Errorf("%s: server got %d requests (%+v), want none", label, n, rs.requests())
	}
}

func TestBridge_BareTokenClaimedAtOwnClaimPath(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr + "\n"))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	got, err := c.ClaimSetupToken(context.Background(), "tok-123")
	if err != nil {
		t.Fatal(err)
	}
	if got != "http://bridge:pw@"+bridgeAddr {
		t.Fatalf("access url = %q", got)
	}
	reqs := rs.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %+v, want one", reqs)
	}
	r := reqs[0]
	if r.Method != http.MethodPost || r.EscapedPath != "/claim/tok-123" || r.RawQuery != "" {
		t.Fatalf("request = %+v", r)
	}
	if r.BodyLen != 0 || r.ContentLength != 0 || r.ContentLengthHeader != "0" {
		t.Fatalf("claim must POST an empty body with Content-Length: 0: %+v", r)
	}
	if d.count(bridgeAddr) != 1 || d.total() != 1 {
		t.Fatalf("dials = %v", d.addrs())
	}
}

func TestBridge_BareTokenThatIsValidBase64(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	if _, err := base64.StdEncoding.DecodeString(tok); err != nil {
		t.Fatalf("precondition: %q must be valid Base64: %v", tok, err)
	}
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
	})
	c := newPinned(t, bridgeOrigin, newDial(rs.addr()))
	if _, err := c.ClaimSetupToken(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	reqs := rs.requests()
	if len(reqs) != 1 || reqs[0].EscapedPath != "/claim/"+tok {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestBridge_UnreservedTokenNeedsNoEscaping(t *testing.T) {
	const tok = "Ab0._~-Ab0._~-Ab0._~-Ab0._~-Ab0._~-"
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
	})
	c := newPinned(t, bridgeOrigin, newDial(rs.addr()))
	if _, err := c.ClaimSetupToken(context.Background(), tok); err != nil {
		t.Fatal(err)
	}
	reqs := rs.requests()
	if len(reqs) != 1 || reqs[0].EscapedPath != "/claim/"+tok {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestBridge_OtherBareValueIsEscapedOnce(t *testing.T) {
	const value = "a/b+c=d?e#f g"
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	c := newPinned(t, bridgeOrigin, newDial(rs.addr()))
	_, err := c.ClaimSetupToken(context.Background(), value)
	if !errors.Is(err, imports.ErrSetupTokenRejected) {
		t.Fatalf("err = %v, want ErrSetupTokenRejected", err)
	}
	reqs := rs.requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %+v, want one", reqs)
	}
	r := reqs[0]
	if r.EscapedPath != "/claim/"+url.PathEscape(value) {
		t.Fatalf("path = %q, want %q", r.EscapedPath, "/claim/"+url.PathEscape(value))
	}
	if strings.Count(r.EscapedPath, "/") != 2 {
		t.Fatalf("path %q must be one segment after /claim/", r.EscapedPath)
	}
	if r.RawQuery != "" || r.ForceQuery {
		t.Fatalf("request carries a query: %+v", r)
	}
}

func TestBridge_PastedValueIsTrimmed(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
	})
	c := newPinned(t, bridgeOrigin, newDial(rs.addr()))
	if _, err := c.ClaimSetupToken(context.Background(), "  tok-123\n"); err != nil {
		t.Fatal(err)
	}
	reqs := rs.requests()
	if len(reqs) != 1 || reqs[0].EscapedPath != "/claim/tok-123" {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestBridge_StandardSetupTokenOnOrigin(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	if _, err := c.ClaimSetupToken(context.Background(), b64(bridgeOrigin+"/claim/abc")); err != nil {
		t.Fatal(err)
	}
	reqs := rs.requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].EscapedPath != "/claim/abc" {
		t.Fatalf("requests = %+v", reqs)
	}
	if d.count(bridgeAddr) != 1 || d.total() != 1 {
		t.Fatalf("dials = %v", d.addrs())
	}
}

func TestBridge_SetupTokenKeepsItsPathAndQuery(t *testing.T) {
	for _, spelled := range []string{bridgeOrigin, "http://BRIDGE-A.Test:8192"} {
		rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
		})
		d := newDial(rs.addr())
		c := newPinned(t, bridgeOrigin, d)
		if _, err := c.ClaimSetupToken(context.Background(), b64(spelled+"/activate%2Fx?ticket=abc")); err != nil {
			t.Fatalf("%s: %v", spelled, err)
		}
		reqs := rs.requests()
		if len(reqs) != 1 {
			t.Fatalf("%s: requests = %+v", spelled, reqs)
		}
		r := reqs[0]
		if r.EscapedPath != "/activate%2Fx" || r.RawQuery != "ticket=abc" {
			t.Fatalf("%s: request = %+v", spelled, r)
		}
		if r.Host != bridgeAddr {
			t.Fatalf("%s: Host = %q, want %q", spelled, r.Host, bridgeAddr)
		}
		if d.count(bridgeAddr) != 1 || d.total() != 1 {
			t.Fatalf("%s: dials = %v", spelled, d.addrs())
		}
	}
}

func TestBridge_OffOriginSetupTokenSendsNothing(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://bridge:pw@" + bridgeAddr))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	for _, claim := range []string{
		"http://other.example/claim/x",
		"https://" + bridgeAddr + "/claim/x",
		"http://bridge-a.test:1/claim/x",
		"http://u:p@" + bridgeAddr + "/claim/x",
		bridgeOrigin + "/claim/x#f",
		bridgeOrigin + "/claim/x#",
	} {
		_, err := c.ClaimSetupToken(context.Background(), b64(claim))
		if !errors.Is(err, imports.ErrSetupTokenRejected) {
			t.Errorf("%s: err = %v, want ErrSetupTokenRejected", claim, err)
		}
		assertNothingSent(t, claim, d, rs)
	}
}

func TestBridge_OffOriginClaimAnswer(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http://u:p@other.example/"))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	_, err := c.ClaimSetupToken(context.Background(), "tok-123")
	if !errors.Is(err, imports.ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable", err)
	}
	if n := len(rs.requests()); n != 1 {
		t.Fatalf("bridge got %d requests, want the one claim", n)
	}
	if d.count("other.example:80") != 0 || d.total() != 1 {
		t.Fatalf("dials = %v, want only the bridge", d.addrs())
	}
}

func TestBridge_AccessURLMustBeOnOrigin(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(accountsDoc))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	for _, access := range []string{
		"http://u:p@other.example",
		"https://u:p@" + bridgeAddr,
		"http://u:p@" + bridgeAddr + "?x=1",
		"http://u:p@" + bridgeAddr + "/sf?x=1",
		"http://u:p@" + bridgeAddr + "/sf?",
		"http://u:p@" + bridgeAddr + "#f",
		"http://u:p@" + bridgeAddr + "/sf#",
	} {
		cred := imports.Credential{AccessURL: access}
		if _, err := c.ListAccounts(context.Background(), cred); !errors.Is(err, imports.ErrCredentialInvalid) {
			t.Errorf("list %s: err = %v, want ErrCredentialInvalid", access, err)
		}
		if _, err := c.FetchTransactions(context.Background(), cred, imports.FetchRequest{}); !errors.Is(err, imports.ErrCredentialInvalid) {
			t.Errorf("fetch %s: err = %v, want ErrCredentialInvalid", access, err)
		}
		assertNothingSent(t, access, d, rs)
	}
}

func TestBridge_OriginTableOnRequests(t *testing.T) {
	cases := []struct {
		origin, access, dialAddr, host string
	}{
		{"http://Bridge.Local:8192", "http://u:p@bridge.local:8192", "bridge.local:8192", "bridge.local:8192"},
		{"http://Bridge.Local:8192", "http://u:p@BRIDGE.LOCAL:8192/", "bridge.local:8192", "bridge.local:8192"},
		{"http://h", "http://u:p@h:80", "h:80", "h"},
		{"http://h:80", "http://u:p@h", "h:80", "h"},
		{"http://[::1]:8192", "http://u:p@[0:0:0:0:0:0:0:1]:8192", "[::1]:8192", "[::1]:8192"},
		{"http://[::1]", "http://u:p@[::1]:80", "[::1]:80", "[::1]"},
	}
	for _, tc := range cases {
		rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(accountsDoc))
		})
		d := newDial(rs.addr())
		c := newPinned(t, tc.origin, d)
		if _, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: tc.access}); err != nil {
			t.Fatalf("%s via %s: %v", tc.access, tc.origin, err)
		}
		if d.count(tc.dialAddr) != 1 || d.total() != 1 {
			t.Fatalf("%s via %s: dials = %v, want %s", tc.access, tc.origin, d.addrs(), tc.dialAddr)
		}
		reqs := rs.requests()
		if len(reqs) != 1 {
			t.Fatalf("%s: requests = %+v", tc.access, reqs)
		}
		if tc.host != "" && reqs[0].Host != tc.host {
			t.Fatalf("%s: Host = %q, want %q", tc.access, reqs[0].Host, tc.host)
		}
	}
}

func TestBridge_ClaimHostHeaderOmitsDefaultPort(t *testing.T) {
	cases := []struct{ origin, token, dialAddr, host string }{
		{"http://bridge-a.test", "tok-123", "bridge-a.test:80", "bridge-a.test"},
		{"http://bridge-a.test", b64("http://bridge-a.test:80/claim/abc"), "bridge-a.test:80", "bridge-a.test"},
		{bridgeOrigin, "tok-123", bridgeAddr, bridgeAddr},
		{bridgeOrigin, b64(bridgeOrigin + "/claim/abc"), bridgeAddr, bridgeAddr},
	}
	for _, tc := range cases {
		rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("http://bridge:pw@" + r.Host))
		})
		d := newDial(rs.addr())
		c := newPinned(t, tc.origin, d)
		if _, err := c.ClaimSetupToken(context.Background(), tc.token); err != nil {
			t.Fatalf("%s %s: %v", tc.origin, tc.token, err)
		}
		reqs := rs.requests()
		if len(reqs) != 1 || reqs[0].Host != tc.host {
			t.Fatalf("%s %s: requests = %+v, want Host %q", tc.origin, tc.token, reqs, tc.host)
		}
		if d.count(tc.dialAddr) != 1 || d.total() != 1 {
			t.Fatalf("%s: dials = %v, want %s", tc.origin, d.addrs(), tc.dialAddr)
		}
	}
}

func TestBridge_HTTPSUsesTheConfiguredServerNameAndVerifies(t *testing.T) {
	var mu sync.Mutex
	var serverNames []string
	var hits int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		_, _ = w.Write([]byte(accountsDoc))
	}))
	srv.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		mu.Lock()
		serverNames = append(serverNames, hello.ServerName)
		mu.Unlock()
		return nil, nil
	}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	d := newDial(srv.Listener.Addr().String())
	c := newPinned(t, "https://bank.test", d)
	_, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: "https://u:p@bank.test/sf"})
	if !errors.Is(err, imports.ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable (untrusted certificate)", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(serverNames) == 0 || serverNames[0] != "bank.test" {
		t.Fatalf("server names = %v, want bank.test", serverNames)
	}
	if hits != 0 {
		t.Fatalf("an unverified server got %d requests", hits)
	}
	if d.count("bank.test:443") == 0 {
		t.Fatalf("dials = %v", d.addrs())
	}
}

func TestBridge_HTTPAndPrivateAddressWork(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(accountsDoc))
	})
	// The second server counts the connections it accepts: with no dial hook
	// that is the only way to see a dial.
	var otherMu sync.Mutex
	otherConns := 0
	other := &recordingServer{}
	other.Server = httptest.NewUnstartedServer(other.wrap(nil))
	other.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			otherMu.Lock()
			otherConns++
			otherMu.Unlock()
		}
	}
	other.Start()
	t.Cleanup(other.Close)

	c := newPinned(t, rs.URL, nil)
	accts, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + rs.addr() + "/sf"})
	if err != nil || len(accts) != 1 {
		t.Fatalf("accounts = %+v err %v", accts, err)
	}
	if len(rs.requests()) != 1 {
		t.Fatalf("requests = %+v", rs.requests())
	}
	_, err = c.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + other.addr() + "/sf"})
	if !errors.Is(err, imports.ErrCredentialInvalid) {
		t.Fatalf("other private address: err = %v, want ErrCredentialInvalid", err)
	}
	otherMu.Lock()
	defer otherMu.Unlock()
	if otherConns != 0 || len(other.requests()) != 0 {
		t.Fatalf("other address got %d connections, %d requests", otherConns, len(other.requests()))
	}
}

func TestBridge_RedirectsRefused(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://target.example/next", http.StatusFound)
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	if _, err := c.ClaimSetupToken(context.Background(), "tok-123"); !errors.Is(err, imports.ErrProviderUnavailable) {
		t.Fatalf("claim: err = %v, want ErrProviderUnavailable", err)
	}
	if _, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + bridgeAddr}); !errors.Is(err, imports.ErrProviderUnavailable) {
		t.Fatalf("accounts: err = %v, want ErrProviderUnavailable", err)
	}
	if d.count("target.example:80") != 0 {
		t.Fatalf("dials = %v, the redirect target was dialled", d.addrs())
	}
	for _, r := range rs.requests() {
		if r.EscapedPath == "/next" {
			t.Fatalf("redirect followed: %+v", rs.requests())
		}
	}
	if n := len(rs.requests()); n != 2 {
		t.Fatalf("bridge got %d requests, want 2", n)
	}
}

func TestBridge_NoEnvironmentProxy(t *testing.T) {
	proxy := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(accountsDoc))
	})
	d := newDial(rs.addr())
	c := newPinned(t, bridgeOrigin, d)
	if _, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + bridgeAddr}); err != nil {
		t.Fatal(err)
	}
	if len(rs.requests()) != 1 {
		t.Fatalf("bridge requests = %+v", rs.requests())
	}
	if len(proxy.requests()) != 0 {
		t.Fatalf("proxy got %+v", proxy.requests())
	}
	if d.count(bridgeAddr) != 1 || d.count(proxy.addr()) != 0 {
		t.Fatalf("dials = %v", d.addrs())
	}
}

func TestBridge_NewPanicsWithInjectedClient(t *testing.T) {
	o, err := model.ParseBridgeOrigin(bridgeOrigin)
	if err != nil {
		t.Fatal(err)
	}
	for name, opts := range map[string]simplefin.Options{
		"client":        {Origin: &o, Client: &http.Client{}},
		"allow http":    {Origin: &o, AllowHTTP: true},
		"private hosts": {Origin: &o, AllowPrivateHosts: true},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: New must panic", name)
				}
			}()
			simplefin.New(opts)
		}()
	}
}

func TestSimpleFIN_InjectedClientRefusesRedirects(t *testing.T) {
	rs := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			_, _ = w.Write([]byte("http://user:s3cret@" + r.Host + "/simplefin"))
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	})
	injected := &http.Client{}
	c := simplefin.New(simplefin.Options{Client: injected, AllowHTTP: true, AllowPrivateHosts: true})
	_, err := c.ClaimSetupToken(context.Background(), b64(rs.URL+"/claim/abc"))
	if !errors.Is(err, imports.ErrProviderUnavailable) {
		t.Fatalf("err = %v, want ErrProviderUnavailable", err)
	}
	for _, r := range rs.requests() {
		if r.EscapedPath == "/next" {
			t.Fatalf("redirect followed: %+v", rs.requests())
		}
	}
	if injected.CheckRedirect != nil {
		t.Fatal("the caller's client was mutated")
	}
}

func TestFetch_AccountsPathKeepsEscapedBase(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/feed%2Fone", "/feed%2Fone/accounts"},
		{"/feed%2Fone/", "/feed%2Fone/accounts"},
		{"/a%2F", "/a%2F/accounts"},
		{"/simplefin", "/simplefin/accounts"},
		{"/simplefin//", "/simplefin/accounts"},
		{"/", "/accounts"},
		{"", "/accounts"},
	}
	for _, tc := range cases {
		pinnedSrv := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(accountsDoc))
		})
		c := newPinned(t, bridgeOrigin, newDial(pinnedSrv.addr()))
		if _, err := c.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + bridgeAddr + tc.path}); err != nil {
			t.Fatalf("pinned %q: %v", tc.path, err)
		}
		if reqs := pinnedSrv.requests(); len(reqs) != 1 || reqs[0].EscapedPath != tc.want {
			t.Errorf("pinned %q: requests = %+v, want path %q", tc.path, reqs, tc.want)
		}

		defaultSrv := newRecordingServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(accountsDoc))
		})
		sf := simplefin.New(simplefin.Options{AllowHTTP: true, AllowPrivateHosts: true})
		if _, err := sf.ListAccounts(context.Background(), imports.Credential{AccessURL: "http://u:p@" + defaultSrv.addr() + tc.path}); err != nil {
			t.Fatalf("default %q: %v", tc.path, err)
		}
		if reqs := defaultSrv.requests(); len(reqs) != 1 || reqs[0].EscapedPath != tc.want {
			t.Errorf("default %q: requests = %+v, want path %q", tc.path, reqs, tc.want)
		}
	}
}
