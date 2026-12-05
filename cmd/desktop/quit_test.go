package main

import (
	"context"
	"testing"
	"time"
)

func TestServerQuit_SecondCallDoesNotWait(t *testing.T) {
	cancels := 0
	stopped := make(chan struct{})
	quit := serverQuit(func() { cancels++ }, stopped, 200*time.Millisecond)

	quit()
	start := time.Now()
	quit()
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("second quit waited %v", d)
	}
	if cancels != 1 {
		t.Fatalf("cancel called %d times", cancels)
	}
}

func TestServerQuit_ReturnsWhenServerStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(stopped)
	}()
	start := time.Now()
	serverQuit(cancel, stopped, 10*time.Second)()
	if d := time.Since(start); d > time.Second {
		t.Fatalf("quit waited %v", d)
	}
}
