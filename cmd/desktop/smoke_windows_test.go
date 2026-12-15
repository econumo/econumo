//go:build windows

package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/econumo/econumo/internal/version"
	"golang.org/x/sys/windows"
)

const versionPrefix = "econumo desktop "

var (
	procAllocConsole                = kernel32.NewProc("AllocConsole")
	procFreeConsole                 = kernel32.NewProc("FreeConsole")
	procReadConsoleOutputCharacterW = kernel32.NewProc("ReadConsoleOutputCharacterW")
)

// smokeExe gates the smoke tests: they drive the installed Econumo.exe and run
// only in the Windows installer workflow, which sets ECONUMO_SMOKE_EXE.
func smokeExe(t *testing.T) string {
	t.Helper()
	exe := os.Getenv("ECONUMO_SMOKE_EXE")
	if exe == "" {
		t.Skip("ECONUMO_SMOKE_EXE does not name an installed Econumo.exe")
	}
	return exe
}

// TestSmoke_CLIPrintsInARealConsole starts the GUI exe the way a terminal
// does, so it has no std handles of its own and must attach to ours.
func TestSmoke_CLIPrintsInARealConsole(t *testing.T) {
	exe := smokeExe(t)
	out := newConsole(t)

	t.Run("plain console", func(t *testing.T) {
		before := strings.Count(screenText(t, out), versionPrefix)
		// Windows may copy our std handle values into the child, where they
		// are stale numbers; with NULLs it starts as it does from cmd.
		withNullStdHandles(t)
		si := windows.StartupInfo{}
		code := runToExit(t, exe, &si, false)
		screen := screenText(t, out)
		if code != 0 || strings.Count(screen, versionPrefix) != before+1 {
			t.Fatalf("exit code %d, screen:\n%s", code, screen)
		}
	})

	t.Run("stdout redirected to a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "stdout.txt")
		sa := windows.SecurityAttributes{InheritHandle: 1}
		sa.Length = uint32(unsafe.Sizeof(sa))
		file, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ, &sa, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		closeFile := sync.OnceFunc(func() { windows.CloseHandle(file) })
		t.Cleanup(closeFile)
		before := strings.Count(screenText(t, out), versionPrefix)
		si := windows.StartupInfo{Flags: windows.STARTF_USESTDHANDLES, StdOutput: file}
		code := runToExit(t, exe, &si, true)
		closeFile()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		screen := screenText(t, out)
		if code != 0 || !strings.Contains(string(got), versionPrefix) || strings.Count(screen, versionPrefix) != before {
			t.Fatalf("exit code %d, file %q, screen:\n%s", code, got, screen)
		}
	})
}

// TestSmoke_SecondLaunchWhileStartingExitsZero stands in for a first copy that
// holds the lock but has no window yet: the second launch must wait for the
// window, give up and exit 0 without a word.
func TestSmoke_SecondLaunchWhileStartingExitsZero(t *testing.T) {
	exe := smokeExe(t)
	if appWindow() != 0 {
		t.Fatal("an Econumo window is already open")
	}
	dir := smokeDataDir(t)
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timeout := time.After(20 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("exit: %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
			}
			if appWindow() != 0 {
				t.Fatal("the second launch opened a window")
			}
			return
		case <-tick.C:
			if appWindow() != 0 {
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("the second launch opened a window")
			}
		case <-timeout:
			_ = cmd.Process.Kill()
			<-done
			t.Fatalf("the second launch did not exit within 20 s; stdout %q, stderr %q", stdout.String(), stderr.String())
		}
	}
}

// smokeDataDir and appWindow default to the direct build's folder and window
// class; the Store smoke names the packaged ones.
func smokeDataDir(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("ECONUMO_SMOKE_DATA_DIR"); dir != "" {
		return dir
	}
	dir, err := dataDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func appWindow() uintptr {
	class := os.Getenv("ECONUMO_SMOKE_WINDOW_CLASS")
	if class == "" {
		class = windowClassFor(version.ChannelDirect)
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16(class))), 0)
	return hwnd
}

// newConsole gives the test process a fresh console the child can attach to.
// The test's own output keeps going to go test's pipes: os.Stdout and
// os.Stderr hold the handles they were created with.
func newConsole(t *testing.T) windows.Handle {
	t.Helper()
	_, _, _ = procFreeConsole.Call()
	if r, _, err := procAllocConsole.Call(); r == 0 {
		t.Fatalf("AllocConsole: %v", err)
	}
	t.Cleanup(func() { _, _, _ = procFreeConsole.Call() })
	out, err := windows.CreateFile(windows.StringToUTF16Ptr("CONOUT$"),
		windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("open CONOUT$: %v", err)
	}
	t.Cleanup(func() { windows.CloseHandle(out) })
	return out
}

// withNullStdHandles clears the process's std handles until the test ends;
// os.Stdout and os.Stderr keep writing to the handles they hold.
func withNullStdHandles(t *testing.T) {
	t.Helper()
	for _, std := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		h, _ := windows.GetStdHandle(std)
		if err := windows.SetStdHandle(std, 0); err != nil {
			t.Fatalf("SetStdHandle: %v", err)
		}
		t.Cleanup(func() { _ = windows.SetStdHandle(std, h) })
	}
}

// runToExit runs `exe version` and returns its exit code.
func runToExit(t *testing.T, exe string, si *windows.StartupInfo, inherit bool) uint32 {
	t.Helper()
	si.Cb = uint32(unsafe.Sizeof(*si))
	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, "version"}))
	if err != nil {
		t.Fatal(err)
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, cmdline, nil, nil, inherit, 0, nil, nil, si, &pi); err != nil {
		t.Fatalf("CreateProcess: %v", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	if ev, err := windows.WaitForSingleObject(pi.Process, 30_000); ev != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("`version` did not exit within 30 s (wait %#x, %v)", ev, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		t.Fatal(err)
	}
	return code
}

// screenText reads the console's screen buffer up to the cursor row.
func screenText(t *testing.T, out windows.Handle) string {
	t.Helper()
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(out, &info); err != nil {
		t.Fatalf("GetConsoleScreenBufferInfo: %v", err)
	}
	width := int(info.Size.X)
	buf := make([]uint16, width)
	var lines []string
	for y := int16(0); y <= info.CursorPosition.Y; y++ {
		var n uint32
		// COORD goes by value, packed into one register: X low, Y high.
		pos := uintptr(uint32(uint16(y)) << 16)
		r, _, err := procReadConsoleOutputCharacterW.Call(uintptr(out), uintptr(unsafe.Pointer(&buf[0])),
			uintptr(width), pos, uintptr(unsafe.Pointer(&n)))
		if r == 0 {
			t.Fatalf("ReadConsoleOutputCharacterW: %v", err)
		}
		lines = append(lines, strings.TrimRight(windows.UTF16ToString(buf[:n]), " "))
	}
	return strings.Join(lines, "\n")
}

// TestSmokePair_VisibleWindowOwners runs in the Store smoke with the direct and
// Store builds open at once. ECONUMO_SMOKE_WINDOW_OWNERS lists class=pid pairs
// separated by ";": the window a second launch of each build would bring
// forward must belong to that build's process (Review Focus 3).
func TestSmokePair_VisibleWindowOwners(t *testing.T) {
	pairs := os.Getenv("ECONUMO_SMOKE_WINDOW_OWNERS")
	if pairs == "" {
		t.Skip("ECONUMO_SMOKE_WINDOW_OWNERS is not set")
	}
	for _, pair := range strings.Split(pairs, ";") {
		class, pidText, ok := strings.Cut(pair, "=")
		want, err := strconv.ParseUint(pidText, 10, 32)
		if !ok || class == "" || err != nil {
			t.Fatalf("bad pair %q in ECONUMO_SMOKE_WINDOW_OWNERS", pair)
		}
		hwnd := visibleAppWindow(class)
		if hwnd == 0 {
			t.Errorf("no visible %s window", class)
			continue
		}
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil {
			t.Fatalf("GetWindowThreadProcessId(%s): %v", class, err)
		}
		if uint64(pid) != want {
			t.Errorf("the visible %s window belongs to process %d, want %d", class, pid, want)
		}
	}
}

// smokeCloudPage is the stamped test Cloud's only page. It reports what the
// test checks to /report: the user agent and the message guard's shape on
// load, then every bridge reply. After the first reply it navigates to a
// download, which must neither show the recovery page nor break the bridge;
// after the second, to a page whose connection drops, which must.
const smokeCloudPage = `<!doctype html><meta charset="utf-8"><title>Econumo smoke Cloud</title><script>
(async () => {
  const report = (o) => fetch("/report", { method: "POST", body: JSON.stringify(o) });
  const w = window.chrome && window.chrome.webview;
  const describe = (o) => {
    const d = o && Object.getOwnPropertyDescriptor(o, "postMessage");
    return d ? { writable: !!d.writable, configurable: !!d.configurable } : null;
  };
  const proto = w && Object.getPrototypeOf(w);
  window.__econumoDesktop = {
    receive(m) {
      report({ event: "reply", reply: m });
      if (m.id === "1") {
        location.href = "/export.csv";
        setTimeout(() => w.postMessage(JSON.stringify({ id: "2", op: "signin.begin", doc: "smoke-doc" })), 5000);
      } else if (m.id === "2") {
        location.href = "/drop";
      }
    },
  };
  await report({ event: "loaded", ua: navigator.userAgent, own: describe(w), proto: describe(proto) });
  w.postMessage({});
  w.postMessage(42);
  w.postMessage(null);
  try { w.postMessage = () => {}; } catch (e) {}
  try { w.postMessageWithAdditionalObjects({}, []); } catch (e) {}
  try { if (proto && typeof proto.postMessage === "function") proto.postMessage.call(w, {}); } catch (e) {}
  w.postMessage(JSON.stringify({ id: "1", op: "signin.begin", doc: "smoke-doc" }));
})();
</script>`

type smokeReport struct {
	Event string          `json:"event"`
	UA    string          `json:"ua"`
	Own   json.RawMessage `json:"own"`
	Proto json.RawMessage `json:"proto"`
	Reply bridgeReply     `json:"reply"`
}

// smokeCloudBuild names the build stamped with a Cloud origin this test serves
// (ECONUMO_SMOKE_CLOUD_EXE, ECONUMO_SMOKE_CLOUD_ORIGIN); the Cloud smokes run
// only in the Windows installer workflow.
func smokeCloudBuild(t *testing.T) (exe string, origin *url.URL) {
	t.Helper()
	exe, raw := os.Getenv("ECONUMO_SMOKE_CLOUD_EXE"), os.Getenv("ECONUMO_SMOKE_CLOUD_ORIGIN")
	if exe == "" || raw == "" {
		t.Skip("ECONUMO_SMOKE_CLOUD_EXE and ECONUMO_SMOKE_CLOUD_ORIGIN are not set")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Port() == "" {
		t.Fatalf("ECONUMO_SMOKE_CLOUD_ORIGIN %q is not https://host:port", raw)
	}
	if appWindow() != 0 {
		t.Fatal("an Econumo window is already open")
	}
	return exe, u
}

// smokeApp is a run of the stamped build with a saved Cloud choice.
type smokeApp struct {
	dir  string
	pid  int
	done chan struct{}
	// err is the app's exit error, set before done is closed.
	err error
}

func startCloudApp(t *testing.T, exe string) *smokeApp {
	t.Helper()
	// A data folder of its own: LOCALAPPDATA decides where the direct build
	// keeps its data, WebView2 profile included.
	home, err := os.MkdirTemp("", "econumo-cloud-smoke-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	dir := filepath.Join(home, "Econumo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveLocation(dir, locationCloud); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logAppLogs(t, dir) })

	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "LOCALAPPDATA="+home)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	app := &smokeApp{dir: dir, pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() { app.err = cmd.Wait(); close(app.done) }()
	t.Cleanup(func() {
		select {
		case <-app.done:
		default:
			_ = cmd.Process.Kill()
			<-app.done
		}
	})
	return app
}

// waitUntil polls ok every half second until it holds, the app exits or
// timeout passes.
func (a *smokeApp) waitUntil(t *testing.T, what string, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("no %s within %s", what, timeout)
		}
		select {
		case <-a.done:
			t.Fatalf("the app exited (%v) while waiting for %s", a.err, what)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (a *smokeApp) closeWindow(t *testing.T) {
	t.Helper()
	hwnd := appWindow()
	if hwnd == 0 {
		t.Fatal("no Econumo window")
	}
	_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	select {
	case <-a.done:
		if a.err != nil {
			t.Fatalf("the app exited with %v after its window closed", a.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the app did not quit within 30 s of closing its window")
	}
}

// TestSmokeCloud_Bridge drives the stamped build: its page posts non-string
// messages, then a valid signin.begin, and must get the reply from the same
// process (Review Focus 3). It trusts a throwaway root machine-wide for the
// run.
func TestSmokeCloud_Bridge(t *testing.T) {
	exe, u := smokeCloudBuild(t)

	root, cert := smokeCertificates(t, u.Hostname())
	trustRootForTest(t, root)

	reports := make(chan smokeReport, 32)
	pageUA := make(chan string, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		select {
		case pageUA <- r.UserAgent():
		default:
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, smokeCloudPage)
	})
	mux.HandleFunc("GET /export.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="econumo-smoke.csv"`)
		io.WriteString(w, "date,amount\n2026-12-12,1\n")
	})
	mux.HandleFunc("GET /drop", func(w http.ResponseWriter, r *http.Request) {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			conn.Close()
		}
	})
	mux.HandleFunc("POST /report", func(w http.ResponseWriter, r *http.Request) {
		var rep smokeReport
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&rep); err == nil {
			reports <- rep
		}
	})
	ln, err := tls.Listen("tcp", u.Host, &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("listen on %s: %v", u.Host, err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })

	app := startCloudApp(t, exe)

	next := func(what string) smokeReport {
		t.Helper()
		select {
		case r := <-reports:
			return r
		case <-app.done:
			t.Fatalf("the app exited (%v) while waiting for %s", app.err, what)
		case <-time.After(60 * time.Second):
			t.Fatalf("no %s within 60 s", what)
		}
		return smokeReport{}
	}

	loaded := next("the page load")
	if loaded.Event != "loaded" {
		t.Fatalf("first report %+v, want the page load", loaded)
	}
	t.Logf("page: user agent %q, postMessage own %s, prototype %s", loaded.UA, loaded.Own, loaded.Proto)
	marker := "EconumoDesktop/"
	if !strings.Contains(loaded.UA, marker) || !strings.Contains(loaded.UA, " (direct)") {
		t.Errorf("navigator.userAgent %q lacks the desktop marker", loaded.UA)
	}
	select {
	case ua := <-pageUA:
		if !strings.Contains(ua, marker) {
			t.Errorf("the page request's User-Agent %q lacks the desktop marker", ua)
		}
	default:
		t.Error("the page request was not recorded")
	}

	for _, id := range []string{"1", "2"} {
		r := next("the signin.begin reply " + id)
		if r.Event != "reply" || r.Reply.ID != id || !r.Reply.OK || r.Reply.Port == 0 || r.Reply.Nonce == "" || r.Reply.Doc != "smoke-doc" {
			t.Fatalf("report %+v, want an ok signin.begin reply %s", r, id)
		}
		t.Logf("reply %s: port %d", id, r.Reply.Port)
	}

	// The app logs how each main-frame navigation without a page ended.
	app.waitUntil(t, "load failure for the dropped connection", 45*time.Second, func() bool {
		return strings.Contains(readAppLogs(app.dir), "load_failed=true")
	})
	log := readAppLogs(app.dir)
	if !strings.Contains(log, "load_failed=false") {
		t.Error("the download was not logged as a navigation that did not fail")
	}
	if strings.Count(log, "load_failed=true") != 1 {
		t.Error("more than the dropped connection was taken for a load failure")
	}
	app.closeWindow(t)
}

// TestSmokeCloud_UnreachableAtLaunch starts the stamped build with a saved
// Cloud choice while nothing listens on the Cloud origin: the refused load
// must be taken for a load failure and the window must end on the chooser's
// recovery view (Review Focus 2).
func TestSmokeCloud_UnreachableAtLaunch(t *testing.T) {
	exe, u := smokeCloudBuild(t)
	if conn, err := net.DialTimeout("tcp", u.Host, 2*time.Second); err == nil {
		conn.Close()
		t.Fatalf("something already listens on %s", u.Host)
	}

	app := startCloudApp(t, exe)
	app.waitUntil(t, "load failure for the refused Cloud origin", 60*time.Second, func() bool {
		return strings.Contains(readAppLogs(app.dir), "load_failed=true")
	})

	var st chooserState
	var probe string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("last chooser probe:\n%s", probe)
		}
	})
	app.waitUntil(t, "offline view on the chooser", 30*time.Second, func() bool {
		var ok bool
		st, probe, ok = probeChooserState(app.pid)
		return ok && st.View == viewOffline
	})
	if st.Current != locationCloud {
		t.Errorf("chooser state %+v, want the current location cloud", st)
	}
	if n := strings.Count(readAppLogs(app.dir), "load_failed=true"); n != 1 {
		t.Errorf("%d load failures logged, want the one refused launch", n)
	}
	app.closeWindow(t)
}

// probeChooserState finds the chooser among the loopback ports pid listens on
// (it picks a free port and publishes it nowhere) and reads its state.json.
// probe describes what was tried, for a failure message.
func probeChooserState(pid int) (st chooserState, probe string, ok bool) {
	out, err := exec.Command("netstat", "-ano", "-p", "TCP").Output()
	if err != nil {
		return st, "netstat: " + err.Error(), false
	}
	var b strings.Builder
	client := &http.Client{Timeout: 2 * time.Second}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "TCP" || f[3] != "LISTENING" || f[4] != strconv.Itoa(pid) || !strings.HasPrefix(f[1], "127.0.0.1:") {
			continue
		}
		resp, err := client.Get("http://" + f[1] + "/state.json")
		if err != nil {
			fmt.Fprintf(&b, "%s: %v\n", f[1], err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
		fmt.Fprintf(&b, "%s: %d %s\n", f[1], resp.StatusCode, bytes.TrimSpace(body))
		var got chooserState
		if resp.StatusCode == http.StatusOK && json.Unmarshal(body, &got) == nil && got.View != "" {
			st, ok = got, true
		}
	}
	if b.Len() == 0 {
		return st, "no loopback listener owned by process " + strconv.Itoa(pid), false
	}
	return st, b.String(), ok
}

// smokeCertificates makes a throwaway root and a server certificate it signs
// for host.
func smokeCertificates(t *testing.T, host string) (root []byte, server tls.Certificate) {
	t.Helper()
	now := time.Now()
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(now.UnixNano()),
		Subject:               pkix.Name{CommonName: "Econumo smoke root"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	root, err = x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, err := x509.ParseCertificate(root)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano() + 1),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, rootCert, &key.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	return root, tls.Certificate{Certificate: [][]byte{der, root}, PrivateKey: key}
}

// trustRootForTest adds root to the machine's trusted roots (an administrator
// runs the workflow) and removes it when the test ends.
func trustRootForTest(t *testing.T, root []byte) {
	t.Helper()
	name, err := windows.UTF16PtrFromString("ROOT")
	if err != nil {
		t.Fatal(err)
	}
	store, err := windows.CertOpenStore(windows.CERT_STORE_PROV_SYSTEM, 0, 0, windows.CERT_SYSTEM_STORE_LOCAL_MACHINE, uintptr(unsafe.Pointer(name)))
	if err != nil {
		t.Fatalf("open the machine's root store (needs an administrator): %v", err)
	}
	t.Cleanup(func() { windows.CertCloseStore(store, 0) })
	ctx, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING|windows.PKCS_7_ASN_ENCODING, &root[0], uint32(len(root)))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CertFreeCertificateContext(ctx)
	var added *windows.CertContext
	if err := windows.CertAddCertificateContextToStore(store, ctx, windows.CERT_STORE_ADD_REPLACE_EXISTING, &added); err != nil {
		t.Fatalf("trust the smoke root: %v", err)
	}
	t.Cleanup(func() {
		if err := windows.CertDeleteCertificateFromStore(added); err != nil {
			t.Errorf("remove the smoke root: %v", err)
		}
	})
}

func logAppLogs(t *testing.T, dir string) {
	t.Logf("app logs:\n%s", readAppLogs(dir))
}

func readAppLogs(dir string) string {
	var b strings.Builder
	files, _ := filepath.Glob(filepath.Join(dir, "logs", "*"))
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			b.Write(data)
		}
	}
	return b.String()
}
