package server_test

import (
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/fixture"
)

func (e *onbEnv) setOnboarding(value string) {
	e.exec(`UPDATE users_options SET value = ? WHERE user_id = ? AND name = 'onboarding'`, value, e.user)
}

func (e *onbEnv) reminderOn() bool {
	return e.count(`SELECT COUNT(*) FROM users_options WHERE user_id = ? AND name = 'notify_reminder' AND value = '1'`, e.user) == 1
}

func (e *onbEnv) setStep(state string) {
	e.t.Helper()
	status, data := e.post("/api/v1/onboarding/set-notifications-step", map[string]any{"state": state})
	if status != 200 {
		e.t.Fatalf("set-notifications-step %s: %d %v", state, status, data)
	}
	if user, _ := data["user"].(map[string]any); user["id"] != e.user {
		e.t.Fatalf("set-notifications-step %s answered %v", state, data)
	}
}

func (e *onbEnv) turnOn(key string) (int, map[string]any) {
	e.t.Helper()
	return e.postKey("/api/v1/onboarding/turn-on-reminder", key, nil)
}

func TestSetNotificationsStep_HandoffOnlyFromAbsent(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.setOnboarding("categories")
	e.setStep("handoff")
	if got := e.onboarding(); got != "categories,~notifications" {
		t.Fatalf("onboarding = %q", got)
	}
	e.setStep("skipped")
	e.setStep("handoff")
	if got := e.onboarding(); got != "categories,!notifications" {
		t.Fatalf("a hand-off replaced a skip: %q", got)
	}
}

func TestSetNotificationsStep_SkipNotOverDone(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.setStep("done")
	e.setStep("skipped")
	if got := e.onboarding(); got != "notifications" {
		t.Fatalf("a skip replaced done: %q", got)
	}
	if status, data := e.post("/api/v1/onboarding/set-notifications-step", map[string]any{"state": "later"}); status != 400 {
		t.Fatalf("bad state %d: %v", status, data)
	}
}

func TestSetNotificationsStep_DoneKeepsReminderOff(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.setStep("handoff")
	if status, data := e.post("/api/v1/notification/update-reminder", map[string]any{"reminder": false}); status != 200 {
		t.Fatalf("update-reminder %d: %v", status, data)
	}
	e.setStep("done")
	if e.reminderOn() || e.onboarding() != "notifications" {
		t.Fatalf("reminder on %v, onboarding %q", e.reminderOn(), e.onboarding())
	}
}

// A skip on one device stands against a stale save from another and a late
// turn-on: the reminder is never switched on behind the user's answer.
func TestSkipThenStaleSaveThenTurnOn(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.setStep("skipped")
	if status, data := e.post("/api/v1/user/update-onboarding", map[string]any{"value": "categories"}); status != 200 {
		t.Fatalf("update-onboarding %d: %v", status, data)
	}
	if got := e.onboarding(); got != "categories,!notifications" {
		t.Fatalf("stale save: onboarding = %q", got)
	}
	status, data := e.turnOn(fixture.NewID())
	if status != 200 || data["turnedOn"] != false {
		t.Fatalf("turn-on %d: %v", status, data)
	}
	if e.reminderOn() || e.onboarding() != "categories,!notifications" {
		t.Fatalf("reminder on %v, onboarding %q", e.reminderOn(), e.onboarding())
	}
}

// The Categories step's own write keeps the notifications entry a phone wrote.
func TestStaleSaveCategoriesKeepsNotificationsEntry(t *testing.T) {
	for state, want := range map[string]string{"skipped": "!notifications", "handoff": "~notifications"} {
		t.Run(state, func(t *testing.T) {
			e := newOnbEnv(t, stepNow)
			e.setStep(state)
			if status, data := e.post("/api/v1/onboarding/save-categories", categoriesBody()); status != 200 {
				t.Fatalf("save-categories %d: %v", status, data)
			}
			if got := e.onboarding(); got != want+",categories" {
				t.Fatalf("onboarding = %q", got)
			}
			status, data := e.turnOn(fixture.NewID())
			if state == "skipped" && (status != 200 || data["turnedOn"] != false || e.reminderOn()) {
				t.Fatalf("turn-on over a skip %d: %v", status, data)
			}
			if state == "handoff" && (status != 200 || data["turnedOn"] != true || e.onboarding() != "notifications,categories") {
				t.Fatalf("turn-on over a hand-off %d: %v, onboarding %q", status, data, e.onboarding())
			}
		})
	}
}

func TestTurnOnReminder_OpenStep(t *testing.T) {
	for _, stored := range []string{"started", "categories,~notifications"} {
		t.Run(stored, func(t *testing.T) {
			e := newOnbEnv(t, stepNow)
			e.setOnboarding(stored)
			status, data := e.turnOn(fixture.NewID())
			if status != 200 || data["turnedOn"] != true {
				t.Fatalf("turn-on %d: %v", status, data)
			}
			want := "notifications"
			if stored != "started" {
				want = "categories,notifications"
			}
			if !e.reminderOn() || e.onboarding() != want {
				t.Fatalf("reminder on %v, onboarding %q", e.reminderOn(), e.onboarding())
			}
			user, _ := data["user"].(map[string]any)
			if user["id"] != e.user {
				t.Fatalf("user = %v", data)
			}
		})
	}
}

func TestTurnOnReminder_ReplayChangesNothing(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	key := fixture.NewID()
	if status, data := e.turnOn(key); status != 200 || data["turnedOn"] != true {
		t.Fatalf("turn-on %d: %v", status, data)
	}
	status, data := e.turnOn(key)
	wantStepReplay(t, status, data)
	if status, data := e.post("/api/v1/notification/update-reminder", map[string]any{"reminder": false}); status != 200 {
		t.Fatalf("update-reminder %d: %v", status, data)
	}
	status, data = e.turnOn(fixture.NewID())
	if status != 200 || data["turnedOn"] != false || e.reminderOn() || e.onboarding() != "notifications" {
		t.Fatalf("turn-on after done %d: %v, reminder %v, onboarding %q", status, data, e.reminderOn(), e.onboarding())
	}
}

func TestLateHandoffAfterCompletion_WritesNothing(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	if status, data := e.post("/api/v1/user/complete-onboarding", nil); status != 200 {
		t.Fatalf("complete %d: %v", status, data)
	}
	e.setStep("handoff")
	e.setStep("done")
	status, data := e.turnOn(fixture.NewID())
	if status != 200 || data["turnedOn"] != false || e.reminderOn() || e.onboarding() != model.OnboardingCompleted {
		t.Fatalf("turn-on %d: %v, reminder %v, onboarding %q", status, data, e.reminderOn(), e.onboarding())
	}
	e.exec(`DELETE FROM users_options WHERE user_id = ? AND name = 'onboarding'`, e.user)
	e.setStep("handoff")
	if n := e.count(`SELECT COUNT(*) FROM users_options WHERE user_id = ? AND name = 'onboarding'`, e.user); n != 0 {
		t.Fatal("a hand-off wrote an absent onboarding option")
	}
	if status, data := e.turnOn(fixture.NewID()); status != 200 || data["turnedOn"] != false || e.reminderOn() {
		t.Fatalf("turn-on without the option %d: %v", status, data)
	}
}

func TestCompleteOnboarding_SkipHandoffOverPendingHandoff(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.setStep("handoff")
	if status, data := e.post("/api/v1/user/complete-onboarding", nil); status != 400 || data["message"] == "" {
		t.Fatalf("complete %d: %v", status, data)
	}
	if got := e.onboarding(); got != "~notifications" {
		t.Fatalf("a refusal wrote %q", got)
	}
	if status, data := e.post("/api/v1/user/complete-onboarding", map[string]any{"skipHandoff": true}); status != 200 {
		t.Fatalf("complete %d: %v", status, data)
	}
	if got := e.onboarding(); got != model.OnboardingCompleted {
		t.Fatalf("onboarding = %q", got)
	}
}

func (e *onbEnv) finishImport(key string, accountIDs ...string) (int, map[string]any) {
	e.t.Helper()
	if accountIDs == nil {
		accountIDs = []string{}
	}
	return e.postKey("/api/v1/onboarding/finish-import", key, map[string]any{"accountIds": accountIDs})
}

func (e *onbEnv) visibleAccount(name string) string {
	e.t.Helper()
	id := e.f.Account(fixture.Account{UserID: e.user, Name: name, CurrencyID: e.eur, Icon: "wallet"})
	return id
}

// Each import's own accounts join the budget; an account the user made in
// between stays out, and only the first call creates the budget and asks the
// savings question.
func TestFinishImport_OnlyGivenAccounts(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	first := e.visibleAccount("Girokonto")
	status, data := e.finishImport(fixture.NewID(), first)
	if status != 200 {
		t.Fatalf("first %d: %v", status, data)
	}
	budget, _ := data["budgetId"].(string)
	if budget == "" || !e.member(budget, first) || e.onboarding() != "import" {
		t.Fatalf("first: budget %q, onboarding %q", budget, e.onboarding())
	}
	unrelated := e.visibleAccount("Bar")
	second := e.visibleAccount("Kreditkarte")
	key := fixture.NewID()
	status, data = e.finishImport(key, second)
	if status != 200 || data["budgetId"] != budget {
		t.Fatalf("second %d: %v", status, data)
	}
	status, data = e.finishImport(key, second)
	wantStepReplay(t, status, data)
	if !e.member(budget, second) || e.member(budget, unrelated) {
		t.Fatalf("members: second %v, unrelated %v", e.member(budget, second), e.member(budget, unrelated))
	}
	if e.budgetCount() != 1 || len(e.dec.of("savings")) != 1 || e.onboarding() != "import" {
		t.Fatalf("budgets %d, savings requests %d, onboarding %q", e.budgetCount(), len(e.dec.of("savings")), e.onboarding())
	}
}

func TestFinishImport_IgnoresHiddenAndForeign(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	budget := e.f.Budget(fixture.Budget{UserID: e.user})
	hiddenFolder := e.f.Folder(fixture.Folder{UserID: e.user, Name: "Old", Hidden: true})
	hidden := e.visibleAccount("Versteck")
	e.f.AccountInFolder(hiddenFolder, hidden)
	other := e.f.User(fixture.User{Email: "other@example.test"})
	foreign := e.f.Account(fixture.Account{UserID: other, Name: "Theirs", CurrencyID: e.eur, Icon: "wallet"})
	e.f.AccountAccess(foreign, e.user, 1)
	deleted := e.f.Account(fixture.Account{UserID: e.user, Name: "Gone", CurrencyID: e.eur, Icon: "wallet", Deleted: true})
	own := e.visibleAccount("Girokonto")
	status, data := e.finishImport(fixture.NewID(), hidden, foreign, deleted, fixture.NewID(), own, own)
	if status != 200 || data["budgetId"] != budget {
		t.Fatalf("status %d: %v", status, data)
	}
	if !e.member(budget, own) || e.member(budget, hidden) || e.member(budget, foreign) || e.member(budget, deleted) {
		t.Fatal("only the caller's own visible live account joins")
	}
	if status, data := e.finishImport("", "not-a-uuid"); status != 400 {
		t.Fatalf("bad id %d: %v", status, data)
	}
}

func TestFinishImport_ManyAccounts(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	budget := e.f.Budget(fixture.Budget{UserID: e.user})
	ids := make([]string, 150)
	for i := range ids {
		ids[i] = e.f.Account(fixture.Account{UserID: e.user, Name: "Konto", CurrencyID: e.eur, Icon: "wallet"})
	}
	if status, data := e.finishImport(fixture.NewID(), ids...); status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_accounts WHERE budget_id = ?`, budget); n != 150 {
		t.Fatalf("members = %d", n)
	}
}

func TestFinishImport_ReadOnlyBudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	other := e.f.User(fixture.User{Email: "other@example.test"})
	budget := e.f.Budget(fixture.Budget{UserID: other})
	e.f.BudgetAccess(budget, e.user, int(model.BudgetRoleGuest), true)
	own := e.visibleAccount("Girokonto")
	status, data := e.finishImport(fixture.NewID(), own)
	if status != 200 || data["budgetId"] != budget {
		t.Fatalf("status %d: %v", status, data)
	}
	if e.member(budget, own) || e.budgetCount() != 0 {
		t.Fatal("a read-only budget took an account, or a budget was created")
	}
}

func TestFinishImport_AfterCompletion_WritesNothing(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	budget := e.f.Budget(fixture.Budget{UserID: e.user})
	if status, data := e.post("/api/v1/user/complete-onboarding", nil); status != 200 {
		t.Fatalf("complete %d: %v", status, data)
	}
	own := e.visibleAccount("Girokonto")
	status, data := e.finishImport(fixture.NewID(), own)
	if status != 200 || data["budgetId"] != budget {
		t.Fatalf("status %d: %v", status, data)
	}
	if e.member(budget, own) || e.onboarding() != model.OnboardingCompleted || e.dec.calls() != 0 {
		t.Fatal("finish-import wrote after completion")
	}
}
