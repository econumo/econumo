// Service wiring: the use-case orchestrator, its dependency seams, the
// constructor, and the shared private helpers. The individual use cases live in
// sibling files (login.go, register.go, profile.go, password.go, onboarding.go).
package user

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Service is the user use-case orchestrator. It owns the tx boundary and builds
// the response-shaped *Result structs directly.
type Service struct {
	repo                Repository
	tx                  port.TxRunner
	encode              *auth.EncodeService
	hasher              *auth.PasswordHasher
	tokens              AccessTokens
	currency            CurrencyLookup
	budgets             BudgetAccess
	passwordRequests    PasswordRequests
	mailer              *mailer.ResetSender
	emailVerifications  EmailVerifications
	verifyMailer        *mailer.VerifySender
	emailChangeRequests EmailChangeRequests
	changeMailer        *mailer.ChangeEmailSender
	avatars             AvatarPicker
	clock               port.Clock
	limiter             AttemptLimiter
	allowRegistration   bool
	trialDays           int
	emailVerification   bool
	// Zero value = enabled, so every construction site that never opts out keeps
	// today's behavior.
	passwordLoginDisabled bool
	logoutURLs            LogoutURLBuilder
	oauthGrants           OAuthReclaimer
	identityEmails        IdentityEmailLister
	aiSuggestions         AISuggestionClearer
	mcpGrants             MCPGrantRevoker
	notificationChannels  NotificationChannels
	autoConnect           UserConnector
	appVersion            string
	deletion              DeletionStore
	audit                 AuditLog
	deletionRequests      DeletionRequests
	deletionCfg           DeletionConfig
	deletionSender        *mailer.DeletionSender
	wipeRetrySleep        func(ctx context.Context, d time.Duration) error
	wiper                 DataWiper
	txState               TxState
}

func NewService(
	repo Repository,
	tx port.TxRunner,
	encode *auth.EncodeService,
	hasher *auth.PasswordHasher,
	tokens AccessTokens,
	currency CurrencyLookup,
	budgets BudgetAccess,
	passwordRequests PasswordRequests,
	mailer *mailer.ResetSender,
	emailVerifications EmailVerifications,
	verifyMailer *mailer.VerifySender,
	emailChangeRequests EmailChangeRequests,
	changeMailer *mailer.ChangeEmailSender,
	avatars AvatarPicker,
	clock port.Clock,
	limiter AttemptLimiter,
	allowRegistration bool,
	trialDays int,
	emailVerification bool,
) *Service {
	return &Service{
		repo:                repo,
		tx:                  tx,
		encode:              encode,
		hasher:              hasher,
		tokens:              tokens,
		currency:            currency,
		budgets:             budgets,
		passwordRequests:    passwordRequests,
		mailer:              mailer,
		emailVerifications:  emailVerifications,
		verifyMailer:        verifyMailer,
		emailChangeRequests: emailChangeRequests,
		changeMailer:        changeMailer,
		avatars:             avatars,
		clock:               clock,
		limiter:             limiter,
		allowRegistration:   allowRegistration,
		trialDays:           trialDays,
		emailVerification:   emailVerification,
	}
}

// DisablePasswordLogin switches off every email+password flow
// (ECONUMO_PASSWORD_LOGIN=false): sign-in, registration, recovery, password
// change, and the login-time email verification that only a password login
// reaches. Provider sign-in, sessions and PATs are unaffected.
func (s *Service) DisablePasswordLogin() { s.passwordLoginDisabled = true }

// requirePasswordLogin runs before any rate-limit accounting or lookup, so a
// disabled flow neither consumes attempts nor reveals whether an account exists.
func (s *Service) requirePasswordLogin() error {
	if s.passwordLoginDisabled {
		return &errs.ValidationError{Msg: "Password sign-in is disabled", MsgCode: errs.CodeUserPasswordLoginDisabled}
	}
	return nil
}

// SetLogoutURLBuilder installs the oauth feature's end-session adapter after
// construction (the composition root wires the two features in either order).
func (s *Service) SetLogoutURLBuilder(b LogoutURLBuilder) { s.logoutURLs = b }

// SetOAuthReclaimer installs the oauth feature's reclaim adapter for the
// password-reset cascade, wired the same way and for the same reason.
func (s *Service) SetOAuthReclaimer(r OAuthReclaimer) { s.oauthGrants = r }

// SetMCPGrantRevoker installs the MCP OAuth server's grant revocation for the
// reclaim and deactivation cascades, wired after construction like the above.
func (s *Service) SetMCPGrantRevoker(r MCPGrantRevoker) { s.mcpGrants = r }

func (s *Service) SetNotificationChannels(n NotificationChannels) { s.notificationChannels = n }

// EnableAutoConnect (ECONUMO_AUTO_CONNECT) makes every newly created user a
// connection of every active user, in the transaction that saves the account.
func (s *Service) EnableAutoConnect(c UserConnector) { s.autoConnect = c }

// SetIdentityEmailLister installs the oauth feature's linked-address lookup for
// the change-email notice, wired after construction like the two above.
func (s *Service) SetIdentityEmailLister(l IdentityEmailLister) { s.identityEmails = l }

// SetAppVersion records the running release so new accounts start with it as
// their last-seen version: someone who never used an older release has no
// "what's new" to see. A non-release version (a dev build) seeds nothing.
// SetAISuggestionClearer installs the imports feature's suggestion removal.
func (s *Service) SetAISuggestionClearer(c AISuggestionClearer) { s.aiSuggestions = c }

func (s *Service) SetAppVersion(v string) { s.appVersion = v }

type DeletionConfig struct {
	InactiveMonths int
	DeletionDays   int
	Exclude        ExcludeList // addresses and `*` patterns the inactivity pass skips
	// Desktop: no email, the request is stored confirmed and its code returned,
	// and the schedule marks and wipes in one transaction.
	Desktop bool
}

// SetDeletion installs the deletion stores. Until it is called the passive
// hooks (the activity stamp, the cancel on sign-in, the deletion-code sweep)
// are no-ops, which keeps unrelated tests untouched, while an explicit mark
// fails with an error rather than reporting a success it did not perform.
func (s *Service) SetDeletion(store DeletionStore, audit AuditLog, requests DeletionRequests, cfg DeletionConfig) {
	s.deletion = store
	s.audit = audit
	s.deletionRequests = requests
	s.deletionCfg = cfg
}

// SetWipeRetrySleep replaces the wait between wipe attempts (tests).
func (s *Service) SetWipeRetrySleep(f func(ctx context.Context, d time.Duration) error) {
	s.wipeRetrySleep = f
}

func (s *Service) SetDeletionSender(sender *mailer.DeletionSender) { s.deletionSender = sender }

// TxState tells whether a context already carries a transaction.
type TxState interface {
	InTx(ctx context.Context) bool
}

// SetTxState lets a top-level wipe know its commit is final. Unset, every
// wipe counts as nested and sends no deleted notice.
func (s *Service) SetTxState(t TxState) { s.txState = t }

// SetDataWiper installs the other features' part of a wipe. nil leaves the
// wipe unwired, which the wipe reports as an error.
func (s *Service) SetDataWiper(w DataWiper) { s.wiper = w }

// Logout revokes the presenting session. The "test" literal is a frozen wire
// constant clients depend on (see LogoutResult).
func (s *Service) Logout(ctx context.Context, tokenID vo.Id) (*model.LogoutResult, error) {
	out := &model.LogoutResult{Result: "test"}
	t, err := s.tokens.GetByID(ctx, tokenID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			// Already gone: logout is idempotent.
			return out, nil
		}
		return nil, err
	}
	if err := s.tokens.Revoke(ctx, t.ID, s.clock.Now()); err != nil {
		return nil, err
	}
	if t.Provider != nil {
		out.Provider = *t.Provider
	}
	// The local revocation above always happens first: a client that ignores
	// the URL still ends its Econumo session.
	if s.logoutURLs != nil && t.Provider != nil && t.IDToken != nil {
		url, uerr := s.logoutURLs.EndSessionURL(ctx, *t.Provider, *t.IDToken)
		if uerr != nil {
			slog.WarnContext(ctx, "end-session url unavailable", "err", uerr.Error())
		} else {
			out.LogoutUrl = url
		}
	}
	return out, nil
}

// mutate locks the user row, loads the user, applies fn, and saves — all in one
// transaction, in that order (see the lock comment below). It returns
// the mutated (in-memory) aggregate so the caller can build its result without
// a second read — the saved state and the in-memory state are identical.
func (s *Service) mutate(ctx context.Context, userID vo.Id, fn func(u *model.User, now time.Time) error) (*model.User, error) {
	var loaded *model.User
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		// The lock comes before the read, because the write below is the WHOLE
		// aggregate: a row read before a reclaim committed would otherwise be
		// saved back over it, restoring the password it just replaced. Paths
		// that lock several rows take budget rows first, then user rows,
		// ascending by id within each pass (the reclaim takes this one row
		// only).
		if err := s.repo.LockRow(ctx, userID); err != nil {
			return err
		}
		u, err := s.repo.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		if err := fn(u, s.clock.Now()); err != nil {
			return err
		}
		if err := s.repo.Save(ctx, u); err != nil {
			return err
		}
		loaded = u
		return nil
	})
	if err != nil {
		return nil, err
	}
	return loaded, nil
}

func (s *Service) toCurrentUser(ctx context.Context, u *model.User) (model.CurrentUserResult, error) {
	email, err := s.encode.Decode(u.Email)
	if err != nil {
		return model.CurrentUserResult{}, err
	}
	return s.toCurrentUserWithEmail(ctx, u, email)
}

// toCurrentUserWithEmail builds the result given an already-decoded email. This
// is the one entity->DTO conversion in the module; the only non-trivial part is
// resolving the synthetic currency_id, which is a real lookup and therefore
// lives here in the service rather than in a mapping helper.
func (s *Service) toCurrentUserWithEmail(ctx context.Context, u *model.User, email string) (model.CurrentUserResult, error) {
	// The stored currency option value is an ID; the wire keeps showing the
	// CODE. The migration guarantees every user holds a live currency id: an
	// absent option or dangling id is data corruption and surfaces as an error.
	o := u.Option(model.OptionCurrency)
	if o == nil || o.Value == nil || *o.Value == "" {
		return model.CurrentUserResult{}, fmt.Errorf("user %s: currency option missing", u.ID)
	}
	currencyID := *o.Value
	code, cerr := s.currency.CodeByID(ctx, currencyID)
	if cerr != nil {
		return model.CurrentUserResult{}, fmt.Errorf("user %s: profile currency %s: %w", u.ID, currencyID, cerr)
	}
	options := make([]model.OptionResult, 0, len(u.Options)+1)
	for _, o := range u.Options {
		if model.IsServerOnlyOption(o.Name) {
			continue
		}
		value := o.Value
		if o.Name == model.OptionCurrency {
			c := code
			value = &c
		}
		options = append(options, model.OptionResult{Name: o.Name, Value: value})
	}
	cid := currencyID
	options = append(options, model.OptionResult{Name: model.OptionCurrencyID, Value: &cid})
	var stored *string
	if o := u.Option(model.OptionInactivityMonths); o != nil {
		stored = o.Value
	}
	months, choices := model.CurrentInactivity(stored, s.deletionCfg.InactiveMonths)

	return model.CurrentUserResult{
		Id:                u.ID.String(),
		Name:              u.Name,
		Email:             email,
		Avatar:            u.Avatar,
		CreatedAt:         datetime.FormatOrEmpty(&u.CreatedAt),
		Options:           options,
		Currency:          code,
		ReportPeriod:      u.ReportPeriod(),
		AccessLevel:       string(u.EffectiveAccessLevel(s.clock.Now())),
		AccessUntil:       datetime.FormatOrEmpty(u.AccessUntil),
		HasPassword:       u.HasPassword(),
		InactivityMonths:  months,
		InactivityChoices: choices,
	}, nil
}

// newCurrencyCode enforces the currency-code invariant: trim, uppercase, 3 or 4
// chars (a global digital currency such as DOGE has 4). Returns a
// *ValidationError on failure (HTTP 400).
func newCurrencyCode(v string) (string, error) {
	c := strings.ToUpper(strings.TrimSpace(v))
	if n := len([]rune(c)); n < 3 || n > 4 {
		return "", errs.NewValidation("CurrencyCode is incorrect",
			errs.FieldError{Key: "currency", Message: "CurrencyCode is incorrect", Code: errs.CodeInvalidCurrencyCode})
	}
	return c, nil
}

// newReportPeriod enforces the report-period invariant: only "monthly" is valid.
func newReportPeriod(v string) (string, error) {
	if v != model.DefaultReportPeriod {
		return "", errs.NewValidation("ReportPeriod is incorrect",
			errs.FieldError{Key: "value", Message: "ReportPeriod is incorrect", Code: errs.CodeUserReportPeriodInvalid})
	}
	return v, nil
}

// newLanguage enforces the language invariant: must be a member of
// i18n.Supported.
func newLanguage(v string) (string, error) {
	for _, lang := range i18n.Supported {
		if v == lang {
			return v, nil
		}
	}
	return "", errs.NewValidation("Language is incorrect",
		errs.FieldError{Key: "language", Message: "Language is incorrect", Code: errs.CodeUserLanguageInvalid})
}

// newSalt generates a salt as sha1(10 random bytes) -> 40 hex chars. See
// CLAUDE.md.
func newSalt() (string, error) {
	b := make([]byte, 10)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	sum := sha1.Sum(b)
	return hex.EncodeToString(sum[:]), nil
}

// allowAttempt / reserveAttempt / clearAttempt guard the optional limiter (nil in
// the CLI and most tests), mirroring the nil-mailer pattern in RemindPassword.
func (s *Service) allowAttempt(ctx context.Context, scope, key string) error {
	if s.limiter == nil {
		return nil
	}
	return s.limiter.Allow(ctx, scope, key)
}

// reservedAttempt is a guess already counted before it was tested. Unless keep
// says it stays counted, giveBack returns it (once), so that only real failures
// add up.
type reservedAttempt struct {
	release func()
	kept    bool
}

func (a *reservedAttempt) keep() { a.kept = true }

func (a *reservedAttempt) giveBack() {
	if !a.kept {
		a.kept = true
		a.release()
	}
}

func (s *Service) reserveAttempt(scope, key string) (*reservedAttempt, error) {
	if s.limiter == nil {
		return &reservedAttempt{release: func() {}}, nil
	}
	if err := s.limiter.Reserve(scope, key); err != nil {
		return nil, err
	}
	return &reservedAttempt{release: func() { s.limiter.Release(scope, key) }}, nil
}

// reserveEmailAttempt counts a guess at an account's credential before it is
// tested, or refuses it, so a burst cannot get past the limits by arriving before
// the first failures are recorded. It runs after the account lookup because only
// real accounts may write the pinned ceiling. The IP's own counter goes first, so
// a burst from one IP stops at its limit and cannot spend the ceiling that would
// lock out the owner.
func (s *Service) reserveEmailAttempt(ctx context.Context, scope, email string) (*reservedAttempt, error) {
	return s.reserveEmailAttemptIn(ctx, scope, scope+EmailCeilingScopeSuffix, email)
}

// countUnknownEmailAttempt counts an address with no account in its own evictable
// ceiling: it answers 429 at the same point as a real one, so the limit reveals
// nothing, while a spray of invented addresses cannot grow the pinned ceiling.
func (s *Service) countUnknownEmailAttempt(ctx context.Context, scope, email string) error {
	attempt, err := s.reserveEmailAttemptIn(ctx, scope, scope+UnknownEmailCeilingScopeSuffix, email)
	if err != nil {
		return err
	}
	attempt.keep()
	return nil
}

func (s *Service) reserveEmailAttemptIn(ctx context.Context, scope, ceilingScope, email string) (*reservedAttempt, error) {
	perIP, err := s.reserveAttempt(scope, emailIPKey(ctx, email))
	if err != nil {
		return nil, err
	}
	ceiling, err := s.reserveAttempt(ceilingScope, email)
	if err != nil {
		perIP.giveBack()
		return nil, err
	}
	return &reservedAttempt{release: func() {
		perIP.giveBack()
		ceiling.giveBack()
	}}, nil
}

// countAttempt is for a limit where every request counts, whatever it turns out
// to be: past the check, the attempt stays counted.
func (s *Service) countAttempt(ctx context.Context, scope, key string) error {
	if err := s.allowAttempt(ctx, scope, key); err != nil {
		return err
	}
	attempt, err := s.reserveAttempt(scope, key)
	if err != nil {
		return err
	}
	attempt.keep()
	return nil
}

// countEmailAttempt is countAttempt for a limit keyed by an email address.
func (s *Service) countEmailAttempt(ctx context.Context, scope, email string) error {
	if err := s.allowEmailAttempt(ctx, scope, email); err != nil {
		return err
	}
	attempt, err := s.reserveEmailAttempt(ctx, scope, email)
	if err != nil {
		return err
	}
	attempt.keep()
	return nil
}

// allowEmailAttempt / clearEmailAttempt guard an attempt that names someone's
// email address per address AND client IP, so a stranger who knows the address
// locks out only their own IP, not its owner. The per-address ceiling, counted
// across all IPs, is what still bounds guessing from many IPs. allowEmailAttempt
// only reads those counters, so every attempt must also reserve its count.
func (s *Service) allowEmailAttempt(ctx context.Context, scope, email string) error {
	// The ceilings first: they spend no IP budget, so retrying a locked address
	// cannot use up what others behind the same IP share.
	if err := s.allowAttempt(ctx, scope+EmailCeilingScopeSuffix, email); err != nil {
		return err
	}
	if err := s.allowAttempt(ctx, scope+UnknownEmailCeilingScopeSuffix, email); err != nil {
		return err
	}
	return s.allowAttempt(ctx, scope, emailIPKey(ctx, email))
}

func (s *Service) clearEmailAttempt(ctx context.Context, scope, email string) {
	s.clearAttempt(scope, emailIPKey(ctx, email))
	s.clearAttempt(scope+EmailCeilingScopeSuffix, email)
	s.clearAttempt(scope+UnknownEmailCeilingScopeSuffix, email)
}

func emailIPKey(ctx context.Context, email string) string {
	if ip := reqctx.ClientIP(ctx); ip != "" {
		return email + "\x00" + ip
	}
	return email
}

func (s *Service) clearAttempt(scope, key string) {
	if s.limiter != nil {
		s.limiter.Clear(scope, key)
	}
}
