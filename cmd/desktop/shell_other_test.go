//go:build !windows && (!darwin || !cgo)

package main

import (
	"testing"
	"time"
)

func TestRunWindow_StopWindowUnblocks(t *testing.T) {
	quits := 0
	returned := make(chan error, 1)
	go func() {
		returned <- runWindow(windowOptions{URL: "http://127.0.0.1:1/", OnQuit: func() { quits++ }})
	}()
	stopWindow()
	stopWindow()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runWindow did not return after stopWindow")
	}
	if quits != 1 {
		t.Fatalf("onQuit called %d times", quits)
	}
}
