package serve

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"

	_ "github.com/econumo/econumo/internal/infra/storage/sqlite"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func startRun(t *testing.T, mode string) (addrCh chan string, cancel context.CancelFunc, done chan error, port string) {
	t.Helper()
	port = freePort(t)
	cfg := config.Config{
		Mode:           mode,
		Port:           port,
		DatabaseURL:    "sqlite:///" + t.TempDir() + "/econumo.db",
		DatabaseDriver: "sqlite",
		CurrencyBase:   "USD",
	}
	ctx, cancel := context.WithCancel(context.Background())
	addrCh = make(chan string, 1)
	done = make(chan error, 1)
	go func() {
		done <- Run(ctx, cfg, Options{OnListening: func(a string) { addrCh <- a }})
	}()
	return addrCh, cancel, done, port
}

func stop(t *testing.T, cancel context.CancelFunc, done chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func TestRun_DesktopBindsLoopbackAndGuardsHost(t *testing.T) {
	addrCh, cancel, done, port := startRun(t, config.ModeDesktop)
	var addr string
	select {
	case addr = <-addrCh:
	case err := <-done:
		t.Fatalf("Run exited early: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("not listening")
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("addr = %q", addr)
	}
	get := func(host string) int {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/health", nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := get(addr); got != http.StatusOK {
		t.Fatalf("own host: %d", got)
	}
	if got := get("evil.test:" + port); got != http.StatusMisdirectedRequest {
		t.Fatalf("foreign host: %d", got)
	}
	stop(t, cancel, done)
}

func TestRun_ServerModeKeepsAllInterfaces(t *testing.T) {
	addrCh, cancel, done, port := startRun(t, config.ModeServer)
	select {
	case addr := <-addrCh:
		if addr != ":"+port {
			t.Fatalf("addr = %q", addr)
		}
	case err := <-done:
		t.Fatalf("Run exited early: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("not listening")
	}
	stop(t, cancel, done)
}
