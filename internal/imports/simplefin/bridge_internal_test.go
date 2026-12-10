package simplefin

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
)

// Go reads the proxy environment once per process, so a request-level test
// cannot prove the bridge transport ignores it; the transport itself can.
func TestBridgeTransport_HasNoProxyAndRefusesRedirects(t *testing.T) {
	o, err := model.ParseBridgeOrigin("http://bridge-a.test:8192")
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{Origin: &o})
	tr, ok := c.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("bridge transport = %T, want *http.Transport", c.http.Transport)
	}
	if tr.Proxy != nil {
		t.Fatal("bridge transport must not use a proxy")
	}
	if tr.DialContext == nil {
		t.Fatal("bridge transport has no dialer")
	}
	if tr.TLSClientConfig != nil && tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("bridge transport skips TLS verification")
	}
	if c.http.CheckRedirect == nil {
		t.Fatal("bridge client must refuse redirects")
	}
	if c.http.Timeout == 0 {
		t.Fatal("bridge client has no timeout")
	}

	sf := New(Options{})
	sfTr, ok := sf.http.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("SimpleFIN transport = %T, want the guard's *http.Transport", sf.http.Transport)
	}
	if _, err := sfTr.DialContext(context.Background(), "tcp", "127.0.0.1:1"); !errors.Is(err, safefetch.ErrBlockedAddress) {
		t.Fatalf("SimpleFIN dial to loopback: err = %v, want safefetch.ErrBlockedAddress", err)
	}
	if sf.http.CheckRedirect == nil {
		t.Fatal("SimpleFIN client must refuse redirects")
	}
}
