// Register use case: create a new user with default options.
package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// Register creates a new user (no token returned; see CLAUDE.md). It is
// gated on ECONUMO_ALLOW_REGISTRATION; the actual creation is shared with the
// ungated CLI admin path via createUser.
func (s *Service) Register(ctx context.Context, req model.RegisterRequest) (*model.RegisterResult, error) {
	if err := s.requirePasswordLogin(); err != nil {
		return nil, err
	}
	limitKey := model.NormalizeEmail(req.Email)
	if err := s.countEmailAttempt(ctx, RateScopeRegister, limitKey); err != nil {
		return nil, err
	}

	if !s.allowRegistration {
		return nil, &errs.ValidationError{Msg: "Registration disabled", MsgCode: errs.CodeUserRegistrationDisabled}
	}

	u, err := s.createUser(ctx, req.Name, req.Email, req.Password, true)
	if err != nil {
		return nil, err
	}

	cur, cerr := s.toCurrentUser(ctx, u)
	if cerr != nil {
		return nil, cerr
	}
	return &model.RegisterResult{User: cur}, nil
}

// createUser is the shared, UNGATED account-creation core used by Register
// (which adds the registration gate) and AdminCreateUser (the CLI, which does
// not). It generates a salt, hashes the password, and delegates the rest of
// the assembly to persistNewUser. Self-service registration grants a trial
// AND is subject to the verification gate; operator-provisioned accounts (the
// CLI) get neither — an admin explicitly provisioning a user is trusted
// access, not a lead to be time-boxed or a mailbox to confirm.
func (s *Service) createUser(ctx context.Context, name, email, password string, selfService bool) (*model.User, error) {
	salt, serr := newSalt()
	if serr != nil {
		return nil, serr
	}
	passwordHash, herr := s.hasher.Hash(password)
	if herr != nil {
		return nil, herr
	}
	return s.persistNewUser(ctx, name, email, func(id vo.Id, encryptedEmail, avatar string, now time.Time) *model.User {
		return model.NewUser(id, encryptedEmail, name, avatar, passwordHash, salt, now)
	}, selfService, selfService && s.emailVerification, !selfService)
}

// persistNewUser is the assembly shared by password registration and external
// provisioning: uniqueness, email encoding, default options, analytics
// default, resolved default currency, the self-service trial, and the
// verification gate. build constructs the bare aggregate for the caller's
// scheme. proven says the caller already holds proof of the mailbox, which is
// what lets a deleted lifetime account's access come back. A duplicate email
// -> a validation error ("User already exists").
// New users are connected to the existing active users only when auto-connect
// is enabled; otherwise connections are created only by accepting an invite.
// A sign-up that still has to verify its email is connected only once it does
// (connectNewlyVerified): until then the address is unproven.
func (s *Service) persistNewUser(ctx context.Context, name, email string,
	build func(id vo.Id, encryptedEmail, avatar string, now time.Time) *model.User,
	selfService, requireVerification, proven bool,
) (*model.User, error) {
	exists, err := s.repo.ExistsByEmail(ctx, email)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, &errs.ValidationError{Msg: "User already exists", MsgCode: errs.CodeUserAlreadyExists}
	}
	encryptedEmail, eerr := s.encode.Encode(model.NormalizeEmail(email))
	if eerr != nil {
		return nil, eerr
	}
	now := s.clock.Now()
	u := build(s.repo.NextIdentity(), encryptedEmail, s.avatars.Pick(), now)
	u.SeedDefaultOptions(s.repo.NextIdentity, now)
	if selfService {
		program, code := reqctx.Affiliate(ctx)
		u.SetAffiliate(program, code, s.repo.NextIdentity, now)
	}
	// Analytics default to on for every new user; the deprecated ECONUMO_ANALYTICS
	// variable governs only the one-time migration:seed-analytics-option backfill
	// of pre-existing users, not this path.
	u.SetAnalytics(true, s.repo.NextIdentity(), now)
	if model.IsReleaseVersion(s.appVersion) {
		u.SetLastSeenVersion(s.appVersion, s.repo.NextIdentity(), now)
	}
	// The currency option stores an ID: seed the resolved default. Reads treat
	// a user without a live currency id as data corruption, so a missing
	// default-currency row fails registration instead of minting such a user.
	defaultID, cerr := s.currency.GetIDByCode(ctx, u.ID.String(), s.currency.DefaultCode())
	if cerr != nil {
		return nil, cerr
	}
	u.UpdateCurrency(defaultID, now)
	if selfService && s.trialDays > 0 {
		until := model.TrialEnd(now, s.trialDays)
		u.SetAccess(model.AccessLevelFull, &until, now)
	}
	if requireVerification {
		u.RequireEmailVerification()
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if proven {
			if _, err := s.regrantLifetime(ctx, u, email, now); err != nil {
				return err
			}
		}
		if err := s.repo.Save(ctx, u); err != nil {
			return err
		}
		if err := s.stampActive(ctx, u.ID, now); err != nil {
			return err
		}
		if !u.EmailVerified {
			return nil
		}
		return s.connectToActiveUsers(ctx, u.ID)
	}); err != nil {
		return nil, err
	}
	return u, nil
}

// connectToActiveUsers runs inside the transaction that creates the user or
// verifies its email, so a failure leaves neither that write nor a partial set
// of connections. It sees only committed users: on PostgreSQL two of these
// transactions running at once can each miss the other, and
// connection:connect-all repairs the pair.
func (s *Service) connectToActiveUsers(ctx context.Context, id vo.Id) error {
	if s.autoConnect == nil {
		return nil
	}
	others, err := s.repo.ListConnectableUserIDs(ctx)
	if err != nil {
		return err
	}
	for _, other := range others {
		if other == id {
			continue
		}
		if err := s.autoConnect.ConnectUsers(ctx, id, other); err != nil {
			return err
		}
	}
	return nil
}

// connectNewlyVerified gives a user whose email has just been verified the
// auto-connect its sign-up skipped. wasVerified is the flag read before the
// write, so a user who was already verified is never connected again.
func (s *Service) connectNewlyVerified(ctx context.Context, wasVerified bool, u *model.User) error {
	if wasVerified || !u.EmailVerified || !u.IsActive {
		return nil
	}
	return s.connectToActiveUsers(ctx, u.ID)
}
