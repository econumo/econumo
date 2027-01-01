// The User entity: the User aggregate root, its UserOption members, the
// Header read projection, and the option-name constants. The repository
// interface, use-case services, and their request/result DTOs stay in
// internal/user; crypto (password hashing, email encryption, identifier
// hashing) lives in the infra auth layer and is invoked by the use-cases, not
// here.
package model

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
)

// UserOption name constants and their defaults. CurrencyID is a synthetic option
// surfaced only in the API result (it is never persisted as a row); the rest are
// real rows.
const (
	OptionCurrency     = "currency"
	OptionCurrencyID   = "currency_id"
	OptionReportPeriod = "report_period"
	OptionBudget       = "budget"
	OptionOnboarding   = "onboarding"
	OptionAnalytics    = "analytics"
	// OptionAI is the user's consent to AI features ("0" off, "1" on); absent
	// reads as on, so no backfill is needed.
	OptionAI = "ai"
	// OptionNumberFormat holds the canonical JSON of the user's moneyfmt.Recipe;
	// absent = the app's default rendering.
	OptionNumberFormat = "number_format"
	// OptionAISuggestRules and OptionAISuggestFill switch the two kinds of AI
	// import suggestion, OptionAISuggestIcons the AI icons for categories,
	// accounts and envelopes, OptionAIImportFiles the AI reading of imported
	// files (a CSV's first row) ("0" off, "1" on); absent reads as on.
	OptionAISuggestRules = "ai_suggest_rules"
	OptionAISuggestFill  = "ai_suggest_fill"
	OptionAISuggestIcons = "ai_suggest_icons"
	OptionAIImportFiles  = "ai_import_files"
	// OptionLastSeenVersion is the newest release whose "what's new" notice the
	// user has seen (a vX.Y.Z string); absent for users predating it.
	OptionLastSeenVersion = "last_seen_version"
	// OptionInactivityMonths is the user's own inactivity period, in months
	// (see InactivityMonths); absent = the server default.
	OptionInactivityMonths = "inactivity_months"
	// The notification settings, written together; absent or out of range
	// reads as the default (on, on, NotifyFromDef, NotifyToDef).
	OptionNotifyLowBalance   = "notify_low_balance"
	OptionNotifyInbox        = "notify_inbox"
	OptionNotifyFrom         = "notify_from"
	OptionNotifyTo           = "notify_to"
	OptionNotifyReminder     = "notify_reminder"
	OptionNotifyReminderHour = "notify_reminder_hour"
	// OptionAppsOrder is the app launcher's order: comma-joined client ids.
	OptionAppsOrder = "apps_order"

	DefaultCurrency     = "USD"
	DefaultReportPeriod = "monthly"

	OnboardingStarted   = "started"
	OnboardingCompleted = "completed"

	OnboardingStepNotifications = "notifications"
)

// States set-notifications-step writes for the notifications step.
const (
	NotificationsHandoff = "handoff"
	NotificationsSkipped = "skipped"
	NotificationsDone    = "done"
)

// Password-hash algorithm markers stored in users.algorithm. sha512 is the
// legacy scheme (see CLAUDE.md); argon2id is written by every new hash.
const (
	AlgorithmSHA512   = "sha512"
	AlgorithmArgon2id = "argon2id"
	// AlgorithmNone marks a user provisioned through an external identity who has
	// never set a password: the hasher fails closed on it, so password login
	// yields the ordinary "Invalid credentials." until the reset flow writes a hash.
	AlgorithmNone = "none"
)

// persistedOptions are the option names that exist as users_options rows, in
// the order they are seeded at registration. CurrencyID is intentionally absent
// (it is computed in the result, never stored).
var persistedOptions = []string{
	OptionCurrency,
	OptionReportPeriod,
	OptionBudget,
	OptionOnboarding,
}

// UserOption is a single name/value setting belonging to a user. Value is a
// pointer because the column is nullable (e.g. budget defaults to NULL). Fields
// are exported for direct read access; all writes after construction go through
// setValue.
type UserOption struct {
	ID        vo.Id
	Name      string
	Value     *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewUserOption builds a fresh option (used when seeding registration defaults).
func NewUserOption(id vo.Id, name string, value *string, now time.Time) UserOption {
	return UserOption{ID: id, Name: name, Value: value, CreatedAt: now, UpdatedAt: now}
}

func ReconstituteUserOption(id vo.Id, name string, value *string, createdAt, updatedAt time.Time) UserOption {
	return UserOption{ID: id, Name: name, Value: value, CreatedAt: createdAt, UpdatedAt: updatedAt}
}

// setValue mutates the option in place, bumping UpdatedAt only on a real change.
func (o *UserOption) setValue(value *string, now time.Time) {
	if equalStrPtr(o.Value, value) {
		return
	}
	o.Value = value
	o.UpdatedAt = now
}

// Header is a lightweight read projection of a user's public display fields
// (id, name, avatar) plus the raw access columns — no options, no credentials.
// Owner/author embeds use it so they need only a single user-row query rather
// than hydrating the full aggregate. AccessLevel/AccessUntil are the stored
// values, not yet collapsed against a clock (see EffectiveAccessLevel); most
// callers (account/budget/transaction author embeds) ignore them, but the
// connection list uses them to show a partner's access state.
type Header struct {
	ID          string
	Name        string
	Avatar      string
	AccessLevel AccessLevel
	AccessUntil *time.Time
	CreatedAt   time.Time
}

// User is the user aggregate root. Strings that are encrypted at rest (Email)
// or hashed (Password) are stored opaquely here; the service layer
// applies/reverses the crypto. The aggregate owns its Options. Fields are
// exported for direct read access; all writes after construction go through the
// mutators.
type User struct {
	ID            vo.Id
	Email         string // AES-encrypted ciphertext (opaque here)
	Name          string
	Avatar        string
	Password      string // hash produced by the scheme in Algorithm (see CLAUDE.md)
	Salt          string // sha1(random) hex, 40 chars (unused by argon2id hashes)
	Algorithm     string // which scheme hashed Password: AlgorithmSHA512 | AlgorithmArgon2id
	IsActive      bool
	EmailVerified bool
	AccessLevel   AccessLevel
	AccessUntil   *time.Time
	// CredentialsGeneration is the account-reclaim fence as of the row read
	// that produced this aggregate. A flow that authenticates with this row
	// (password hash, linked identity, provisioned user) presents the value at
	// write time; the reclaim bumps it, so a write built on a pre-reclaim read
	// affects zero rows. Zero for an aggregate that has never been persisted.
	CredentialsGeneration int64
	CreatedAt             time.Time
	UpdatedAt             time.Time
	Options               []UserOption
}

// NewUser constructs a freshly-registered user. The caller (the service) has
// already encrypted the email, picked the avatar, and hashed the password.
// Options are seeded separately via SeedDefaultOptions.
func NewUser(id vo.Id, encryptedEmail, name, avatar, passwordHash, salt string, now time.Time) *User {
	return &User{
		ID:            id,
		Email:         encryptedEmail,
		Name:          name,
		Avatar:        avatar,
		Password:      passwordHash,
		Salt:          salt,
		Algorithm:     AlgorithmArgon2id,
		IsActive:      true,
		EmailVerified: true,
		AccessLevel:   AccessLevelFull,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// NewPasswordlessUser constructs a user provisioned from a verified external
// identity (OAuth/OIDC). No hash, no salt, algorithm "none"; the email counts as
// verified because the callback rejected unverified claims before reaching here.
func NewPasswordlessUser(id vo.Id, encryptedEmail, name, avatar string, now time.Time) *User {
	u := NewUser(id, encryptedEmail, name, avatar, "", "", now)
	u.Algorithm = AlgorithmNone
	return u
}

func (u *User) HasPassword() bool { return HasPasswordAlgorithm(u.Algorithm) }

// HasPasswordAlgorithm answers the same question for callers that hold only the
// algorithm column (read-model rows), so the rule lives in exactly one place.
func HasPasswordAlgorithm(alg string) bool { return alg != AlgorithmNone }

// Option returns the option with the given name, or nil if absent.
func (u *User) Option(name string) *UserOption {
	for i := range u.Options {
		if u.Options[i].Name == name {
			return &u.Options[i]
		}
	}
	return nil
}

// ReportPeriod returns the user's report_period option value or the default.
func (u *User) ReportPeriod() string {
	if o := u.Option(OptionReportPeriod); o != nil && o.Value != nil && *o.Value != "" {
		return *o.Value
	}
	return DefaultReportPeriod
}

// AnalyticsEnabled reports the user's product-analytics preference. Absent or
// empty reads as enabled: rows predating the option, and any user the backfill
// migration has not reached, default to the shipped behaviour.
func (u *User) AnalyticsEnabled() bool {
	o := u.Option(OptionAnalytics)
	if o == nil || o.Value == nil || *o.Value == "" {
		return true
	}
	return *o.Value != "0"
}

// AIEnabled reports whether the user lets their data reach the configured AI
// provider. Absent or empty reads as enabled, like AnalyticsEnabled.
func (u *User) AIEnabled() bool {
	o := u.Option(OptionAI)
	if o == nil || o.Value == nil || *o.Value == "" {
		return true
	}
	return *o.Value != "0"
}

// AISuggestRules reports whether AI may propose import rules for the user.
func (u *User) AISuggestRules() bool { return u.optionOnByDefault(OptionAISuggestRules) }

// AISuggestFill reports whether AI may propose values for blank fields of
// imported transactions.
func (u *User) AISuggestFill() bool { return u.optionOnByDefault(OptionAISuggestFill) }

// AISuggestIcons reports whether AI may pick icons for the user's new
// categories, accounts and envelopes.
func (u *User) AISuggestIcons() bool { return u.optionOnByDefault(OptionAISuggestIcons) }

// AIImportFiles reports whether AI may read the files the user imports.
func (u *User) AIImportFiles() bool { return u.optionOnByDefault(OptionAIImportFiles) }

func (u *User) optionOnByDefault(name string) bool {
	o := u.Option(name)
	if o == nil || o.Value == nil || *o.Value == "" {
		return true
	}
	return *o.Value != "0"
}

// AIActive is whether AI may run on the user's data right now: consent given
// and full access. A read-only account is treated as AI off without touching
// the stored preference, so restoring access brings AI back.
func (u *User) AIActive(now time.Time) bool {
	return u.AIEnabled() && u.EffectiveAccessLevel(now) == AccessLevelFull
}

func (u *User) UpdateName(name string, now time.Time) {
	u.Name = name
	u.UpdatedAt = now
}

func (u *User) UpdateAvatar(avatar string, now time.Time) {
	u.Avatar = avatar
	u.UpdatedAt = now
}

// Activate marks the account active, bumping UpdatedAt only when the state
// actually changes so a no-op activate leaves the row untouched.
func (u *User) Activate(now time.Time) {
	if u.IsActive {
		return
	}
	u.IsActive = true
	u.UpdatedAt = now
}

// Deactivate marks the account inactive, bumping UpdatedAt only on a real state
// change.
func (u *User) Deactivate(now time.Time) {
	if !u.IsActive {
		return
	}
	u.IsActive = false
	u.UpdatedAt = now
}

// RequireEmailVerification marks a freshly created user as needing email
// verification before the first login (ECONUMO_EMAIL_VERIFICATION). Creation
// time only; no UpdatedAt bump.
func (u *User) RequireEmailVerification() { u.EmailVerified = false }

// MarkEmailVerified records proof of mailbox ownership, bumping UpdatedAt only
// on a real state change.
func (u *User) MarkEmailVerified(now time.Time) {
	if u.EmailVerified {
		return
	}
	u.EmailVerified = true
	u.UpdatedAt = now
}

// UpdatePassword replaces the stored password hash and records which algorithm
// produced it. The caller hashes the plaintext first.
func (u *User) UpdatePassword(passwordHash, algorithm string, now time.Time) {
	u.Password = passwordHash
	u.Algorithm = algorithm
	u.UpdatedAt = now
}

// UpdateEmail replaces the encrypted email. The identifier column is derived
// from the row id at persistence time, so it needs no update here.
func (u *User) UpdateEmail(encryptedEmail string, now time.Time) {
	u.Email = encryptedEmail
	u.UpdatedAt = now
}

// UpdateCurrency sets the currency option value (a currency ID; the wire
// code is derived at render time).
func (u *User) UpdateCurrency(currencyID string, now time.Time) {
	if o := u.Option(OptionCurrency); o != nil {
		v := currencyID
		o.setValue(&v, now)
	}
}

func (u *User) UpdateReportPeriod(period string, now time.Time) {
	if o := u.Option(OptionReportPeriod); o != nil {
		v := period
		o.setValue(&v, now)
	}
}

// SetAnalytics writes the preference, appending the option row when the user
// has none — unlike the other option setters, which no-op on a missing row.
// id is consumed only in that case.
func (u *User) SetAnalytics(enabled bool, id vo.Id, now time.Time) {
	v := "0"
	if enabled {
		v = "1"
	}
	if o := u.Option(OptionAnalytics); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionAnalytics, &v, now))
}

// SetAI writes the AI preference, appending the option row when absent (like
// SetAnalytics).
func (u *User) SetAI(enabled bool, id vo.Id, now time.Time) {
	v := "0"
	if enabled {
		v = "1"
	}
	if o := u.Option(OptionAI); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionAI, &v, now))
}

// NumberFormat is the stored recipe; ok is false when none is stored or the
// stored value no longer parses (callers treat both as unset).
func (u *User) NumberFormat() (moneyfmt.Recipe, bool) {
	o := u.Option(OptionNumberFormat)
	if o == nil || o.Value == nil {
		return moneyfmt.Recipe{}, false
	}
	return moneyfmt.Parse(*o.Value)
}

// SetNumberFormat writes the recipe in its canonical JSON, appending the option
// row when absent (like SetAnalytics).
func (u *User) SetNumberFormat(r moneyfmt.Recipe, id vo.Id, now time.Time) {
	v := r.JSON()
	if o := u.Option(OptionNumberFormat); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionNumberFormat, &v, now))
}

// SetInactivityMonths writes the inactivity period, appending the option row
// when absent (like SetAnalytics).
func (u *User) SetInactivityMonths(months int, id vo.Id, now time.Time) {
	v := strconv.Itoa(months)
	if o := u.Option(OptionInactivityMonths); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionInactivityMonths, &v, now))
}

// InactivityMonths is the user's effective inactivity period. It does not apply
// the server switch: a serverMonths of 0 means the feature is off, which the
// callers check.
func (u *User) InactivityMonths(serverMonths int) int {
	var value *string
	if o := u.Option(OptionInactivityMonths); o != nil {
		value = o.Value
	}
	return inactivityMonths(value, serverMonths)
}

// SetAISuggestions writes the per-feature AI switches, appending the option
// rows that are absent (newID names each new row).
func (u *User) SetAISuggestions(rules, fill, icons, importFiles bool, newID func() vo.Id, now time.Time) {
	u.setBoolOption(OptionAISuggestRules, rules, newID, now)
	u.setBoolOption(OptionAISuggestFill, fill, newID, now)
	u.setBoolOption(OptionAISuggestIcons, icons, newID, now)
	u.setBoolOption(OptionAIImportFiles, importFiles, newID, now)
}

// NotifySettings returns the notification settings. Each field falls back to
// its default on its own, so one bad value does not reset the others; a range
// whose start is not before its end reads as the default range.
func (u *User) NotifySettings() NotifySettings {
	s := NotifySettings{
		LowBalance: u.optionOnByDefault(OptionNotifyLowBalance),
		Inbox:      u.optionOnByDefault(OptionNotifyInbox),
		From:       u.intOptionInRange(OptionNotifyFrom, NotifyFromMin, NotifyFromMax, NotifyFromDef),
		To:         u.intOptionInRange(OptionNotifyTo, NotifyToMin, NotifyToMax, NotifyToDef),
	}
	if s.From >= s.To {
		s.From, s.To = NotifyFromDef, NotifyToDef
	}
	if o := u.Option(OptionNotifyReminder); o != nil && o.Value != nil && *o.Value == "1" {
		s.Reminder = true
	}
	s.ReminderHour = ClampReminderHour(u.intOptionInRange(OptionNotifyReminderHour, ReminderHourMin, ReminderHourMax, NotifyReminderHourDef), s.From, s.To)
	return s
}

func (u *User) intOptionInRange(name string, lo, hi, def int) int {
	o := u.Option(name)
	if o == nil || o.Value == nil {
		return def
	}
	n, err := strconv.Atoi(*o.Value)
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

// SetNotifySettings writes the notification settings, appending the option
// rows that are absent.
func (u *User) SetNotifySettings(s NotifySettings, newID func() vo.Id, now time.Time) {
	u.setBoolOption(OptionNotifyLowBalance, s.LowBalance, newID, now)
	u.setBoolOption(OptionNotifyInbox, s.Inbox, newID, now)
	u.setStringOption(OptionNotifyFrom, strconv.Itoa(s.From), newID, now)
	u.setStringOption(OptionNotifyTo, strconv.Itoa(s.To), newID, now)
	u.setBoolOption(OptionNotifyReminder, s.Reminder, newID, now)
	u.setStringOption(OptionNotifyReminderHour, strconv.Itoa(ClampReminderHour(s.ReminderHour, s.From, s.To)), newID, now)
}

func (u *User) setStringOption(name, v string, newID func() vo.Id, now time.Time) {
	if o := u.Option(name); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(newID(), name, &v, now))
}

func (u *User) setBoolOption(name string, on bool, newID func() vo.Id, now time.Time) {
	v := "0"
	if on {
		v = "1"
	}
	if o := u.Option(name); o != nil {
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(newID(), name, &v, now))
}

// SetOnboardingProgress stores the step states of an onboarding still in
// progress ("started" or a step list, see UpdateOnboardingRequest). Completion is
// terminal and written only by CompleteOnboarding, so a completed (or absent,
// i.e. predating the option) onboarding is left alone. Reports whether the
// option is still in progress.
func (u *User) SetOnboardingProgress(value string, now time.Time) bool {
	o := u.Option(OptionOnboarding)
	if o == nil || o.Value == nil || *o.Value == OnboardingCompleted || value == OnboardingCompleted {
		return false
	}
	v := keepServerSteps(*o.Value, value)
	o.setValue(&v, now)
	return true
}

// serverSteps are the steps the onboarding step writes mark done after
// creating their rows. A stale client write must not reopen one: a later save
// under a new operation id would then create the rows a second time.
var serverSteps = []string{"import", "categories", "accounts", "plan"}

// keepServerSteps returns next with every server step done in stored kept
// done, replacing a skipped entry for it. The notifications entry is written
// only by its own endpoints (a hand-off started on another device, a skip, a
// reminder turned on), so the stored one is kept in any form and next's is
// dropped: a stale tab must neither clear a pending hand-off nor undo a skip.
func keepServerSteps(stored, next string) string {
	listed := func(value, step string) bool {
		return value != OnboardingStarted && slices.Contains(strings.Split(value, ","), step)
	}
	var items []string
	if next != OnboardingStarted && next != "" {
		items = strings.Split(next, ",")
	}
	storedEntry := OnboardingNotificationsEntry(&stored)
	nextEntry := OnboardingNotificationsEntry(&next)
	changed := storedEntry != nextEntry
	if changed {
		items = slices.DeleteFunc(items, isNotificationsEntry)
		if storedEntry != "" {
			items = append(items, storedEntry)
		}
	}
	for _, step := range serverSteps {
		if !listed(stored, step) || listed(next, step) {
			continue
		}
		items = append(slices.DeleteFunc(items, func(item string) bool { return item == "!"+step }), step)
		changed = true
	}
	if !changed {
		return next
	}
	if len(items) == 0 {
		return OnboardingStarted
	}
	return strings.Join(items, ",")
}

func isNotificationsEntry(item string) bool {
	return strings.TrimLeft(item, "!~") == OnboardingStepNotifications
}

// OnboardingNotificationsEntry is the notifications step's entry in a stored
// onboarding value: "notifications" (done), "!notifications" (skipped),
// "~notifications" (install hand-off pending) or "" (unanswered, or no step
// list at all).
func OnboardingNotificationsEntry(value *string) string {
	if value == nil || *value == OnboardingStarted || *value == OnboardingCompleted {
		return ""
	}
	for _, item := range strings.Split(*value, ",") {
		if isNotificationsEntry(item) {
			return item
		}
	}
	return ""
}

// SetNotificationsStep writes the notifications step's entry, bypassing the
// progress merger (which never lets a client change it). A hand-off is only
// recorded on an unanswered step, a skip never replaces done, and done
// replaces any entry. A completed or absent onboarding is left alone. Reports
// whether the option changed.
func (u *User) SetNotificationsStep(state string, now time.Time) bool {
	o := u.Option(OptionOnboarding)
	if o == nil || o.Value == nil || *o.Value == OnboardingCompleted {
		return false
	}
	current := OnboardingNotificationsEntry(o.Value)
	var want string
	switch state {
	case NotificationsHandoff:
		if current != "" {
			return false
		}
		want = "~" + OnboardingStepNotifications
	case NotificationsSkipped:
		if current == OnboardingStepNotifications {
			return false
		}
		want = "!" + OnboardingStepNotifications
	case NotificationsDone:
		want = OnboardingStepNotifications
	default:
		return false
	}
	if current == want {
		return false
	}
	var items []string
	if *o.Value != OnboardingStarted {
		items = strings.Split(*o.Value, ",")
	}
	if i := slices.IndexFunc(items, isNotificationsEntry); i >= 0 {
		items[i] = want
	} else {
		items = append(items, want)
	}
	v := strings.Join(items, ",")
	o.setValue(&v, now)
	return true
}

// OnboardingStepDone reports whether step needs no more work: it is in the
// stored step list unskipped, or onboarding is completed or predates the
// option (neither is ever reopened).
func OnboardingStepDone(value *string, step string) bool {
	if value == nil || *value == OnboardingCompleted {
		return true
	}
	if *value == OnboardingStarted {
		return false
	}
	for _, item := range strings.Split(*value, ",") {
		if item == step {
			return true
		}
	}
	return false
}

// MarkOnboardingStep records step as finished in an onboarding still in
// progress, replacing a skipped entry for it; a completed or absent onboarding
// is left alone. Reports whether the option changed.
func (u *User) MarkOnboardingStep(step string, now time.Time) bool {
	o := u.Option(OptionOnboarding)
	if o == nil || OnboardingStepDone(o.Value, step) {
		return false
	}
	var items []string
	if *o.Value != OnboardingStarted {
		for _, item := range strings.Split(*o.Value, ",") {
			if item != "!"+step && item != "~"+step {
				items = append(items, item)
			}
		}
	}
	v := strings.Join(append(items, step), ",")
	o.setValue(&v, now)
	return true
}

// SetLastSeenVersion records the release whose "what's new" notice the user has
// seen, appending the option row when absent (like SetAnalytics). It only moves
// forward: a tab still running an older release must not lower the marker and
// bring back a notice already dismissed elsewhere. id is consumed only when the
// row is appended.
func (u *User) SetLastSeenVersion(version string, id vo.Id, now time.Time) {
	v := version
	if o := u.Option(OptionLastSeenVersion); o != nil {
		if o.Value != nil && IsReleaseVersion(*o.Value) && !releaseNewer(version, *o.Value) {
			return
		}
		o.setValue(&v, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionLastSeenVersion, &v, now))
}

// SetAppsOrder stores the launcher order, appending the option row when
// absent; id is consumed only then.
func (u *User) SetAppsOrder(value string, id vo.Id, now time.Time) {
	if o := u.Option(OptionAppsOrder); o != nil {
		o.setValue(&value, now)
		return
	}
	u.Options = append(u.Options, NewUserOption(id, OptionAppsOrder, &value, now))
}

// IsReleaseVersion reports whether v is a published release version (vX.Y.Z);
// dev builds and custom labels are not, and never reach the option. The digit
// cap keeps a valid-looking value inside the option column on both engines.
func IsReleaseVersion(v string) bool { return releaseVersionPattern.MatchString(v) }

var releaseVersionPattern = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

// releaseNewer reports a > b for two release versions.
func releaseNewer(a, b string) bool {
	am, bm := releaseVersionPattern.FindStringSubmatch(a), releaseVersionPattern.FindStringSubmatch(b)
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(am[i])
		y, _ := strconv.Atoi(bm[i])
		if x != y {
			return x > y
		}
	}
	return false
}

// UpdateBudget sets the user's active budget option.
func (u *User) UpdateBudget(budgetID string, now time.Time) {
	if o := u.Option(OptionBudget); o != nil {
		v := budgetID
		o.setValue(&v, now)
	}
}

// ClearBudget clears the active-budget option when it points at the given
// budget (access revoked or budget deleted — a stale id would make the client
// load a budget it can no longer read). Reports whether anything changed.
func (u *User) ClearBudget(budgetID string, now time.Time) bool {
	o := u.Option(OptionBudget)
	if o == nil || o.Value == nil || *o.Value != budgetID {
		return false
	}
	o.setValue(nil, now)
	return true
}

// CompleteOnboardingChecked completes onboarding unless the install hand-off
// to a phone is still pending: then only an explicit skipHandoff (the user
// chose to finish without the phone) completes it, so a stale tab cannot end
// onboarding under the phone that is setting up.
func (u *User) CompleteOnboardingChecked(skipHandoff bool, now time.Time) error {
	if o := u.Option(OptionOnboarding); o != nil && !skipHandoff && OnboardingNotificationsEntry(o.Value) == "~"+OnboardingStepNotifications {
		return &errs.ValidationError{Msg: "Finish setting up on your phone, or skip it.", MsgCode: errs.CodeOnboardingHandoffPending}
	}
	u.CompleteOnboarding(now)
	return nil
}

// CompleteOnboarding sets the onboarding option to completed.
func (u *User) CompleteOnboarding(now time.Time) {
	if o := u.Option(OptionOnboarding); o != nil {
		v := OnboardingCompleted
		o.setValue(&v, now)
	}
}

// SeedDefaultOptions populates the four persisted default options for a new
// user, in the registration seed order and with their default values. nextID
// supplies a fresh Id per option (the repo's NextIdentity).
func (u *User) SeedDefaultOptions(nextID func() vo.Id, now time.Time) {
	defaults := map[string]*string{
		// The currency option stores a currency ID: the registration service
		// fills in the resolved default; nil keeps the USD read fallback.
		OptionCurrency:     nil,
		OptionReportPeriod: strPtr(DefaultReportPeriod),
		OptionBudget:       nil,
		OptionOnboarding:   strPtr(OnboardingStarted),
	}
	u.Options = u.Options[:0]
	for _, name := range persistedOptions {
		u.Options = append(u.Options, NewUserOption(nextID(), name, defaults[name], now))
	}
}

func strPtr(s string) *string { return &s }

func equalStrPtr(a, b *string) bool {
	switch {
	case a == nil && b == nil:
		return true
	case a == nil || b == nil:
		return false
	default:
		return *a == *b
	}
}

type AccessLevel string

const (
	AccessLevelFull     AccessLevel = "full"
	AccessLevelReadonly AccessLevel = "readonly"
)

func ParseAccessLevel(s string) (AccessLevel, error) {
	switch AccessLevel(s) {
	case AccessLevelFull:
		return AccessLevelFull, nil
	case AccessLevelReadonly:
		return AccessLevelReadonly, nil
	default:
		return "", fmt.Errorf("unknown access level %q (want full or readonly)", s)
	}
}

// EffectiveAccessLevel collapses the stored level and expiry against the clock.
// No job "expires" users: an elapsed access_until IS read-only, so no row can be
// left stale by a run that did not happen.
func (u *User) EffectiveAccessLevel(now time.Time) AccessLevel {
	return EffectiveAccessLevel(u.AccessLevel, u.AccessUntil, now)
}

// EffectiveAccessLevel is the free-function form of the same rule, for callers
// (read-model projections, owner/connection embeds) that carry the level and
// expiry without hydrating a full User aggregate.
func EffectiveAccessLevel(level AccessLevel, until *time.Time, now time.Time) AccessLevel {
	if until != nil && !now.Before(*until) {
		return AccessLevelReadonly
	}
	return level
}

func (u *User) SetAccess(level AccessLevel, until *time.Time, now time.Time) {
	u.AccessLevel = level
	u.AccessUntil = until
	u.UpdatedAt = now
}
