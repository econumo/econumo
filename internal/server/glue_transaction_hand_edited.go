package server

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
	apptransaction "github.com/econumo/econumo/internal/transaction"
)

type importLinkMarkers interface {
	ClearAssignedByTransaction(ctx context.Context, transactionID vo.Id) error
}

// TransactionHandEditedImports clears who classified an imported transaction
// once the user edits it by hand. It runs inside the edit's own DB
// transaction.
type TransactionHandEditedImports struct {
	links importLinkMarkers
}

func NewTransactionHandEditedImports(links importLinkMarkers) *TransactionHandEditedImports {
	return &TransactionHandEditedImports{links: links}
}

func (a *TransactionHandEditedImports) EditedByHand(ctx context.Context, transactionID vo.Id) error {
	return a.links.ClearAssignedByTransaction(ctx, transactionID)
}

var _ apptransaction.HandEditListener = (*TransactionHandEditedImports)(nil)
