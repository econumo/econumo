package imports_test

import (
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"encoding/base64"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	sessionTwo = "Tw0vYQ1m5sT8uW2zB4cD6e"
	sessionNew = "Th3vYQ1m5sT8uW2zB4cD6e"
)

type connectionVector struct {
	PrivateKey   string `json:"private_key"`
	PublicKey    string `json:"public_key"`
	ConnectionID string `json:"connection_id"`
	Connection   string `json:"connection"`
	Ciphertext   string `json:"ciphertext"`
}

func readConnectionVector(t *testing.T) connectionVector {
	t.Helper()
	raw, err := os.ReadFile("testdata/bridge_connection.json")
	if err != nil {
		t.Fatal(err)
	}
	var v connectionVector
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// userKey is the vector's pair, so one private key opens both.
func userKey(t *testing.T) (public, privateCiphertext string) {
	t.Helper()
	return readConnectionVector(t).PublicKey, "v1:iv:private"
}

// openConnection does what the browser does with a stored connection.
func openConnection(t *testing.T, connectionID, ciphertext string) string {
	t.Helper()
	dec := func(s string) []byte { return must(base64.RawURLEncoding.DecodeString(s)) }
	key := must(hpke.NewDHKEMPrivateKey(must(ecdh.X25519().NewPrivateKey(dec(readConnectionVector(t).PrivateKey)))))
	sealed, ok := strings.CutPrefix(ciphertext, "v1.")
	if !ok {
		t.Fatalf("ciphertext %q", ciphertext)
	}
	text, err := hpke.Open(key, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte("econumo bridge connection\n"+connectionID), dec(sealed))
	if err != nil {
		t.Fatalf("the stored connection does not open: %v", err)
	}
	return string(text)
}

func TestConnectionVector(t *testing.T) {
	v := readConnectionVector(t)
	if got := openConnection(t, v.ConnectionID, v.Ciphertext); got != v.Connection {
		t.Fatalf("opened %q", got)
	}
}

func stored(t *testing.T, h *harness) (connection string, revision int64) {
	t.Helper()
	res := must(h.svc.GetBridgeConnection(context.Background(), vo.MustParseId(userA), ebSource))
	if res.Ciphertext == "" {
		return "", res.Revision
	}
	return openConnection(t, res.ConnectionId, res.Ciphertext), res.Revision
}

// store has the bridge return a connection to a session that then ends.
func store(t *testing.T, h *harness, connection string) {
	t.Helper()
	c, err := h.repo.PutBridgeConnection(context.Background(), vo.MustParseId(ebSource), ebRow(t, h).EBridgeConnectionID(), sealFor(t, h, connection), now)
	if err != nil || c < 1 {
		t.Fatal(c, err)
	}
}

func sealFor(t *testing.T, h *harness, connection string) string {
	t.Helper()
	raw := must(base64.RawURLEncoding.DecodeString(readConnectionVector(t).PublicKey))
	pub := must(hpke.NewDHKEMPublicKey(must(ecdh.X25519().NewPublicKey(raw))))
	info := []byte("econumo bridge connection\n" + ebRow(t, h).EBridgeConnectionID())
	return "v1." + base64.RawURLEncoding.EncodeToString(must(hpke.Seal(pub, hpke.HKDFSHA256(), hpke.AES256GCM(), info, []byte(connection))))
}

func in(session string) func(*model.CallBridgeRequest) {
	return func(r *model.CallBridgeRequest) { r.Session = session }
}

func with(connection string, revision int64) func(*model.CallBridgeRequest) {
	return func(r *model.CallBridgeRequest) { r.Connection, r.Revision = &connection, revision }
}

func TestCallBridge_EveryAnswerStoresItsConnection(t *testing.T) {
	wait := &model.EBridgeQuestion{ID: "q1", Text: "Wait"}
	h, f := ebridgeHarness(t, "l1")
	if c, rev := stored(t, h); c != "" || rev != 0 {
		t.Fatalf("before = %q, %d", c, rev)
	}
	accounts := bankAnswer(time.Time{})
	for i, a := range []imports.EBridgeAnswer{{Ask: wait}, {Error: "try_later"}, {Error: "needs_user"}, {Error: "unsupported"}, accounts} {
		a.Connection = "v1.bridge-" + string(rune('a'+i))
		f.answers(a)
		res := relay(t, h, balances)
		if c, rev := stored(t, h); c != a.Connection || rev != int64(i+1) || res.Revision != rev || res.Connection != a.Connection {
			t.Fatalf("answer %d stored %q as %d, result %+v", i, c, rev, res)
		}
	}
	f.answers(imports.EBridgeAnswer{Ask: wait})
	if res := relay(t, h); res.Revision != 0 || res.Connection != "" {
		t.Fatalf("an answer without a connection = %+v", res)
	}
	if item := ebSourceItem(t, h); !item.Connected {
		t.Fatalf("item = %+v", item)
	}
	if _, err := h.svc.GetBridgeConnection(context.Background(), vo.MustParseId(userB), ebSource); err == nil {
		t.Fatal("another user read it")
	}
}

func TestCallBridge_NeedsAPassphrase(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	if err := h.repo.DeleteCredentialKey(context.Background(), vo.MustParseId(userA)); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.CallBridge(context.Background(), vo.MustParseId(userA), callReq())
	if codeOf(err) != errs.CodeImportCredentialKeyRequired || len(f.calls) != 0 {
		t.Fatalf("%v, %d calls", err, len(f.calls))
	}
}

func TestCallBridge_TwoDevicesAskOnce(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	l := &bridgeLimiter{counts: map[string]int{}}
	h.withEBridgeLimiter(l, f)
	store(t, h, "v1.one")
	started, release := make(chan struct{}), make(chan struct{})
	f.answer = func(context.Context, imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
		started <- struct{}{}
		<-release
		a := bankAnswer(time.Time{})
		a.Connection = "v1.two"
		return a, nil
	}
	done := make(chan *model.CallBridgeResult)
	go func() { done <- relay(t, h, with("v1.one", 1)) }()
	<-started
	second := func() *model.CallBridgeResult { return relay(t, h, in(sessionTwo), with("v1.one", 1)) }
	if res := second(); res.Error != "busy" || !res.NoAnswer || res.RetryAfter < 1 {
		t.Fatalf("during the first = %+v", res)
	}
	close(release)
	if res := <-done; res.Kind != "accounts" {
		t.Fatalf("first = %+v", res)
	}
	if res := second(); res.Error != "outdated" || !res.NoAnswer {
		t.Fatalf("after the first = %+v", res)
	}
	if len(f.calls) != 1 || len(ebRuns(t, h)) != 1 || l.counts[imports.RateScopeBridgeStart] != 1 {
		t.Fatalf("%d calls, %d runs, counts %v", len(f.calls), len(ebRuns(t, h)), l.counts)
	}
	go func() { <-started }()
	if res := relay(t, h, in(sessionTwo), with("v1.two", 2)); res.Kind != "accounts" {
		t.Fatalf("with the new one = %+v", res)
	}
}

// A sign-in from nothing while a connection is stored would leave the stored
// one open at the bank.
func TestCallBridge_AFirstRequestNamesWhatIsStored(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	f.answers(bankAnswer(time.Time{}))
	if res := relay(t, h, with("v1.gone", 0)); res.Error != "outdated" {
		t.Fatalf("a connection that is not stored = %+v", res)
	}
	store(t, h, "v1.one")
	if res := relay(t, h, func(r *model.CallBridgeRequest) { r.Revision = 1 }); res.Error != "outdated" {
		t.Fatalf("from nothing = %+v", res)
	}
	if len(f.calls) != 0 {
		t.Fatalf("%d calls", len(f.calls))
	}
}

func TestCallBridge_AQuestionGivesWayToAnotherDevice(t *testing.T) {
	ask := func(q model.EBridgeQuestion) imports.EBridgeAnswer {
		q.ID, q.Text = "q1", "Text"
		return imports.EBridgeAnswer{Ask: &q}
	}
	typing := ask(model.EBridgeQuestion{Fields: []model.EBridgeField{{ID: "code", Type: "code"}}})
	background := func(r *model.CallBridgeRequest) { r.Interactive = false }
	h, f := ebridgeHarness(t, "l1")

	f.answers(ask(model.EBridgeQuestion{}))
	relay(t, h, balances)
	if res := relay(t, h, balances, in(sessionTwo)); res.Error != "busy" {
		t.Fatalf("while the bridge works = %+v", res)
	}
	f.answers(typing)
	relay(t, h, balances)
	if res := relay(t, h, in(sessionTwo), background); res.Error != "busy" {
		t.Fatalf("a background sync = %+v", res)
	}
	if res := relay(t, h, balances, in(sessionTwo)); res.Kind != "ask" {
		t.Fatalf("another device = %+v", res)
	}
	calls := len(f.calls)
	late := relay(t, h, balances, func(r *model.CallBridgeRequest) { r.Ask, r.Answers = "q1", map[string]string{"code": "1"} })
	if late.Error != "try_later" || !late.NoAnswer || len(f.calls) != calls {
		t.Fatalf("the first device's answer = %+v", late)
	}
}

func TestCallBridge_SignInAgainEndsTheConnection(t *testing.T) {
	h, f := ebridgeHarness(t, "l1")
	link := mapped(h)
	a := bankAnswer(time.Time{}, "P1")
	a.Connection = "v1.one"
	f.answers(a)
	relay(t, h)
	wantPendingIDs(t, h, link, "P1")
	f.answers(imports.EBridgeAnswer{Error: "sign_in_again", Connection: "v1.dead"})
	if res := relay(t, h); res.Error != "sign_in_again" || res.Connection != "" {
		t.Fatalf("answer = %+v", res)
	}
	wantPendingIDs(t, h, link)
	if c, _ := stored(t, h); c != "" || ebRow(t, h).ConnectionNumber != 1 || ebSourceItem(t, h).Connected || ebSourceItem(t, h).LastRunErrorCode != errs.CodeImportBridgeSignInAgain {
		t.Fatalf("left %q, source %+v", c, ebRow(t, h))
	}
	if runs := ebRuns(t, h); len(runs) != 2 || runs[0].Status != model.ImportRunStatusFailed && runs[1].Status != model.ImportRunStatusFailed {
		t.Fatalf("runs = %+v", runs)
	}
}

// Mapping an account writes a run of its own, which must not keep the sidebar
// from the first sync.
func TestLastRunAtCountsOnlySyncs(t *testing.T) {
	h, f := ebridgeHarness(t, ebSource+".0")
	ctx, user := context.Background(), vo.MustParseId(userA)
	last := func() string {
		return must(h.svc.GetBridgeConnection(ctx, user, ebSource)).LastRunAt
	}
	mapped(h)
	h.f.ImportRun(fixture.ImportRun{UserID: userA, SourceID: ebSource, Provider: cityBank, Params: `{"externalAccountId":"ACT-2"}`, StartedAt: now})
	if len(ebRuns(t, h)) != 1 || last() != "" {
		t.Fatalf("runs = %d, last sync = %q", len(ebRuns(t, h)), last())
	}
	f.answers(bankAnswer(now))
	relay(t, h)
	if last() == "" {
		t.Fatal("a sync does not count")
	}
}
