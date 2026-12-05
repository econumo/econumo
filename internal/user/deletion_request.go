package user

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var errDeletionNotWired = errors.New("user deletion is not wired")

// RequestUserDeletion emails a code that confirms the deletion. The password
// is checked only where one can be used to sign in: a passwordless user, or
// any user on a server with password sign-in disabled, has only the mailbox.
// In desktop mode nothing is emailed: the request is stored confirmed and the
// code is returned to the caller that passed the password check.
func (s *Service) RequestUserDeletion(ctx context.Context, userID vo.Id, req model.RequestUserDeletionRequest) (*model.RequestUserDeletionResult, error) {
	desktop := s.deletionCfg.Desktop
	if s.deletionRequests == nil || (s.deletionSender == nil && !desktop) {
		return nil, errDeletionNotWired
	}
	if desktop {
		if err := s.requireOwnSession(ctx, userID, req.TokenID); err != nil {
			return nil, err
		}
	}
	if err := s.countAttempt(ctx, RateScopeRequestUserDeletion, userID.String()); err != nil {
		return nil, err
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.Algorithm != model.AlgorithmNone && !s.passwordLoginDisabled &&
		!s.hasher.Verify(u.Algorithm, u.Password, req.Password, u.Salt) {
		return nil, &errs.ValidationError{Msg: "Password is not correct", MsgCode: errs.CodeUserPasswordIncorrect}
	}
	to, err := s.encode.Decode(u.Email)
	if err != nil {
		return nil, err
	}
	code, err := generatePasswordCode()
	if err != nil {
		return nil, err
	}
	r := model.NewDeletionRequest(vo.NewId(), u.ID, u.Email, HashResetCode(code), s.clock.Now())
	// Fenced on the generation read with the verified password, under the row
	// lock, for the reasons given on issueEmailChangeCode.
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if lerr := s.repo.LockRow(ctx, u.ID); lerr != nil {
			return lerr
		}
		// A handler that authenticated before a mark committed can read the
		// user after it, past the generation fence; the mark revoked this
		// caller, so the answer is the fence's. So is a row wiped meanwhile.
		if s.deletion != nil {
			st, gerr := s.deletion.GetState(ctx, u.ID)
			if gerr != nil {
				if isNotFound(gerr) {
					return errs.NewUnauthorized("Invalid access token")
				}
				return gerr
			}
			if st.MarkedAt != nil {
				return errs.NewUnauthorized("Invalid access token")
			}
		}
		if derr := s.deletionRequests.DeleteByUser(ctx, u.ID); derr != nil {
			return derr
		}
		rows, serr := s.deletionRequests.Save(ctx, r, u.CredentialsGeneration)
		if serr != nil {
			return serr
		}
		if rows != 1 {
			return errs.NewUnauthorized("Invalid access token")
		}
		if !desktop {
			return nil
		}
		stamped, cerr := s.deletionRequests.Confirm(ctx, r.ID, u.ID, s.clock.Now())
		if cerr != nil {
			return cerr
		}
		if stamped != 1 {
			return fmt.Errorf("confirm deletion request: stamped %d rows, want 1", stamped)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if desktop {
		return &model.RequestUserDeletionResult{Code: code}, nil
	}
	if err := s.deletionSender.SendDeletionCode(ctx, strings.TrimSpace(to), u.Name, code); err != nil {
		return nil, err
	}
	return &model.RequestUserDeletionResult{}, nil
}

// requireOwnSession refuses any credential but the user's own session. On
// desktop the deletion request answers with the proof for an immediate wipe,
// and a passwordless profile has no other gate, so a personal or OAuth token
// handed to another program must not obtain it.
func (s *Service) requireOwnSession(ctx context.Context, userID, tokenID vo.Id) error {
	refused := &errs.AccessDeniedError{Msg: "Invalid credentials.", Code: errs.CodeInvalidCredentials}
	if tokenID.IsZero() {
		return refused
	}
	tok, err := s.tokens.GetByID(ctx, tokenID)
	if err != nil {
		if isNotFound(err) {
			return refused
		}
		return err
	}
	if tok.Kind != model.TokenKindSession || !tok.UserID.Equal(userID) {
		return refused
	}
	return nil
}

// ConfirmUserDeletion checks the code and stamps the request as confirmed. It
// marks nobody: ScheduleUserDeletion does, within DeletionScheduleWindow.
func (s *Service) ConfirmUserDeletion(ctx context.Context, userID vo.Id, req model.ConfirmUserDeletionRequest) (*model.ConfirmUserDeletionResult, error) {
	if s.deletionRequests == nil || s.deletion == nil {
		return nil, errDeletionNotWired
	}
	key := userID.String()
	if err := s.allowAttempt(ctx, RateScopeConfirmUserDeletion, key); err != nil {
		return nil, err
	}
	attempt, err := s.reserveAttempt(RateScopeConfirmUserDeletion, key)
	if err != nil {
		return nil, err
	}
	defer attempt.giveBack()
	invalid := &errs.ValidationError{Msg: "The confirmation code is not valid.", MsgCode: errs.CodeUserVerificationCodeInvalid}

	r, err := s.deletionRequests.GetByUser(ctx, userID)
	if err != nil {
		if isNotFound(err) {
			attempt.keep()
			return nil, invalid
		}
		return nil, err
	}
	if HashResetCode(strings.TrimSpace(req.Code)) != r.Code {
		attempt.keep()
		return nil, invalid
	}
	expired := &errs.ValidationError{Msg: "The code is expired", MsgCode: errs.CodeUserVerificationCodeExpired}
	if r.IsExpired(s.clock.Now()) {
		attempt.keep()
		return nil, expired
	}
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if lerr := s.repo.LockRow(ctx, userID); lerr != nil {
			return lerr
		}
		u, gerr := s.repo.GetByID(ctx, userID)
		if gerr != nil {
			return gerr
		}
		// The code proves the mailbox it was sent to, and an email change does
		// not bump the credentials generation, so the address is compared here.
		if u.Email != r.Email {
			return invalid
		}
		// Again under the lock: the confirm may have waited behind another
		// writer of the row while the code ran out.
		if r.IsExpired(s.clock.Now()) {
			return expired
		}
		stamped, cerr := s.deletionRequests.Confirm(ctx, r.ID, userID, s.clock.Now())
		if cerr != nil {
			return cerr
		}
		if stamped == 1 {
			return nil
		}
		// Nothing stamped: either a repeat of a confirm that landed, or the row
		// read above was replaced or dropped in the meantime.
		cur, rerr := s.deletionRequests.GetByUser(ctx, userID)
		if rerr != nil {
			if isNotFound(rerr) {
				return invalid
			}
			return rerr
		}
		if cur.ID != r.ID || cur.ConfirmedAt == nil {
			return invalid
		}
		return nil
	}); err != nil {
		if errors.Is(err, invalid) || errors.Is(err, expired) {
			attempt.keep()
		}
		return nil, err
	}
	s.clearAttempt(RateScopeConfirmUserDeletion, key)
	attempt.keep()
	return &model.ConfirmUserDeletionResult{}, nil
}

// ScheduleUserDeletion marks the user once the code was confirmed, which
// revokes every credential, the presenting session included. The code is
// presented again so that another credential of the same user cannot finish a
// deletion it never saw the code for; its guesses share the confirm's counter.
// Only the schedule window applies here, not the code's own expiry.
// In desktop mode the mark is followed by the wipe in the same transaction,
// under the wipe's locks, so a failure leaves the user unmarked.
func (s *Service) ScheduleUserDeletion(ctx context.Context, userID vo.Id, req model.ScheduleUserDeletionRequest) (*model.ScheduleUserDeletionResult, error) {
	if s.deletionRequests == nil || s.deletion == nil {
		return nil, errDeletionNotWired
	}
	desktop := s.deletionCfg.Desktop
	if desktop && (s.wiper == nil || s.audit == nil) {
		return nil, errors.New("wipe is not wired")
	}
	key := userID.String()
	// The shared wrong-code count refuses first, so a user over it spends no
	// IP allowance; the IP cap is this endpoint's own.
	attempt, err := s.reserveAttempt(RateScopeConfirmUserDeletion, key)
	if err != nil {
		return nil, err
	}
	defer attempt.giveBack()
	if err := s.allowAttempt(ctx, RateScopeScheduleUserDeletion, key); err != nil {
		return nil, err
	}
	invalid := &errs.ValidationError{Msg: "The confirmation code is not valid.", MsgCode: errs.CodeUserVerificationCodeInvalid}
	expired := &errs.ValidationError{Msg: "The code is expired", MsgCode: errs.CodeUserVerificationCodeExpired}
	if desktop {
		// The request's Idempotency-Key is recorded by the first top-level
		// transaction, after its work: were that the wipe, the key row would be
		// written naming the user after Erase deleted the user's keys. This empty
		// one records it while the user exists; the wipe then deletes it.
		if err := s.tx.WithTx(ctx, func(context.Context) error { return nil }); err != nil {
			return nil, err
		}
	}
	stale := false
	if err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if desktop {
			if lerr := s.lockForWipe(ctx, userID); lerr != nil {
				return lerr
			}
		} else if lerr := s.repo.LockRow(ctx, userID); lerr != nil {
			return lerr
		}
		r, gerr := s.deletionRequests.GetByUser(ctx, userID)
		if gerr != nil {
			if isNotFound(gerr) {
				return invalid
			}
			return gerr
		}
		if r.ConfirmedAt == nil {
			return invalid
		}
		// Before the window check, so a wrong code changes nothing.
		if HashResetCode(strings.TrimSpace(req.Code)) != r.Code {
			return invalid
		}
		// The clock is read under the lock: the call may have waited behind
		// another writer of the row while the window ran out. The stale row is
		// deleted by committing, so the refusal is returned after the commit.
		if r.ScheduleWindowPassed(s.clock.Now()) {
			stale = true
			_, cerr := s.deletionRequests.Consume(ctx, r.ID, userID)
			return cerr
		}
		u, uerr := s.repo.GetByID(ctx, userID)
		if uerr != nil {
			return uerr
		}
		// As in ConfirmUserDeletion: the code proved the mailbox it was sent to.
		if u.Email != r.Email {
			return invalid
		}
		taken, cerr := s.deletionRequests.Consume(ctx, r.ID, userID)
		if cerr != nil {
			return cerr
		}
		if taken != 1 {
			return invalid
		}
		if merr := s.markForDeletion(ctx, userID, model.DeletionReasonSelf); merr != nil {
			return merr
		}
		if !desktop {
			return nil
		}
		return s.eraseMarked(ctx, userID, model.DeletionReasonSelf)
	}); err != nil {
		if errors.Is(err, invalid) {
			attempt.keep()
		}
		return nil, err
	}
	if stale {
		return nil, expired
	}
	s.clearAttempt(RateScopeConfirmUserDeletion, key)
	attempt.keep()
	return &model.ScheduleUserDeletionResult{}, nil
}
