// Package port holds the cross-cutting seam interfaces every feature consumes:
// the clock and the transaction runner. One
// canonical declaration each — features used to re-declare these locally, and
// Go's structural typing means consolidating them changes nothing at runtime.
package port

import (
	"context"
	"time"
)

// Clock supplies the current instant; the infra implementation wraps time.Now,
// tests pin a fixed instant.
type Clock interface{ Now() time.Time }

// TxRunner runs fn inside one database transaction.
type TxRunner interface {
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
}
