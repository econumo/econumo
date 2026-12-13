package main

import (
	"encoding/json"
	"net/url"
	"strings"
)

// bridgeMaxBody fits an OIDC end-session URL, which carries the ID token.
const bridgeMaxBody = 16 << 10

// bridgeMessage is a page-to-shell message; a field of another JSON type
// fails the decode and drops the message.
type bridgeMessage struct {
	ID       string `json:"id"`
	Op       string `json:"op"`
	Doc      string `json:"doc"`
	Nonce    string `json:"nonce"`
	URL      string `json:"url"`
	Location string `json:"location"`
}

type bridgeReply struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Port  int    `json:"port,omitempty"`
	Nonce string `json:"nonce,omitempty"`
	Doc   string `json:"doc"`
}

type bridgeEvent struct {
	Event  string `json:"event"`
	Nonce  string `json:"nonce"`
	Kind   string `json:"kind,omitempty"`
	Code   string `json:"code,omitempty"`
	Error  string `json:"error,omitempty"`
	Intent string `json:"intent,omitempty"`
	Doc    string `json:"doc"`
}

// handleMessage is the native OnMessage callback. Bad bodies are dropped here;
// origin and pin are checked on the worker, when the message is acted on, so a
// message queued behind a navigation away from its page does nothing.
func (c *controller) handleMessage(origin, body string) {
	if len(body) > bridgeMaxBody {
		return
	}
	var m bridgeMessage
	if json.Unmarshal([]byte(body), &m) != nil {
		return
	}
	o, ok := originOf(origin)
	if !ok {
		return
	}
	gen := c.gen.Load()
	c.enqueue(func() { c.dispatch(o, m, gen) })
}

func (c *controller) dispatch(origin string, m bridgeMessage, gen uint64) {
	// The sending document was replaced (a reload, a same-origin navigation)
	// while its message waited: acting on it would start work no page owns.
	if gen != c.gen.Load() {
		return
	}
	pinned := c.pinned()
	switch m.Op {
	case "signin.begin", "signin.cancel", "open":
		if origin != cloudOrigin() || pinned != origin || m.Doc == "" {
			return
		}
		c.docs[origin] = m.Doc
		switch m.Op {
		case "signin.begin":
			c.beginSignin(m, gen)
		case "signin.cancel":
			c.signin.Cancel(m.Nonce)
			if c.attempt != nil && c.attempt.nonce == m.Nonce {
				c.attempt = nil
			}
		case "open":
			if m.ID == "" {
				return
			}
			ok := isHTTPSURL(m.URL) && c.deps.openExternal(m.URL)
			c.reply(bridgeReply{ID: m.ID, OK: ok, Doc: m.Doc}, gen)
		}
	case "location.choose", "location.cancel", "location.retry", "location.switch", "location.newAddress":
		if c.chooser == nil || origin != c.chooser.origin || pinned != origin {
			return
		}
		switch m.Op {
		case "location.choose":
			c.choose(location(m.Location))
		case "location.cancel":
			c.cancel()
		case "location.retry":
			c.retry()
		case "location.switch":
			// The page shows the choice itself; a reload must find it too.
			c.showChoice()
		case "location.newAddress":
			c.newAddress()
		}
	}
}

func (c *controller) beginSignin(m bridgeMessage, gen uint64) {
	if m.ID == "" {
		return
	}
	port, nonce, err := c.signin.Begin(cloudOrigin())
	if err != nil {
		c.attempt = nil
		c.reply(bridgeReply{ID: m.ID, OK: false, Doc: m.Doc}, gen)
		return
	}
	c.attempt = &pendingSignin{nonce: nonce, doc: m.Doc, gen: gen}
	c.reply(bridgeReply{ID: m.ID, OK: true, Port: port, Nonce: nonce, Doc: m.Doc}, gen)
}

// signinDelivered and signinExpired are the sign-in manager's callbacks, which
// it calls with its lock held: they only enqueue.
func (c *controller) signinDelivered(r signinResult) {
	c.enqueue(func() {
		c.signinEvent(bridgeEvent{Event: "signin.result", Nonce: r.Nonce, Kind: r.Kind, Code: r.Code, Error: r.Error, Intent: r.Intent}, true)
	})
}

func (c *controller) signinExpired(nonce string) {
	c.enqueue(func() { c.signinEvent(bridgeEvent{Event: "signin.expired", Nonce: nonce}, false) })
}

// signinEvent reaches only the document that began the attempt, and only while
// Cloud is still pinned and that attempt is the current one. The generation
// check covers a reload whose new document has not spoken yet, which would
// otherwise still be fronted.
func (c *controller) signinEvent(e bridgeEvent, front bool) {
	a := c.attempt
	cloud := cloudOrigin()
	if a == nil || a.nonce != e.Nonce || c.pinned() != cloud || c.docs[cloud] != a.doc || a.gen != c.gen.Load() {
		return
	}
	c.attempt = nil
	e.Doc = a.doc
	c.reply(e, a.gen)
	if front {
		c.deps.front()
	}
}

func (c *controller) reply(v any, gen uint64) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	c.deps.eval("window.__econumoDesktop&&window.__econumoDesktop.receive("+string(b)+")", gen)
}

func isHTTPSURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" && u.User == nil
}
