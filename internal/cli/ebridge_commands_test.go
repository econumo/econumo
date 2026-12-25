package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	ebridgeSecret = "0123456789abcdef0123456789abcdef"
	ebridgeKey    = "BuP-V6bdcEh-2tn5bO53ko1a7P68gp7kIXXgnlyaOAI"
)

func serviceServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+ebridgeSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestBridgeAdd_ShowsTheServicesAndSaves(t *testing.T) {
	c, _, _ := bridgeEnv(t)
	addr := serviceServer(t, `{"answer_key":"`+ebridgeKey+`","services":[
		{"id":"citybank","name":"City\u001b[2J Bank","background":true},
		{"id":"new","name":"New Bank","needs":["telepathy"]}]}`)
	var out bytes.Buffer
	if err := bridgeAdd(context.Background(), c, strings.NewReader(ebridgeSecret+"\r\n"), &out, " Example ", addr+"/"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"citybank", "City[2J Bank", "New Bank", "needs a newer Econumo", "Answers are encrypted", "Added"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), ebridgeSecret) || strings.Contains(out.String(), "\x1b") {
		t.Errorf("output shows the secret or a control character:\n%q", out.String())
	}
	got, err := c.bridges.ListEBridges(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("bridges = %+v, %v", got, err)
	}
	if b := got[0]; b.ID != "example" || b.Name != "Example" || b.Address != addr || b.Secret != ebridgeSecret || !b.AnswerKeySeen {
		t.Fatalf("saved %+v", b)
	}
}

func TestBridgeAdd_RefusalsSaveNothing(t *testing.T) {
	good := serviceServer(t, `{"services":[{"id":"citybank","name":"City Bank"}]}`)
	badKey := serviceServer(t, `{"answer_key":"short","services":[{"id":"citybank","name":"City Bank"}]}`)
	noServices := serviceServer(t, `{"services":[]}`)
	html := serviceServer(t, `<html>hello</html>`)
	cases := []struct{ name, bridge, addr, secret, want string }{
		{"short secret", "Example", good, "short", "at least 32 characters"},
		{"no secret", "Example", good, "", "at least 32 characters"},
		{"wrong secret", "Example", good, strings.Repeat("x", 32), "refused the secret"},
		{"bad name", "Ex_ample", good, ebridgeSecret, "not a valid bridge name"},
		{"other scheme", "Example", "ftp://a", ebridgeSecret, "invalid address"},
		{"a user in the address", "Example", strings.Replace(good, "http://", "http://u:p@", 1), ebridgeSecret, "invalid address"},
		{"a path", "Example", good + "/v1", ebridgeSecret, "invalid address"},
		{"a query", "Example", good + "?a=b", ebridgeSecret, "invalid address"},
		{"invalid answer key", "Example", badKey, ebridgeSecret, "answer_key"},
		{"no services", "Example", noServices, ebridgeSecret, "no usable service"},
		{"not a bridge", "Example", html, ebridgeSecret, "not answer like a bridge"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _ := bridgeEnv(t)
			var out bytes.Buffer
			err := bridgeAdd(context.Background(), c, strings.NewReader(tc.secret+"\n"), &out, tc.bridge, tc.addr)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if tc.secret != "" && strings.Contains(out.String()+err.Error(), tc.secret) {
				t.Fatal("the secret is printed")
			}
			if got, _ := c.bridges.ListEBridges(context.Background()); len(got) != 0 {
				t.Fatalf("saved %+v", got)
			}
		})
	}
}

// A bridge that lost its key looks like one that never had it: only an operator
// who removes it says that readable answers are fine.
func TestBridgeAdd_ALostKeyIsRefusedUntilTheBridgeIsRemoved(t *testing.T) {
	c, _, _ := bridgeEnv(t)
	ctx := context.Background()
	keyed := serviceServer(t, `{"answer_key":"`+ebridgeKey+`","services":[{"id":"citybank","name":"City Bank"}]}`)
	plain := serviceServer(t, `{"services":[{"id":"citybank","name":"City Bank"}]}`)
	add := func(addr string) error {
		return bridgeAdd(ctx, c, strings.NewReader(ebridgeSecret+"\n"), &bytes.Buffer{}, "Example", addr)
	}
	if err := add(keyed); err != nil {
		t.Fatal(err)
	}
	if err := add(plain); err == nil || !strings.Contains(err.Error(), "bridge:remove") {
		t.Fatalf("err = %v, want the way out", err)
	}
	if got, _ := c.bridges.ListEBridges(ctx); len(got) != 1 || got[0].Address != keyed || !got[0].AnswerKeySeen {
		t.Fatalf("the refusal changed %+v", got)
	}
	if err := bridgeRemove(ctx, c, &bytes.Buffer{}, "Example"); err != nil {
		t.Fatal(err)
	}
	if err := add(plain); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.bridges.ListEBridges(ctx); len(got) != 1 || got[0].Address != plain || got[0].AnswerKeySeen {
		t.Fatalf("added after the removal = %+v", got)
	}
}

func TestBridgeCommands_BothKinds(t *testing.T) {
	c, db, f := bridgeEnv(t, "Monobank")
	repo := importsrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()
	addr := serviceServer(t, `{"services":[{"id":"citybank","name":"City Bank"},{"id":"other","name":"Other"}]}`)
	var out bytes.Buffer
	if err := bridgeAdd(ctx, c, strings.NewReader(ebridgeSecret), &out, "Example", addr); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Answers are not encrypted") {
		t.Errorf("output does not say that answers are readable:\n%s", out.String())
	}
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserA, Provider: "ebridge:example:citybank", LoginID: "a"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "ebridge:example:other", LoginID: "b"})
	f.ImportSource(fixture.ImportSource{UserID: bridgeUserB, Provider: "ebridge:gone:citybank", LoginID: "c"})

	list := func() string {
		var out bytes.Buffer
		if err := bridgeList(ctx, c, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	want := bridgeLine("Monobank", "configured", 0) + protocolLine("Example", "econumo", "added", 2) + protocolLine("gone", "econumo", "removed", 1)
	if got := list(); got != want {
		t.Fatalf("bridge:list\n%s\nwant\n%s", got, want)
	}

	for name, run := range map[string]func() error{
		"rename": func() error { return bridgeRename(ctx, c, &bytes.Buffer{}, "Example", "Other") },
		"delete": func() error { return bridgeDelete(ctx, c, &bytes.Buffer{}, "Example", true) },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), "bridge:remove") {
			t.Errorf("%s of a new bridge = %v, want a pointer to bridge:remove", name, err)
		}
	}

	out.Reset()
	if err := bridgeRemove(ctx, c, &out, "Example"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"c1", "c2"} {
		if err := repo.PutBridgeTicket(ctx, id, "ebridge:example:citybank", "leak-marker", c.clk.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if got := list(); !strings.Contains(got, "2 connection(s) at example are still to be ended") || strings.Contains(got, "leak-marker") {
		t.Fatalf("after the removal\n%s", got)
	}
	if err := bridgeRemove(ctx, c, &out, "Example"); err == nil {
		t.Error("removing it twice succeeded")
	}
	if got := list(); !strings.Contains(got, protocolLine("example", "econumo", "removed", 2)) {
		t.Fatalf("after the removal\n%s", got)
	}
}
