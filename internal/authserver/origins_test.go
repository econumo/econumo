package authserver

import (
	"context"
	"errors"
	"testing"
	"time"
)

type stubOriginSource struct {
	origins []string
	err     error
	calls   int
}

func (s *stubOriginSource) AppOrigins(context.Context) ([]string, error) {
	s.calls++
	return s.origins, s.err
}

func TestAppOriginCache_ReloadsAtMostOncePerMinute(t *testing.T) {
	ctx := context.Background()
	src := &stubOriginSource{origins: []string{"https://notes.example"}}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)

	if !c.HasOrigin(ctx, "https://notes.example") {
		t.Fatal("first call: app origin not allowed")
	}
	clock.Advance(30 * time.Second)
	if c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("unknown origin allowed")
	}
	clock.Advance(29 * time.Second)
	src.origins = []string{"https://notes.example", "https://other.example"}
	if c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("origin added within the minute allowed before the reload")
	}
	if src.calls != 1 {
		t.Fatalf("source calls=%d within 59s, want 1", src.calls)
	}
	clock.Advance(2 * time.Second)
	if !c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("origin added before the reload not allowed after it")
	}
	if src.calls != 2 {
		t.Fatalf("source calls=%d after 61s, want 2", src.calls)
	}
}

func TestAppOriginCache_ErrorKeepsPreviousSet(t *testing.T) {
	ctx := context.Background()
	src := &stubOriginSource{origins: []string{"https://notes.example"}}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	if !c.HasOrigin(ctx, "https://notes.example") {
		t.Fatal("app origin not allowed")
	}

	clock.Advance(AppOriginReload + time.Second)
	src.origins, src.err = nil, errors.New("database is down")
	if !c.HasOrigin(ctx, "https://notes.example") {
		t.Fatal("a failed reload dropped the previous set")
	}
	if !c.HasOrigin(ctx, "https://notes.example") || src.calls != 2 {
		t.Fatalf("source calls=%d, want 2: a failed reload is not retried within the minute", src.calls)
	}
}

func TestAppOriginCache_NothingLoadedFailsClosed(t *testing.T) {
	src := &stubOriginSource{err: errors.New("database is down")}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	if c.HasOrigin(context.Background(), "https://notes.example") {
		t.Fatal("an origin was allowed with no set loaded")
	}
}

func TestAppOriginCache_NullAndEmptyNeverMatch(t *testing.T) {
	src := &stubOriginSource{origins: []string{"null", ""}}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	for _, o := range []string{"null", ""} {
		if c.HasOrigin(context.Background(), o) {
			t.Errorf("origin %q allowed", o)
		}
	}
}

func TestService_AppOriginsListsEmbeddableApps(t *testing.T) {
	a := newAppsFixture(t)
	a.globalNotes(t)
	got, err := a.s.AppOrigins(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != notesOrigin {
		t.Fatalf("AppOrigins=%v want [%s]", got, notesOrigin)
	}
}

type blockingOriginSource struct {
	entered chan struct{}
	release chan struct{}
}

func (s *blockingOriginSource) AppOrigins(context.Context) ([]string, error) {
	s.entered <- struct{}{}
	<-s.release
	return []string{"https://notes.example"}, nil
}

func TestAppOriginCache_RequestsDoNotQueueBehindReload(t *testing.T) {
	src := &blockingOriginSource{entered: make(chan struct{}, 2), release: make(chan struct{})}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)

	first := make(chan bool)
	go func() { first <- c.HasOrigin(context.Background(), "https://notes.example") }()
	<-src.entered

	if c.HasOrigin(context.Background(), "https://notes.example") {
		t.Fatal("an origin was allowed before the first load finished")
	}
	close(src.release)
	if !<-first {
		t.Fatal("the reloading request did not see the loaded origin")
	}
	if len(src.entered) != 0 {
		t.Fatal("a second reload ran concurrently")
	}
}

// hangingOriginSource answers once, then hangs until its context is done.
type hangingOriginSource struct {
	calls int
}

func (s *hangingOriginSource) AppOrigins(ctx context.Context) ([]string, error) {
	s.calls++
	if s.calls == 1 {
		return []string{"https://notes.example"}, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestAppOriginCache_HungReloadTimesOut(t *testing.T) {
	src := &hangingOriginSource{}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	c.reloadTimeout = 20 * time.Millisecond
	if !c.HasOrigin(context.Background(), "https://notes.example") {
		t.Fatal("app origin not allowed")
	}

	clock.Advance(AppOriginReload + time.Second)
	done := make(chan bool, 1)
	go func() { done <- c.HasOrigin(context.Background(), "https://notes.example") }()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("a timed-out reload dropped the previous set")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the reload ignored its deadline")
	}
	if c.HasOrigin(context.Background(), "https://notes.example"); src.calls != 2 {
		t.Fatalf("source calls=%d, want 2: a timed-out reload waits the interval", src.calls)
	}
	clock.Advance(AppOriginReload + time.Second)
	c.HasOrigin(context.Background(), "https://notes.example")
	if src.calls != 3 {
		t.Fatalf("source calls=%d, want 3: the next interval reloads again", src.calls)
	}
}

func TestAppOriginCache_InvalidateReloadsOnTheNextRequest(t *testing.T) {
	ctx := context.Background()
	src := &stubOriginSource{origins: []string{"https://notes.example"}}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	if c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("unknown origin allowed")
	}
	src.origins = []string{"https://notes.example", "https://other.example"}
	c.Invalidate()
	if !c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("an origin added before Invalidate not allowed on the next request")
	}
	if !c.HasOrigin(ctx, "https://other.example") || src.calls != 2 {
		t.Fatalf("source calls=%d, want 2: Invalidate reloads once", src.calls)
	}

	c.Invalidate()
	src.origins, src.err = nil, errors.New("database is down")
	if !c.HasOrigin(ctx, "https://other.example") {
		t.Fatal("a failed reload after Invalidate dropped the previous set")
	}
	if c.HasOrigin(ctx, "https://other.example"); src.calls != 3 {
		t.Fatalf("source calls=%d, want 3: a failed reload waits the interval", src.calls)
	}
}

func TestAppOriginCache_InvalidateDuringALoadReloadsAgain(t *testing.T) {
	src := &blockingOriginSource{entered: make(chan struct{}, 2), release: make(chan struct{}, 2)}
	clock := &fixedClock{t: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	c := NewAppOriginCache(src, clock)
	done := make(chan bool)
	go func() { done <- c.HasOrigin(context.Background(), "https://notes.example") }()
	<-src.entered
	c.Invalidate()
	src.release <- struct{}{}
	<-done
	src.release <- struct{}{}
	c.HasOrigin(context.Background(), "https://notes.example")
	select {
	case <-src.entered:
	default:
		t.Fatal("an Invalidate during a load did not make the next request reload")
	}
}
