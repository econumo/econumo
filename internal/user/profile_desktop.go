// Desktop profile use cases. Only the desktop routes, which require the
// per-launch desktop key, reach them: a passwordless open or create from any
// other local program would hand out a session for nothing.
package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) ListProfiles(ctx context.Context) (*model.GetProfileListResult, error) {
	ids, err := s.repo.ListActiveUserIDs(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]model.ProfileResult, 0, len(ids))
	for _, id := range ids {
		u, err := s.repo.GetByID(ctx, id)
		if err != nil {
			// Deleted between the two reads: the list is simply one shorter.
			if _, ok := errs.AsNotFound(err); ok {
				continue
			}
			return nil, err
		}
		hasPassword := 0
		if u.HasPassword() {
			hasPassword = 1
		}
		items = append(items, model.ProfileResult{ID: u.ID.String(), Name: u.Name, Avatar: u.Avatar, HasPassword: hasPassword})
	}
	return &model.GetProfileListResult{Items: items}, nil
}

// OpenProfile signs in to a profile by id. Unknown, malformed and inactive ids
// answer exactly like a wrong password, as login does.
func (s *Service) OpenProfile(ctx context.Context, req model.OpenProfileRequest, userAgent string) (*model.LoginResult, error) {
	invalid := &errs.UnauthorizedError{Msg: "Invalid credentials.", Code: errs.CodeInvalidCredentials}
	id, err := vo.ParseId(req.ID)
	if err != nil {
		return nil, invalid
	}
	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil, invalid
		}
		return nil, err
	}
	if !u.IsActive {
		return nil, invalid
	}
	now := s.clock.Now()
	if u.HasPassword() {
		// Counted only after the lookup, so the keys are real profile ids and a
		// spray of invented ones cannot evict them.
		attempt, err := s.reserveAttempt(RateScopeOpenProfile, u.ID.String())
		if err != nil {
			return nil, err
		}
		defer attempt.giveBack()
		if !s.hasher.Verify(u.Algorithm, u.Password, req.Password, u.Salt) {
			attempt.keep()
			return nil, invalid
		}
		s.clearAttempt(RateScopeOpenProfile, u.ID.String())
		s.rehashLegacyPassword(ctx, u, req.Password, now)
	}
	return s.startSession(ctx, u, userAgent, "", nil, now, u.CredentialsGeneration)
}

// CreateProfile creates an operator-trusted user (no trial, no email
// verification), passwordless when req.Password is empty, and signs it in.
func (s *Service) CreateProfile(ctx context.Context, req model.CreateProfileRequest, userAgent string) (*model.LoginResult, error) {
	var (
		u   *model.User
		err error
	)
	if req.Password == "" {
		u, err = s.persistNewUser(ctx, req.Name, req.Email, func(id vo.Id, encryptedEmail, avatar string, now time.Time) *model.User {
			return model.NewPasswordlessUser(id, encryptedEmail, req.Name, avatar, now)
		}, false, false, true)
	} else {
		u, err = s.createUser(ctx, req.Name, req.Email, req.Password, false)
	}
	if err != nil {
		return nil, err
	}
	return s.startSession(ctx, u, userAgent, "", nil, s.clock.Now(), u.CredentialsGeneration)
}

// SetPassword gives a passwordless profile its first password. It is a
// credential change like UpdatePassword: the other sessions, opened without
// any password, are revoked, while the presenting session and PATs stay.
func (s *Service) SetPassword(ctx context.Context, userID, currentTokenID vo.Id, req model.SetPasswordRequest) (*model.SetPasswordResult, error) {
	incorrect := &errs.ValidationError{Msg: "Password is not correct", MsgCode: errs.CodeUserPasswordIncorrect}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.HasPassword() {
		return nil, incorrect
	}
	newHash, err := s.hasher.Hash(req.Password)
	if err != nil {
		return nil, err
	}
	if err := s.replaceCredential(ctx, u, currentTokenID, newHash, model.AlgorithmArgon2id, incorrect); err != nil {
		return nil, err
	}
	return &model.SetPasswordResult{}, nil
}

// RemovePassword makes a profile passwordless after confirming its current
// password, with UpdatePassword's cascade.
func (s *Service) RemovePassword(ctx context.Context, userID, currentTokenID vo.Id, req model.RemovePasswordRequest) (*model.RemovePasswordResult, error) {
	incorrect := &errs.ValidationError{Msg: "Password is not correct", MsgCode: errs.CodeUserPasswordIncorrect}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !s.hasher.Verify(u.Algorithm, u.Password, req.Password, u.Salt) {
		return nil, incorrect
	}
	if err := s.replaceCredential(ctx, u, currentTokenID, "", model.AlgorithmNone, incorrect); err != nil {
		return nil, err
	}
	return &model.RemovePasswordResult{}, nil
}
