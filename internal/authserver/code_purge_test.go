package authserver

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type countingCodeRepo struct {
	*authrepo.Repo
	purged []int64
}

func (c *countingCodeRepo) PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error) {
	n, err := c.Repo.PurgeExpiredCodes(ctx, before, limit)
	c.purged = append(c.purged, n)
	return n, err
}

// The scheduled pass also clears expired codes, in batches, so a server whose
// clients never refresh does not keep every code it issued.
func TestCodePurger_DeletesExpiredCodesInBatches(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := f.User(fixture.User{Name: "a", Email: "purge-codes@example.test"})
	client := f.OAuthClient(fixture.OAuthClient{Name: "Claude", RedirectURIs: []string{"https://claude.test/cb"}, IsGlobal: true})
	now := time.Date(2026, 12, 7, 10, 4, 1, 0, time.UTC)
	insert := func(hash string, expires time.Time) {
		db.Exec(t, db.Rebind(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope) VALUES (?, ?, ?, 'x', 'c', 'r', 1, ?, ?, 'mcp')`),
			hash, client, user, now.Add(-time.Hour), expires)
	}
	for i := range codePurgeBatch + 5 {
		insert(fmt.Sprintf("old-%d", i), now.Add(-time.Minute))
	}
	insert("live", now.Add(time.Minute))

	codes := &countingCodeRepo{Repo: authrepo.NewRepo(db.Engine, db.TX)}
	NewCodePurger(codes, &fixedClock{t: now}).purge(context.Background())

	if !slices.Equal(codes.purged, []int64{codePurgeBatch, 5}) {
		t.Fatalf("codes purged per call = %v, want [%d 5]", codes.purged, codePurgeBatch)
	}
	var left []string
	rows, err := db.Raw.QueryContext(context.Background(), `SELECT code_hash FROM oauth_authorization_codes`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		left = append(left, h)
	}
	if !slices.Equal(left, []string{"live"}) {
		t.Fatalf("codes left = %v, want [live]", left)
	}
}
