//go:build !windows && (!darwin || !cgo)

package main

import (
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
)

var (
	windowStop     = make(chan struct{})
	windowStopOnce sync.Once
)

// runWindow has no window on this platform: it prints the page to open and
// waits for a signal or stopWindow.
func runWindow(opts windowOptions) error {
	fmt.Println(opts.URL)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(ch)
	select {
	case <-ch:
	case <-windowStop:
	}
	opts.OnQuit()
	return nil
}

func stopWindow() { windowStopOnce.Do(func() { close(windowStop) }) }

func navigateWindow(url string) { fmt.Println(url) }

func evalInWindow(string, uint64) {}

func bringWindowToFront() {}

func setWindowTitle(string) {}

func openExternally(string) bool { return false }
