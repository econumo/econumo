package authserver

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type invalidation struct {
	scope *vo.Id // nil: every user with a grant or an approval of the client
	// actor, the caller of a user route, is locked even when it holds no grant
	// or approval.
	actor *vo.Id
	// locked runs right after the locks, before the affected user set is
	// checked, so its refusal wins over a retry for new users. before runs
	// under the locks once that set is confirmed, before anything is dropped;
	// after runs once everything is dropped.
	locked func(ctx context.Context) error
	before func(ctx context.Context) error
	after  func(ctx context.Context) error
	// resourceOnly, read after before, narrows what is dropped to the
	// assistants' connections to the app's MCP server. Every affected user is
	// locked all the same: before may find that everything goes.
	resourceOnly func() bool
}

// errSkipInvalidation, returned by a before hook, means the situation changed
// and nothing is to be done: invalidateApp rolls back and returns it.
var errSkipInvalidation = errors.New("invalidation skipped")

// deleteAppAttempts bounds how often invalidateApp starts over because a user
// it had not locked got a grant or an approval before it took the client lock.
const deleteAppAttempts = 5

var errAffectedUsersChanged = errors.New("grants or approvals for unlocked users appeared")

// invalidateApp drops the client's outstanding codes and approvals and revokes
// its grants with their access tokens, in one transaction, and returns how
// many live grants it revoked.
//
// Revoking a grant's tokens, like minting a code or a grant, needs its user's
// row lock, taken before the client lock (the order approve and exchange use).
// A user who got a grant or an approval after the users were read cannot be
// locked once the client lock is held without inverting that order, so the
// attempt rolls back and starts over with that user locked too. The client
// lock closes the race with a concurrent exchange: its grant either commits
// before the lock and is revoked here, or comes after and finds its code gone.
func (s *Service) invalidateApp(ctx context.Context, clientID vo.Id, inv invalidation) (int, error) {
	n, err := s.invalidateAppRaw(ctx, clientID, inv)
	return n, publicAppErr(err)
}

// invalidateAppRaw returns errAppGone, not appNotFound, when the client row is
// gone by the time it is locked.
func (s *Service) invalidateAppRaw(ctx context.Context, clientID vo.Id, inv invalidation) (int, error) {
	var users []vo.Id
	if inv.actor != nil {
		users = addUsers(users, *inv.actor)
	}
	if inv.scope != nil {
		users = addUsers(users, *inv.scope)
	} else {
		grants, err := s.repo.ListClientGrants(ctx, clientID)
		if err != nil {
			return 0, err
		}
		approved, err := s.repo.ListApprovedInstallUsers(ctx, clientID)
		if err != nil {
			return 0, err
		}
		users = addUsers(users, affectedUsers(grants, approved)...)
	}
	for range deleteAppAttempts {
		revoked, seen, err := s.invalidateAttempt(ctx, clientID, inv, users)
		if !errors.Is(err, errAffectedUsersChanged) {
			return revoked, err
		}
		users = addUsers(users, seen...)
	}
	return 0, ErrAppBusy
}

// invalidateAttempt returns errAffectedUsersChanged with the users read under
// the client lock when one of them is outside users.
func (s *Service) invalidateAttempt(ctx context.Context, clientID vo.Id, inv invalidation, users []vo.Id) (int, []vo.Id, error) {
	revoked := 0
	var seen []vo.Id
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		revoked, seen = 0, nil
		if err := s.lockUsersAndClient(ctx, clientID, users); err != nil {
			return err
		}
		if inv.locked != nil {
			if err := inv.locked(ctx); err != nil {
				return err
			}
		}
		grants, err := s.repo.ListClientGrants(ctx, clientID)
		if err != nil {
			return err
		}
		if inv.scope == nil {
			approved, err := s.repo.ListApprovedInstallUsers(ctx, clientID)
			if err != nil {
				return err
			}
			seen = affectedUsers(grants, approved)
			if slices.ContainsFunc(seen, func(u vo.Id) bool { return !slices.ContainsFunc(users, u.Equal) }) {
				return errAffectedUsersChanged
			}
		}
		if inv.before != nil {
			if err := inv.before(ctx); err != nil {
				return err
			}
		}
		if inv.resourceOnly != nil && inv.resourceOnly() {
			revoked, err = s.dropAssistants(ctx, clientID, inv.scope, grants, s.clock.Now())
		} else {
			revoked, err = s.dropClientAccess(ctx, clientID, inv.scope, grants, s.clock.Now())
		}
		if err != nil {
			return err
		}
		if inv.after != nil {
			return inv.after(ctx)
		}
		return nil
	})
	if err != nil {
		return 0, seen, err
	}
	return revoked, nil, nil
}

// dropClientAccess runs under the locks lockUsersAndClient takes; current is
// the client's grants read under them.
func (s *Service) dropClientAccess(ctx context.Context, clientID vo.Id, scope *vo.Id, current []model.OAuthGrant, now time.Time) (int, error) {
	if err := s.dropAppNotifications(ctx, clientID, scope); err != nil {
		return 0, err
	}
	if _, err := s.repo.DeleteClientCodes(ctx, clientID, scope); err != nil {
		return 0, err
	}
	if _, err := s.repo.DropClientApprovals(ctx, clientID, scope, now.UTC()); err != nil {
		return 0, err
	}
	if scope != nil {
		return s.revokeGrants(ctx, grantsWhere(current, func(g *model.OAuthGrant) bool { return g.UserID.Equal(*scope) }), now)
	}
	return s.revokeAllGrants(ctx, clientID, current, now, s.repo.RevokeClientGrants)
}

// dropAssistants ends the assistants' connections to the app's MCP server, only
// scope's when it is set, and nothing else, under the same locks as
// dropClientAccess.
func (s *Service) dropAssistants(ctx context.Context, appID vo.Id, scope *vo.Id, current []model.OAuthGrant, now time.Time) (int, error) {
	if _, err := s.repo.DeleteResourceCodes(ctx, appID, scope); err != nil {
		return 0, err
	}
	theirs := grantsWhere(current, func(g *model.OAuthGrant) bool {
		return g.IsFor(appID) && (scope == nil || g.UserID.Equal(*scope))
	})
	if scope != nil {
		return s.revokeGrants(ctx, theirs, now)
	}
	return s.revokeAllGrants(ctx, appID, theirs, now, s.repo.RevokeResourceGrants)
}

func grantsWhere(grants []model.OAuthGrant, keep func(g *model.OAuthGrant) bool) []model.OAuthGrant {
	var out []model.OAuthGrant
	for i := range grants {
		if keep(&grants[i]) {
			out = append(out, grants[i])
		}
	}
	return out
}

// revokeGrants counts only grants this call revoked.
func (s *Service) revokeGrants(ctx context.Context, grants []model.OAuthGrant, now time.Time) (int, error) {
	revoked := 0
	for _, g := range grants {
		n, err := s.repo.RevokeGrant(ctx, g.ID, now)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if err := s.creds.RevokeOAuthGrantTokens(ctx, g.ID); err != nil {
			return 0, err
		}
		if g.IsLive(now) {
			revoked++
		}
	}
	return revoked, nil
}

// revokeAllGrants is revokeGrants for every user of the client: sweep then
// revokes any grant the read under the lock missed.
func (s *Service) revokeAllGrants(ctx context.Context, clientID vo.Id, current []model.OAuthGrant, now time.Time,
	sweep func(ctx context.Context, clientID vo.Id, now time.Time) ([]vo.Id, error)) (int, error) {
	revoked, err := s.revokeGrants(ctx, current, now)
	if err != nil {
		return 0, err
	}
	missed, err := sweep(ctx, clientID, now)
	if err != nil {
		return 0, err
	}
	for _, g := range missed {
		if err := s.creds.RevokeOAuthGrantTokens(ctx, g); err != nil {
			return 0, err
		}
		// Committed after the read, so it is new.
		revoked++
	}
	return revoked, nil
}

func (s *Service) lockUsersAndClient(ctx context.Context, id vo.Id, users []vo.Id) error {
	for _, u := range users {
		if _, err := s.creds.LockForOAuth(ctx, u); err != nil {
			if _, ok := errs.AsNotFound(err); ok {
				return errs.NewNotFound("user not found")
			}
			return err
		}
	}
	if err := s.repo.LockClient(ctx, id); err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return errAppGone
		}
		return err
	}
	return nil
}

// errAppGone is the client lock finding no client row; the public operations
// report it as appNotFound through publicAppErr.
var errAppGone = errors.New("the app is gone")

func publicAppErr(err error) error {
	if errors.Is(err, errAppGone) {
		return appNotFound()
	}
	return err
}

func affectedUsers(grants []model.OAuthGrant, approved []vo.Id) []vo.Id {
	users := slices.Clone(approved)
	for _, g := range grants {
		users = append(users, g.UserID)
	}
	return users
}

// addUsers keeps users sorted by id and free of duplicates: the lock order.
func addUsers(users []vo.Id, more ...vo.Id) []vo.Id {
	for _, u := range more {
		if !slices.ContainsFunc(users, u.Equal) {
			users = append(users, u)
		}
	}
	slices.SortFunc(users, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })
	return users
}
