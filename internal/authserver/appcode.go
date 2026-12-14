package authserver

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// legacyScope is the token scope an approval mints until tokens carry the
// granted set itself: never more than was granted, so write only with both
// write and import (what scope write reaches), read otherwise.
func legacyScope(granted model.PermissionSet) model.TokenScope {
	if granted.Has(model.PermissionWrite) && granted.Has(model.PermissionImport) {
		return model.TokenScopeWrite
	}
	return model.TokenScopeRead
}

func appNotApproved() error {
	return coded("This app needs your approval before it can open.", errs.CodeAuthServerAppNotApproved)
}

// IssueAppCode mints a one-time code for an approved app, bound to the
// approved origin and to the approval it is issued under. It is checked and
// written under the user row lock and the client's share lock, so an
// invalidation either ran first and there is no approval, or runs after and
// deletes this code. It never writes the client row: every user of a global
// app would queue on it, and nothing needs the mark (global clients are never
// purged, an app installed by address is marked used at install).
func (s *Service) IssueAppCode(ctx context.Context, userID, tokenID vo.Id, req model.IssueAppCodeRequest) (model.IssueAppCodeResult, error) {
	if err := s.appRoute(ctx, userID, tokenID); err != nil {
		return model.IssueAppCodeResult{}, err
	}
	if !validChallenge(req.CodeChallenge) {
		return model.IssueAppCodeResult{}, errs.NewValidation("Validation failed",
			errs.FieldError{Key: "codeChallenge", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
	}
	id := vo.MustParseId(req.ID)
	if s.limiter != nil {
		// Keyed by user and app, so one app's sign-ins never spend another's.
		// Only an app the user can see is counted: an invented id must not
		// mint limiter keys.
		if _, err := s.visibleApp(ctx, userID, id); err != nil {
			return model.IssueAppCodeResult{}, err
		}
		key := userID.String() + ":" + id.String()
		if err := s.limiter.Allow(ctx, RateScopeAppCode, key); err != nil {
			return model.IssueAppCodeResult{}, err
		}
		if err := s.limiter.Reserve(RateScopeAppCode, key); err != nil {
			return model.IssueAppCodeResult{}, err
		}
	}
	reqctx.AddLogAttr(ctx, "client_id", id.String())
	raw, hash, err := newSecret()
	if err != nil {
		return model.IssueAppCodeResult{}, err
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		gen, err := s.lockLiveSession(ctx, userID, tokenID)
		if err != nil {
			return err
		}
		if err := s.repo.ShareLockClient(ctx, id); err != nil {
			if isNotFound(err) {
				return userAppNotFound()
			}
			return err
		}
		c, err := s.visibleApp(ctx, userID, id)
		if err != nil {
			return err
		}
		if s.excluded(c) {
			return appNotForServer()
		}
		in, err := s.repo.GetInstall(ctx, userID, id)
		if isNotFound(err) {
			in, err = nil, nil
		}
		if err != nil {
			return err
		}
		if in == nil {
			if in, err = s.materializeOperatorApproval(ctx, userID, c, nil); err != nil {
				return err
			}
		}
		if in == nil || in.ApprovalID == nil || in.Approved == nil || in.Approved.Origin != req.Origin ||
			!in.Covers(c.App.Manifest.Asks(c.App.Origin)) {
			return appNotApproved()
		}
		now := s.clock.Now().UTC()
		return s.repo.InsertCode(ctx, &model.OAuthAuthorizationCode{
			CodeHash: hash, ClientID: id, UserID: userID, RedirectURI: in.Approved.Origin, CodeChallenge: req.CodeChallenge,
			Resource: s.ResourceURL(), Scope: legacyScope(in.Granted), CredentialsGeneration: gen, CreatedAt: now,
			ExpiresAt: now.Add(CodeTTL), ApprovalID: in.ApprovalID,
		})
	})
	if err != nil {
		return model.IssueAppCodeResult{}, err
	}
	return model.IssueAppCodeResult{Code: raw}, nil
}
