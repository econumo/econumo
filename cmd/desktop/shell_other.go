//go:build !darwin

package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func runWindow(url string, onQuit func()) error {
	fmt.Println(url)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	onQuit()
	return nil
}
