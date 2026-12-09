package admin

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
)

type stubMarketing struct {
	rows []model.AdminMarketingUserRecord
}

func (s stubMarketing) ListMarketingUsers(context.Context, string, int) ([]model.AdminMarketingUserRecord, error) {
	return s.rows, nil
}

func TestMarketingUsersCollapsesAgainstTheClock(t *testing.T) {
	later := now.Add(time.Second)
	rows := []model.AdminMarketingUserRecord{
		{ID: "1", AccessLevel: model.AccessLevelFull, AccessUntil: &now, Onboarding: model.OnboardingStarted},
		{ID: "2", AccessLevel: model.AccessLevelFull, AccessUntil: &later, Onboarding: model.OnboardingCompleted, LastActiveAt: &now},
		{ID: "3", AccessLevel: model.AccessLevelReadonly, Onboarding: ""},
	}
	svc := NewService(nil, nil, nil, stubMarketing{rows: rows}, nil, noDeletions{}, testClock{})
	got, err := svc.MarketingUsers(context.Background(), "", 500)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ level, onboarding, lastActive string }{
		{"readonly", "in_progress", ""},
		{"full", "completed", "2026-07-20 12:00:00"},
		{"readonly", "", ""},
	}
	for i, w := range want {
		if got[i].AccessLevel != w.level || got[i].Onboarding != w.onboarding || got[i].LastActiveAt != w.lastActive {
			t.Errorf("row %d = %+v, want %+v", i, got[i], w)
		}
	}
}
