package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testPinned = "https://app.econumo.com"

type signinRecorder struct {
	mu      sync.Mutex
	results []signinResult
	expired []string
}

func (r *signinRecorder) deliver(res signinResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.results = append(r.results, res)
}

func (r *signinRecorder) expire(nonce string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expired = append(r.expired, nonce)
}

func (r *signinRecorder) delivered() []signinResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]signinResult(nil), r.results...)
}

func newTestSignin(t *testing.T, timeout time.Duration) (*signinManager, *signinRecorder) {
	t.Helper()
	rec := &signinRecorder{}
	m := newSigninManager(rec.deliver, rec.expire, timeout)
	t.Cleanup(m.Close)
	return m, rec
}

func signinClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type postOpts struct {
	host   string
	origin *string
	body   string
}

func signinPost(t *testing.T, port int, o postOpts) (int, string, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/econumo-signin", port), strings.NewReader(o.body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	if o.origin != nil {
		origin = *o.origin
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if o.host != "" {
		req.Host = o.host
	}
	resp, err := signinClient().Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), nil
}

func loginBody(nonce string) string {
	return url.Values{"kind": {"login"}, "code": {"handoff-1"}, "nonce": {nonce}, "iss": {testPinned}}.Encode()
}

func mustRefuse(t *testing.T, status int, body string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if status != http.StatusBadRequest || !strings.Contains(body, "This sign-in link is not valid.") {
		t.Fatalf("want 400 refusal, got %d %q", status, body)
	}
}

func strp(s string) *string { return &s }

func TestSigninDeliversOnce(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, err := m.Begin(testPinned)
	if err != nil {
		t.Fatal(err)
	}
	if len(nonce) != 22 {
		t.Fatalf("nonce %q: want 22 chars", nonce)
	}
	if got, ok := m.Pending(); !ok || got != nonce {
		t.Fatalf("Pending = %q %v", got, ok)
	}
	status, body, err := signinPost(t, port, postOpts{body: loginBody(nonce)})
	if err != nil || status != http.StatusOK || !strings.Contains(body, "You can close this tab and return to Econumo.") {
		t.Fatalf("accept: %d %q %v", status, body, err)
	}
	want := signinResult{Nonce: nonce, Kind: "login", Code: "handoff-1"}
	if got := rec.delivered(); len(got) != 1 || got[0] != want {
		t.Fatalf("delivered %+v, want [%+v]", got, want)
	}
	if _, ok := m.Pending(); ok {
		t.Fatal("attempt still pending after delivery")
	}
	status, _, err = signinPost(t, port, postOpts{body: loginBody(nonce)})
	if err == nil && status == http.StatusOK {
		t.Fatal("second POST accepted")
	}
	if got := rec.delivered(); len(got) != 1 {
		t.Fatalf("delivered %d times", len(got))
	}
}

func TestSigninLinkDelivers(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin("HTTPS://App.Econumo.com:443/")
	body := url.Values{"kind": {"link"}, "code": {"c2"}, "nonce": {nonce}, "iss": {testPinned}}.Encode()
	if status, b, err := signinPost(t, port, postOpts{body: body}); err != nil || status != 200 {
		t.Fatalf("%d %q %v", status, b, err)
	}
	if got := rec.delivered(); len(got) != 1 || got[0] != (signinResult{Nonce: nonce, Kind: "link", Code: "c2"}) {
		t.Fatalf("delivered %+v", got)
	}
}

func TestSigninWrongHost(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)

	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/econumo-signin", port), nil)
	req.Host = fmt.Sprintf("localhost:%d", port)
	resp, err := signinClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("GET wrong host: %d", resp.StatusCode)
	}

	for _, host := range []string{fmt.Sprintf("localhost:%d", port), "127.0.0.1", "evil.test", fmt.Sprintf("127.0.0.1:%d", port+1)} {
		status, body, err := signinPost(t, port, postOpts{host: host, body: loginBody(nonce)})
		mustRefuse(t, status, body, err)
	}
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered on wrong host")
	}
	if _, ok := m.Pending(); !ok {
		t.Fatal("refusal dropped the attempt")
	}
}

func TestSigninWrongOrigin(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	for _, origin := range []string{"", "null", "https://evil.test", fmt.Sprintf("http://localhost:%d", port), fmt.Sprintf("http://127.0.0.1:%d", port+1)} {
		status, body, err := signinPost(t, port, postOpts{origin: strp(origin), body: loginBody(nonce)})
		mustRefuse(t, status, body, err)
	}
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered with wrong origin")
	}
}

func TestSigninWrongNonce(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	for _, n := range []string{"", "x", strings.Repeat("A", 22), nonce + "x"} {
		status, body, err := signinPost(t, port, postOpts{body: loginBody(n)})
		mustRefuse(t, status, body, err)
	}
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered with wrong nonce")
	}
}

func TestSigninWrongIssuer(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	for _, iss := range []string{"https://evil.test", "", "http://app.econumo.com", "https://app.econumo.com.evil.test"} {
		body := url.Values{"kind": {"login"}, "code": {"c"}, "nonce": {nonce}, "iss": {iss}}.Encode()
		status, b, err := signinPost(t, port, postOpts{body: body})
		mustRefuse(t, status, b, err)
	}
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered with wrong iss")
	}
	if _, ok := m.Pending(); !ok {
		t.Fatal("refusal dropped the attempt")
	}
}

func TestSigninFieldValidation(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	bad := []url.Values{
		{"kind": {"login"}},
		{"kind": {"login"}, "code": {""}},
		{"kind": {"session"}, "code": {"c"}},
		{"kind": {"error"}, "error": {"not_a_code"}, "intent": {"login"}},
		{"kind": {"error"}, "error": {""}, "intent": {"login"}},
		{"kind": {"error"}, "error": {"denied"}, "intent": {"register"}},
		{"kind": {"error"}, "error": {"denied"}},
	}
	for _, v := range bad {
		v.Set("nonce", nonce)
		v.Set("iss", testPinned)
		status, body, err := signinPost(t, port, postOpts{body: v.Encode()})
		mustRefuse(t, status, body, err)
	}
	dup := loginBody(nonce) + "&nonce=" + nonce
	status, body, err := signinPost(t, port, postOpts{body: dup})
	mustRefuse(t, status, body, err)
	if len(rec.delivered()) != 0 {
		t.Fatalf("delivered %+v", rec.delivered())
	}
}

func TestSigninErrorKind(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	body := url.Values{"kind": {"error"}, "error": {"account_inactive"}, "intent": {"link"}, "nonce": {nonce}, "iss": {testPinned}}.Encode()
	if status, b, err := signinPost(t, port, postOpts{body: body}); err != nil || status != 200 {
		t.Fatalf("%d %q %v", status, b, err)
	}
	want := signinResult{Nonce: nonce, Kind: "error", Error: "account_inactive", Intent: "link"}
	if got := rec.delivered(); len(got) != 1 || got[0] != want {
		t.Fatalf("delivered %+v", got)
	}
}

func TestSigninEveryErrorCodeAccepted(t *testing.T) {
	for _, code := range []string{"denied", "account_exists_password", "email_unverified", "email_required",
		"account_inactive", "identity_taken", "provider_already_linked", "provider_error", "registration_disabled"} {
		m, rec := newTestSignin(t, time.Minute)
		port, nonce, _ := m.Begin(testPinned)
		body := url.Values{"kind": {"error"}, "error": {code}, "intent": {"login"}, "nonce": {nonce}, "iss": {testPinned}}.Encode()
		if status, _, err := signinPost(t, port, postOpts{body: body}); err != nil || status != 200 {
			t.Fatalf("%s: %d %v", code, status, err)
		}
		if len(rec.delivered()) != 1 {
			t.Fatalf("%s not delivered", code)
		}
	}
}

func TestSigninOversizeBody(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	body := loginBody(nonce) + "&pad=" + strings.Repeat("a", 4096)
	status, b, err := signinPost(t, port, postOpts{body: body})
	mustRefuse(t, status, b, err)
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered oversize body")
	}
}

func TestSigninQueryStringIgnored(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/econumo-signin?%s", port, loginBody(nonce)), strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", fmt.Sprintf("http://127.0.0.1:%d", port))
	resp, err := signinClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || len(rec.delivered()) != 0 {
		t.Fatalf("query string accepted: %d", resp.StatusCode)
	}
}

func TestSigninOtherPaths404(t *testing.T) {
	m, _ := newTestSignin(t, time.Minute)
	port, _, _ := m.Begin(testPinned)
	for _, p := range []string{"/", "/econumo-signin/x", "/favicon.ico"} {
		resp, err := signinClient().Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, p))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
}

func TestSigninNewBeginReplacesOld(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	oldPort, oldNonce, _ := m.Begin(testPinned)
	newPort, newNonce, err := m.Begin(testPinned)
	if err != nil {
		t.Fatal(err)
	}
	if oldNonce == newNonce {
		t.Fatal("nonce reused")
	}
	if got, _ := m.Pending(); got != newNonce {
		t.Fatalf("Pending = %q", got)
	}
	// The old listener is closed; if the OS handed its port to the new one, the
	// old nonce still meets the new attempt and must be refused there.
	if status, _, err := signinPost(t, oldPort, postOpts{body: loginBody(oldNonce)}); err == nil && status == http.StatusOK {
		t.Fatal("old nonce accepted on old port")
	}
	status, body, err := signinPost(t, newPort, postOpts{body: loginBody(oldNonce)})
	mustRefuse(t, status, body, err)
	if len(rec.delivered()) != 0 {
		t.Fatal("old attempt delivered")
	}
	if status, _, err := signinPost(t, newPort, postOpts{body: loginBody(newNonce)}); err != nil || status != 200 {
		t.Fatalf("new attempt: %d %v", status, err)
	}
	if got := rec.delivered(); len(got) != 1 || got[0].Nonce != newNonce {
		t.Fatalf("delivered %+v", got)
	}
}

func TestSigninCancel(t *testing.T) {
	m, rec := newTestSignin(t, time.Minute)
	port, nonce, _ := m.Begin(testPinned)
	m.Cancel("another")
	if got, ok := m.Pending(); !ok || got != nonce {
		t.Fatal("Cancel of another nonce dropped the attempt")
	}
	m.Cancel(nonce)
	if _, ok := m.Pending(); ok {
		t.Fatal("still pending after Cancel")
	}
	if status, _, err := signinPost(t, port, postOpts{body: loginBody(nonce)}); err == nil && status == http.StatusOK {
		t.Fatal("accepted after Cancel")
	}
	if len(rec.delivered()) != 0 || len(rec.expired) != 0 {
		t.Fatal("callback after Cancel")
	}
}

func TestSigninCancelRaceWithReturn(t *testing.T) {
	for i := 0; i < 200; i++ {
		var cancelled atomic.Bool
		var lateDelivery atomic.Bool
		var count atomic.Int32
		m := newSigninManager(func(signinResult) {
			if cancelled.Load() {
				lateDelivery.Store(true)
			}
			count.Add(1)
		}, func(string) {}, time.Minute)
		port, nonce, err := m.Begin(testPinned)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _, _ = signinPost(t, port, postOpts{body: loginBody(nonce)})
		}()
		go func() {
			defer wg.Done()
			m.Cancel(nonce)
			cancelled.Store(true)
		}()
		wg.Wait()
		m.Close()
		if count.Load() > 1 {
			t.Fatalf("iteration %d: delivered %d times", i, count.Load())
		}
		if lateDelivery.Load() {
			t.Fatalf("iteration %d: delivered after Cancel returned", i)
		}
	}
}

func TestSigninTimeoutCallsExpired(t *testing.T) {
	m, rec := newTestSignin(t, 50*time.Millisecond)
	port, nonce, _ := m.Begin(testPinned)
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec.mu.Lock()
		n := len(rec.expired)
		rec.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired never called")
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec.mu.Lock()
	got := append([]string(nil), rec.expired...)
	rec.mu.Unlock()
	if len(got) != 1 || got[0] != nonce {
		t.Fatalf("expired %v", got)
	}
	if _, ok := m.Pending(); ok {
		t.Fatal("still pending after timeout")
	}
	if status, _, err := signinPost(t, port, postOpts{body: loginBody(nonce)}); err == nil && status == http.StatusOK {
		t.Fatal("accepted after timeout")
	}
	if len(rec.delivered()) != 0 {
		t.Fatal("delivered after timeout")
	}
}

func TestSigninTimeoutConstant(t *testing.T) {
	if signinTimeout != 10*time.Minute {
		t.Fatalf("signinTimeout = %v", signinTimeout)
	}
}

func TestSigninBeginRejectsBadPin(t *testing.T) {
	m, _ := newTestSignin(t, time.Minute)
	if _, _, err := m.Begin("not a url"); err == nil {
		t.Fatal("Begin accepted an invalid pinned origin")
	}
}

func TestSigninPageCSP(t *testing.T) {
	m, _ := newTestSignin(t, time.Minute)
	port, _, _ := m.Begin(testPinned)
	resp, err := signinClient().Get(fmt.Sprintf("http://127.0.0.1:%d/econumo-signin", port))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	page := string(b)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if strings.Count(page, "<script>") != 1 || strings.Count(page, "</script>") != 1 {
		t.Fatal("want exactly one inline script")
	}
	start := strings.Index(page, "<script>") + len("<script>")
	end := strings.Index(page, "</script>")
	sum := sha256.Sum256([]byte(page[start:end]))
	wantCSP := "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; form-action 'self'; base-uri 'none'"
	if got := resp.Header.Get("Content-Security-Policy"); got != wantCSP {
		t.Fatalf("CSP\n got %q\nwant %q", got, wantCSP)
	}
	for _, s := range []string{"http://", "https://", "//"} {
		if strings.Contains(page, s) {
			t.Fatalf("page contains external reference %q", s)
		}
	}
	script := page[start:end]
	rs := strings.Index(script, "history.replaceState")
	sub := strings.Index(script, ".submit()")
	if rs < 0 || sub < 0 || rs > sub {
		t.Fatalf("replaceState (%d) must come before submit (%d)", rs, sub)
	}
	if !strings.Contains(page, `method="post"`) || !strings.Contains(page, `action="/econumo-signin"`) {
		t.Fatal("form must POST to /econumo-signin")
	}
}
