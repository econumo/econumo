package model_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/model"
)

func TestAppActivityName(t *testing.T) {
	long := strings.Repeat("é", 70)
	cases := []struct {
		name, client string
		manifest     []byte
		want         string
	}{
		{"manifest name cleaned", "x", []byte(`{"name":"Notes\u0000` + "​" + `"}`), "Notes"},
		{"invalid manifest", "Client", []byte(`{"name":`), "Client"},
		{"nil manifest", "Client", nil, "Client"},
		{"empty manifest name", "Client", []byte(`{"name":"​"}`), "Client"},
		{"cut to 60 runes", "x", []byte(`{"name":"` + long + `"}`), strings.Repeat("é", 60)},
		{"client name cleaned", "\tCal\n", nil, "Cal"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := model.AppActivityName(c.client, c.manifest)
			if got != c.want {
				t.Fatalf("AppActivityName = %q, want %q", got, c.want)
			}
			if utf8.RuneCountInString(got) > model.AppNameMax {
				t.Fatalf("name has %d runes", utf8.RuneCountInString(got))
			}
		})
	}
}

func TestActivityDays_DST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	days := model.ActivityDays(time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC), loc, 3)
	if len(days) != 3 {
		t.Fatalf("len = %d", len(days))
	}
	utc := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, time.UTC) }
	want := []model.ActivityDay{
		{Key: "2026-03-30", Start: utc(29, 22), End: utc(30, 22)},
		{Key: "2026-03-29", Start: utc(28, 23), End: utc(29, 22)},
		{Key: "2026-03-28", Start: utc(27, 23), End: utc(28, 23)},
	}
	for i, w := range want {
		g := days[i]
		if g.Key != w.Key || !g.Start.Equal(w.Start) || !g.End.Equal(w.End) {
			t.Fatalf("day %d = %s [%s, %s), want %s [%s, %s)", i, g.Key, g.Start, g.End, w.Key, w.Start, w.End)
		}
		if g.Start.Location() != time.UTC || g.End.Location() != time.UTC {
			t.Fatalf("day %d bounds not in UTC", i)
		}
	}
	if d := days[1].End.Sub(days[1].Start); d != 23*time.Hour {
		t.Fatalf("2026-03-29 lasts %s, want 23h", d)
	}
	for i := 1; i < len(days); i++ {
		if !days[i].End.Equal(days[i-1].Start) {
			t.Fatalf("day %d ends at %s, the newer day starts at %s", i, days[i].End, days[i-1].Start)
		}
	}
}

func TestActivityDays_UTC(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	days := model.ActivityDays(now, time.UTC, 92)
	if len(days) != 92 {
		t.Fatalf("len = %d, want 92", len(days))
	}
	first := days[0]
	if first.Key != "2026-12-07" || !first.Start.Equal(now) || !first.End.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("first day = %s [%s, %s)", first.Key, first.Start, first.End)
	}
	if last := days[91]; last.Key != "2026-09-07" {
		t.Fatalf("last day = %s, want 2026-09-07", last.Key)
	}
}

func checkActivityDays(t *testing.T, days []model.ActivityDay, loc *time.Location) {
	t.Helper()
	seen := map[string]bool{}
	for i, d := range days {
		if seen[d.Key] {
			t.Fatalf("key %s appears twice", d.Key)
		}
		seen[d.Key] = true
		if !d.Start.Before(d.End) {
			t.Fatalf("day %s is empty: [%s, %s)", d.Key, d.Start, d.End)
		}
		if got := d.Start.In(loc).Format(time.DateOnly); got != d.Key {
			t.Fatalf("day %s starts on local date %s", d.Key, got)
		}
		if got := d.End.Add(-time.Second).In(loc).Format(time.DateOnly); got != d.Key {
			t.Fatalf("day %s ends on local date %s", d.Key, got)
		}
		if i > 0 && !d.End.Equal(days[i-1].Start) {
			t.Fatalf("day %s ends at %s, the newer day starts at %s", d.Key, d.End, days[i-1].Start)
		}
	}
}

func TestActivityDays_MidnightGap(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	days := model.ActivityDays(time.Date(2026, 9, 7, 15, 0, 0, 0, time.UTC), loc, 4)
	keys := []string{"2026-09-07", "2026-09-06", "2026-09-05", "2026-09-04"}
	for i, k := range keys {
		if days[i].Key != k {
			t.Fatalf("day %d = %s, want %s", i, days[i].Key, k)
		}
	}
	if want := time.Date(2026, 9, 6, 4, 0, 0, 0, time.UTC); !days[1].Start.Equal(want) {
		t.Fatalf("2026-09-06 starts at %s, want %s", days[1].Start, want)
	}
	if d := days[1].End.Sub(days[1].Start); d != 23*time.Hour {
		t.Fatalf("2026-09-06 lasts %s, want 23h", d)
	}
	checkActivityDays(t, days, loc)
}

func TestActivityDays_FallBack(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	days := model.ActivityDays(time.Date(2026, 11, 2, 15, 0, 0, 0, time.UTC), loc, 3)
	if days[1].Key != "2026-11-01" || !days[1].Start.Equal(time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("day 1 = %s from %s", days[1].Key, days[1].Start)
	}
	if d := days[1].End.Sub(days[1].Start); d != 25*time.Hour {
		t.Fatalf("2026-11-01 lasts %s, want 25h", d)
	}
	checkActivityDays(t, days, loc)
}

func TestActivityDays_WestOfUTC(t *testing.T) {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	days := model.ActivityDays(time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC), loc, 92)
	if days[0].Key != "2026-12-07" || !days[0].Start.Equal(time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("today = %s from %s", days[0].Key, days[0].Start)
	}
	if d := days[0].End.Sub(days[0].Start); d != 24*time.Hour {
		t.Fatalf("today lasts %s", d)
	}
	checkActivityDays(t, days, loc)
}
