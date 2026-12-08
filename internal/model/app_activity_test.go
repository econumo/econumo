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
