package notification

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func TestLifetimeOf(t *testing.T) {
	s := NewService(Deps{})
	activated := time.Date(2026, 12, 5, 10, 5, 0, 0, time.UTC)

	low := &model.Notification{ID: vo.NewId(), Kind: model.NotificationKindLowBalance, ActivatedAt: &activated}
	if end, ok := s.lifetimeOf(low); !ok || !end.Equal(time.Date(2026, 12, 6, 10, 5, 0, 0, time.UTC)) {
		t.Fatalf("low balance lifetime = %s %v", end, ok)
	}
	if s.handlerOf(low) == nil {
		t.Fatal("low balance has no handler")
	}

	never := &model.Notification{ID: vo.NewId(), Kind: model.NotificationKindLowBalance}
	if _, ok := s.lifetimeOf(never); ok {
		t.Fatal("a never activated warning has a lifetime")
	}

	app := &model.Notification{ID: vo.NewId(), Kind: "app", ActivatedAt: &activated}
	if _, ok := s.lifetimeOf(app); ok {
		t.Fatal("an unhandled kind has a lifetime")
	}
	if s.handlerOf(app) != nil {
		t.Fatal("an unhandled kind has a handler")
	}

	if s.handlerOf(nil) != nil {
		t.Fatal("nil has a handler")
	}
	if _, ok := s.lifetimeOf(nil); ok {
		t.Fatal("nil has a lifetime")
	}
}

func TestUnhandledEnd(t *testing.T) {
	activated := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	seen := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

	if got := unhandledEnd(&model.Notification{Kind: "app", ActivatedAt: &activated, FirstSeenAt: seen}); !got.Equal(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("end from activation = %s", got)
	}
	// Not plantable in the database: the CHECK requires activated_at on an app row.
	if got := unhandledEnd(&model.Notification{Kind: "app", FirstSeenAt: seen}); !got.Equal(time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("end from first sight = %s", got)
	}
}

func TestUnhandledWarnDue(t *testing.T) {
	s := NewService(Deps{})
	t0 := time.Date(2026, 12, 5, 10, 6, 0, 0, time.UTC)
	for i, c := range []struct {
		kind model.NotificationKind
		at   time.Time
		want bool
	}{
		{"app", t0, true},
		{"app", t0.Add(59 * time.Second), false},
		{"other", t0.Add(59 * time.Second), true},
		{"app", t0.Add(60 * time.Second), true},
		{"app", t0.Add(61 * time.Second), false},
	} {
		if got := s.unhandledWarnDue(c.kind, c.at); got != c.want {
			t.Fatalf("step %d (%s at %s) = %v, want %v", i, c.kind, c.at, got, c.want)
		}
	}
}

func TestVerdict_ZeroValueIsNoAction(t *testing.T) {
	zero := verdict{}.action
	for _, a := range []verdictAction{verdictSend, verdictSkip, verdictWait} {
		if zero == a {
			t.Fatalf("zero verdict equals action %d", a)
		}
	}
}
