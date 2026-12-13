package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// harness records every effect the controller has on the window and the local
// server in one ordered log.
type harness struct {
	t   *testing.T
	dir string

	mu         sync.Mutex
	log        []string
	navs       []string
	evals      []evalCall
	fronts     int
	titles     []string
	opened     []string
	openResult bool

	startErrs  []error
	startDelay time.Duration
	stopDelay  time.Duration
	starts     int
	alive      int
	maxAlive   int
	nextID     int
	newAddress int
	addressErr error
	listen     func() (net.Listener, error)
}

type evalCall struct {
	js  string
	gen uint64
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, dir: t.TempDir(), openResult: true}
}

func (h *harness) record(s string) {
	h.log = append(h.log, s)
}

func (h *harness) deps() controllerDeps {
	return controllerDeps{
		startLocal: h.startLocal,
		newLocalAddress: func() error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.newAddress++
			h.record("newAddress")
			return h.addressErr
		},
		navigate: func(url string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.navs = append(h.navs, url)
			h.record("navigate " + url)
		},
		eval: func(js string, gen uint64) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.evals = append(h.evals, evalCall{js, gen})
		},
		front: func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.fronts++
		},
		title: func(s string) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.titles = append(h.titles, s)
		},
		openExternal: func(url string) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.opened = append(h.opened, url)
			return h.openResult
		},
		channel: "direct",
		version: "v1.9.0",
		listen:  h.listen,
	}
}

// startLocal fakes a server that publishes its id as the listening port, like
// the real one, and withdraws it when stopped.
func (h *harness) startLocal() (localServer, error) {
	h.mu.Lock()
	h.starts++
	var err error
	if len(h.startErrs) > 0 {
		err, h.startErrs = h.startErrs[0], h.startErrs[1:]
	}
	delay := h.startDelay
	h.mu.Unlock()
	time.Sleep(delay)
	if err != nil {
		return localServer{}, err
	}
	h.mu.Lock()
	h.nextID++
	id := strconv.Itoa(41000 + h.nextID)
	h.alive++
	h.maxAlive = max(h.maxAlive, h.alive)
	h.record("start " + id)
	h.mu.Unlock()
	if err := publishListening(h.dir, "127.0.0.1:"+id); err != nil {
		h.t.Error(err)
	}
	return localServer{
		URL: "http://127.0.0.1:" + id + "/#desktop-key=k",
		Stop: func() {
			time.Sleep(h.stopDelay)
			withdrawListening(h.dir)
			h.mu.Lock()
			defer h.mu.Unlock()
			h.alive--
			h.record("stop " + id)
		},
	}, nil
}

func (h *harness) snapshot() (navs []string, evals []evalCall, log []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.navs...), append([]evalCall(nil), h.evals...), append([]string(nil), h.log...)
}

func (h *harness) lastNav() string {
	navs, _, _ := h.snapshot()
	if len(navs) == 0 {
		return ""
	}
	return navs[len(navs)-1]
}

func (h *harness) aliveCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.alive
}

func (h *harness) writeDB() {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.dir, "econumo.sqlite"), nil, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) saveLocation(l location) {
	h.t.Helper()
	if err := saveLocation(h.dir, l); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) controller() (*controller, string) {
	h.t.Helper()
	c := newController(h.dir, h.deps())
	h.t.Cleanup(c.shutdown)
	url, err := c.initialURL()
	if err != nil {
		h.t.Fatal(err)
	}
	return c, url
}

func settle(t *testing.T, c *controller) {
	t.Helper()
	done := make(chan struct{})
	c.enqueue(func() { close(done) })
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("controller did not settle")
	}
}

func chooseMsg(l location) string {
	return `{"op":"location.choose","location":"` + string(l) + `","doc":"chooser-doc"}`
}

func post(t *testing.T, c *controller, origin, body string) {
	t.Helper()
	c.handleMessage(origin, body)
	settle(t, c)
}

func cloudURL() string { return cloudOrigin() + "/" }

func TestFirstLaunchShowsChooser(t *testing.T) {
	h := newHarness(t)
	c, url := h.controller()
	if url != c.chooser.url || c.pinned() != c.chooser.origin {
		t.Fatalf("initial %q pinned %q, want the chooser %q", url, c.pinned(), c.chooser.url)
	}
	if st := c.chooserState(); st != (chooserState{Current: "", View: viewChoose}) {
		t.Fatalf("state %+v", st)
	}
	if h.starts != 0 {
		t.Fatal("first launch started the local server")
	}
}

func TestUpgradeGoesLocal(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	c, url := h.controller()
	if h.starts != 1 || url != "http://127.0.0.1:41001/#desktop-key=k" {
		t.Fatalf("starts %d url %q", h.starts, url)
	}
	if c.pinned() != "http://127.0.0.1:41001" {
		t.Fatalf("pinned %q", c.pinned())
	}
	if c.windowOptions(url, func() {}).Title != "Econumo" {
		t.Fatal("local title")
	}
}

func TestSavedCloudSkipsLocalServer(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.dir, "econumo.sqlite"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.saveLocation(locationCloud)
	c, url := h.controller()
	if url != cloudURL() || c.pinned() != cloudOrigin() {
		t.Fatalf("initial %q pinned %q", url, c.pinned())
	}
	if h.starts != 0 {
		t.Fatal("Cloud start-up started the local server")
	}
	if got := c.windowOptions(url, func() {}).Title; got != "Econumo — "+cloudHost() {
		t.Fatalf("title %q", got)
	}
}

func TestWindowOptions(t *testing.T) {
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, url := h.controller()
	opts := c.windowOptions(url, func() {})
	if opts.URL != url || opts.UserAgentSuffix != "EconumoDesktop/1.9.0 (direct)" {
		t.Fatalf("%+v", opts)
	}
	if !opts.KeepsInWindow(cloudOrigin()+"/budget", false) || opts.KeepsInWindow("https://evil.test/", false) {
		t.Fatal("keepsInWindow does not follow the pin")
	}
	if !opts.AllowsDownload(cloudOrigin()+"/x.csv") || opts.AllowsDownload("https://evil.test/x.csv") {
		t.Fatal("allowsDownload does not follow the pin")
	}
	g1 := opts.OnNavigationStarted()
	g2 := opts.OnNavigationStarted()
	if g2 != g1+1 {
		t.Fatalf("generations %d %d", g1, g2)
	}
}

func TestChooseCloudStopsLocalAndWaits(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	h.stopDelay = 50 * time.Millisecond
	c, _ := h.controller()
	c.switchRequested()
	settle(t, c)
	post(t, c, c.chooser.origin, chooseMsg(locationCloud))
	_, _, log := h.snapshot()
	want := []string{"start 41001", "navigate " + c.chooser.url, "stop 41001", "navigate " + cloudURL()}
	if strings.Join(log, "|") != strings.Join(want, "|") {
		t.Fatalf("log %q, want %q", log, want)
	}
	if l, _, _ := loadLocation(h.dir); l != locationCloud {
		t.Fatalf("saved %q", l)
	}
	if c.pinned() != cloudOrigin() {
		t.Fatalf("pinned %q", c.pinned())
	}
}

func TestRapidSwitching(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	h.startDelay = 20 * time.Millisecond
	h.stopDelay = 20 * time.Millisecond
	c, _ := h.controller()
	for i, l := range []location{locationCloud, locationLocal, locationCloud, locationLocal, locationCloud} {
		c.switchRequested()
		settle(t, c)
		post(t, c, c.chooser.origin, chooseMsg(l))
		port, err := readListening(h.dir)
		switch l {
		case locationLocal:
			if h.aliveCount() != 1 || err != nil || "http://127.0.0.1:"+port != c.pinned() {
				t.Fatalf("step %d: alive %d listening %q %v pinned %q", i, h.aliveCount(), port, err, c.pinned())
			}
		case locationCloud:
			if h.aliveCount() != 0 || err == nil || c.pinned() != cloudOrigin() {
				t.Fatalf("step %d: alive %d listening %q pinned %q", i, h.aliveCount(), port, c.pinned())
			}
		}
	}
	if h.maxAlive != 1 {
		t.Fatalf("%d servers alive at once", h.maxAlive)
	}
}

func TestCloudLoadFailureShowsOffline(t *testing.T) {
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	c.loadFailed(cloudOrigin() + "/budget")
	settle(t, c)
	if h.lastNav() != c.chooser.url || c.pinned() != c.chooser.origin {
		t.Fatalf("nav %q pinned %q", h.lastNav(), c.pinned())
	}
	if st := c.chooserState(); st != (chooserState{Current: locationCloud, View: viewOffline}) {
		t.Fatalf("state %+v", st)
	}
}

func TestRetryReloadsCloud(t *testing.T) {
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	c.loadFailed(cloudURL())
	settle(t, c)
	post(t, c, c.chooser.origin, `{"op":"location.retry","doc":"d"}`)
	if h.lastNav() != cloudURL() || c.pinned() != cloudOrigin() {
		t.Fatalf("nav %q pinned %q", h.lastNav(), c.pinned())
	}
}

func TestOfflineSwitchShowsChooser(t *testing.T) {
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	c.loadFailed(cloudURL())
	settle(t, c)
	navs, _, _ := h.snapshot()
	post(t, c, c.chooser.origin, `{"op":"location.switch","doc":"d"}`)
	if st := c.chooserState(); st.View != viewChoose || st.Current != locationCloud {
		t.Fatalf("state %+v", st)
	}
	if after, _, _ := h.snapshot(); len(after) != len(navs) {
		t.Fatal("location.switch navigated")
	}
	post(t, c, c.chooser.origin, `{"op":"location.cancel","doc":"d"}`)
	if h.lastNav() != cloudURL() {
		t.Fatalf("cancel went to %q", h.lastNav())
	}
}

func TestLocalStartFailureShowsLocalFailed(t *testing.T) {
	h := newHarness(t)
	h.startErrs = []error{errors.New("migration failed")}
	c, _ := h.controller()
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	if h.lastNav() != c.chooser.url {
		t.Fatalf("nav %q", h.lastNav())
	}
	if st := c.chooserState(); st != (chooserState{Current: locationLocal, View: viewLocalFailed}) {
		t.Fatalf("state %+v", st)
	}
	if l, _, _ := loadLocation(h.dir); l != locationLocal {
		t.Fatalf("saved %q", l)
	}
}

func TestRetryAfterLocalFailureRetriesLocal(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	h.startErrs = []error{errors.New("database is damaged")}
	c, url := h.controller()
	if url != c.chooser.url || c.chooserState().View != viewLocalFailed {
		t.Fatalf("start-up failure: url %q state %+v", url, c.chooserState())
	}
	post(t, c, c.chooser.origin, `{"op":"location.retry","doc":"d"}`)
	if h.starts != 2 || h.lastNav() != "http://127.0.0.1:41001/#desktop-key=k" {
		t.Fatalf("starts %d nav %q", h.starts, h.lastNav())
	}
}

func TestChooseLocalReusesRunningServer(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	c, url := h.controller()
	c.switchRequested()
	settle(t, c)
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	if h.starts != 1 || h.lastNav() != url {
		t.Fatalf("starts %d nav %q", h.starts, h.lastNav())
	}
}

func TestCancelKeepsServer(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	c, url := h.controller()
	c.switchRequested()
	settle(t, c)
	if h.aliveCount() != 1 {
		t.Fatal("switching stopped the server")
	}
	post(t, c, c.chooser.origin, `{"op":"location.cancel","doc":"d"}`)
	_, _, log := h.snapshot()
	if h.lastNav() != url || h.starts != 1 || h.aliveCount() != 1 || strings.Contains(strings.Join(log, "|"), "stop") {
		t.Fatalf("nav %q starts %d log %q", h.lastNav(), h.starts, log)
	}
}

func TestReturnToLocalKeepsPort(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	h.startErrs = []error{errPortTaken, errPortTaken}
	c, url := h.controller()
	if url != c.chooser.url {
		t.Fatalf("start-up with a taken port went to %q", url)
	}
	if st := c.chooserState(); st != (chooserState{Current: locationLocal, View: viewLocalFailed, PortTaken: true}) {
		t.Fatalf("state %+v", st)
	}
	post(t, c, c.chooser.origin, `{"op":"location.retry","doc":"d"}`)
	if h.lastNav() != c.chooser.url || !c.chooserState().PortTaken || h.newAddress != 0 {
		t.Fatalf("retry while taken: nav %q state %+v", h.lastNav(), c.chooserState())
	}
	post(t, c, c.chooser.origin, `{"op":"location.switch","doc":"d"}`)
	post(t, c, c.chooser.origin, `{"op":"location.cancel","doc":"d"}`)
	if st := c.chooserState(); st.View != viewLocalFailed || !st.PortTaken {
		t.Fatalf("switch then cancel: state %+v", st)
	}
	post(t, c, c.chooser.origin, `{"op":"location.retry","doc":"d"}`)
	if h.lastNav() != "http://127.0.0.1:41001/#desktop-key=k" || h.newAddress != 0 {
		t.Fatalf("retry once free: nav %q newAddress %d", h.lastNav(), h.newAddress)
	}

	// Switching away and back meets a taken port again; only the explicit
	// choice moves the app to a new address.
	h.startErrs = []error{errPortTaken}
	c.switchRequested()
	settle(t, c)
	post(t, c, c.chooser.origin, chooseMsg(locationCloud))
	c.switchRequested()
	settle(t, c)
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	if st := c.chooserState(); st.View != viewLocalFailed || !st.PortTaken {
		t.Fatalf("switch back: state %+v", st)
	}
	post(t, c, c.chooser.origin, `{"op":"location.newAddress","doc":"d"}`)
	if h.newAddress != 1 || h.lastNav() != "http://127.0.0.1:41002/#desktop-key=k" {
		t.Fatalf("newAddress %d nav %q", h.newAddress, h.lastNav())
	}
}

// The chooser waits for the window to move after "Start on a new address", so
// a failure brings it back, reloaded, instead of leaving it waiting.
func TestNewAddressFailureReloadsTheChooser(t *testing.T) {
	h := newHarness(t)
	h.startErrs = []error{errPortTaken}
	h.addressErr = errors.New("no free port")
	c, _ := h.controller()
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	before := len(h.navs)
	post(t, c, c.chooser.origin, `{"op":"location.newAddress","doc":"d"}`)
	if h.newAddress != 1 || h.starts != 1 || len(h.navs) != before+1 || h.lastNav() != c.chooser.url {
		t.Fatalf("newAddress %d starts %d navs %q", h.newAddress, h.starts, h.navs)
	}
	if st := c.chooserState(); st.View != viewLocalFailed || !st.PortTaken {
		t.Fatalf("state %+v", st)
	}
}

func TestNewAddressOnlyWhenThePortIsTaken(t *testing.T) {
	h := newHarness(t)
	h.startErrs = []error{errors.New("damaged")}
	c, _ := h.controller()
	post(t, c, c.chooser.origin, chooseMsg(locationLocal))
	post(t, c, c.chooser.origin, `{"op":"location.newAddress","doc":"d"}`)
	if h.newAddress != 0 || h.starts != 1 {
		t.Fatalf("newAddress %d starts %d", h.newAddress, h.starts)
	}
}

func TestLoadFailedIgnoredForOtherOrigin(t *testing.T) {
	h := newHarness(t)
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	c.loadFailed("https://evil.test/")
	settle(t, c)
	if navs, _, _ := h.snapshot(); len(navs) != 0 || c.pinned() != cloudOrigin() {
		t.Fatalf("navs %q", navs)
	}

	h2 := newHarness(t)
	h2.writeDB()
	c2, _ := h2.controller()
	c2.loadFailed(cloudURL())
	settle(t, c2)
	if navs, _, _ := h2.snapshot(); len(navs) != 0 {
		t.Fatalf("a Cloud failure while local is pinned navigated: %q", navs)
	}
}

func TestListenersAvoidSavedPort(t *testing.T) {
	h := newHarness(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, saved, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	writeDataFile(t, h.dir, "port", saved)
	var mu sync.Mutex
	offers := 0
	// The OS is made to hand out the saved port whenever it is free.
	h.listen = func() (net.Listener, error) {
		if l, err := net.Listen("tcp", "127.0.0.1:"+saved); err == nil {
			mu.Lock()
			offers++
			mu.Unlock()
			return l, nil
		}
		return net.Listen("tcp", "127.0.0.1:0")
	}
	h.saveLocation(locationCloud)
	c, _ := h.controller()
	if strings.HasSuffix(c.chooser.origin, ":"+saved) {
		t.Fatal("the chooser holds the saved local port")
	}
	post(t, c, cloudOrigin(), `{"id":"1","op":"signin.begin","doc":"d1"}`)
	r := lastReply(t, h)
	if r["ok"] != true || fmt.Sprint(r["port"]) == saved {
		t.Fatalf("sign-in reply %v (saved port %s)", r, saved)
	}
	mu.Lock()
	defer mu.Unlock()
	if offers < 2 {
		t.Fatalf("the saved port was offered %d times", offers)
	}
}

func TestListenAvoidingClosesTheSavedPort(t *testing.T) {
	first, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, saved, _ := net.SplitHostPort(first.Addr().String())
	calls := 0
	l, err := listenAvoiding(saved, func() (net.Listener, error) {
		calls++
		if calls == 1 {
			return first, nil
		}
		return net.Listen("tcp", "127.0.0.1:0")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, p, _ := net.SplitHostPort(l.Addr().String()); p == saved || calls != 2 {
		t.Fatalf("port %s calls %d", p, calls)
	}
	if _, err := first.Accept(); err == nil {
		t.Fatal("the saved port's listener was left open")
	}
}

func TestShutdownStopsLocal(t *testing.T) {
	h := newHarness(t)
	h.writeDB()
	c, _ := h.controller()
	c.shutdown()
	c.shutdown()
	if h.aliveCount() != 0 {
		t.Fatal("shutdown left the server running")
	}
	resp, err := http.Get(c.chooser.url + "state.json")
	if err == nil {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		t.Fatal("chooser still serving after shutdown")
	}
}

func lastReply(t *testing.T, h *harness) map[string]any {
	t.Helper()
	_, evals, _ := h.snapshot()
	if len(evals) == 0 {
		t.Fatal("no reply")
	}
	return parseEval(t, evals[len(evals)-1].js)
}

func parseEval(t *testing.T, js string) map[string]any {
	t.Helper()
	const prefix = "window.__econumoDesktop&&window.__econumoDesktop.receive("
	body, ok := strings.CutPrefix(js, prefix)
	if !ok || !strings.HasSuffix(body, ")") {
		t.Fatalf("eval %q", js)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSuffix(body, ")")), &m); err != nil {
		t.Fatalf("eval %q: %v", js, err)
	}
	return m
}
