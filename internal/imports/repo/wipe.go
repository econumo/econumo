package repo

import (
	"context"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/shared/vo"
)

// LockLinksAppliedToUserForWipe locks, in id order, the links
// ClearAppliedRefsToUser will rewrite (FOR UPDATE on PostgreSQL, a plain read
// on SQLite). The wipe takes it before the user's accounts: a queue writer
// locks its link and then writes a transaction on the account, so the clear
// waiting on that link while the wipe held the account would deadlock.
func (r *Repo) LockLinksAppliedToUserForWipe(ctx context.Context, userID vo.Id) error {
	_, err := r.q.LockImportLinksAppliedToUserForWipe(ctx, r.db(ctx), userID.String())
	return err
}

// ClearAppliedRefsToUser nulls the applied category, payee, tag and rule of
// other users' import links that point at the user's rows. Those columns have
// no foreign key, so deleting the user would otherwise leave them dangling;
// the user's own links go with the import_sources cascade.
func (r *Repo) ClearAppliedRefsToUser(ctx context.Context, userID vo.Id) error {
	for _, run := range []func(context.Context, backend.DBTX, string) error{
		r.q.ClearImportLinkAppliedCategoryOfUser,
		r.q.ClearImportLinkAppliedPayeeOfUser,
		r.q.ClearImportLinkAppliedTagOfUser,
		r.q.ClearImportLinkAppliedRuleOfUser,
	} {
		if err := run(ctx, r.db(ctx), userID.String()); err != nil {
			return err
		}
	}
	return nil
}
