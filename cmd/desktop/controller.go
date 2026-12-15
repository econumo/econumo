package main

import (
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// shutdownWait bounds a quit: a server that does not drain in time is left to
// the process exit.
const shutdownWait = 10 * time.Second

// errPortTaken is a local start that found the saved port held by another
// process; the app keeps that port (its origin holds the offline edits) until
// the user picks "Start on a new address".
var errPortTaken = errors.New("the saved local port is taken")

// windowOptions is everything the native window needs from the controller.
// The callbacks are called on the UI thread and never block on a server start
// or stop.
type windowOptions struct {
	URL             string
	Title           string
	UserAgentSuffix string
	KeepsInWindow   func(url string, bootstrapping bool) bool
	AllowsDownload  func(url string) bool
	// OnMessage takes main-frame messages with a string body only.
	OnMessage func(origin, body string)
	// OnNavigationStarted is called when a main-frame navigation commits (the
	// new document replaces the old; never for a 204, a download or a cancelled
	// navigation); the native side keeps the returned generation and runs an
	// evalInWindow only while its generation is still the latest.
	OnNavigationStarted func() uint64
	OnLoadFailed        func(url string)
	OnSwitch            func()
	OnQuit              func()
}

// localServer is a running local Econumo server. Stop returns only once the
// server goroutine has exited and the listening file is withdrawn.
type localServer struct {
	URL  string
	Stop func()
}

type controllerDeps struct {
	startLocal func() (localServer, error)
	// newLocalAddress saves a new port for the next startLocal.
	newLocalAddress func() error
	navigate        func(url string)
	eval            func(js string, generation uint64)
	front           func()
	title           func(title string)
	openExternal    func(url string) bool
	// chooserAssets is the bundled chooser; nil serves a page saying the build
	// lacks it.
	chooserAssets fs.FS
	channel       string
	version       string
	// listen binds a loopback listener on a free port; nil uses loopbackListen.
	listen func() (net.Listener, error)
}

type view string

const (
	viewChoose      view = "choose"
	viewOffline     view = "offline"
	viewLocalFailed view = "localFailed"
)

type pendingSignin struct {
	nonce, doc string
	gen        uint64
}

// controller decides what the window shows: the chooser, the local server or
// Econumo Cloud. Every transition runs on one worker goroutine, in arrival
// order, so a server start or stop never runs twice at once and never holds up
// the UI thread.
type controller struct {
	dir     string
	deps    controllerDeps
	signin  *signinManager
	chooser *chooserServer

	pinMu sync.Mutex
	pin   string
	gen   atomic.Uint64

	qmu    sync.Mutex
	queue  []func()
	wake   chan struct{}
	quit   chan struct{}
	exited chan struct{}
	stop   func()

	// mu guards what the chooser's state.json reads.
	mu        sync.Mutex
	loc       location
	view      view
	portTaken bool

	// Owned by the worker.
	local   *localServer
	docs    map[string]string
	attempt *pendingSignin
}

func newController(dir string, deps controllerDeps) *controller {
	if deps.listen == nil {
		deps.listen = loopbackListen
	}
	c := &controller{
		dir:    dir,
		deps:   deps,
		wake:   make(chan struct{}, 1),
		quit:   make(chan struct{}),
		exited: make(chan struct{}),
		docs:   map[string]string{},
		view:   viewChoose,
	}
	c.signin = newSigninManager(c.signinDelivered, c.signinExpired, signinTimeout)
	c.signin.listen = c.listenAvoidingSaved
	c.stop = serverQuit(func() { close(c.quit) }, c.exited, shutdownWait)
	go c.work()
	return c
}

// listenAvoidingSaved keeps the chooser and sign-in listeners off the saved
// local port, which would otherwise move the local app to a new origin and
// strand its origin-scoped offline edits.
func (c *controller) listenAvoidingSaved() (net.Listener, error) {
	saved, _ := readPort(c.dir)
	return listenAvoiding(saved, c.deps.listen)
}

// initialURL starts the chooser server and decides the first page, starting
// the local server only when local is the start-up location.
func (c *controller) initialURL() (string, error) {
	ch, err := startChooserServer(c.listenAvoidingSaved, c.deps.chooserAssets, c.chooserState)
	if err != nil {
		return "", err
	}
	c.chooser = ch
	loc, choose := startupLocation(c.dir)
	c.setLocation(loc)
	switch {
	case choose:
		return c.pinTo(c.chooser.url), nil
	case loc == locationCloud:
		return c.pinTo(cloudOrigin() + "/"), nil
	}
	if c.startLocal() {
		return c.pinTo(c.local.URL), nil
	}
	return c.pinTo(c.chooser.url), nil
}

func (c *controller) windowOptions(url string, onQuit func()) windowOptions {
	return windowOptions{
		URL:                 url,
		Title:               titleFor(c.pinned()),
		UserAgentSuffix:     "EconumoDesktop/" + strings.TrimPrefix(c.deps.version, "v") + " (" + c.deps.channel + ")",
		KeepsInWindow:       c.keepsInWindow,
		AllowsDownload:      c.allowsDownload,
		OnMessage:           c.handleMessage,
		OnNavigationStarted: c.navigationStarted,
		OnLoadFailed:        c.loadFailed,
		OnSwitch:            c.switchRequested,
		OnQuit:              onQuit,
	}
}

func titleFor(origin string) string {
	if origin == cloudOrigin() {
		return "Econumo — " + cloudHost()
	}
	return "Econumo"
}

func (c *controller) pinned() string {
	c.pinMu.Lock()
	defer c.pinMu.Unlock()
	return c.pin
}

func (c *controller) pinTo(url string) string {
	origin, _ := originOf(url)
	c.pinMu.Lock()
	c.pin = origin
	c.pinMu.Unlock()
	return url
}

func (c *controller) keepsInWindow(url string, boot bool) bool {
	return keepsInWindow(url, c.pinned(), boot)
}

func (c *controller) allowsDownload(url string) bool {
	return allowsDownload(url, c.pinned())
}

func (c *controller) navigationStarted() uint64 {
	return c.gen.Add(1)
}

func (c *controller) loadFailed(url string) {
	c.enqueue(func() {
		if origin, ok := originOf(url); !ok || origin != cloudOrigin() || c.pinned() != cloudOrigin() {
			return
		}
		c.setView(viewOffline, false)
		c.navigate(c.chooser.url)
	})
}

func (c *controller) switchRequested() {
	c.enqueue(func() {
		c.showChoice()
		c.navigate(c.chooser.url)
	})
}

// shutdown is idempotent and bounded by shutdownWait.
func (c *controller) shutdown() { c.stop() }

func (c *controller) chooserState() chooserState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return chooserState{Current: c.loc, View: c.view, PortTaken: c.portTaken}
}

func (c *controller) setLocation(l location) {
	c.mu.Lock()
	c.loc = l
	c.mu.Unlock()
}

func (c *controller) setView(v view, portTaken bool) {
	c.mu.Lock()
	c.view, c.portTaken = v, portTaken
	c.mu.Unlock()
}

// showChoice keeps portTaken, so Cancel can bring back "Start on a new
// address" while the port is still taken.
func (c *controller) showChoice() {
	c.mu.Lock()
	c.view = viewChoose
	c.mu.Unlock()
}

// navigate is the only way the pin moves after start-up. It runs on the
// worker. A sign-in belongs to the document that started it, so any
// navigation ends it.
func (c *controller) navigate(url string) {
	c.signin.Close()
	c.attempt = nil
	clear(c.docs)
	origin, _ := originOf(c.pinTo(url))
	c.deps.title(titleFor(origin))
	c.deps.navigate(url)
}

// startLocal runs on the worker (or before it has work, at start-up).
func (c *controller) startLocal() bool {
	if c.local != nil {
		return true
	}
	srv, err := c.deps.startLocal()
	if err != nil {
		slog.Error("local server did not start", "err", err)
		c.setView(viewLocalFailed, errors.Is(err, errPortTaken))
		return false
	}
	c.local = &srv
	c.mu.Lock()
	c.portTaken = false
	c.mu.Unlock()
	return true
}

func (c *controller) openLocal() {
	if c.startLocal() {
		c.navigate(c.local.URL)
		return
	}
	c.navigate(c.chooser.url)
}

func (c *controller) stopLocal() {
	if c.local != nil {
		c.local.Stop()
		c.local = nil
	}
}

func (c *controller) choose(l location) {
	if !l.valid() {
		return
	}
	if err := saveLocation(c.dir, l); err != nil {
		slog.Error("could not save the location", "err", err)
	}
	c.setLocation(l)
	if l == locationLocal {
		c.openLocal()
		return
	}
	c.stopLocal()
	c.navigate(cloudOrigin() + "/")
}

// cancel returns to the current location without starting or stopping the
// local server.
func (c *controller) cancel() {
	switch c.chooserState().Current {
	case locationCloud:
		c.navigate(cloudOrigin() + "/")
	case locationLocal:
		if c.local != nil {
			c.navigate(c.local.URL)
			return
		}
		c.setView(viewLocalFailed, c.chooserState().PortTaken)
		c.navigate(c.chooser.url)
	}
}

func (c *controller) retry() {
	switch c.chooserState().Current {
	case locationCloud:
		c.navigate(cloudOrigin() + "/")
	case locationLocal:
		c.openLocal()
	}
}

func (c *controller) newAddress() {
	if st := c.chooserState(); st.View != viewLocalFailed || !st.PortTaken {
		return
	}
	if err := c.deps.newLocalAddress(); err != nil {
		slog.Error("could not choose a new local port", "err", err)
		c.navigate(c.chooser.url)
		return
	}
	c.openLocal()
}

// enqueue never blocks: the sign-in manager calls it with its lock held, and
// the native side calls it on the UI thread.
func (c *controller) enqueue(f func()) {
	c.qmu.Lock()
	c.queue = append(c.queue, f)
	c.qmu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *controller) next() func() {
	c.qmu.Lock()
	defer c.qmu.Unlock()
	if len(c.queue) == 0 {
		return nil
	}
	f := c.queue[0]
	c.queue[0] = nil
	c.queue = c.queue[1:]
	return f
}

func (c *controller) work() {
	defer close(c.exited)
	defer c.cleanUp()
	for {
		select {
		case <-c.quit:
			return
		case <-c.wake:
		}
		for f := c.next(); f != nil; f = c.next() {
			select {
			case <-c.quit:
				return
			default:
			}
			f()
		}
	}
}

func (c *controller) cleanUp() {
	c.signin.Close()
	c.stopLocal()
	if c.chooser != nil {
		c.chooser.close()
	}
}
