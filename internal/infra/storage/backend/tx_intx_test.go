package backend_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/test/dbtest"
)

func TestInTx(t *testing.T) {
	db := dbtest.New(t)
	m := db.TX
	ctx := context.Background()
	if m.InTx(ctx) {
		t.Fatal("InTx outside any transaction")
	}
	var top, nested bool
	err := m.WithTx(ctx, func(ctx context.Context) error {
		top = m.InTx(ctx)
		return m.WithTx(ctx, func(ctx context.Context) error {
			nested = m.InTx(ctx)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !top || !nested {
		t.Fatalf("InTx = top %v, nested %v; want both true", top, nested)
	}
	if m.InTx(ctx) {
		t.Fatal("InTx after the transaction ended")
	}

	tx, err := db.Raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if !m.InTx(backend.ContextWithTx(ctx, tx)) {
		t.Fatal("InTx false for a context built with ContextWithTx")
	}
}
