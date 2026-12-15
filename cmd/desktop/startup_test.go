package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestStartPage_NeverNavigatesWhenGuardingFails(t *testing.T) {
	register := func(ok bool) error {
		if !ok {
			return errors.New("add_NewWindowRequested failed")
		}
		return nil
	}
	guard := func() error {
		if err := register(true); err != nil {
			return err
		}
		return register(false)
	}
	navigated := false
	err := startPage(func() bool { return false }, guard, func() error { return nil }, func() error { navigated = true; return nil })
	if err == nil {
		t.Fatal("a failed registration was not reported")
	}
	if navigated {
		t.Fatal("navigated without both link rules in place")
	}
}

func TestStartPage_NeverNavigatesWhenSettingsFail(t *testing.T) {
	tooOld := errors.New("the runtime is too old")
	navigated := false
	err := startPage(func() bool { return false },
		func() error { return nil },
		func() error { return fmt.Errorf("set the user agent: %w", tooOld) },
		func() error { navigated = true; return nil })
	if err == nil || navigated {
		t.Fatalf("err = %v, navigated = %v", err, navigated)
	}
	if !errors.Is(err, tooOld) || strings.Contains(err.Error(), "link rules") {
		t.Fatalf("err = %v, want the settings failure, still unwrappable", err)
	}
}

func TestStartPage_ClosedDuringEmbedSkipsEverything(t *testing.T) {
	calls := 0
	err := startPage(func() bool { return true },
		func() error { calls++; return nil },
		func() error { calls++; return nil },
		func() error { calls++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("%d steps ran after a close during embedding", calls)
	}
}

func TestStartPage_NavigatesWhenAllSucceed(t *testing.T) {
	var order []string
	err := startPage(func() bool { return false },
		func() error { order = append(order, "guard"); return nil },
		func() error { order = append(order, "settings"); return nil },
		func() error { order = append(order, "navigate"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if got := len(order); got != 3 || order[0] != "guard" || order[1] != "settings" || order[2] != "navigate" {
		t.Fatalf("order = %v", order)
	}
}

func TestStartPage_ReportsAFailedStart(t *testing.T) {
	err := startPage(func() bool { return false },
		func() error { return nil },
		func() error { return nil },
		func() error { return errors.New("AddScriptToExecuteOnDocumentCreated failed") })
	if err == nil {
		t.Fatal("a page that could not start was not reported")
	}
}

func TestCloseAction_KeepsTheWindowWhileEmbedding(t *testing.T) {
	if closeAction(true) {
		t.Fatal("a close while embedding destroyed the window")
	}
	if !closeAction(false) {
		t.Fatal("a close after embedding kept the window")
	}
}
