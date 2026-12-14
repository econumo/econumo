package apiparity

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// A full-scope personal token of the owner, which the middleware admits on
// every route: only the audit event list's own session check refuses it.
const (
	FullPATToken   = "eco_pat_owner-full-pat-0000000000000000000000000000"
	FullPATTokenID = "99999999-9999-9999-9999-9999999999f1"
)

// SeedFullPAT adds FullPATToken.
func SeedFullPAT(t *testing.T, h *Harness) {
	t.Helper()
	fixture.New(t, h.db).AccessToken(fixture.AccessToken{ID: FullPATTokenID, UserID: OwnerID, Kind: model.TokenKindPersonal,
		TokenHash: appuser.HashAccessToken(FullPATToken), Name: "Full", Scope: string(model.TokenScopeFull)})
}

// SeedAuditEvents adds the Notes app's write tokens and an activity history:
// the owner's three writes (one on OwnerAccount, one on an account that does
// not exist), four reads of transactions by Notes (one refused), one read by
// Claude, five requests refused by the ceiling folded into one row, one row
// of the guest's, and the owner's personal token "Full": a read, a write to a
// route no app may call and an Apple Wallet event received. Ids increase with time, as the writer mints them.
func SeedAuditEvents(t *testing.T, h *Harness) {
	t.Helper()
	SeedAppWriteTokens(t, h)
	day := ClockTime.UTC().Truncate(24 * time.Hour)
	const guestGrant = "e2000000-0000-0000-0000-0000000000a1"
	rows := []struct {
		user, client, grant, name, source, subject, verb, kind, outcome string
		count                                                           int
		resourceType, resourceID, foldKey                               any
	}{
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "transaction", "added", "write", "ok", 1, "transaction", Txn1, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "account", "changed", "write", "ok", 1, "account", OwnerAccount, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "account", "deleted", "write", "ok", 1, "account", "a0000000-0000-0000-0000-0000000000ff", nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "transaction", "read", "read", "ok", 1, nil, nil, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "transaction", "read", "read", "ok", 1, nil, nil, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "transaction", "read", "read", "refused", 1, nil, nil, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "transaction", "read", "read", "ok", 1, nil, nil, nil},
		{OwnerID, OAuthClientID, OAuthGrantID, "Claude", "app", "account", "read", "read", "ok", 1, nil, nil, nil},
		{OwnerID, AppGlobalClientID, AppWriteGrantID, "Notes", "app", "request", "denied", "read", "refused", 5, nil, nil,
			AppWriteGrantID + "@" + day.Format("2006-01-02 15:04")},
		{GuestID, OAuthClientID, guestGrant, "Claude", "app", "transaction", "added", "write", "ok", 1, "transaction", Txn2, nil},
		{OwnerID, FullPATTokenID, FullPATTokenID, "Full", "token", "account", "read", "read", "ok", 1, nil, nil, nil},
		{OwnerID, FullPATTokenID, FullPATTokenID, "Full", "token", "request", "sent", "write", "ok", 1, nil, nil, nil},
		{OwnerID, FullPATTokenID, FullPATTokenID, "Full", "token", "import_event", "received", "write", "ok", 1, nil, nil, nil},
	}
	for i, r := range rows {
		id := fmt.Sprintf("ac000000-0000-0000-0000-0000000000%02d", i+1)
		at := day.Add(time.Duration(i+1) * time.Second).Format(time.DateTime)
		if _, err := h.db.Raw.ExecContext(context.Background(), h.db.Rebind(`INSERT INTO audit_events
			(id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			id, r.user, r.client, r.grant, r.name, r.source, r.subject, r.verb, r.kind, r.outcome, r.count,
			r.resourceType, r.resourceID, r.foldKey, at); err != nil {
			t.Fatal(err)
		}
	}
}
