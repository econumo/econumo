package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/internal/test/mcptest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

func newTimezoneTestUserSvc(t *testing.T, db *dbtest.DB) *appuser.Service {
	t.Helper()
	enc := auth.NewEncodeService("")
	hasher := auth.NewPasswordHasher()
	repo := userrepo.NewRepo(db.Engine, db.TX)
	tokens := userrepo.NewAccessTokenRepo(db.Engine, db.TX)
	lookup := currencyrepo.New(db.Engine, db.TX)
	budgets := NewUserBudgetAccess(db.Engine, db.TX)
	return appuser.NewService(repo, db.TX, enc, hasher, tokens, NewUserCurrencyLookup(lookup), budgets, nil, nil,
		userrepo.NewEmailVerificationRepo(db.Engine, db.TX), nil,
		userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX), nil,
		appuser.FixedAvatarPicker(appuser.DefaultAvatar), clock.New(), nil, false, 0, false)
}

func TestTimezoneTrackingAuthenticator(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	userSvc := newTimezoneTestUserSvc(t, db)
	authn := NewTimezoneTrackingAuthenticator(authstub.Authenticator{}, userSvc, nil)

	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	uid, err := vo.ParseId(userID)
	if err != nil {
		t.Fatalf("ParseId: %v", err)
	}

	ctx := reqctx.WithLocation(context.Background(), time.UTC)
	if _, err := authn.Authenticate(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "" {
		t.Fatalf("persisted %q for non-explicit request", tz)
	}

	ctx = reqctx.WithExplicitLocation(context.Background(), loc)
	if _, err := authn.Authenticate(ctx, userID); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "Europe/Amsterdam" {
		t.Fatalf("timezone = %q, want Europe/Amsterdam", tz)
	}

	if _, err := authn.Authenticate(ctx, "not-a-user-id"); err == nil {
		t.Fatal("want auth error")
	}
}

type fixedScopeAuthenticator struct {
	user  vo.Id
	scope model.TokenScope
}

func (a fixedScopeAuthenticator) Authenticate(context.Context, string) (model.Principal, error) {
	return model.Principal{UserID: a.user, TokenID: a.user, Level: model.AccessLevelFull, Scope: a.scope}, nil
}

func TestTimezoneTrackingAuthenticator_ReadScopeWritesNothing(t *testing.T) {
	db := dbtest.NewSQLite(t)
	uid := vo.MustParseId(fixture.New(t, db).User(fixture.User{}))
	userSvc := newTimezoneTestUserSvc(t, db)
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	ctx := reqctx.WithExplicitLocation(context.Background(), loc)

	if _, err := NewTimezoneTrackingAuthenticator(fixedScopeAuthenticator{uid, model.TokenScopeRead}, userSvc, nil).Authenticate(ctx, "t"); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "" {
		t.Fatalf("a read token persisted timezone %q", tz)
	}

	if _, err := NewTimezoneTrackingAuthenticator(fixedScopeAuthenticator{uid, model.TokenScopeMCP}, userSvc, nil).Authenticate(ctx, "t"); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "Europe/Amsterdam" {
		t.Fatalf("mcp scope timezone = %q, want Europe/Amsterdam", tz)
	}
}

// stubGrantApp answers a grant of the user's current app approval.
type stubGrantApp struct{ user vo.Id }

func (s stubGrantApp) GrantApp(context.Context, vo.Id) (model.GrantApp, error) {
	return model.GrantApp{ClientID: vo.NewId(), AppOrigin: "https://app.example.test", UserID: s.user,
		Scope: model.TokenScopeApp, Live: true, Current: true, Granted: "import read write"}, nil
}

func TestTimezoneTrackingAuthenticator_AppScopeWritesNothing(t *testing.T) {
	db := dbtest.NewSQLite(t)
	uid := vo.MustParseId(fixture.New(t, db).User(fixture.User{}))
	userSvc := newTimezoneTestUserSvc(t, db)
	if err := userSvc.PersistTimezone(context.Background(), uid, "Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	ctx := reqctx.WithExplicitLocation(context.Background(), loc)
	grant := vo.NewId()
	app := grantScopeAuthenticator{fixedScopeAuthenticator{uid, model.TokenScopeApp}, &grant}
	apps := stubGrantApp{uid}

	if _, err := NewOAuthScopeGate(NewTimezoneTrackingAuthenticator(app, userSvc, nil), false, apps, nil).Authenticate(ctx, "t"); err == nil {
		t.Fatal("an app token must be refused while the OAuth server is off")
	}
	if _, err := NewOAuthScopeGate(NewTimezoneTrackingAuthenticator(app, userSvc, nil), true, apps, nil).Authenticate(ctx, "t"); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "Asia/Tokyo" {
		t.Fatalf("an app token persisted timezone %q", tz)
	}

	session := fixedScopeAuthenticator{uid, model.TokenScopeFull}
	if _, err := NewOAuthScopeGate(NewTimezoneTrackingAuthenticator(session, userSvc, nil), true, apps, nil).Authenticate(ctx, "t"); err != nil {
		t.Fatal(err)
	}
	if tz, _ := userSvc.GetTimezone(context.Background(), uid); tz != "Europe/Amsterdam" {
		t.Fatalf("session timezone = %q, want Europe/Amsterdam", tz)
	}
}

type grantScopeAuthenticator struct {
	fixedScopeAuthenticator
	grant *vo.Id
}

func (a grantScopeAuthenticator) Authenticate(ctx context.Context, token string) (model.Principal, error) {
	p, err := a.fixedScopeAuthenticator.Authenticate(ctx, token)
	p.GrantID, p.TokenKind = a.grant, model.TokenKindOAuth
	return p, err
}

// runTimezoneFallback runs the middleware over ctx and reports the timezone
// the wrapped handler observed via reqctx.Location.
func runTimezoneFallback(t *testing.T, users *appuser.Service, ctx context.Context) string {
	t.Helper()
	var got string
	h := timezoneFallback(users)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = reqctx.Location(r.Context()).String()
	}))
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil).WithContext(ctx)
	h.ServeHTTP(httptest.NewRecorder(), req)
	return got
}

// timezoneFallbackFixture builds a fresh DB per subtest: the fixture's
// no-crypto user identifier is derived from the id's leading bytes, which
// collide for UUIDv7s minted in quick succession, so sharing one DB across
// scenarios would hit spurious UNIQUE violations.
func timezoneFallbackFixture(t *testing.T) (*appuser.Service, *fixture.Builder) {
	t.Helper()
	db := dbtest.NewSQLite(t)
	return newTimezoneTestUserSvc(t, db), fixture.New(t, db)
}

func TestTimezoneFallback(t *testing.T) {
	t.Run("non-explicit uses stored timezone", func(t *testing.T) {
		userSvc, f := timezoneFallbackFixture(t)
		userID := f.User(fixture.User{})
		uid, err := vo.ParseId(userID)
		if err != nil {
			t.Fatal(err)
		}
		if err := userSvc.PersistTimezone(context.Background(), uid, "Europe/Amsterdam"); err != nil {
			t.Fatal(err)
		}
		ctx := mcptest.CtxWithUser(t, userID)
		if got := runTimezoneFallback(t, userSvc, ctx); got != "Europe/Amsterdam" {
			t.Fatalf("timezone = %q, want Europe/Amsterdam", got)
		}
	})

	t.Run("explicit header wins over stored timezone", func(t *testing.T) {
		userSvc, f := timezoneFallbackFixture(t)
		userID := f.User(fixture.User{})
		uid, err := vo.ParseId(userID)
		if err != nil {
			t.Fatal(err)
		}
		if err := userSvc.PersistTimezone(context.Background(), uid, "Europe/Amsterdam"); err != nil {
			t.Fatal(err)
		}
		loc, err := time.LoadLocation("America/New_York")
		if err != nil {
			t.Fatalf("LoadLocation: %v", err)
		}
		ctx := reqctx.WithExplicitLocation(mcptest.CtxWithUser(t, userID), loc)
		if got := runTimezoneFallback(t, userSvc, ctx); got != "America/New_York" {
			t.Fatalf("timezone = %q, want America/New_York", got)
		}
	})

	t.Run("no stored timezone falls back to UTC", func(t *testing.T) {
		userSvc, f := timezoneFallbackFixture(t)
		userID := f.User(fixture.User{})
		ctx := mcptest.CtxWithUser(t, userID)
		if got := runTimezoneFallback(t, userSvc, ctx); got != "UTC" {
			t.Fatalf("timezone = %q, want UTC", got)
		}
	})

	t.Run("no auth user in context defaults to UTC without panic", func(t *testing.T) {
		userSvc, _ := timezoneFallbackFixture(t)
		ctx := context.Background()
		if got := runTimezoneFallback(t, userSvc, ctx); got != "UTC" {
			t.Fatalf("timezone = %q, want UTC", got)
		}
	})
}
