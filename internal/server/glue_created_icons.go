package server

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	appaccount "github.com/econumo/econumo/internal/account"
	appbudget "github.com/econumo/econumo/internal/budget"
	appcategory "github.com/econumo/econumo/internal/category"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type createdIconsAssigner interface {
	AssignCreatedIcons(ctx context.Context, ownerID vo.Id, kind string, budgetID vo.Id, ids []vo.Id)
}

type createdIconsTx interface {
	TxValue(ctx context.Context, key any, init func() any) (any, bool)
	AfterCommit(ctx context.Context, key any, fn func(ctx context.Context)) bool
}

// CreatedIcons hands the categories, accounts and envelopes created on the
// placeholder icon to onboarding's AI icon assignment once their transaction
// commits: the job reads on another connection, so before the commit it would
// find nothing. What one transaction created goes as one request per owner,
// kind and budget (an onboarding step creates many rows at once).
type CreatedIcons struct {
	tx    createdIconsTx
	icons createdIconsAssigner
}

var (
	_ appcategory.CreatedIcons = (*CreatedIcons)(nil)
	_ appaccount.CreatedIcons  = (*CreatedIcons)(nil)
	_ appbudget.CreatedIcons   = (*CreatedIcons)(nil)
)

func NewCreatedIcons(tx createdIconsTx, icons createdIconsAssigner) *CreatedIcons {
	return &CreatedIcons{tx: tx, icons: icons}
}

func (c *CreatedIcons) CategoryCreated(ctx context.Context, ownerID, id vo.Id) {
	c.note(ctx, createdGroup{owner: ownerID, kind: model.SuggestIconCategory}, id)
}

func (c *CreatedIcons) AccountCreated(ctx context.Context, ownerID, id vo.Id) {
	c.note(ctx, createdGroup{owner: ownerID, kind: model.SuggestIconAccount}, id)
}

func (c *CreatedIcons) EnvelopeCreated(ctx context.Context, ownerID, budgetID, id vo.Id) {
	c.note(ctx, createdGroup{owner: ownerID, kind: model.SuggestIconEnvelope, budget: budgetID}, id)
}

type createdGroup struct {
	owner  vo.Id
	kind   string
	budget vo.Id
}

type createdBatch struct {
	mu    sync.Mutex
	order []createdGroup
	ids   map[createdGroup][]vo.Id
}

type createdIconsKey struct{}

// importIconReviewKey marks a create made by the CSV import: the import's own
// icon review asks about everything it created, in one batch after its last
// chunk, so asking here as well would pay twice.
type importIconReviewKey struct{}

func withImportIconReview(ctx context.Context) context.Context {
	return context.WithValue(ctx, importIconReviewKey{}, true)
}

func (c *CreatedIcons) note(ctx context.Context, g createdGroup, id vo.Id) {
	if ctx.Value(importIconReviewKey{}) != nil {
		return
	}
	v, inTx := c.tx.TxValue(ctx, createdIconsKey{}, func() any { return &createdBatch{ids: map[createdGroup][]vo.Id{}} })
	if !inTx {
		c.assign(ctx, g, []vo.Id{id})
		return
	}
	b := v.(*createdBatch)
	b.mu.Lock()
	if _, seen := b.ids[g]; !seen {
		b.order = append(b.order, g)
	}
	b.ids[g] = append(b.ids[g], id)
	b.mu.Unlock()
	c.tx.AfterCommit(ctx, createdIconsKey{}, func(ctx context.Context) {
		b.mu.Lock()
		order, ids := b.order, b.ids
		b.mu.Unlock()
		for _, g := range order {
			c.assign(ctx, g, ids[g])
		}
	})
}

// assign runs right after a commit, inside the request: a panic must not turn
// a committed create into an error response.
func (c *CreatedIcons) assign(ctx context.Context, g createdGroup, ids []vo.Id) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "new item icons panicked", "user_id", g.owner.String(), "kind", g.kind, "err_type", fmt.Sprintf("%T", r))
		}
	}()
	c.icons.AssignCreatedIcons(ctx, g.owner, g.kind, g.budget, ids)
}
