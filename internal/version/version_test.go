package version

import "testing"

func TestDefaultIsDev(t *testing.T) {
	if Version != "dev" {
		t.Fatalf("Version = %q, want %q (the unstamped default)", Version, "dev")
	}
}

func TestRefPrefersTheStampedCommit(t *testing.T) {
	old := Commit
	t.Cleanup(func() { Commit = old })
	Commit = "abc123"
	if got := Ref(); got != "abc123" {
		t.Fatalf("Ref() = %q, want %q", got, "abc123")
	}
}

func TestAnalyticsOnlyWhenStampedOn(t *testing.T) {
	old := Analytics
	t.Cleanup(func() { Analytics = old })
	for value, want := range map[string]bool{"": false, "off": false, "true": false, "on": true} {
		Analytics = value
		if got := AnalyticsEnabled(); got != want {
			t.Fatalf("Analytics=%q: AnalyticsEnabled() = %v, want %v", value, got, want)
		}
	}
}

func TestDesktopChannel(t *testing.T) {
	old := Channel
	t.Cleanup(func() { Channel = old })
	for stamp, want := range map[string]string{"": "direct", "direct": "direct", "bogus": "direct", "mas": "mas", "msstore": "msstore"} {
		Channel = stamp
		if got := DesktopChannel(); got != want {
			t.Fatalf("Channel=%q: DesktopChannel() = %q, want %q", stamp, got, want)
		}
		if store := StoreBuild(); store != (want != "direct") {
			t.Fatalf("Channel=%q: StoreBuild() = %v", stamp, store)
		}
	}
}
