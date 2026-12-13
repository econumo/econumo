package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// signinTimeout is how long a browser sign-in waits for the provider's return.
const signinTimeout = 10 * time.Minute

const (
	signinPath      = "/econumo-signin"
	signinMaxBody   = 4 << 10
	signinRefusal   = "This sign-in link is not valid."
	signinClosePage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Econumo</title></head>
<body><p>You can close this tab and return to Econumo.</p></body></html>
`
)

var signinErrorCodes = map[string]bool{
	"denied":                  true,
	"account_exists_password": true,
	"email_unverified":        true,
	"email_required":          true,
	"account_inactive":        true,
	"identity_taken":          true,
	"provider_already_linked": true,
	"provider_error":          true,
	"registration_disabled":   true,
}

//go:embed signin_page.html
var signinPage []byte

var signinPageCSP = func() string {
	start := bytes.Index(signinPage, []byte("<script>"))
	end := bytes.Index(signinPage, []byte("</script>"))
	if start < 0 || end < start {
		panic("signin_page.html: no inline script")
	}
	sum := sha256.Sum256(signinPage[start+len("<script>") : end])
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; form-action 'self'; base-uri 'none'"
}()

// signinResult is what the browser brought back for one attempt: a one-shot
// code for kind login/link, or an error code and the flow's intent.
type signinResult struct {
	Nonce, Kind, Code, Error, Intent string
}

// signinManager runs at most one loopback listener at a time for a browser
// sign-in. deliver and expired are called with the manager's lock held, which
// is what guarantees nothing arrives after Cancel, Begin or Close returned; so
// they must hand off and never call back into the manager.
type signinManager struct {
	deliver func(signinResult)
	expired func(nonce string)
	timeout time.Duration
	// listen binds the attempt's loopback listener; set before the first Begin.
	listen func() (net.Listener, error)

	mu  sync.Mutex
	cur *signinAttempt
}

type signinAttempt struct {
	nonce  string
	pinned string
	host   string
	origin string
	ln     net.Listener
	srv    *http.Server
	timer  *time.Timer
}

func newSigninManager(deliver func(signinResult), expired func(nonce string), timeout time.Duration) *signinManager {
	return &signinManager{deliver: deliver, expired: expired, timeout: timeout, listen: loopbackListen}
}

// Begin replaces any pending attempt with a new listener on 127.0.0.1 that
// accepts one result whose iss is the pinned origin.
func (m *signinManager) Begin(pinned string) (int, string, error) {
	origin, ok := originOf(pinned)
	if !ok {
		return 0, "", errors.New("signin: invalid pinned origin")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return 0, "", fmt.Errorf("signin: nonce: %w", err)
	}
	nonce := base64.RawURLEncoding.EncodeToString(raw)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropLocked()

	ln, err := m.listen()
	if err != nil {
		return 0, "", fmt.Errorf("signin: listen: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	a := &signinAttempt{
		nonce:  nonce,
		pinned: origin,
		host:   "127.0.0.1:" + strconv.Itoa(port),
		origin: "http://127.0.0.1:" + strconv.Itoa(port),
		ln:     ln,
	}
	a.srv = &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { m.serve(a, w, r) }),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	a.timer = time.AfterFunc(m.timeout, func() { m.expire(a) })
	m.cur = a
	go func() { _ = a.srv.Serve(ln) }()
	return port, nonce, nil
}

// Cancel drops the pending attempt if it is nonce's; a stale nonce is a no-op.
func (m *signinManager) Cancel(nonce string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != nil && m.cur.nonce == nonce {
		m.dropLocked()
	}
}

func (m *signinManager) Pending() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur == nil {
		return "", false
	}
	return m.cur.nonce, true
}

func (m *signinManager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropLocked()
}

func (m *signinManager) dropLocked() {
	a := m.cur
	if a == nil {
		return
	}
	m.cur = nil
	a.timer.Stop()
	_ = a.srv.Close()
}

func (m *signinManager) expire(a *signinAttempt) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != a {
		return
	}
	m.dropLocked()
	m.expired(a.nonce)
}

func (m *signinManager) serve(a *signinAttempt, w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Host != a.host {
		refuse(w)
		return
	}
	if r.URL.Path != signinPath {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", signinPageCSP)
		_, _ = w.Write(signinPage)
	case http.MethodPost:
		res, ok := a.parse(w, r)
		if !ok || !m.accept(a, res) {
			refuse(w)
			return
		}
		h.Set("Connection", "close")
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; form-action 'none'")
		_, _ = w.Write([]byte(signinClosePage))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = a.srv.Shutdown(ctx)
			_ = a.srv.Close()
		}()
	default:
		h.Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// accept delivers res if a is still the pending attempt and the nonce is its
// own, ending the attempt; the listener is shut down by the caller once the
// close-this-tab page is written.
func (m *signinManager) accept(a *signinAttempt, res signinResult) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cur != a || subtle.ConstantTimeCompare([]byte(res.Nonce), []byte(a.nonce)) != 1 {
		return false
	}
	m.cur = nil
	a.timer.Stop()
	_ = a.ln.Close()
	m.deliver(res)
	return true
}

func (a *signinAttempt) parse(w http.ResponseWriter, r *http.Request) (signinResult, bool) {
	if r.Header.Get("Origin") != a.origin {
		return signinResult{}, false
	}
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/x-www-form-urlencoded" {
		return signinResult{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, signinMaxBody)
	if err := r.ParseForm(); err != nil {
		return signinResult{}, false
	}
	form := r.PostForm
	for _, vs := range form {
		if len(vs) != 1 {
			return signinResult{}, false
		}
	}
	if iss, ok := originOf(form.Get("iss")); !ok || iss != a.pinned {
		return signinResult{}, false
	}
	res := signinResult{Nonce: form.Get("nonce"), Kind: form.Get("kind")}
	switch res.Kind {
	case "login", "link":
		res.Code = form.Get("code")
		if res.Code == "" {
			return signinResult{}, false
		}
	case "error":
		res.Error, res.Intent = form.Get("error"), form.Get("intent")
		if !signinErrorCodes[res.Error] || (res.Intent != "login" && res.Intent != "link") {
			return signinResult{}, false
		}
	default:
		return signinResult{}, false
	}
	return res, true
}

func refuse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(signinRefusal))
}
