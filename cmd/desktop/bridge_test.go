package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func cloudHarness(t *testing.T) (*harness, *controller) {
	t.Helper()
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	return h, c
}

func evalCount(h *harness) int {
	_, evals, _ := h.snapshot()
	return len(evals)
}

func beginSignin(t *testing.T, h *harness, c *controller, id, doc string) (port int, nonce string) {
	t.Helper()
	post(t, c, cloudOrigin(), `{"id":"`+id+`","op":"signin.begin","doc":"`+doc+`"}`)
	r := lastReply(t, h)
	if r["id"] != id || r["ok"] != true || r["doc"] != doc {
		t.Fatalf("begin reply %v", r)
	}
	return int(r["port"].(float64)), r["nonce"].(string)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBridgeOriginRules(t *testing.T) {
	h := newHarness(t)
	c, _ := h.controller()

	post(t, c, c.chooser.origin, `{"id":"1","op":"signin.begin","doc":"d"}`)
	if _, pending := c.signin.Pending(); pending || evalCount(h) != 0 {
		t.Fatal("signin.begin from the chooser was handled")
	}

	post(t, c, c.chooser.origin, chooseMsg(locationCloud))
	if c.pinned() != cloudOrigin() {
		t.Fatalf("pinned %q", c.pinned())
	}
	navs, _, _ := h.snapshot()

	post(t, c, cloudOrigin(), chooseMsg(locationLocal))
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	for _, body := range []string{
		`{"id":"1","op":"signin.begin","doc":"d"}`,
		`{"id":"2","op":"open","url":"https://example.com/","doc":"d"}`,
		chooseMsg(locationLocal),
		`{"op":"location.switch","doc":"d"}`,
	} {
		post(t, c, "https://evil.test", body)
	}
	// The localhost alias is a different origin to the bridge.
	post(t, c, strings.Replace(c.chooser.origin, "127.0.0.1", "localhost", 1), chooseMsg(locationLocal))
	if after, _, _ := h.snapshot(); len(after) != len(navs) || h.starts != 0 || evalCount(h) != 0 || len(h.opened) != 0 {
		t.Fatalf("a dropped message acted: navs %q starts %d evals %d opened %q", after, h.starts, evalCount(h), h.opened)
	}
	if _, pending := c.signin.Pending(); pending {
		t.Fatal("a sign-in started")
	}

	beginSignin(t, h, c, "7", "d1")
	post(t, c, cloudOrigin(), `{"op":"no.such.op","doc":"d1"}`)
	if evalCount(h) != 1 {
		t.Fatal("unknown op answered")
	}
}

func TestBridgeDropsBadBodies(t *testing.T) {
	h, c := cloudHarness(t)
	long := "https://example.com/?t=" + strings.Repeat("a", 17<<10)
	for _, body := range []string{
		`"x"`,
		`[]`,
		`null`,
		`{"id":"1","op":"open","url":"` + long + `","doc":"d"}`,
		`{"id":"1","op":"open",`,
		`{"id":1,"op":"signin.begin","doc":"d"}`,
		`{"id":"1","op":"signin.begin"}`,
	} {
		post(t, c, cloudOrigin(), body)
	}
	if evalCount(h) != 0 || len(h.opened) != 0 {
		t.Fatalf("evals %d opened %d", evalCount(h), len(h.opened))
	}
	if _, pending := c.signin.Pending(); pending {
		t.Fatal("a sign-in started")
	}
}

func TestOpenHttpsOnly(t *testing.T) {
	h, c := cloudHarness(t)
	long := "https://idp.example.com/end-session?id_token_hint=" + strings.Repeat("x", 8<<10)
	post(t, c, cloudOrigin(), `{"id":"o1","op":"open","url":"`+long+`","doc":"d"}`)
	if r := lastReply(t, h); r["id"] != "o1" || r["ok"] != true || r["doc"] != "d" {
		t.Fatalf("reply %v", r)
	}
	if len(h.opened) != 1 || h.opened[0] != long {
		t.Fatal("the long https URL was not opened")
	}
	for i, u := range []string{"http://example.com/", "javascript:alert(1)", "file:///etc/passwd", "https://"} {
		id := fmt.Sprint("r", i)
		post(t, c, cloudOrigin(), `{"id":"`+id+`","op":"open","url":"`+u+`","doc":"d"}`)
		if r := lastReply(t, h); r["id"] != id || r["ok"] != false {
			t.Fatalf("%s: reply %v", u, r)
		}
	}
	if len(h.opened) != 1 {
		t.Fatalf("opened %q", h.opened)
	}
	h.mu.Lock()
	h.openResult = false
	h.mu.Unlock()
	post(t, c, cloudOrigin(), `{"id":"o2","op":"open","url":"https://example.com/","doc":"d"}`)
	if r := lastReply(t, h); r["ok"] != false {
		t.Fatalf("a refused open answered %v", r)
	}
}

func TestSigninResultFrontsWindow(t *testing.T) {
	h, c := cloudHarness(t)
	gen := c.navigationStarted()
	port, nonce := beginSignin(t, h, c, "1", "d1")
	status, _, err := signinPost(t, port, postOpts{body: loginBody(nonce)})
	if err != nil || status != 200 {
		t.Fatalf("post: %d %v", status, err)
	}
	waitFor(t, "the result", func() bool { return evalCount(h) == 2 })
	_, evals, _ := h.snapshot()
	r := parseEval(t, evals[1].js)
	if r["event"] != "signin.result" || r["nonce"] != nonce || r["kind"] != "login" || r["code"] != "handoff-1" || r["doc"] != "d1" {
		t.Fatalf("result %v", r)
	}
	if _, has := r["error"]; has {
		t.Fatalf("result carries an empty error: %v", r)
	}
	if evals[1].gen != gen {
		t.Fatalf("result generation %d, want %d", evals[1].gen, gen)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fronts != 1 {
		t.Fatalf("fronts %d", h.fronts)
	}
}

func TestSigninResultOnlyWhileCloudPinned(t *testing.T) {
	h, c := cloudHarness(t)
	_, nonce := beginSignin(t, h, c, "1", "d1")
	c.switchRequested()
	settle(t, c)
	if _, pending := c.signin.Pending(); pending {
		t.Fatal("leaving Cloud kept the sign-in listener")
	}
	c.signinDelivered(signinResult{Nonce: nonce, Kind: "login", Code: "c"})
	c.signinExpired(nonce)
	settle(t, c)
	if evalCount(h) != 1 || h.fronts != 0 {
		t.Fatalf("evals %d fronts %d", evalCount(h), h.fronts)
	}
}

func TestSigninResultOnlyToTheCurrentAttemptAndDoc(t *testing.T) {
	h, c := cloudHarness(t)
	_, first := beginSignin(t, h, c, "1", "d1")
	_, second := beginSignin(t, h, c, "2", "d1")
	c.signinDelivered(signinResult{Nonce: first, Kind: "login", Code: "c"})
	settle(t, c)
	if evalCount(h) != 2 {
		t.Fatal("a superseded attempt's result was delivered")
	}

	// A reload's new document has spoken: the old one's result has nowhere to go.
	post(t, c, cloudOrigin(), `{"op":"signin.cancel","nonce":"other","doc":"d2"}`)
	c.signinDelivered(signinResult{Nonce: second, Kind: "login", Code: "c"})
	settle(t, c)
	if evalCount(h) != 2 || h.fronts != 0 {
		t.Fatalf("evals %d fronts %d", evalCount(h), h.fronts)
	}

	_, third := beginSignin(t, h, c, "3", "d2")
	c.signinExpired(third)
	settle(t, c)
	if r := lastReply(t, h); r["event"] != "signin.expired" || r["nonce"] != third || r["doc"] != "d2" {
		t.Fatalf("expiry %v", r)
	}
	if h.fronts != 0 {
		t.Fatal("an expiry fronted the window")
	}
}

func TestBridgeSigninCancel(t *testing.T) {
	h, c := cloudHarness(t)
	_, nonce := beginSignin(t, h, c, "1", "d1")
	post(t, c, cloudOrigin(), `{"op":"signin.cancel","nonce":"`+nonce+`","doc":"d1"}`)
	if _, pending := c.signin.Pending(); pending {
		t.Fatal("cancel left the attempt pending")
	}
	if evalCount(h) != 1 {
		t.Fatal("cancel was answered")
	}
}

func TestSigninResultDroppedAfterAReload(t *testing.T) {
	h, c := cloudHarness(t)
	_, nonce := beginSignin(t, h, c, "1", "d1")
	c.navigationStarted()
	c.signinDelivered(signinResult{Nonce: nonce, Kind: "login", Code: "c"})
	settle(t, c)
	if evalCount(h) != 1 || h.fronts != 0 {
		t.Fatalf("evals %d fronts %d", evalCount(h), h.fronts)
	}
}

func TestBridgeDropsMessagesFromAReplacedDocument(t *testing.T) {
	h, c := cloudHarness(t)
	for _, body := range []string{
		`{"id":"1","op":"signin.begin","doc":"old"}`,
		`{"id":"2","op":"open","url":"https://example.com/","doc":"old"}`,
	} {
		hold := make(chan struct{})
		c.enqueue(func() { <-hold })
		c.handleMessage(cloudOrigin(), body)
		c.navigationStarted()
		close(hold)
		settle(t, c)
	}
	if _, pending := c.signin.Pending(); pending || len(h.opened) != 0 || evalCount(h) != 0 {
		t.Fatalf("a message from a replaced document acted: opened %q evals %d", h.opened, evalCount(h))
	}
}
