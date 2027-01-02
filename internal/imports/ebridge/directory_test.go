package ebridge_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/ebridge"
	"github.com/econumo/econumo/internal/model"
)

type store struct {
	mu      sync.Mutex
	bridges []model.EBridge
	removed []model.EBridge
	broken  bool // the mark cannot be written
	marks   int
}

func (s *store) ListEBridges(context.Context) ([]model.EBridge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]model.EBridge(nil), s.bridges...), nil
}

func (s *store) GetEBridge(_ context.Context, id string) (*model.EBridge, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range append(s.bridges, s.removed...) {
		if b.ID == id {
			return &b, nil
		}
	}
	return nil, nil
}

func (s *store) MarkEBridgeAnswerKeySeen(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marks++
	if s.broken {
		return errors.New("the table is locked")
	}
	for i := range s.bridges {
		if s.bridges[i].ID == id {
			s.bridges[i].AnswerKeySeen = true
		}
	}
	return nil
}

func (s *store) set(b ...model.EBridge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bridges = b
}

type clock struct{ at atomic.Int64 }

func (c *clock) Now() time.Time      { return time.Unix(c.at.Load(), 0) }
func (c *clock) add(d time.Duration) { c.at.Add(int64(d / time.Second)) }
func newClock() *clock               { c := &clock{}; c.at.Store(1_772_000_000); return c }
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

type listServer struct {
	model.EBridge
	hits   atomic.Int32
	body   atomic.Value
	accts  atomic.Value
	status atomic.Int32
}

func newListServer(t *testing.T, body string) *listServer {
	t.Helper()
	s := &listServer{}
	s.body.Store(body)
	s.accts.Store(`{}`)
	s.status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/accounts" {
			_, _ = w.Write([]byte(s.accts.Load().(string)))
			return
		}
		s.hits.Add(1)
		w.WriteHeader(int(s.status.Load()))
		_, _ = w.Write([]byte(s.body.Load().(string)))
	}))
	t.Cleanup(srv.Close)
	s.EBridge = model.EBridge{ID: "example", Name: "Example", Address: srv.URL, Secret: secret}
	return s
}

const (
	cityList   = `{"services":[{"id":"citybank","name":"City Bank"}]}`
	cityKeyed  = `{"answer_key":"` + answerKey + `","services":[{"id":"citybank","name":"City Bank"}]}`
	cityBadKey = `{"answer_key":"broken","services":[{"id":"citybank","name":"City Bank"}]}`
	city       = "ebridge:example:citybank"
)

func TestDirectory_CachesTheTableAndTheList(t *testing.T) {
	s := newListServer(t, cityList)
	st, clk, ctx := &store{}, newClock(), context.Background()
	d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
	if _, ok := d.Get(ctx, city); ok || len(d.All(ctx)) != 0 {
		t.Fatal("found a service without a bridge")
	}
	st.set(s.EBridge)
	if _, ok := d.Get(ctx, city); ok {
		t.Fatal("the table was read again within a minute")
	}
	clk.add(61 * time.Second)
	for range 5 {
		got, ok := d.Get(ctx, city)
		if !ok || !got.Ready || got.Service.Name != "City Bank" || got.Provider() != city || got.Bridge.Name != "Example" {
			t.Fatalf("Get = %+v, %v", got, ok)
		}
	}
	if n := s.hits.Load(); n != 1 {
		t.Fatalf("the list was read %d times", n)
	}
	if _, ok := d.Get(ctx, "ebridge:example:other"); ok {
		t.Fatal("found a service the bridge does not list")
	}
	s.body.Store(`{"services":[{"id":"citybank","name":"New Name"}]}`)
	clk.add(5*time.Minute + time.Second)
	eventually(t, "the new list", func() bool { got, _ := d.Get(ctx, city); return got.Service.Name == "New Name" })

	st.set()
	clk.add(61 * time.Second)
	if _, ok := d.Get(ctx, city); ok {
		t.Fatal("a removed bridge is still found")
	}
}

func TestDirectory_KeepsTheListOfABridgeThatIsDownForAnHour(t *testing.T) {
	s := newListServer(t, cityList)
	st, clk, ctx := &store{}, newClock(), context.Background()
	st.set(s.EBridge)
	d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
	d.Get(ctx, city)
	s.status.Store(500)
	clk.add(50 * time.Minute)
	before := s.hits.Load()
	if got, ok := d.Get(ctx, city); !ok || !got.Ready {
		t.Fatalf("after 50 minutes = %+v, %v", got, ok)
	}
	eventually(t, "a try", func() bool { return s.hits.Load() > before })
	clk.add(11 * time.Minute)
	got, ok := d.Get(ctx, city)
	if !ok || got.Ready || got.Service.ID != "citybank" {
		t.Fatalf("after an hour = %+v, %v: want it found, not ready", got, ok)
	}
	if all := d.All(ctx); len(all) != 0 {
		t.Fatalf("All offers a service of a bridge that is down: %+v", all)
	}
	s.status.Store(200)
	d.Refresh(ctx, "example")
	if got, _ := d.Get(ctx, city); !got.Ready {
		t.Fatal("not ready after a refresh")
	}
}

func TestDirectory_AnotherAddressIsReadAtOnce(t *testing.T) {
	a, b := newListServer(t, cityList), newListServer(t, `{"services":[{"id":"citybank","name":"Moved"}]}`)
	st, clk, ctx := &store{}, newClock(), context.Background()
	st.set(a.EBridge)
	d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
	d.Get(ctx, city)
	st.set(b.EBridge)
	clk.add(61 * time.Second)
	if got, ok := d.Get(ctx, city); !ok || got.Service.Name != "Moved" {
		t.Fatalf("Get = %+v, %v", got, ok)
	}
}

func TestDirectory_ALostKeyAsksNothing(t *testing.T) {
	for name, body := range map[string]string{"no key": cityList, "an invalid key": cityBadKey} {
		t.Run(name, func(t *testing.T) {
			s := newListServer(t, cityKeyed)
			st, clk, ctx := &store{}, newClock(), context.Background()
			st.set(s.EBridge)
			d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
			got, _ := d.Get(ctx, city)
			if got.AnswerKey != answerKey || got.KeyMissing {
				t.Fatalf("with a key = %+v", got)
			}
			eventually(t, "the mark in the table", func() bool { l, _ := st.ListEBridges(ctx); return l[0].AnswerKeySeen })
			s.body.Store(body)
			clk.add(2 * time.Minute)
			d.Refresh(ctx, "example")
			got, ok := d.Get(ctx, city)
			if !ok || got.AnswerKey != "" || !got.KeyMissing {
				t.Fatalf("without it = %+v, %v", got, ok)
			}
			for body, want := range map[string]string{
				`{"ask":{"id":"q","text":"Password","fields":[{"id":"p","type":"password","label":"P"}]},"connection":"v1.x"}`: "try_later",
				`{"ask":{"id":"q","text":"Read","ok":true}}`:                           "try_later",
				`{"ask":{"id":"q","text":"Open","link":{"url":"https://b.example/"}}}`: "try_later",
				`{"ask":{"id":"q","text":"Still working"}}`:                            "",
				`{"accounts":[]}`: "",
			} {
				s.accts.Store(body)
				a, err := d.Call(ctx, got, imports.EBridgeRequest{})
				if err != nil || a.Error != want {
					t.Errorf("%s = %+v, %v", body, a, err)
				}
			}
		})
	}
	// An invalid key counts as unusable from the first time, not as missing.
	s := newListServer(t, cityBadKey)
	st := &store{}
	st.set(s.EBridge)
	if got, _ := ebridge.NewDirectory(st, ebridge.New(nil), newClock().Now).Get(context.Background(), city); !got.KeyMissing {
		t.Fatal("an invalid key reads as none")
	}
}

func TestDirectory_FindNeverWaitsForTheBridge(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release
		_, _ = w.Write([]byte(cityList))
	}))
	t.Cleanup(srv.Close)
	st, ctx := &store{}, context.Background()
	st.set(model.EBridge{ID: "example", Name: "Example", Address: srv.URL, Secret: secret})
	d := ebridge.NewDirectory(st, ebridge.New(nil), newClock().Now)
	began := time.Now()
	got, ok := d.Find(ctx, city)
	if took := time.Since(began); !ok || got.Ready || took > time.Second {
		t.Fatalf("Find = %+v, %v after %v", got, ok, took)
	}
	close(release)
	eventually(t, "the list read in the background", func() bool { got, _ := d.Find(ctx, city); return got.Ready })
}

func TestDirectory_ManyCallersReadTheListOnce(t *testing.T) {
	s := newListServer(t, cityList)
	st, clk, ctx := &store{}, newClock(), context.Background()
	st.set(s.EBridge)
	d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if i%4 == 0 {
				d.All(ctx)
			} else if got, ok := d.Get(ctx, city); !ok || !got.Ready {
				t.Errorf("Get = %+v, %v", got, ok)
			}
		})
	}
	wg.Wait()
	if n := s.hits.Load(); n != 1 {
		t.Fatalf("the list was read %d times", n)
	}
}

func TestDirectory_DoesNotWaitForASlowBridge(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	st := &store{}
	st.set(model.EBridge{ID: "example", Address: srv.URL, Secret: secret})
	d := ebridge.NewDirectory(st, ebridge.New(nil), newClock().Now)
	d.SetWait(20 * time.Millisecond)
	start := time.Now()
	got, ok := d.Get(context.Background(), city)
	if !ok || got.Ready || time.Since(start) > 3*time.Second {
		t.Fatalf("Get = %+v, %v after %v", got, ok, time.Since(start))
	}
}

func TestDirectory_AKeyItCouldNotRememberIsNotForgotten(t *testing.T) {
	s := newListServer(t, cityKeyed)
	st, clk, ctx := &store{broken: true}, newClock(), context.Background()
	s.UpdatedAt = clk.Now()
	st.set(s.EBridge)
	d := ebridge.NewDirectory(st, ebridge.New(nil), clk.Now)
	d.Get(ctx, city)
	marks := func() int { st.mu.Lock(); defer st.mu.Unlock(); return st.marks }
	eventually(t, "a try to remember the key", func() bool { return marks() == 1 })
	s.body.Store(cityList)
	for range 3 {
		clk.add(6 * time.Minute)
		d.Refresh(ctx, "example")
		if got, _ := d.Get(ctx, city); !got.KeyMissing {
			t.Fatal("the lost key was forgotten")
		}
	}
	st.mu.Lock()
	st.broken = false
	st.mu.Unlock()
	clk.add(6 * time.Minute)
	d.Refresh(ctx, "example")
	eventually(t, "the mark in the table", func() bool { l, _ := st.ListEBridges(ctx); return l[0].AnswerKeySeen })

	// Added again by the operator, now without a key.
	again := s.EBridge
	again.UpdatedAt = clk.Now()
	st.set(again)
	clk.add(2 * time.Minute)
	if got, _ := d.Get(ctx, city); got.KeyMissing || !got.Ready {
		t.Fatalf("after bridge:add = %+v", got)
	}
}

func TestDirectory_ReadableAnswersNeverLeaveForABridgeWithAKey(t *testing.T) {
	b := newBridge(t, `{"accounts":[]}`)
	st := &store{}
	d := ebridge.NewDirectory(st, ebridge.New(nil), newClock().Now)
	readable := imports.EBridgeRequest{Ask: "q", Answers: map[string]string{"p": "hunter2"}}
	sealed := imports.EBridgeRequest{Ask: "q", AnswersSealed: "abc"}
	seen := b.EBridge
	seen.AnswerKeySeen = true
	for name, tc := range map[string]struct {
		target imports.EBridgeTarget
		req    imports.EBridgeRequest
	}{
		"a key":                  {imports.EBridgeTarget{Bridge: b.EBridge, AnswerKey: answerKey}, readable},
		"a lost key":             {imports.EBridgeTarget{Bridge: b.EBridge, KeyMissing: true}, readable},
		"a key seen before":      {imports.EBridgeTarget{Bridge: seen}, readable},
		"sealed for a lost key":  {imports.EBridgeTarget{Bridge: b.EBridge, KeyMissing: true}, sealed},
		"sealed for a plain one": {imports.EBridgeTarget{Bridge: b.EBridge}, sealed},
	} {
		got, err := d.Call(context.Background(), tc.target, tc.req)
		if err != nil || got.Error != "try_later" || got.Problem == "" || !got.NoAnswer || b.seen != nil {
			t.Errorf("%s = %+v, %v, reached the bridge: %v", name, got, err, b.seen != nil)
		}
		b.seen = nil
	}
	for name, tc := range map[string]struct {
		target imports.EBridgeTarget
		req    imports.EBridgeRequest
	}{
		"sealed":   {imports.EBridgeTarget{Bridge: seen, AnswerKey: answerKey}, sealed},
		"readable": {imports.EBridgeTarget{Bridge: b.EBridge}, readable},
	} {
		if got, err := d.Call(context.Background(), tc.target, tc.req); err != nil || got.Accounts == nil {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
	}
}

func TestDirectory_ARemovedBridgeStillHearsAboutItsConnections(t *testing.T) {
	b := newBridge(t, `{}`)
	b.EBridge.ID = "example"
	d := ebridge.NewDirectory(&store{removed: []model.EBridge{b.EBridge}}, ebridge.New(nil), time.Now)
	if err := d.Disconnect(context.Background(), "ebridge:example:citybank", "c.0", "v1.t"); err != nil {
		t.Fatal(err)
	}
	if got, want := string(b.request), `{"connection_id":"c.0","service":"citybank","ticket":"v1.t"}`; got != want {
		t.Fatalf("sent %s", got)
	}
	for _, unknown := range []string{"ebridge:other:citybank", "simplefin"} {
		if err := d.Disconnect(context.Background(), unknown, "c.0", "v1.t"); err == nil {
			t.Errorf("%s: no error", unknown)
		}
	}
}
