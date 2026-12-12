package notification_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// fakeUsers stores settings per user; methods a test does not need panic
// through the embedded nil interface.
type fakeUsers struct {
	notification.UserFacts
	settings map[vo.Id]model.NotifySettings
	updates  int
	locs     map[vo.Id]*time.Location
	inactive map[vo.Id]bool
	owners   []vo.Id
	// reconcileLists counts the worker's reconcile passes.
	reconcileLists atomic.Int32
	gens           map[vo.Id]int64
	langs          map[vo.Id]string
	recipes        map[vo.Id]moneyfmt.Recipe
	// sessions maps a live session token id to its user.
	sessions map[vo.Id]vo.Id
	genErr   error
	// onLock runs inside LockRow, standing in for time spent waiting on it.
	onLock    func()
	readonly  map[vo.Id]bool
	noAccount map[vo.Id]bool
	// latestReminder answers a candidate's LatestReminderDate; nil = none.
	latestReminder func(vo.Id) string
	// candidateLists counts the reminder passes' candidate reads.
	candidateLists atomic.Int32
	// onUpdate runs inside UpdateNotifySettings with the caller's context.
	onUpdate func(ctx context.Context)
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{
		settings: map[vo.Id]model.NotifySettings{}, locs: map[vo.Id]*time.Location{}, inactive: map[vo.Id]bool{},
		gens: map[vo.Id]int64{}, langs: map[vo.Id]string{}, recipes: map[vo.Id]moneyfmt.Recipe{}, sessions: map[vo.Id]vo.Id{},
		readonly: map[vo.Id]bool{}, noAccount: map[vo.Id]bool{},
	}
}

func (f *fakeUsers) WriteAccess(_ context.Context, userID vo.Id, _ time.Time) (bool, error) {
	return !f.inactive[userID] && !f.readonly[userID], nil
}

func (f *fakeUsers) HasWritableAccount(_ context.Context, userID vo.Id) (bool, error) {
	return !f.noAccount[userID], nil
}

func (f *fakeUsers) ReminderCandidates(context.Context) ([]model.ReminderCandidate, error) {
	f.candidateLists.Add(1)
	var out []model.ReminderCandidate
	for id, s := range f.settings {
		if !s.Reminder || f.inactive[id] {
			continue
		}
		c := model.ReminderCandidate{UserID: id, Settings: s}
		if l, ok := f.locs[id]; ok {
			c.Timezone = l.String()
		}
		if f.latestReminder != nil {
			c.LatestReminderDate = f.latestReminder(id)
		}
		out = append(out, c)
	}
	return out, nil
}

func (f *fakeUsers) LockRow(context.Context, vo.Id) error {
	if f.onLock != nil {
		f.onLock()
	}
	return nil
}

func (f *fakeUsers) Generation(_ context.Context, userID vo.Id) (int64, error) {
	if f.genErr != nil {
		return 0, f.genErr
	}
	return f.gens[userID], nil
}

func (f *fakeUsers) Language(_ context.Context, userID vo.Id) (string, error) {
	return f.langs[userID], nil
}

func (f *fakeUsers) NumberFormat(_ context.Context, userID vo.Id) (moneyfmt.Recipe, bool, error) {
	r, ok := f.recipes[userID]
	return r, ok, nil
}

func (f *fakeUsers) PresenterIsLiveSession(_ context.Context, userID, tokenID vo.Id) (bool, error) {
	owner, ok := f.sessions[tokenID]
	return ok && owner.Equal(userID), nil
}

func (f *fakeUsers) Location(_ context.Context, userID vo.Id) (*time.Location, error) {
	if l, ok := f.locs[userID]; ok {
		return l, nil
	}
	return time.UTC, nil
}

func (f *fakeUsers) IsActive(_ context.Context, userID vo.Id) (bool, error) {
	return !f.inactive[userID], nil
}

func (f *fakeUsers) UsersToReconcile(context.Context) ([]vo.Id, error) {
	f.reconcileLists.Add(1)
	return f.owners, nil
}

func (f *fakeUsers) NotifySettings(_ context.Context, userID vo.Id) (model.NotifySettings, error) {
	s, ok := f.settings[userID]
	if !ok {
		return model.DefaultNotifySettings(), nil
	}
	return s, nil
}

func (f *fakeUsers) UpdateNotifySettings(ctx context.Context, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) (model.NotifySettings, model.NotifySettings, error) {
	if f.onUpdate != nil {
		f.onUpdate(ctx)
	}
	before, _ := f.NotifySettings(ctx, userID)
	after := apply(before)
	f.updates++
	f.settings[userID] = after
	return before, after, nil
}

// fakeTelegram serves the Telegram destination and challenge of each user
// from maps; methods a test does not need panic through the embedded nil
// interface.
type fakeTelegram struct {
	notification.DestinationRepository
	links    map[vo.Id]*tgLink
	pairings map[vo.Id]*tgPairing
}

func newFakeTelegram() *fakeTelegram {
	return &fakeTelegram{links: map[vo.Id]*tgLink{}, pairings: map[vo.Id]*tgPairing{}}
}

func (f *fakeTelegram) Destinations(_ context.Context, userID vo.Id, provider string) ([]model.Destination, error) {
	l := f.links[userID]
	if l == nil || provider != model.ProviderTelegram {
		return nil, nil
	}
	return []model.Destination{{ID: l.ID, UserID: l.UserID, Provider: provider, Address: str(l.ChatID),
		SenderInstanceID: str(l.BotID), DisplayName: l.DisplayName, ConnectedAt: l.ConnectedAt}}, nil
}

func (f *fakeTelegram) DestinationRefs(_ context.Context, userID vo.Id, providers []string) ([]notification.DestinationRef, error) {
	l := f.links[userID]
	if l == nil || !slices.Contains(providers, model.ProviderTelegram) {
		return nil, nil
	}
	return []notification.DestinationRef{{ID: l.ID, Provider: model.ProviderTelegram}}, nil
}

func (f *fakeTelegram) Verification(_ context.Context, userID vo.Id, provider string, stage model.VerificationStage) (*model.Verification, error) {
	p := f.pairings[userID]
	if p == nil || provider != model.ProviderTelegram || stage != model.VerificationChallenge {
		return nil, nil
	}
	return &model.Verification{ID: p.ID, UserID: p.UserID, Provider: provider, Stage: stage, Address: str(p.ChatID),
		SenderInstanceID: str(p.BotID), DisplayName: p.DisplayName, Attempts: p.Attempts, Generation: p.Generation, ExpiresAt: p.ExpiresAt}, nil
}

func (f *fakeTelegram) Cursor(context.Context, string, string) (int64, time.Time, error) {
	return 0, time.Time{}, nil
}

// fakeApps answers NotifyEligibility for one user and one client from elig
// (another pair is gone); methods a test does not need panic through the
// embedded nil interface.
type fakeApps struct {
	notification.AppFacts
	mu           sync.Mutex
	user, client vo.Id
	elig         model.AppNotifyEligibility
	reads        int
	// access and lockErr answer LockForNotify; locked records each call's
	// user, client and token ids.
	access  model.AppNotifyAccess
	lockErr error
	locked  [][3]vo.Id
	onLock  func()
	// dismissErr answers LockForDismiss; onDismissLock runs inside it.
	dismissErr    error
	onDismissLock func()
	// notifying answers NotifyingApps; notifyingLang records its language.
	notifying     []model.AppNotifyFacts
	notifyingLang string
}

func (f *fakeApps) LockForDismiss(context.Context, vo.Id, vo.Id) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onDismissLock != nil {
		f.onDismissLock()
	}
	return f.dismissErr
}

func (f *fakeApps) NotifyingApps(_ context.Context, _ vo.Id, lang string) ([]model.AppNotifyFacts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifyingLang = lang
	return f.notifying, nil
}

func (f *fakeApps) LockForNotify(_ context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locked = append(f.locked, [3]vo.Id{userID, clientID, tokenID})
	if f.onLock != nil {
		f.onLock()
	}
	if f.lockErr != nil {
		return model.AppNotifyAccess{}, f.lockErr
	}
	return f.access, nil
}

func (f *fakeApps) lockCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.locked)
}

func (f *fakeApps) NotifyEligibility(_ context.Context, userID, clientID vo.Id, _ string) (model.AppNotifyEligibility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if !userID.Equal(f.user) || !clientID.Equal(f.client) {
		return model.AppNotifyEligibility{State: model.AppNotifyGone}, nil
	}
	return f.elig, nil
}

func (f *fakeApps) set(e model.AppNotifyEligibility) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.elig = e
}
