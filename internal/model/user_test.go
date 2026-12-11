package model

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

func mustID(t *testing.T, s string) vo.Id {
	t.Helper()
	v, err := vo.ParseId(s)
	if err != nil {
		t.Fatalf("parse id %q: %v", s, err)
	}
	return v
}

var (
	tu0 = time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	tu1 = time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)
	tu2 = time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
)

// seqIDs returns a NextIdentity-style generator over a fixed list of uuids.
func seqIDs(t *testing.T, uuids ...string) func() vo.Id {
	t.Helper()
	i := 0
	return func() vo.Id {
		if i >= len(uuids) {
			t.Fatalf("ran out of seeded ids (asked for #%d)", i+1)
		}
		id := mustID(t, uuids[i])
		i++
		return id
	}
}

func newUser(t *testing.T) *User {
	return NewUser(
		mustID(t, "11111111-1111-1111-1111-111111111111"),
		"encrypted-email", "Alice", "https://avatar/x",
		"password-hash", "salt-hex", tu0)
}

// seeded builds a user with the four default options seeded.
func seeded(t *testing.T) *User {
	u := newUser(t)
	u.SeedDefaultOptions(seqIDs(t,
		"aaaaaaaa-0000-0000-0000-000000000001",
		"aaaaaaaa-0000-0000-0000-000000000002",
		"aaaaaaaa-0000-0000-0000-000000000003",
		"aaaaaaaa-0000-0000-0000-000000000004",
	), tu0)
	return u
}

func TestNewUser_Getters(t *testing.T) {
	u := newUser(t)
	if u.Email != "encrypted-email" {
		t.Errorf("Email()=%q", u.Email)
	}
	if u.Name != "Alice" {
		t.Errorf("Name()=%q", u.Name)
	}
	if u.Avatar != "https://avatar/x" {
		t.Errorf("Avatar()=%q", u.Avatar)
	}
	if u.Password != "password-hash" {
		t.Errorf("Password()=%q", u.Password)
	}
	if u.Salt != "salt-hex" {
		t.Errorf("Salt()=%q", u.Salt)
	}
	if u.Algorithm != AlgorithmArgon2id {
		t.Errorf("Algorithm()=%q, want %q", u.Algorithm, AlgorithmArgon2id)
	}
	if !u.IsActive {
		t.Error("new user must be active")
	}
	if !u.CreatedAt.Equal(tu0) || !u.UpdatedAt.Equal(tu0) {
		t.Errorf("timestamps: %v / %v", u.CreatedAt, u.UpdatedAt)
	}
}

func TestUser_StructLiteral_RoundTrip(t *testing.T) {
	id := mustID(t, "11111111-1111-1111-1111-111111111111")
	opt := NewUserOption(mustID(t, "aaaaaaaa-0000-0000-0000-000000000001"), OptionBudget, strPtr("b-1"), tu0)
	u := &User{ID: id, Email: "email", Name: "Bob", Avatar: "avatar", Password: "pw",
		Salt: "salt", IsActive: false, CreatedAt: tu0, UpdatedAt: tu1, Options: []UserOption{opt}}
	if !u.ID.Equal(id) || u.Name != "Bob" || u.IsActive {
		t.Fatal("scalar fields did not round-trip")
	}
	if !u.CreatedAt.Equal(tu0) || !u.UpdatedAt.Equal(tu1) {
		t.Errorf("timestamps: %v / %v", u.CreatedAt, u.UpdatedAt)
	}
	if len(u.Options) != 1 {
		t.Fatalf("options len=%d want 1", len(u.Options))
	}
}

func TestUser_DefaultsWhenNoOptions(t *testing.T) {
	u := newUser(t) // no options seeded
	if u.ReportPeriod() != DefaultReportPeriod {
		t.Errorf("ReportPeriod()=%q want %q", u.ReportPeriod(), DefaultReportPeriod)
	}
	if u.Option(OptionCurrency) != nil {
		t.Error("Option on a user with no options should be nil")
	}
}

func TestUser_SeedDefaultOptions(t *testing.T) {
	u := seeded(t)
	opts := u.Options
	if len(opts) != 4 {
		t.Fatalf("seeded option count=%d want 4", len(opts))
	}
	// Order must match persistedOptions / the registration seed order.
	wantNames := []string{OptionCurrency, OptionReportPeriod, OptionBudget, OptionOnboarding}
	for i, n := range wantNames {
		if opts[i].Name != n {
			t.Errorf("option[%d].Name()=%q want %q", i, opts[i].Name, n)
		}
		if !opts[i].CreatedAt.Equal(tu0) {
			t.Errorf("option[%d] createdAt=%v want %v", i, opts[i].CreatedAt, tu0)
		}
	}
	// Default values. The currency option seeds EMPTY: it stores a currency
	// ID and the registration service fills the resolved default.
	if c := u.Option(OptionCurrency); c == nil || c.Value != nil {
		t.Errorf("currency default wrong (want nil value): %+v", c)
	}
	if rp := u.Option(OptionReportPeriod); rp == nil || rp.Value == nil || *rp.Value != DefaultReportPeriod {
		t.Errorf("report_period default wrong: %+v", rp)
	}
	if b := u.Option(OptionBudget); b == nil || b.Value != nil {
		t.Errorf("budget default should be nil value: %+v", b)
	}
	if ob := u.Option(OptionOnboarding); ob == nil || ob.Value == nil || *ob.Value != OnboardingStarted {
		t.Errorf("onboarding default wrong: %+v", ob)
	}
	// The currency option seeds EMPTY (an id slot; the registration service
	// fills the resolved default) — surfaced helpers reflect the others.
	if o := u.Option(OptionCurrency); o == nil || o.Value != nil {
		t.Errorf("currency option must seed with a nil value, got %+v", o)
	}
	if u.ReportPeriod() != DefaultReportPeriod {
		t.Errorf("ReportPeriod()=%q", u.ReportPeriod())
	}
}

func TestUser_SeedDefaultOptions_Idempotent(t *testing.T) {
	u := seeded(t)
	// Re-seed: must reset to exactly four (truncate-then-append), not duplicate.
	u.SeedDefaultOptions(seqIDs(t,
		"bbbbbbbb-0000-0000-0000-000000000001",
		"bbbbbbbb-0000-0000-0000-000000000002",
		"bbbbbbbb-0000-0000-0000-000000000003",
		"bbbbbbbb-0000-0000-0000-000000000004",
	), tu1)
	if len(u.Options) != 4 {
		t.Fatalf("re-seed option count=%d want 4", len(u.Options))
	}
}

func TestUser_UpdateName(t *testing.T) {
	u := newUser(t)
	u.UpdateName("Carol", tu1)
	if u.Name != "Carol" || !u.UpdatedAt.Equal(tu1) {
		t.Fatalf("UpdateName: %q / %v", u.Name, u.UpdatedAt)
	}
}

func TestUser_UpdatePassword(t *testing.T) {
	u := newUser(t)
	u.UpdatePassword("new-hash", AlgorithmArgon2id, tu1)
	if u.Password != "new-hash" || u.Algorithm != AlgorithmArgon2id || !u.UpdatedAt.Equal(tu1) {
		t.Fatalf("UpdatePassword: %q / %q / %v", u.Password, u.Algorithm, u.UpdatedAt)
	}
}

func TestUser_UpdateEmail(t *testing.T) {
	u := newUser(t)
	avatarBefore := u.Avatar
	u.UpdateEmail("new-cipher", tu1)
	if u.Email != "new-cipher" {
		t.Fatalf("UpdateEmail email: %q", u.Email)
	}
	if u.Avatar != avatarBefore {
		t.Errorf("UpdateEmail must not change Avatar: got %q want %q", u.Avatar, avatarBefore)
	}
	if !u.UpdatedAt.Equal(tu1) {
		t.Errorf("UpdateEmail updatedAt=%v want %v", u.UpdatedAt, tu1)
	}
}

func TestUser_UpdateCurrency(t *testing.T) {
	u := seeded(t)
	u.UpdateCurrency("cur-eur-id", tu1)
	if o := u.Option(OptionCurrency); o == nil || o.Value == nil || *o.Value != "cur-eur-id" {
		t.Fatalf("currency option = %+v, want the stored id", o)
	}
	o := u.Option(OptionCurrency)
	if !o.UpdatedAt.Equal(tu1) {
		t.Errorf("currency option updatedAt=%v want %v", o.UpdatedAt, tu1)
	}
	// Setting the same value again must not bump the option's updatedAt.
	u.UpdateCurrency("cur-eur-id", tu2)
	if !u.Option(OptionCurrency).UpdatedAt.Equal(tu1) {
		t.Error("setting same currency bumped option updatedAt")
	}
}

func TestUser_UpdateCurrency_NoOptionIsNoop(t *testing.T) {
	u := newUser(t) // no options
	u.UpdateCurrency("cur-eur-id", tu1)
	if u.Option(OptionCurrency) != nil {
		t.Error("UpdateCurrency must not create an option when none exists")
	}
}

func TestUser_UpdateBudget(t *testing.T) {
	u := seeded(t)
	u.UpdateBudget("budget-id-123", tu1)
	o := u.Option(OptionBudget)
	if o == nil || o.Value == nil || *o.Value != "budget-id-123" {
		t.Fatalf("budget option: %+v", o)
	}
	if !o.UpdatedAt.Equal(tu1) {
		t.Errorf("budget option updatedAt=%v want %v", o.UpdatedAt, tu1)
	}
}

func TestUser_CompleteOnboarding(t *testing.T) {
	u := seeded(t)
	u.CompleteOnboarding(tu1)
	o := u.Option(OptionOnboarding)
	if o == nil || o.Value == nil || *o.Value != OnboardingCompleted {
		t.Fatalf("onboarding option: %+v", o)
	}
	if !o.UpdatedAt.Equal(tu1) {
		t.Errorf("onboarding option updatedAt=%v want %v", o.UpdatedAt, tu1)
	}
	// Re-completing is a no-op for updatedAt.
	u.CompleteOnboarding(tu2)
	if !u.Option(OptionOnboarding).UpdatedAt.Equal(tu1) {
		t.Error("re-completing onboarding bumped updatedAt")
	}
}

// TestUser_UpdateReportPeriod writes the period into the report_period option
// and leaves the currency option untouched.
func TestUser_UpdateReportPeriod(t *testing.T) {
	u := seeded(t)
	u.UpdateReportPeriod("weekly", tu1)

	// The report_period option holds the new value.
	rp := u.Option(OptionReportPeriod)
	if rp == nil || rp.Value == nil || *rp.Value != "weekly" {
		t.Fatalf("expected report_period option 'weekly', got %+v", rp)
	}
	// The currency option is untouched at its seeded default (nil value).
	cur := u.Option(OptionCurrency)
	if cur == nil || cur.Value != nil {
		t.Fatalf("currency option should be untouched (nil value), got %+v", cur)
	}
	// ReportPeriod() reads the updated report_period option.
	if u.ReportPeriod() != "weekly" {
		t.Errorf("ReportPeriod()=%q want %q", u.ReportPeriod(), "weekly")
	}
}

func TestUserOption_Accessors_AndReconstitute(t *testing.T) {
	id := mustID(t, "aaaaaaaa-0000-0000-0000-000000000001")
	o := ReconstituteUserOption(id, OptionBudget, strPtr("b-9"), tu0, tu1)
	if !o.ID.Equal(id) {
		t.Errorf("Id()=%v want %v", o.ID, id)
	}
	if o.Name != OptionBudget {
		t.Errorf("Name()=%q", o.Name)
	}
	if o.Value == nil || *o.Value != "b-9" {
		t.Errorf("Value()=%v want b-9", o.Value)
	}
	if !o.CreatedAt.Equal(tu0) || !o.UpdatedAt.Equal(tu1) {
		t.Errorf("timestamps: %v / %v", o.CreatedAt, o.UpdatedAt)
	}
}

func TestUserOption_setValue_NilTransitions(t *testing.T) {
	now := tu0
	// nil -> nil is a no-op (no bump).
	o := NewUserOption(mustID(t, "aaaaaaaa-0000-0000-0000-000000000001"), OptionBudget, nil, now)
	o.setValue(nil, tu1)
	if !o.UpdatedAt.Equal(tu0) {
		t.Error("nil->nil bumped updatedAt")
	}
	// nil -> value bumps.
	o.setValue(strPtr("x"), tu1)
	if o.Value == nil || *o.Value != "x" || !o.UpdatedAt.Equal(tu1) {
		t.Fatalf("nil->value: %v / %v", o.Value, o.UpdatedAt)
	}
	// same value -> no bump.
	o.setValue(strPtr("x"), tu2)
	if !o.UpdatedAt.Equal(tu1) {
		t.Error("same value bumped updatedAt")
	}
	// value -> nil bumps.
	o.setValue(nil, tu2)
	if o.Value != nil || !o.UpdatedAt.Equal(tu2) {
		t.Fatalf("value->nil: %v / %v", o.Value, o.UpdatedAt)
	}
}

func TestEqualStrPtr(t *testing.T) {
	a, b := "x", "x"
	c := "y"
	cases := []struct {
		name string
		l, r *string
		want bool
	}{
		{"both nil", nil, nil, true},
		{"left nil", nil, &a, false},
		{"right nil", &a, nil, false},
		{"equal", &a, &b, true},
		{"differ", &a, &c, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := equalStrPtr(tc.l, tc.r); got != tc.want {
				t.Errorf("equalStrPtr=%v want %v", got, tc.want)
			}
		})
	}
}

func TestAnalyticsOption(t *testing.T) {
	now := time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)
	u := &User{}

	if !u.AnalyticsEnabled() {
		t.Fatal("absent option must read as enabled")
	}

	// Missing row: SetAnalytics appends one, so users predating the option work.
	u.SetAnalytics(false, vo.NewId(), now)
	if len(u.Options) != 1 || u.Options[0].Name != OptionAnalytics {
		t.Fatalf("options = %+v, want one analytics row", u.Options)
	}
	if got := *u.Options[0].Value; got != "0" {
		t.Fatalf("value = %q, want \"0\"", got)
	}
	if u.AnalyticsEnabled() {
		t.Fatal("AnalyticsEnabled = true after opting out")
	}

	// Existing row: updated in place, no second row, no new id.
	id := u.Options[0].ID
	later := now.Add(time.Hour)
	u.SetAnalytics(true, vo.NewId(), later)
	if len(u.Options) != 1 {
		t.Fatalf("options = %d, want 1", len(u.Options))
	}
	if u.Options[0].ID != id {
		t.Fatal("existing option id was replaced")
	}
	if !u.AnalyticsEnabled() {
		t.Fatal("AnalyticsEnabled = false after opting in")
	}
	if !u.Options[0].UpdatedAt.Equal(later) {
		t.Fatalf("UpdatedAt = %v, want %v", u.Options[0].UpdatedAt, later)
	}
}

func TestLastSeenVersionOption(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	u := &User{}

	u.SetLastSeenVersion("v1.5.0", vo.NewId(), now)
	if len(u.Options) != 1 || u.Options[0].Name != OptionLastSeenVersion || *u.Options[0].Value != "v1.5.0" {
		t.Fatalf("options = %+v, want one last_seen_version row", u.Options)
	}

	id := u.Options[0].ID
	u.SetLastSeenVersion("v1.10.0", vo.NewId(), now.Add(time.Hour))
	if len(u.Options) != 1 || u.Options[0].ID != id || *u.Options[0].Value != "v1.10.0" {
		t.Fatalf("options = %+v, want the existing row updated in place", u.Options)
	}

	// An older release (a stale tab) never lowers the marker.
	u.SetLastSeenVersion("v1.9.5", vo.NewId(), now.Add(2*time.Hour))
	if *u.Options[0].Value != "v1.10.0" {
		t.Fatalf("value = %q, want v1.10.0 kept", *u.Options[0].Value)
	}
}

func TestIsReleaseVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v1.6.0": true, "v10.20.30": true,
		"dev": false, "": false, "1.6.0": false, "v1.6": false, "v1.6.0-rc1": false, "v1.6.0 ": false,
		"v1234567890.0.0": false,
	} {
		if got := IsReleaseVersion(v); got != want {
			t.Errorf("IsReleaseVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestOptionConstants_Pinned(t *testing.T) {
	// These names + defaults are part of the wire/storage contract.
	pins := map[string]string{
		OptionCurrency:      "currency",
		OptionCurrencyID:    "currency_id",
		OptionReportPeriod:  "report_period",
		OptionBudget:        "budget",
		OptionOnboarding:    "onboarding",
		DefaultCurrency:     "USD",
		DefaultReportPeriod: "monthly",
		OnboardingStarted:   "started",
		OnboardingCompleted: "completed",
	}
	for got, want := range pins {
		if got != want {
			t.Errorf("constant drifted: got %q want %q", got, want)
		}
	}
}

func TestSetOnboardingProgress(t *testing.T) {
	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	started := OnboardingStarted
	u := &User{Options: []UserOption{NewUserOption(vo.NewId(), OptionOnboarding, &started, now)}}

	later := now.Add(time.Hour)
	if !u.SetOnboardingProgress("plan,!import", later) {
		t.Fatal("in-progress onboarding must accept progress")
	}
	if got := *u.Option(OptionOnboarding).Value; got != "plan,!import" {
		t.Fatalf("value = %q", got)
	}
	if !u.Option(OptionOnboarding).UpdatedAt.Equal(later) {
		t.Fatalf("UpdatedAt not bumped")
	}
	if u.SetOnboardingProgress(OnboardingCompleted, later) {
		t.Fatal("completed must not be written through progress")
	}

	u.CompleteOnboarding(later)
	if u.SetOnboardingProgress("plan", later.Add(time.Hour)) {
		t.Fatal("completed onboarding must stay completed")
	}
	if got := *u.Option(OptionOnboarding).Value; got != OnboardingCompleted {
		t.Fatalf("value = %q, want completed", got)
	}

	// a stale client write cannot reopen a step the server marked done
	marked := "!import,categories,accounts"
	m := &User{Options: []UserOption{NewUserOption(vo.NewId(), OptionOnboarding, &marked, now)}}
	m.SetOnboardingProgress("!import,!categories,!plan", later)
	if got := *m.Option(OptionOnboarding).Value; got != "!import,!plan,categories,accounts" {
		t.Fatalf("value = %q", got)
	}
	m.SetOnboardingProgress(OnboardingStarted, later)
	if got := *m.Option(OptionOnboarding).Value; got != "categories,accounts" {
		t.Fatalf("value = %q", got)
	}
	m.SetOnboardingProgress("apple_wallet", later)
	if got := *m.Option(OptionOnboarding).Value; got != "apple_wallet,categories,accounts" {
		t.Fatalf("value = %q", got)
	}

	none := &User{}
	if none.SetOnboardingProgress("plan", now) || len(none.Options) != 0 {
		t.Fatal("a user without the option must be left alone")
	}
}

func TestAIOption(t *testing.T) {
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	u := &User{}
	if !u.AIEnabled() {
		t.Fatal("absent option must read as enabled")
	}
	u.SetAI(false, vo.NewId(), now)
	if len(u.Options) != 1 || u.Options[0].Name != OptionAI || *u.Options[0].Value != "0" || u.AIEnabled() {
		t.Fatalf("options = %+v after opting out", u.Options)
	}
	id := u.Options[0].ID
	u.SetAI(true, vo.NewId(), now.Add(time.Hour))
	if len(u.Options) != 1 || u.Options[0].ID != id || *u.Options[0].Value != "1" || !u.AIEnabled() {
		t.Fatalf("options = %+v after opting in", u.Options)
	}
}

func TestUserAISuggestionsDefaultOn(t *testing.T) {
	now := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	u := &User{}
	if !u.AISuggestRules() || !u.AISuggestFill() || !u.AISuggestIcons() || !u.AIImportFiles() {
		t.Fatal("absent options must read as on")
	}
	off, empty := "0", ""
	u.Options = append(u.Options, NewUserOption(vo.NewId(), OptionAISuggestRules, &off, now), NewUserOption(vo.NewId(), OptionAISuggestFill, &empty, now))
	if u.AISuggestRules() || !u.AISuggestFill() {
		t.Fatalf("rules=%v fill=%v", u.AISuggestRules(), u.AISuggestFill())
	}
	u.SetAISuggestions(true, false, false, false, vo.NewId, now.Add(time.Hour))
	if len(u.Options) != 4 || !u.AISuggestRules() || u.AISuggestFill() || u.AISuggestIcons() || u.AIImportFiles() {
		t.Fatalf("options = %+v", u.Options)
	}
	u.SetAISuggestions(true, false, true, true, vo.NewId, now.Add(2*time.Hour))
	if len(u.Options) != 4 || !u.AISuggestIcons() || !u.AIImportFiles() {
		t.Fatalf("options = %+v", u.Options)
	}
}

func TestUser_NotifySettings_DefaultsWhenAbsent(t *testing.T) {
	u := &User{}
	if got := u.NotifySettings(); got != DefaultNotifySettings() {
		t.Fatalf("got %+v, want %+v", got, DefaultNotifySettings())
	}
	if d := DefaultNotifySettings(); !d.LowBalance || !d.Inbox || d.From != 9 || d.To != 22 {
		t.Fatalf("defaults = %+v", d)
	}
}

func TestUser_NotifySettings_InvalidFieldFallsBackAlone(t *testing.T) {
	str := func(s string) *string { return &s }
	u := &User{Options: []UserOption{
		{Name: OptionNotifyLowBalance, Value: str("0")},
		{Name: OptionNotifyInbox, Value: str("0")},
		{Name: OptionNotifyFrom, Value: str("4")},
		{Name: OptionNotifyTo, Value: str("20")},
	}}
	if got := u.NotifySettings(); got != (NotifySettings{From: 9, To: 20, ReminderHour: 19}) {
		t.Fatalf("got %+v, want off off 9-20", got)
	}
	u.Options[2].Value = str("7")
	u.Options[3].Value = str("x")
	if got := u.NotifySettings(); got.From != 7 || got.To != 22 {
		t.Fatalf("got %+v, want 7-22", got)
	}
}

func TestUser_NotifySettings_InvertedRangeReadsAsDefault(t *testing.T) {
	str := func(s string) *string { return &s }
	u := &User{Options: []UserOption{
		{Name: OptionNotifyFrom, Value: str("20")},
		{Name: OptionNotifyTo, Value: str("10")},
	}}
	if got := u.NotifySettings(); got.From != 9 || got.To != 22 {
		t.Fatalf("got %+v, want 9-22", got)
	}
}

func TestUser_SetNotifySettings_AppendsThenUpdates(t *testing.T) {
	u := &User{}
	first := NotifySettings{LowBalance: false, Inbox: false, From: 22, To: 23, ReminderHour: 22}
	u.SetNotifySettings(first, seqIDs(t,
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000004",
		"00000000-0000-0000-0000-000000000005",
		"00000000-0000-0000-0000-000000000006"), tu0)
	if len(u.Options) != 6 {
		t.Fatalf("options = %d, want 6", len(u.Options))
	}
	if got := u.NotifySettings(); got != first {
		t.Fatalf("got %+v", got)
	}
	second := NotifySettings{LowBalance: true, Inbox: true, From: 5, To: 6, Reminder: true, ReminderHour: 5}
	u.SetNotifySettings(second, func() vo.Id { t.Fatal("no new row expected"); return vo.Id{} }, tu1)
	if got := u.NotifySettings(); got != second {
		t.Fatalf("got %+v", got)
	}
}

func TestNotifySettings_ReminderDefaultsOff(t *testing.T) {
	got := (&User{}).NotifySettings()
	if got.Reminder || got.ReminderHour != 20 {
		t.Fatalf("got %+v, want off at 20", got)
	}
}

func TestNotifySettings_ReminderHourClampedToRange(t *testing.T) {
	str := func(s string) *string { return &s }
	u := &User{Options: []UserOption{
		{Name: OptionNotifyReminder, Value: str("1")},
		{Name: OptionNotifyReminderHour, Value: str("22")},
		{Name: OptionNotifyFrom, Value: str("9")},
		{Name: OptionNotifyTo, Value: str("18")},
	}}
	if got := u.NotifySettings(); !got.Reminder || got.ReminderHour != 17 {
		t.Fatalf("got %+v, want hour 17", got)
	}
	u.Options[1].Value = str("6")
	if got := u.NotifySettings(); got.ReminderHour != 9 {
		t.Fatalf("got %+v, want hour 9", got)
	}
}

func TestSetNotifySettings_ClampsHour(t *testing.T) {
	u := &User{}
	u.SetNotifySettings(NotifySettings{From: 9, To: 18, Reminder: true, ReminderHour: 22}, seqIDs(t,
		"00000000-0000-0000-0000-000000000001",
		"00000000-0000-0000-0000-000000000002",
		"00000000-0000-0000-0000-000000000003",
		"00000000-0000-0000-0000-000000000004",
		"00000000-0000-0000-0000-000000000005",
		"00000000-0000-0000-0000-000000000006"), tu0)
	if o := u.Option(OptionNotifyReminderHour); o == nil || *o.Value != "17" {
		t.Fatalf("stored hour = %v, want 17", o)
	}
}

func onboardingUser(value string) *User {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	return &User{Options: []UserOption{NewUserOption(vo.NewId(), OptionOnboarding, &value, now)}}
}

func TestSetOnboardingProgress_KeepsNotificationsEntry(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	cases := []struct{ stored, next, want string }{
		{"categories,~notifications", "categories,accounts", "categories,accounts,~notifications"},
		{"categories,!notifications", "categories,accounts", "categories,accounts,!notifications"},
		{"categories,notifications", "categories,accounts", "categories,accounts,notifications"},
		{"~notifications", "started", "~notifications"},
		{"categories,~notifications", "categories,notifications", "categories,~notifications"},
		{"categories,~notifications", "categories,!notifications", "categories,~notifications"},
		{"!notifications", "categories,~notifications", "categories,!notifications"},
		{"notifications", "!notifications", "notifications"},
		{"categories", "categories,notifications", "categories"},
		{"started", "~notifications", "started"},
		{"started", "plan,!import", "plan,!import"},
	}
	for _, tc := range cases {
		u := onboardingUser(tc.stored)
		u.SetOnboardingProgress(tc.next, later)
		if got := *u.Option(OptionOnboarding).Value; got != tc.want {
			t.Errorf("stored %q + next %q = %q, want %q", tc.stored, tc.next, got, tc.want)
		}
	}
}

func TestMarkOnboardingStep_DropsPendingHandoffOfItsStep(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	u := onboardingUser("categories,~notifications")
	if !u.MarkOnboardingStep(OnboardingStepNotifications, later) {
		t.Fatal("marking must change the option")
	}
	if got := *u.Option(OptionOnboarding).Value; got != "categories,notifications" {
		t.Fatalf("value = %q", got)
	}
	u = onboardingUser("~notifications")
	u.MarkOnboardingStep("plan", later)
	if got := *u.Option(OptionOnboarding).Value; got != "~notifications,plan" {
		t.Fatalf("marking another step touched the hand-off: %q", got)
	}
}

func TestSetNotificationsStep_HandoffOnlyFromAbsent(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	cases := []struct{ stored, want string }{
		{"started", "~notifications"},
		{"categories", "categories,~notifications"},
		{"categories,~notifications", "categories,~notifications"},
		{"categories,!notifications", "categories,!notifications"},
		{"categories,notifications", "categories,notifications"},
	}
	for _, tc := range cases {
		u := onboardingUser(tc.stored)
		changed := u.SetNotificationsStep(NotificationsHandoff, later)
		if got := *u.Option(OptionOnboarding).Value; got != tc.want || changed != (tc.stored != tc.want) {
			t.Errorf("handoff on %q = %q (changed %v), want %q", tc.stored, got, changed, tc.want)
		}
	}
}

func TestSetNotificationsStep_SkipNotOverDone(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	cases := []struct{ stored, want string }{
		{"started", "!notifications"},
		{"categories,~notifications,plan", "categories,!notifications,plan"},
		{"!notifications", "!notifications"},
		{"categories,notifications", "categories,notifications"},
	}
	for _, tc := range cases {
		u := onboardingUser(tc.stored)
		u.SetNotificationsStep(NotificationsSkipped, later)
		if got := *u.Option(OptionOnboarding).Value; got != tc.want {
			t.Errorf("skip on %q = %q, want %q", tc.stored, got, tc.want)
		}
	}
}

func TestSetNotificationsStep_Done(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	for stored, want := range map[string]string{
		"started":                   "notifications",
		"!notifications,plan":       "notifications,plan",
		"categories,~notifications": "categories,notifications",
		"categories,notifications":  "categories,notifications",
	} {
		u := onboardingUser(stored)
		u.SetNotificationsStep(NotificationsDone, later)
		if got := *u.Option(OptionOnboarding).Value; got != want {
			t.Errorf("done on %q = %q, want %q", stored, got, want)
		}
	}
}

func TestSetNotificationsStep_TerminalStatesWriteNothing(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	for _, state := range []string{NotificationsHandoff, NotificationsSkipped, NotificationsDone} {
		u := onboardingUser(OnboardingCompleted)
		if u.SetNotificationsStep(state, later) || *u.Option(OptionOnboarding).Value != OnboardingCompleted {
			t.Fatalf("%s reopened a completed onboarding", state)
		}
		none := &User{}
		if none.SetNotificationsStep(state, later) || len(none.Options) != 0 {
			t.Fatalf("%s wrote an absent option", state)
		}
	}
}

func TestOnboardingNotificationsEntry(t *testing.T) {
	str := func(s string) *string { return &s }
	for value, want := range map[*string]string{
		nil:                              "",
		str("started"):                   "",
		str("categories,~notifications"): "~notifications",
		str("!notifications"):            "!notifications",
		str("plan,notifications"):        "notifications",
	} {
		if got := OnboardingNotificationsEntry(value); got != want {
			t.Errorf("entry = %q, want %q", got, want)
		}
	}
}

func TestCompleteOnboardingChecked(t *testing.T) {
	later := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	u := onboardingUser("categories,~notifications")
	if err := u.CompleteOnboardingChecked(false, later); err == nil {
		t.Fatal("a pending hand-off must refuse completion")
	}
	if got := *u.Option(OptionOnboarding).Value; got != "categories,~notifications" {
		t.Fatalf("refusal wrote %q", got)
	}
	if err := u.CompleteOnboardingChecked(true, later); err != nil {
		t.Fatal(err)
	}
	if got := *u.Option(OptionOnboarding).Value; got != OnboardingCompleted {
		t.Fatalf("value = %q", got)
	}
	for _, v := range []string{"categories,!notifications", "started", "notifications"} {
		u := onboardingUser(v)
		if err := u.CompleteOnboardingChecked(false, later); err != nil || *u.Option(OptionOnboarding).Value != OnboardingCompleted {
			t.Fatalf("%q: %v", v, err)
		}
	}
}
