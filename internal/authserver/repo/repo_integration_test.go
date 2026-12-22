package repo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// Asserted here, not in repo.go: the authserver package tests import repo.
var _ authserver.Repository = (*authrepo.Repo)(nil)

const userA = "11111111-1111-1111-1111-111111111111"

func TestRepo_ClientCodeGrantLifecycle(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	fixture.New(t, db).User(fixture.User{ID: userA, Name: "u"})
	userID := vo.MustParseId(userA)
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)

	c := &model.OAuthClient{ID: vo.NewId(), Name: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}, CreatedAt: now}
	if err := r.InsertClient(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetClient(ctx, c.ID)
	if err != nil || got.Name != "Claude" || len(got.RedirectURIs) != 1 || got.LastUsedAt != nil {
		t.Fatalf("GetClient = %+v, %v", got, err)
	}
	if _, err := r.GetClient(ctx, vo.NewId()); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("missing client: want NotFound, got %v", err)
	}

	code := &model.OAuthAuthorizationCode{CodeHash: "h1", ClientID: c.ID, UserID: userID, RedirectURI: c.RedirectURIs[0],
		CodeChallenge: "ch", Resource: "https://x.test/mcp", Scope: model.TokenScopeMCP, CredentialsGeneration: 3, CreatedAt: now, ExpiresAt: now.Add(2 * time.Minute)}
	if err := r.InsertCode(ctx, code); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ConsumeCode(ctx, "h1"); err != nil || got.CredentialsGeneration != 3 || got.UserID != userID {
		t.Fatalf("consume = %+v %v", got, err)
	}
	if _, err := r.ConsumeCode(ctx, "h1"); err == nil {
		t.Fatal("second consume must be NotFound")
	}

	g := &model.OAuthGrant{ID: vo.NewId(), UserID: userID, ClientID: c.ID, RefreshTokenHash: "r1", Scope: model.TokenScopeMCP, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(90 * 24 * time.Hour)}
	if err := r.InsertGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	if n, err := r.RotateGrant(ctx, g.ID, "r1", "r2", now, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("rotate = %d %v", n, err)
	}
	if n, _ := r.RotateGrant(ctx, g.ID, "r1", "r3", now, now.Add(time.Hour)); n != 0 {
		t.Fatal("stale rotate must match nothing")
	}
	if _, err := r.GetGrantBySpentRefreshHash(ctx, "r1"); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("an unrecorded hash is not spent: %v", err)
	}
	if err := r.InsertSpentRefreshHash(ctx, g.ID, "r1", now); err != nil {
		t.Fatal(err)
	}
	if err := r.InsertSpentRefreshHash(ctx, g.ID, "r0", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	bySpent, err := r.GetGrantBySpentRefreshHash(ctx, "r1")
	if err != nil || bySpent.ID != g.ID || bySpent.RotatedAt == nil || bySpent.PrevRefreshTokenHash == nil || *bySpent.PrevRefreshTokenHash != "r1" {
		t.Fatalf("by spent = %+v %v", bySpent, err)
	}
	if old, err := r.GetGrantBySpentRefreshHash(ctx, "r0"); err != nil || old.ID != g.ID {
		t.Fatalf("older spent hash = %+v %v", old, err)
	}
	byCur, err := r.GetGrantByRefreshHash(ctx, "r2")
	if err != nil || byCur.ID != g.ID {
		t.Fatalf("by refresh = %+v %v", byCur, err)
	}
	byID, err := r.GetGrant(ctx, g.ID)
	if err != nil || byID.RefreshTokenHash != "r2" || byID.PrevRefreshTokenHash == nil || *byID.PrevRefreshTokenHash != "r1" {
		t.Fatalf("by id = %+v %v", byID, err)
	}
	if _, err := r.GetGrant(ctx, vo.NewId()); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("missing grant: want NotFound, got %v", err)
	}
	list, err := r.ListUnrevokedGrants(ctx, userID)
	if err != nil || len(list) != 1 || list[0].ClientName != "Claude" || len(list[0].RedirectURIs) != 1 {
		t.Fatalf("list = %+v %v", list, err)
	}
	if n, _ := r.RevokeUserGrants(ctx, userID, now); n != 1 {
		t.Fatal("revoke user grants")
	}
	if n, _ := r.RevokeGrant(ctx, g.ID, now); n != 0 {
		t.Fatal("revoking an already revoked grant must match nothing")
	}
	if list, _ := r.ListUnrevokedGrants(ctx, userID); len(list) != 0 {
		t.Fatal("revoked grant still listed")
	}
	if n, err := r.DeleteDeadGrants(ctx, now.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("delete dead = %d %v", n, err)
	}
	if _, err := r.GetGrantBySpentRefreshHash(ctx, "r1"); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("spent hashes must go with their grant: %v", err)
	}

	stale := &model.OAuthClient{ID: vo.NewId(), Name: "x", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: now.Add(-48 * time.Hour)}
	if err := r.InsertClient(ctx, stale); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.PurgeUnusedClients(ctx, now.Add(-24*time.Hour)); n != 1 {
		t.Fatalf("purge = %d", n)
	}
	if err := r.MarkClientUsed(ctx, c.ID, now); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetClient(ctx, c.ID); got.LastUsedAt == nil || !got.LastUsedAt.Equal(now) {
		t.Fatalf("MarkClientUsed not persisted: %+v", got)
	}

	var unused []vo.Id
	for i := range 3 {
		u := &model.OAuthClient{ID: vo.NewId(), Name: "x", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: now.Add(time.Duration(i) * time.Minute)}
		if err := r.InsertClient(ctx, u); err != nil {
			t.Fatal(err)
		}
		unused = append(unused, u.ID)
	}
	if n, err := r.PurgeExcessUnusedClients(ctx, 2); err != nil || n != 1 {
		t.Fatalf("excess purge = %d %v", n, err)
	}
	if _, err := r.GetClient(ctx, unused[0]); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("the oldest unused client must go: %v", err)
	}
	for _, id := range unused[1:] {
		if _, err := r.GetClient(ctx, id); err != nil {
			t.Fatalf("the newest unused clients must stay: %v", err)
		}
	}

	for hash, expires := range map[string]time.Time{"old1": now.Add(-time.Hour), "old2": now.Add(-time.Hour), "old3": now.Add(-time.Second), "live": now.Add(time.Minute)} {
		if err := r.InsertCode(ctx, &model.OAuthAuthorizationCode{CodeHash: hash, ClientID: c.ID, UserID: userID, RedirectURI: "x",
			CodeChallenge: "c", Resource: "r", Scope: model.TokenScopeMCP, CreatedAt: now.Add(-time.Hour), ExpiresAt: expires}); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []int64{2, 1, 0} {
		if n, err := r.PurgeExpiredCodes(ctx, now, 2); err != nil || n != want {
			t.Fatalf("purge %d = %d %v, want %d", i, n, err, want)
		}
	}
	for _, hash := range []string{"old1", "old2", "old3"} {
		if _, err := r.ConsumeCode(ctx, hash); err == nil {
			t.Fatalf("expired code %s must have been purged", hash)
		}
	}
	if _, err := r.ConsumeCode(ctx, "live"); err != nil {
		t.Fatalf("a live code was purged: %v", err)
	}
}

func TestRepo_RevokeOtherGrants(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "u"})
	userID := vo.MustParseId(userA)
	otherUser := vo.MustParseId(f.User(fixture.User{}))
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)

	newClient := func() vo.Id {
		c := &model.OAuthClient{ID: vo.NewId(), Name: "c", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: now}
		if err := r.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	newGrant := func(user, client vo.Id) vo.Id {
		g := &model.OAuthGrant{ID: vo.NewId(), UserID: user, ClientID: client, RefreshTokenHash: vo.NewId().String(), Scope: model.TokenScopeMCP,
			CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := r.InsertGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	client, otherClient := newClient(), newClient()
	old1, old2 := newGrant(userID, client), newGrant(userID, client)
	keep := newGrant(userID, client)
	sibling := newGrant(userID, otherClient)
	foreign := newGrant(otherUser, client)

	ids, err := r.RevokeOtherGrants(ctx, userID, client, keep, "", now)
	if err != nil || len(ids) != 2 {
		t.Fatalf("revoked = %v %v", ids, err)
	}
	got := map[vo.Id]bool{ids[0]: true, ids[1]: true}
	if !got[old1] || !got[old2] {
		t.Fatalf("revoked the wrong grants: %v", ids)
	}
	for _, id := range []vo.Id{keep, sibling, foreign} {
		if g, _ := r.GetGrant(ctx, id); g.RevokedAt != nil {
			t.Fatalf("grant %s must stay live", id)
		}
	}
	if ids, err := r.RevokeOtherGrants(ctx, userID, client, keep, "", now); err != nil || len(ids) != 0 {
		t.Fatalf("already revoked grants must not be returned again: %v %v", ids, err)
	}
}

func TestRepo_ClientOwnershipAndAdmin(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "a"})
	userB := f.User(fixture.User{})
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	uris := []string{"https://a.test/cb"}

	self := &model.OAuthClient{ID: vo.NewId(), Name: "self", RedirectURIs: uris, CreatedAt: now}
	global := &model.OAuthClient{ID: vo.NewId(), Name: "global", RedirectURIs: uris, CreatedAt: now.Add(time.Minute), IsGlobal: true}
	for _, c := range []*model.OAuthClient{self, global} {
		if err := r.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.GetClient(ctx, global.ID); !got.IsGlobal || got.OwnerUserID != nil {
		t.Fatalf("global client = %+v", got)
	}
	a, b := vo.MustParseId(userA), vo.MustParseId(userB)

	if n, err := r.ClaimClient(ctx, self.ID, a); err != nil || n != 1 {
		t.Fatalf("claim = %d %v", n, err)
	}
	if got, _ := r.GetClient(ctx, self.ID); got.OwnerUserID == nil || *got.OwnerUserID != a {
		t.Fatalf("owner = %+v", got.OwnerUserID)
	}
	if n, _ := r.ClaimClient(ctx, self.ID, b); n != 0 {
		t.Fatal("a claimed client must not be claimable again")
	}
	if got, _ := r.GetClient(ctx, self.ID); *got.OwnerUserID != a {
		t.Fatal("owner changed")
	}
	if n, _ := r.ClaimClient(ctx, global.ID, a); n != 0 {
		t.Fatal("a global client must not be claimable")
	}
	if got, _ := r.GetClient(ctx, global.ID); got.OwnerUserID != nil {
		t.Fatal("global client gained an owner")
	}

	if n, _ := r.UpdateGlobalClient(ctx, self.ID, "x", uris); n != 0 {
		t.Fatal("update-global must not touch a user app")
	}
	if n, err := r.UpdateGlobalClient(ctx, global.ID, "New", []string{"https://b.test/cb"}); err != nil || n != 1 {
		t.Fatalf("update-global = %d %v", n, err)
	}
	if got, _ := r.GetClient(ctx, global.ID); got.Name != "New" || len(got.RedirectURIs) != 1 || got.RedirectURIs[0] != "https://b.test/cb" {
		t.Fatalf("updated = %+v", got)
	}

	if n, err := r.MakeClientGlobal(ctx, self.ID); err != nil || n != 1 {
		t.Fatalf("make global = %d %v", n, err)
	}
	if got, _ := r.GetClient(ctx, self.ID); !got.IsGlobal || got.OwnerUserID != nil {
		t.Fatalf("made global = %+v", got)
	}
	if n, _ := r.MakeClientGlobal(ctx, self.ID); n != 0 {
		t.Fatal("already global must match nothing")
	}

	hash := "secret"
	conf := &model.OAuthClient{ID: vo.NewId(), Name: "conf", RedirectURIs: uris, SecretHash: &hash, CreatedAt: now}
	public := &model.OAuthClient{ID: vo.NewId(), Name: "pub", RedirectURIs: uris, CreatedAt: now}
	for _, c := range []*model.OAuthClient{conf, public} {
		if err := r.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := r.SetClientSecret(ctx, public.ID, "h"); n != 0 {
		t.Fatal("a public client must stay public")
	}
	if n, err := r.SetClientSecret(ctx, conf.ID, "h2"); err != nil || n != 1 {
		t.Fatalf("set secret = %d %v", n, err)
	}
	if got, _ := r.GetClient(ctx, conf.ID); got.SecretHash == nil || *got.SecretHash != "h2" {
		t.Fatalf("secret = %+v", got.SecretHash)
	}

	all, err := r.ListClients(ctx)
	if err != nil || len(all) != 4 {
		t.Fatalf("list = %+v %v", all, err)
	}
	for i := 1; i < len(all); i++ {
		if all[i].CreatedAt.Before(all[i-1].CreatedAt) {
			t.Fatalf("list not ordered by created_at: %+v", all)
		}
	}

	if err := r.LockClient(ctx, vo.NewId()); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("lock missing: %v", err)
	}
	if err := r.LockClient(ctx, conf.ID); err != nil {
		t.Fatal(err)
	}

	newGrant := func(user vo.Id, client vo.Id, revoked bool) vo.Id {
		g := &model.OAuthGrant{ID: vo.NewId(), UserID: user, ClientID: client, RefreshTokenHash: vo.NewId().String(), Scope: model.TokenScopeMCP,
			CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(time.Hour)}
		if revoked {
			g.RevokedAt = &now
		}
		if err := r.InsertGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	g1, g2 := newGrant(a, conf.ID, false), newGrant(b, conf.ID, true)
	other := newGrant(a, public.ID, false)

	cg, err := r.ListClientGrants(ctx, conf.ID)
	if err != nil || len(cg) != 1 || cg[0].ID != g1 {
		t.Fatalf("client grants = %+v %v", cg, err)
	}
	un, err := r.ListAllUnrevokedGrants(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[vo.Id]bool{}
	for _, g := range un {
		seen[g.ID] = true
	}
	if !seen[g1] || !seen[other] || seen[g2] {
		t.Fatalf("all unrevoked = %v", seen)
	}

	ids, err := r.RevokeClientGrants(ctx, conf.ID, now)
	if err != nil || len(ids) != 1 || ids[0] != g1 {
		t.Fatalf("revoke client grants = %v %v", ids, err)
	}
	if g, _ := r.GetGrant(ctx, other); g.RevokedAt != nil {
		t.Fatal("another client's grant was revoked")
	}

	if n, err := r.DeleteClient(ctx, conf.ID); err != nil || n != 1 {
		t.Fatalf("delete = %d %v", n, err)
	}
	if _, err := r.GetClient(ctx, conf.ID); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("deleted client: %v", err)
	}
	if _, err := r.GetGrant(ctx, g2); !errors.As(err, new(*errs.NotFoundError)) {
		t.Fatalf("grant must cascade: %v", err)
	}
}

func TestRepo_ListUnrevokedGrantsReportsGlobalClient(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "a"})
	a := vo.MustParseId(userA)
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	for i, global := range []bool{true, false} {
		c := &model.OAuthClient{ID: vo.NewId(), Name: "c", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: now, IsGlobal: global}
		if err := r.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
		g := &model.OAuthGrant{ID: vo.NewId(), UserID: a, ClientID: c.ID, RefreshTokenHash: vo.NewId().String(), Scope: model.TokenScopeMCP,
			CreatedAt: now.Add(time.Duration(i) * time.Minute), LastUsedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := r.InsertGrant(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	list, err := r.ListUnrevokedGrants(ctx, a)
	if err != nil || len(list) != 2 || !list[0].ClientIsGlobal || list[1].ClientIsGlobal {
		t.Fatalf("list = %+v %v", list, err)
	}
}

func TestRepo_PurgeSkipsGlobalClients(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	global := &model.OAuthClient{ID: vo.NewId(), Name: "g", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: old, IsGlobal: true}
	self := &model.OAuthClient{ID: vo.NewId(), Name: "s", RedirectURIs: []string{"https://a.test/cb"}, CreatedAt: old}
	for _, c := range []*model.OAuthClient{global, self} {
		if err := r.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.PurgeUnusedClients(ctx, old.Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("purge = %d %v", n, err)
	}
	if _, err := r.GetClient(ctx, global.ID); err != nil {
		t.Fatalf("global client purged: %v", err)
	}
	if n, err := r.PurgeExcessUnusedClients(ctx, 0); err != nil || n != 0 {
		t.Fatalf("excess purge = %d %v", n, err)
	}
	if _, err := r.GetClient(ctx, global.ID); err != nil {
		t.Fatalf("global client purged by cap: %v", err)
	}
}

func TestRepo_Scopes(t *testing.T) {
	db := dbtest.New(t)
	ctx := context.Background()
	r := authrepo.NewRepo(db.Engine, db.TX)
	fixture.New(t, db).User(fixture.User{ID: userA, Name: "u"})
	userID := vo.MustParseId(userA)
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)

	c := &model.OAuthClient{ID: vo.NewId(), Name: "Reports", RedirectURIs: []string{"https://reports.test/cb"}, CreatedAt: now}
	if err := r.InsertClient(ctx, c); err != nil {
		t.Fatal(err)
	}

	if err := r.InsertCode(ctx, &model.OAuthAuthorizationCode{CodeHash: "cr", ClientID: c.ID, UserID: userID, RedirectURI: "x",
		CodeChallenge: "c", Resource: "r", Scope: model.TokenScopeRead, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if code, err := r.ConsumeCode(ctx, "cr"); err != nil || code.Scope != model.TokenScopeRead {
		t.Fatalf("code = %+v %v", code, err)
	}

	g := &model.OAuthGrant{ID: vo.NewId(), UserID: userID, ClientID: c.ID, RefreshTokenHash: "rr", Scope: model.TokenScopeRead,
		CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := r.InsertGrant(ctx, g); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetGrant(ctx, g.ID); err != nil || got.Scope != model.TokenScopeRead {
		t.Fatalf("grant = %+v %v", got, err)
	}
	if got, err := r.GetGrantByRefreshHash(ctx, "rr"); err != nil || got.Scope != model.TokenScopeRead {
		t.Fatalf("grant by hash = %+v %v", got, err)
	}
	if n, _ := r.RotateGrant(ctx, g.ID, "rr", "rr2", now, now.Add(time.Hour)); n != 1 {
		t.Fatal("rotate")
	}
	if err := r.InsertSpentRefreshHash(ctx, g.ID, "rr", now); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetGrantBySpentRefreshHash(ctx, "rr"); err != nil || got.Scope != model.TokenScopeRead {
		t.Fatalf("grant by spent = %+v %v", got, err)
	}
	if list, err := r.ListUnrevokedGrants(ctx, userID); err != nil || len(list) != 1 || list[0].Grant.Scope != model.TokenScopeRead {
		t.Fatalf("list = %+v %v", list, err)
	}
}

var testPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R'}

type appsEnv struct {
	t   *testing.T
	ctx context.Context
	r   *authrepo.Repo
	f   *fixture.Builder
	db  *dbtest.DB
	now time.Time
}

func newAppsEnv(t *testing.T) *appsEnv {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: userA, Name: "u"})
	return &appsEnv{t: t, ctx: context.Background(), r: authrepo.NewRepo(db.Engine, db.TX), f: f, db: db,
		now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
}

func (e *appsEnv) client(owner *vo.Id, global bool) vo.Id {
	e.t.Helper()
	c := &model.OAuthClient{ID: vo.NewId(), Name: "app", RedirectURIs: []string{"https://app.test"}, CreatedAt: e.now,
		OwnerUserID: owner, IsGlobal: global}
	if err := e.r.InsertClient(e.ctx, c); err != nil {
		e.t.Fatal(err)
	}
	return c.ID
}

func testApp(origin string, checkedAt *time.Time, fetchedAt time.Time) model.OAuthClientApp {
	return model.OAuthClientApp{
		Origin: origin,
		Manifest: model.AppManifest{Version: 1, Name: "Reports", Names: map[string]string{"ru": "Otchety"},
			Permissions: []string{"read", "notifications"}, Page: "/"},
		FetchedAt: fetchedAt, CheckedAt: checkedAt,
	}
}

func (e *appsEnv) setApp(id vo.Id, app model.OAuthClientApp, logo *model.AppLogo) {
	e.t.Helper()
	if n, err := e.r.SetClientApp(e.ctx, id, app, logo, false); err != nil || n != 1 {
		e.t.Fatalf("SetClientApp = %d %v", n, err)
	}
}

func (e *appsEnv) approve(user, client vo.Id, origin string) vo.Id {
	e.t.Helper()
	approval := vo.NewId()
	in := &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved,
		Approved: &model.AppPermissions{Origin: origin, Requested: "notifications read"}, Granted: "notifications read",
		ApprovalID: &approval, ApprovedAt: &e.now, NotifySendSince: &e.now, CreatedAt: e.now, UpdatedAt: e.now}
	if err := e.r.UpsertApprovedInstall(e.ctx, in); err != nil {
		e.t.Fatal(err)
	}
	return approval
}

func isNotFound(err error) bool { return errors.As(err, new(*errs.NotFoundError)) }

func TestRepo_ClientAppRoundTrip(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	id := e.client(&user, false)
	app := testApp("https://reports.test", &e.now, e.now)
	e.setApp(id, app, &model.AppLogo{Type: model.AppLogoPNG, Data: testPNG})

	got, err := e.r.GetClient(e.ctx, id)
	if err != nil || got.App == nil {
		t.Fatalf("GetClient = %+v %v", got, err)
	}
	if got.App.Origin != app.Origin || !reflect.DeepEqual(got.App.Manifest, app.Manifest) || !got.App.HasLogo ||
		!got.App.FetchedAt.Equal(e.now) || got.App.CheckedAt == nil || !got.App.CheckedAt.Equal(e.now) {
		t.Fatalf("App = %+v", got.App)
	}
	list, err := e.r.ListClients(e.ctx)
	if err != nil || len(list) != 1 || list[0].App == nil || list[0].App.Origin != app.Origin {
		t.Fatalf("ListClients = %+v %v", list, err)
	}
	visible, err := e.r.ListVisibleApps(e.ctx, user)
	if err != nil || len(visible) != 1 || visible[0].Logo == nil {
		t.Fatalf("ListVisibleApps = %+v %v", visible, err)
	}
	if visible[0].Logo.Type != model.AppLogoPNG || !bytes.Equal(visible[0].Logo.Data, testPNG) {
		t.Fatalf("logo = %+v", visible[0].Logo)
	}
}

func TestRepo_SetClientAppKeepLogo(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	id := e.client(&user, false)
	e.setApp(id, testApp("https://reports.test", nil, e.now), &model.AppLogo{Type: model.AppLogoPNG, Data: testPNG})

	renamed := testApp("https://reports.test", nil, e.now.Add(time.Hour))
	renamed.Manifest.Name = "Reports 2"
	if n, err := e.r.SetClientApp(e.ctx, id, renamed, nil, true); err != nil || n != 1 {
		t.Fatalf("keep logo = %d %v", n, err)
	}
	visible, err := e.r.ListVisibleApps(e.ctx, user)
	if err != nil || len(visible) != 1 || visible[0].Client.App.Manifest.Name != "Reports 2" ||
		visible[0].Logo == nil || !bytes.Equal(visible[0].Logo.Data, testPNG) {
		t.Fatalf("after keepLogo = %+v %v", visible, err)
	}

	if n, err := e.r.SetClientApp(e.ctx, id, renamed, nil, false); err != nil || n != 1 {
		t.Fatalf("drop logo = %d %v", n, err)
	}
	if got, _ := e.r.GetClient(e.ctx, id); got.App == nil || got.App.HasLogo {
		t.Fatalf("logo must be gone: %+v", got.App)
	}

	if n, err := e.r.ClearClientApp(e.ctx, id); err != nil || n != 1 {
		t.Fatalf("clear = %d %v", n, err)
	}
	if got, err := e.r.GetClient(e.ctx, id); err != nil || got.App != nil {
		t.Fatalf("cleared client = %+v %v", got, err)
	}
}

func TestRepo_OwnerOriginUnique(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	first, second := e.client(&user, false), e.client(&user, false)
	global := e.client(nil, true)
	e.setApp(first, testApp("https://reports.test", nil, e.now), nil)
	if _, err := e.r.SetClientApp(e.ctx, second, testApp("https://reports.test", nil, e.now), nil, false); err == nil {
		t.Fatal("a second app of one owner at the same origin must be refused")
	}
	e.setApp(global, testApp("https://reports.test", nil, e.now), nil)
}

func TestRepo_InstallLifecycle(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)

	approval := e.approve(user, client, "https://reports.test")
	got, err := e.r.GetInstall(e.ctx, user, client)
	if err != nil || got.State != model.AppInstallApproved || got.ApprovalID == nil || *got.ApprovalID != approval ||
		got.Approved == nil || *got.Approved != (model.AppPermissions{Origin: "https://reports.test", Requested: "notifications read"}) ||
		got.Granted != "notifications read" || got.ApprovedAt == nil || !got.ApprovedAt.Equal(e.now) || got.LauncherText != "" {
		t.Fatalf("GetInstall = %+v %v", got, err)
	}

	if n, err := e.r.SetLauncherText(e.ctx, user, client, "3 due", e.now); err != nil || n != 1 {
		t.Fatalf("SetLauncherText = %d %v", n, err)
	}
	same := &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved, Approved: got.Approved, Granted: got.Granted,
		ApprovalID: &approval, ApprovedAt: &e.now, NotifySendSince: &e.now, CreatedAt: e.now.Add(time.Hour), UpdatedAt: e.now.Add(time.Hour)}
	if err := e.r.UpsertApprovedInstall(e.ctx, same); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.r.GetInstall(e.ctx, user, client); got.LauncherText != "3 due" || !got.CreatedAt.Equal(e.now) || !got.UpdatedAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("re-approval under the same id = %+v", got)
	}
	e.approve(user, client, "https://reports.test")
	if got, _ := e.r.GetInstall(e.ctx, user, client); got.LauncherText != "" {
		t.Fatalf("a new approval must clear the launcher text: %+v", got)
	}

	if n, err := e.r.DropClientApprovals(e.ctx, client, nil, e.now); err != nil || n != 1 {
		t.Fatalf("DropClientApprovals = %d %v", n, err)
	}
	if got, err := e.r.GetInstall(e.ctx, user, client); err != nil || got.State != model.AppInstallConsentRequired || got.ApprovalID != nil || got.LauncherText != "" {
		t.Fatalf("a cleared approval stays on the launcher as consent_required, got %+v %v", got, err)
	}

	if err := e.r.SetInstallUninstalled(e.ctx, user, client, e.now); err != nil {
		t.Fatal(err)
	}
	got, err = e.r.GetInstall(e.ctx, user, client)
	if err != nil || got.State != model.AppInstallUninstalled || got.Approved != nil || got.ApprovalID != nil || got.ApprovedAt != nil {
		t.Fatalf("uninstalled = %+v %v", got, err)
	}
	if n, err := e.r.DropClientApprovals(e.ctx, client, &user, e.now); err != nil || n != 0 {
		t.Fatalf("an uninstalled mark is not an approval: %d %v", n, err)
	}
	if n, err := e.r.SetLauncherText(e.ctx, user, client, "x", e.now); err != nil || n != 0 {
		t.Fatalf("SetLauncherText without approval = %d %v", n, err)
	}
	if n, err := e.r.Reinstall(e.ctx, user, client, e.now); err != nil || n != 1 {
		t.Fatalf("Reinstall = %d %v", n, err)
	}
	if got, err := e.r.GetInstall(e.ctx, user, client); err != nil || got.State != model.AppInstallConsentRequired || got.Approved != nil {
		t.Fatalf("after Reinstall: want consent_required, got %+v %v", got, err)
	}
	if n, err := e.r.Reinstall(e.ctx, user, client, e.now); err != nil || n != 0 {
		t.Fatalf("Reinstall of a row that is not uninstalled = %d %v", n, err)
	}
	e.approve(user, client, "https://reports.test")
	if n, err := e.r.Reinstall(e.ctx, user, client, e.now); err != nil || n != 0 {
		t.Fatalf("Reinstall over an approval = %d %v", n, err)
	}
	if got, _ := e.r.GetInstall(e.ctx, user, client); got.State != model.AppInstallApproved {
		t.Fatalf("Reinstall must leave an approval alone: %+v", got)
	}
	other := vo.NewId()
	e.f.User(fixture.User{ID: other.String(), Name: "other"})
	if n, err := e.r.Reinstall(e.ctx, other, client, e.now); err != nil || n != 1 {
		t.Fatalf("Reinstall of a user with no row = %d %v", n, err)
	}
	if got, err := e.r.GetInstall(e.ctx, other, client); err != nil || got.State != model.AppInstallConsentRequired || !got.CreatedAt.Equal(e.now) {
		t.Fatalf("installed from no row: want consent_required, got %+v %v", got, err)
	}

	e.approve(user, client, "https://reports.test")
	if err := e.r.SetInstallUninstalled(e.ctx, user, client, e.now); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.r.GetInstall(e.ctx, user, client); got.State != model.AppInstallUninstalled || got.ApprovalID != nil {
		t.Fatalf("uninstall over an approval = %+v", got)
	}
}

func TestRepo_ListVisibleApps(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	other := vo.MustParseId(e.f.User(fixture.User{}))
	global := e.client(nil, true)
	own := e.client(&user, false)
	foreign := e.client(&other, false)
	plain := e.client(nil, true)
	e.setApp(global, testApp("https://global.test", nil, e.now), nil)
	e.setApp(own, testApp("https://own.test", nil, e.now), nil)
	e.setApp(foreign, testApp("https://foreign.test", nil, e.now), nil)
	approval := e.approve(user, own, "https://own.test")
	e.approve(other, global, "https://global.test")
	if n, err := e.r.SetLauncherText(e.ctx, user, own, "4 due", e.now); err != nil || n != 1 {
		t.Fatalf("SetLauncherText = %d %v", n, err)
	}

	list, err := e.r.ListVisibleApps(e.ctx, user)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListVisibleApps = %+v %v", list, err)
	}
	byID := map[vo.Id]model.VisibleApp{list[0].Client.ID: list[0], list[1].Client.ID: list[1]}
	if g, ok := byID[global]; !ok || g.Install != nil || g.Logo != nil || !g.Client.IsGlobal {
		t.Fatalf("global app = %+v", g)
	}
	if o, ok := byID[own]; !ok || o.Install == nil || o.Install.ApprovalID == nil || *o.Install.ApprovalID != approval || o.Client.App.Origin != "https://own.test" {
		t.Fatalf("own app = %+v", o)
	}
	if _, ok := byID[plain]; ok {
		t.Fatal("a non-embeddable client must not be listed")
	}
	wantInstall, _ := e.r.GetInstall(e.ctx, user, own)
	wantClient, _ := e.r.GetClient(e.ctx, own)
	if o := byID[own]; !reflect.DeepEqual(o.Install, wantInstall) || !reflect.DeepEqual(o.Client, *wantClient) {
		t.Fatalf("joined rows differ from the direct reads:\n%+v\n%+v\n%+v\n%+v", o.Install, wantInstall, o.Client, *wantClient)
	}
}

func TestRepo_FindUserAppByOrigin(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	other := vo.MustParseId(e.f.User(fixture.User{}))
	own := e.client(&user, false)
	foreign := e.client(&other, false)
	e.setApp(own, testApp("https://own.test", nil, e.now), nil)
	e.setApp(foreign, testApp("https://foreign.test", nil, e.now), nil)

	if c, err := e.r.FindUserAppByOrigin(e.ctx, user, "https://own.test"); err != nil || c.ID != own || c.App == nil {
		t.Fatalf("own = %+v %v", c, err)
	}
	if _, err := e.r.FindUserAppByOrigin(e.ctx, user, "https://foreign.test"); !isNotFound(err) {
		t.Fatalf("another user's app: want NotFound, got %v", err)
	}
	global := e.client(nil, true)
	e.setApp(global, testApp("https://own.test", nil, e.now), nil)
	if c, err := e.r.FindUserAppByOrigin(e.ctx, user, "https://own.test"); err != nil || c.ID != global {
		t.Fatalf("a global app wins over the user's own: %+v %v", c, err)
	}
	origins, err := e.r.ListAppOrigins(e.ctx, false)
	slices.Sort(origins)
	if err != nil || !slices.Equal(origins, []string{"https://foreign.test", "https://own.test"}) {
		t.Fatalf("ListAppOrigins = %v %v", origins, err)
	}
	// own.test stays: the global app shares the user app's origin.
	if origins, err := e.r.ListAppOrigins(e.ctx, true); err != nil || !slices.Equal(origins, []string{"https://own.test"}) {
		t.Fatalf("ListAppOrigins(global only) = %v %v", origins, err)
	}
}

func TestRepo_CountUserInstalledApps(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	other := vo.MustParseId(e.f.User(fixture.User{}))
	for i, owner := range []*vo.Id{&user, &user, &other} {
		id := e.client(owner, false)
		e.setApp(id, testApp(fmt.Sprintf("https://app%d.test", i), nil, e.now), nil)
	}
	e.client(&user, false)
	global := e.client(&user, true)
	e.setApp(global, testApp("https://global.test", nil, e.now), nil)
	if n, err := e.r.CountUserInstalledApps(e.ctx, user); err != nil || n != 2 {
		t.Fatalf("CountUserInstalledApps = %d %v", n, err)
	}
}

func TestRepo_RequireUserConsentAndCodes(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	a, b, c := e.client(nil, true), e.client(nil, true), e.client(nil, true)
	for _, id := range []vo.Id{a, b, c} {
		e.setApp(id, testApp("https://"+id.String()+".test", nil, e.now), nil)
	}
	e.approve(user, a, "https://a.test")
	e.approve(user, b, "https://b.test")
	if err := e.r.SetInstallUninstalled(e.ctx, user, c, e.now); err != nil {
		t.Fatal(err)
	}
	for i, client := range []vo.Id{a, b} {
		if err := e.r.InsertCode(e.ctx, &model.OAuthAuthorizationCode{CodeHash: "code" + string(rune('0'+i)), ClientID: client, UserID: user,
			RedirectURI: "x", CodeChallenge: "c", Resource: "r", Scope: model.TokenScopeRead, CreatedAt: e.now, ExpiresAt: e.now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if users, err := e.r.ListApprovedInstallUsers(e.ctx, a); err != nil || len(users) != 1 || users[0] != user {
		t.Fatalf("ListApprovedInstallUsers = %v %v", users, err)
	}
	if users, err := e.r.ListApprovedInstallUsers(e.ctx, c); err != nil || len(users) != 0 {
		t.Fatalf("an uninstalled mark is not an approved user: %v %v", users, err)
	}

	if n, err := e.r.RequireUserConsent(e.ctx, user, e.now); err != nil || n != 2 {
		t.Fatalf("RequireUserConsent = %d %v", n, err)
	}
	for _, client := range []vo.Id{a, b} {
		got, err := e.r.GetInstall(e.ctx, user, client)
		if err != nil || got.State != model.AppInstallConsentRequired || got.Approved != nil || got.ApprovalID != nil || got.LauncherText != "" {
			t.Fatalf("a dropped approval must stay as consent_required: %+v %v", got, err)
		}
	}
	if got, err := e.r.GetInstall(e.ctx, user, c); err != nil || got.State != model.AppInstallUninstalled {
		t.Fatalf("uninstalled mark must survive: %+v %v", got, err)
	}
	if n, err := e.r.DeleteUserCodes(e.ctx, user); err != nil || n != 2 {
		t.Fatalf("DeleteUserCodes = %d %v", n, err)
	}
	if _, err := e.r.GetCode(e.ctx, "code0"); !isNotFound(err) {
		t.Fatalf("code must be gone: %v", err)
	}
}

func TestRepo_CodeCarriesApprovalID(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	approval := vo.NewId()
	code := func(hash string, approvalID *vo.Id) *model.OAuthAuthorizationCode {
		scope := model.TokenScopeRead
		if approvalID != nil {
			scope = model.TokenScopeApp
		}
		return &model.OAuthAuthorizationCode{CodeHash: hash, ClientID: client, UserID: user, RedirectURI: "https://app.test",
			CodeChallenge: "c", Resource: "r", Scope: scope, CreatedAt: e.now, ExpiresAt: e.now.Add(time.Minute), ApprovalID: approvalID}
	}
	for _, c := range []*model.OAuthAuthorizationCode{code("with", &approval), code("without", nil)} {
		if err := e.r.InsertCode(e.ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := e.r.GetCode(e.ctx, "with"); err != nil || got.ApprovalID == nil || *got.ApprovalID != approval {
		t.Fatalf("GetCode = %+v %v", got, err)
	}
	if got, err := e.r.ConsumeCode(e.ctx, "with"); err != nil || got.ApprovalID == nil || *got.ApprovalID != approval {
		t.Fatalf("ConsumeCode = %+v %v", got, err)
	}
	if got, err := e.r.GetCode(e.ctx, "without"); err != nil || got.ApprovalID != nil {
		t.Fatalf("GetCode without approval = %+v %v", got, err)
	}
	if got, err := e.r.ConsumeCode(e.ctx, "without"); err != nil || got.ApprovalID != nil {
		t.Fatalf("ConsumeCode without approval = %+v %v", got, err)
	}
}

func TestRepo_GetGrantApp(t *testing.T) {
	e := newAppsEnv(t)
	app, plain := e.client(nil, true), e.client(nil, true)
	e.setApp(app, testApp("https://reports.test", nil, e.now), nil)
	appGrant := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: app.String(), RefreshHash: "g1"})
	plainGrant := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: plain.String(), RefreshHash: "g2"})

	user := vo.MustParseId(userA)
	userApp := e.client(&user, false)
	limited := testApp("https://mine.test", nil, e.now)
	limited.Manifest.Issuers = []string{"https://a.example.test", "https://b.example.test"}
	e.setApp(userApp, limited, nil)
	userGrant := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: userApp.String(), RefreshHash: "g3"})

	userID := vo.MustParseId(userA)
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(appGrant), e.now); err != nil || !reflect.DeepEqual(g, model.GrantApp{ClientID: app, AppOrigin: "https://reports.test", IsGlobal: true, Name: "Reports",
		UserID: userID, Scope: model.TokenScopeMCP, Live: true}) {
		t.Fatalf("app grant = %+v %v", g, err)
	}
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(plainGrant), e.now); err != nil || !reflect.DeepEqual(g, model.GrantApp{ClientID: plain, IsGlobal: true, Name: "app",
		UserID: userID, Scope: model.TokenScopeMCP, Live: true}) {
		t.Fatalf("plain grant = %+v %v", g, err)
	}
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(userGrant), e.now); err != nil || !reflect.DeepEqual(g, model.GrantApp{ClientID: userApp, AppOrigin: "https://mine.test", Name: "Reports",
		Issuers: []string{"https://a.example.test", "https://b.example.test"}, UserID: userID, Scope: model.TokenScopeMCP, Live: true}) {
		t.Fatalf("user app grant = %+v %v", g, err)
	}
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(plainGrant), time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil || g.Live {
		t.Fatalf("expired grant = %+v %v, want not live", g, err)
	}

	approval := e.approve(userID, app, "https://reports.test")
	current := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: app.String(), RefreshHash: "g4", Scope: "app", ApprovalID: approval.String()})
	stale := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: app.String(), RefreshHash: "g5", Scope: "app", ApprovalID: vo.NewId().String()})
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(current), e.now); err != nil || g.Scope != model.TokenScopeApp || !g.Live || !g.Current || g.Granted != "notifications read" {
		t.Fatalf("current app grant = %+v %v", g, err)
	}
	if g, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(stale), e.now); err != nil || g.Scope != model.TokenScopeApp || g.Current || g.Granted != "" {
		t.Fatalf("stale app grant = %+v %v, want not current and nothing granted", g, err)
	}
	if got, err := e.r.GetGrant(e.ctx, vo.MustParseId(current)); err != nil || got.ApprovalID == nil || *got.ApprovalID != approval {
		t.Fatalf("GetGrant approval = %+v %v", got, err)
	}
	g := &model.OAuthGrant{ID: vo.NewId(), UserID: userID, ClientID: app, RefreshTokenHash: "g6", Scope: model.TokenScopeApp, ApprovalID: &approval,
		CreatedAt: e.now, LastUsedAt: e.now, ExpiresAt: e.now.Add(time.Hour)}
	if err := e.r.InsertGrant(e.ctx, g); err != nil {
		t.Fatal(err)
	}
	if got, err := e.r.GetGrantByRefreshHash(e.ctx, "g6"); err != nil || got.ApprovalID == nil || *got.ApprovalID != approval {
		t.Fatalf("GetGrantByRefreshHash approval = %+v %v", got, err)
	}
	if list, err := e.r.ListUnrevokedGrants(e.ctx, userID); err != nil {
		t.Fatal(err)
	} else {
		var seen bool
		for _, x := range list {
			if x.Grant.ID == g.ID {
				seen = x.Grant.ApprovalID != nil && *x.Grant.ApprovalID == approval
			}
		}
		if !seen {
			t.Fatalf("ListUnrevokedGrants lost the approval id: %+v", list)
		}
	}
	if _, err := e.r.GetGrantApp(e.ctx, vo.NewId(), e.now); !isNotFound(err) {
		t.Fatalf("unknown grant: want NotFound, got %v", err)
	}
}

// GetVisibleApp answers exactly the ListVisibleApps entry, logo and install
// included, and NotFound for an app the user does not see or a plain client.
func TestRepo_GetVisibleApp(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	other := vo.MustParseId(e.f.User(fixture.User{}))
	own, foreign, plain := e.client(&user, false), e.client(&other, false), e.client(nil, true)
	e.setApp(own, testApp("https://own.test", nil, e.now), &model.AppLogo{Type: model.AppLogoPNG, Data: testPNG})
	e.setApp(foreign, testApp("https://foreign.test", nil, e.now), nil)
	e.approve(user, own, "https://own.test")

	list, err := e.r.ListVisibleApps(e.ctx, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListVisibleApps = %+v %v", list, err)
	}
	got, err := e.r.GetVisibleApp(e.ctx, user, own)
	if err != nil || !reflect.DeepEqual(got, list[0]) || got.Logo == nil || got.Install == nil {
		t.Fatalf("GetVisibleApp = %+v %v, want %+v", got, err, list[0])
	}
	for name, id := range map[string]vo.Id{"another user's app": foreign, "a plain client": plain, "an unknown id": vo.NewId()} {
		if _, err := e.r.GetVisibleApp(e.ctx, user, id); !isNotFound(err) {
			t.Fatalf("%s: want NotFound, got %v", name, err)
		}
	}
}

// The origin and the app row are written in one transaction; a client left
// with an origin and no app row cannot be judged (origin check, inert
// switches), so it is refused instead of read as a plain client, and left out
// of the app list, which stays readable.
func TestRepo_AppWithoutAppRowFailsClosed(t *testing.T) {
	e := newAppsEnv(t)
	app := e.client(nil, true)
	e.setApp(app, testApp("https://reports.test", nil, e.now), nil)
	grant := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: app.String(), RefreshHash: "g1"})
	e.db.Exec(t, e.db.Rebind(`DELETE FROM oauth_apps WHERE client_id = ?`), app.String())

	if _, err := e.r.GetGrantApp(e.ctx, vo.MustParseId(grant), e.now); !isNotFound(err) {
		t.Fatalf("grant of an app without its app row: want NotFound, got %v", err)
	}
	if c, err := e.r.GetClient(e.ctx, app); err == nil {
		t.Fatalf("client without its app row = %+v, want an error", c)
	}
	sound := e.client(nil, true)
	e.setApp(sound, testApp("https://sound.test", nil, e.now), nil)
	list, err := e.r.ListVisibleApps(e.ctx, vo.MustParseId(userA))
	if err != nil || len(list) != 1 || list[0].Client.ID != sound {
		t.Fatalf("visible apps with one client missing its app row = %+v, %v; want only the sound app", list, err)
	}
	if _, err := e.r.GetVisibleApp(e.ctx, vo.MustParseId(userA), app); !isNotFound(err) {
		t.Fatalf("the app without its app row, read alone: want NotFound, got %v", err)
	}
}

// The schema refuses an origin no owner check can reach, an empty origin, and
// a logo without its type (or with an unknown one).
func TestRepo_AppSchemaChecks(t *testing.T) {
	e := newAppsEnv(t)
	ownerless, global := e.client(nil, false), e.client(nil, true)
	exec := func(q string, args ...any) error {
		_, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind(q), args...)
		return err
	}
	if err := exec(`UPDATE oauth_clients SET app_origin = 'https://x.test' WHERE id = ?`, ownerless.String()); err == nil {
		t.Fatal("an ownerless non-global client took an app origin")
	}
	if err := exec(`UPDATE oauth_clients SET app_origin = '' WHERE id = ?`, global.String()); err == nil {
		t.Fatal("an empty app origin was stored")
	}
	if err := exec(`UPDATE oauth_clients SET app_origin = 'https://x.test' WHERE id = ?`, global.String()); err != nil {
		t.Fatalf("a global client's origin: %v", err)
	}
	insert := func(logoType any, logo any) error {
		return exec(`INSERT INTO oauth_apps (client_id, name, manifest, logo_type, fetched_at, logo) VALUES (?, 'X', '{}', ?, ?, ?)`,
			global.String(), logoType, e.now, logo)
	}
	for name, c := range map[string]struct{ typ, logo any }{
		"logo without type": {nil, []byte{1}},
		"type without logo": {"image/png", nil},
		"unknown type":      {"image/gif", []byte{1}},
	} {
		if err := insert(c.typ, c.logo); err == nil {
			t.Fatalf("%s was stored", name)
		}
	}
	if err := insert("image/svg+xml", []byte("<svg/>")); err != nil {
		t.Fatalf("a valid logo: %v", err)
	}
}

func TestRepo_ListAppsDueForCheck(t *testing.T) {
	e := newAppsEnv(t)
	stale, fresh, never, plain := e.client(nil, true), e.client(nil, true), e.client(nil, true), e.client(nil, true)
	staleAt, freshAt := e.now.Add(-25*time.Hour), e.now.Add(-time.Hour)
	e.setApp(stale, testApp("https://stale.test", &staleAt, staleAt), nil)
	e.setApp(fresh, testApp("https://fresh.test", &freshAt, freshAt), nil)
	e.setApp(never, testApp("https://never.test", nil, e.now), nil)

	due, err := e.r.ListAppsDueForCheck(e.ctx, e.now.Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	got := map[vo.Id]bool{}
	for _, c := range due {
		if c.App == nil {
			t.Fatalf("due client without app: %+v", c)
		}
		got[c.ID] = true
	}
	if len(due) != 2 || !got[stale] || !got[never] || got[fresh] || got[plain] {
		t.Fatalf("due = %+v", due)
	}

	if err := e.r.MarkClientAppChecked(e.ctx, stale, e.now); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.r.GetClient(e.ctx, stale); c.App.CheckedAt == nil || !c.App.CheckedAt.Equal(e.now) {
		t.Fatalf("MarkClientAppChecked = %+v", c.App)
	}
}

func TestRepo_ClaimAppCheckOnlyOneWins(t *testing.T) {
	e := newAppsEnv(t)
	id := e.client(nil, true)
	e.setApp(id, testApp("https://reports.test", nil, e.now), nil)
	before := e.now.Add(-24 * time.Hour)

	if won, err := e.r.ClaimAppCheck(e.ctx, id, before, e.now); err != nil || !won {
		t.Fatalf("first claim = %v %v", won, err)
	}
	if won, err := e.r.ClaimAppCheck(e.ctx, id, before, e.now.Add(time.Second)); err != nil || won {
		t.Fatalf("second claim = %v %v", won, err)
	}
	if c, _ := e.r.GetClient(e.ctx, id); c.App.CheckedAt == nil || !c.App.CheckedAt.Equal(e.now) {
		t.Fatalf("checked_at = %+v", c.App.CheckedAt)
	}
	plain := e.client(nil, true)
	if won, err := e.r.ClaimAppCheck(e.ctx, plain, before, e.now); err != nil || won {
		t.Fatalf("a non-embeddable client is never claimed: %v %v", won, err)
	}
}

func TestRepo_ReadsFixtureAppRows(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	clientID := e.f.OAuthClient(fixture.OAuthClient{Name: "Reports", RedirectURIs: []string{"https://reports.test"}, IsGlobal: true,
		AppOrigin: "https://reports.test", AppManifest: `{"version":1,"name":"Reports","permissions":["read","write","import"],"page":"/"}`,
		AppLogo: testPNG, AppLogoType: model.AppLogoPNG})
	approval := vo.NewId()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: userA, ClientID: clientID, Origin: "https://reports.test", Requested: "import read write",
		ApprovalID: approval.String(), LauncherText: "2 new"})
	grant := e.f.OAuthGrant(fixture.OAuthGrant{UserID: userA, ClientID: clientID, RefreshHash: "fx"})
	e.f.AccessToken(fixture.AccessToken{UserID: userA, Kind: "oauth", TokenHash: "fx-token", Scope: "write", GrantID: grant})

	c, err := e.r.GetClient(e.ctx, vo.MustParseId(clientID))
	if err != nil || c.App == nil || !slices.Equal(c.App.Manifest.Permissions, []string{"read", "write", "import"}) || !c.App.HasLogo {
		t.Fatalf("fixture client = %+v %v", c, err)
	}
	in, err := e.r.GetInstall(e.ctx, user, c.ID)
	if err != nil || in.ApprovalID == nil || *in.ApprovalID != approval || in.LauncherText != "2 new" || in.Approved == nil || in.Approved.Requested != "import read write" || in.Granted != "import read write" {
		t.Fatalf("fixture install = %+v %v", in, err)
	}
}

func TestInstall_NotifySwitches(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	perms := model.AppPermissions{Origin: "https://reports.test", Requested: "notifications read"}
	upsert := func(approval vo.Id, approvedAt, since time.Time) {
		t.Helper()
		in := &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved, Approved: &perms, Granted: perms.Requested,
			ApprovalID: &approval, ApprovedAt: &approvedAt, NotifySendSince: &since, CreatedAt: e.now, UpdatedAt: e.now}
		if err := e.r.UpsertApprovedInstall(e.ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, send, dot, status bool, since *time.Time) {
		t.Helper()
		got, err := e.r.GetInstall(e.ctx, user, client)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		sinceOK := (since == nil) == (got.NotifySendSince == nil) && (since == nil || got.NotifySendSince.Equal(*since))
		if got.NotifySend != send || got.NotifyDot != dot || got.NotifyStatus != status || !sinceOK {
			t.Fatalf("%s: send=%v dot=%v status=%v since=%v, want %v %v %v %v", step, got.NotifySend, got.NotifyDot, got.NotifyStatus,
				got.NotifySendSince, send, dot, status, since)
		}
		list, err := e.r.ListVisibleApps(e.ctx, user)
		if err != nil || len(list) != 1 || list[0].Install == nil {
			t.Fatalf("%s: ListVisibleApps = %+v %v", step, list, err)
		}
		if l := list[0].Install; !reflect.DeepEqual(l, got) {
			t.Fatalf("%s: ListVisibleApps install = %+v, GetInstall = %+v", step, l, got)
		}
	}
	switches := func(send, dot, status bool, since time.Time) int64 {
		t.Helper()
		n, err := e.r.SetNotifySwitches(e.ctx, user, client, model.AppNotificationSettings{Send: send, Dot: dot, Status: status}, since, e.now)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t0 := e.now
	a, b := vo.NewId(), vo.NewId()
	upsert(a, t0.Add(700*time.Millisecond), t0)
	check("new approval", true, true, true, &t0)

	t1 := t0.Add(time.Minute)
	if n := switches(false, true, true, t1); n != 1 {
		t.Fatalf("Send off = %d rows", n)
	}
	check("Send off", false, true, true, &t0)

	t2 := t0.Add(2 * time.Minute)
	switches(true, true, true, t2)
	check("Send on again", true, true, true, &t2)

	t3 := t0.Add(3 * time.Minute)
	switches(true, false, false, t3)
	check("Dot and Status changed with Send on", true, false, false, &t2)

	upsert(a, t0.Add(4*time.Minute), t0.Add(4*time.Minute))
	check("same approval again", true, false, false, &t2)

	t4 := t0.Add(5 * time.Minute)
	upsert(b, t4, t4)
	check("new approval id", true, true, true, &t4)

	switches(false, false, false, t4)
	if err := e.r.SetInstallUninstalled(e.ctx, user, client, e.now); err != nil {
		t.Fatal(err)
	}
	got, err := e.r.GetInstall(e.ctx, user, client)
	if err != nil || got.State != model.AppInstallUninstalled || !got.NotifySend || !got.NotifyDot || !got.NotifyStatus || got.NotifySendSince != nil {
		t.Fatalf("uninstalled mark = %+v %v", got, err)
	}
	if n := switches(true, true, true, t4); n != 0 {
		t.Fatalf("switches on an uninstalled mark = %d rows, want 0", n)
	}
	check("uninstalled", true, true, true, nil)
}

func TestInstall_SetGrantedPermissions(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	perms := model.AppPermissions{Origin: "https://reports.test", Requested: "notifications read"}
	approval, t0 := vo.NewId(), e.now
	if err := e.r.UpsertApprovedInstall(e.ctx, &model.OAuthAppInstall{UserID: user, ClientID: client, State: model.AppInstallApproved,
		Approved: &perms, Granted: perms.Requested, ApprovalID: &approval, ApprovedAt: &t0, NotifySendSince: &t0,
		CreatedAt: e.now, UpdatedAt: e.now}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.r.SetNotifySwitches(e.ctx, user, client, model.AppNotificationSettings{}, t0, e.now); err != nil || n != 1 {
		t.Fatalf("switches off = %d %v", n, err)
	}
	check := func(step string, granted model.PermissionSet, send, dot bool, since time.Time) {
		t.Helper()
		got, err := e.r.GetInstall(e.ctx, user, client)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got.Granted != granted || got.NotifySend != send || got.NotifyDot != dot || got.NotifyStatus != dot || got.NotifySendSince == nil ||
			!got.NotifySendSince.Equal(since) || !got.ApprovalID.Equal(approval) {
			t.Fatalf("%s: %+v since %v, want %q %v %v %v", step, got, got.NotifySendSince, granted, send, dot, since)
		}
	}
	set := func(approvalID vo.Id, granted model.PermissionSet, since *time.Time) int64 {
		t.Helper()
		n, err := e.r.SetGrantedPermissions(e.ctx, user, client, approvalID, granted, since, e.now)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	read := model.NewPermissionSet(model.PermissionRead)

	if n := set(vo.NewId(), read, nil); n != 0 {
		t.Fatalf("another approval id = %d rows, want 0", n)
	}
	check("another approval id", perms.Requested, false, false, t0)

	if n := set(approval, read, nil); n != 1 {
		t.Fatalf("withdraw = %d rows", n)
	}
	check("withdraw, no since", read, false, false, t0)

	t1 := t0.Add(time.Minute)
	if n := set(approval, perms.Requested, &t1); n != 1 {
		t.Fatalf("grant = %d rows", n)
	}
	check("grant with a since", perms.Requested, true, true, t1)
}

func TestRepo_ListGrantedClientIDs(t *testing.T) {
	e := newAppsEnv(t)
	const userB = "22222222-2222-2222-2222-222222222222"
	e.f.User(fixture.User{ID: userB, Name: "b"})
	a, b := vo.MustParseId(userA), vo.MustParseId(userB)
	grant := func(user, client vo.Id, expires time.Time, revoked bool) {
		t.Helper()
		g := &model.OAuthGrant{ID: vo.NewId(), UserID: user, ClientID: client, RefreshTokenHash: vo.NewId().String(), Scope: model.TokenScopeMCP,
			CreatedAt: e.now, LastUsedAt: e.now, ExpiresAt: expires}
		if err := e.r.InsertGrant(e.ctx, g); err != nil {
			t.Fatal(err)
		}
		if revoked {
			if n, err := e.r.RevokeGrant(e.ctx, g.ID, e.now); err != nil || n != 1 {
				t.Fatalf("RevokeGrant = %d %v", n, err)
			}
		}
	}
	live, revoked, expired, foreign := e.client(nil, true), e.client(nil, true), e.client(nil, true), e.client(nil, true)
	grant(a, live, e.now.Add(time.Hour), false)
	grant(a, live, e.now.Add(2*time.Hour), false)
	grant(a, live, e.now.Add(time.Hour), true)
	grant(a, revoked, e.now.Add(time.Hour), true)
	grant(a, expired, e.now, false)
	grant(b, foreign, e.now.Add(time.Hour), false)

	got, err := e.r.ListGrantedClientIDs(e.ctx, a, e.now)
	if err != nil || len(got) != 1 || got[0] != live {
		t.Fatalf("ListGrantedClientIDs = %v %v, want [%s]", got, err, live)
	}
	if got, err := e.r.ListGrantedClientIDs(e.ctx, a, e.now.Add(-time.Second)); err != nil || len(got) != 2 {
		t.Fatalf("before the expiry: %v %v", got, err)
	}
}

func TestRepo_LegacyPreinstallReadAndCleared(t *testing.T) {
	e := newAppsEnv(t)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	e.db.Exec(t, e.db.Rebind(`UPDATE oauth_apps SET preinstall_origin = ?, preinstall_requested = ?, preinstall_granted = ?,
		preinstalled_at = ? WHERE client_id = ?`), "https://reports.test", "notifications read", "read", e.now, client.String())
	want := model.AppPreinstall{Origin: "https://reports.test", Requested: "notifications read", Granted: "read", At: e.now}
	c, err := e.r.GetClient(e.ctx, client)
	if err != nil || c.App.Preinstall == nil || *c.App.Preinstall != want {
		t.Fatalf("stored preinstall = %+v %v", c.App.Preinstall, err)
	}
	if n, err := e.r.ClearAppPreinstall(e.ctx, client); err != nil || n != 1 {
		t.Fatalf("ClearAppPreinstall = %d %v", n, err)
	}
	if c, err := e.r.GetClient(e.ctx, client); err != nil || c.App.Preinstall != nil {
		t.Fatalf("cleared preinstall = %+v %v", c.App.Preinstall, err)
	}
}

func TestRepo_ListUsersWithoutInstall(t *testing.T) {
	e := newAppsEnv(t)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	without := vo.MustParseId(e.f.User(fixture.User{Email: "without@example.test"}))
	with := vo.MustParseId(e.f.User(fixture.User{Email: "with@example.test"}))
	e.approve(with, client, "https://reports.test")
	inactive := vo.MustParseId(e.f.User(fixture.User{Email: "inactive@example.test"}))
	e.db.Exec(t, e.db.Rebind(`UPDATE users SET is_active = false WHERE id = ?`), inactive.String())
	got, err := e.r.ListUsersWithoutInstall(e.ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(got, without.Equal) || slices.ContainsFunc(got, with.Equal) || slices.ContainsFunc(got, inactive.Equal) {
		t.Fatalf("ListUsersWithoutInstall = %v", got)
	}
}

// A stored set that is not canonical is never read some other way: the read fails.
func TestRepo_NonCanonicalGrantedSetFailsTheRead(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	e.approve(user, client, "https://reports.test")
	e.db.Exec(t, e.db.Rebind(`UPDATE oauth_app_installs SET granted_permissions = 'read notifications' WHERE client_id = ?`), client.String())
	if _, err := e.r.GetInstall(e.ctx, user, client); err == nil {
		t.Fatal("a non-canonical granted set was read")
	}
}
