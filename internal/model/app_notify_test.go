package model_test

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
)

func TestAppSendEligible(t *testing.T) {
	since := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return since.Add(d) }
	sub := func(ns int) *time.Time {
		v := since.Add(time.Duration(ns))
		return &v
	}
	cases := []struct {
		name      string
		send      bool
		since     *time.Time
		activated time.Time
		want      bool
	}{
		{"send off, no bound", false, nil, at(time.Hour), false},
		{"send off, after the bound", false, &since, at(time.Hour), false},
		{"send on, no bound", true, nil, at(-time.Hour), true},
		{"one second before the bound", true, &since, at(-time.Second), false},
		{"the same second as the bound", true, &since, since, true},
		{"after the bound", true, &since, at(time.Second), true},
		{"sub-second parts are ignored", true, sub(900_000_000), at(100 * time.Millisecond), true},
		{"a fraction before the bound's second", true, &since, at(-100 * time.Millisecond), false},
	}
	for _, c := range cases {
		if got := model.AppSendEligible(c.send, c.since, c.activated); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
