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

func runWindow(url string, onQuit func()) error {
	fmt.Println(url)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(ch)
	select {
	case <-ch:
	case <-windowStop:
	}
	onQuit()
	return nil
}

func stopWindow() { windowStopOnce.Do(func() { close(windowStop) }) }
