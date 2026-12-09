package user_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type savesCounter struct {
	appuser.Repository
	saves int
}

func (c *savesCounter) Save(ctx context.Context, u *model.User) error {
	c.saves++
	return c.Repository.Save(ctx, u)
}

func numberFormatEnv(t *testing.T) (*appuser.Service, *savesCounter, vo.Id) {
	t.Helper()
	db := dbtest.New(t)
	clk := &testClock{now: authT0}
	enc := auth.NewEncodeService("")
	repo := &savesCounter{Repository: userrepo.NewRepo(db.Engine, db.TX)}
	ecRepo := userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX)
	svc, _ := newChangeEmailSvc(t, db, repo, ecRepo, enc, &captureMailer{}, clk)
	uid := createChangeEmailUser(t, svc, "Me", "me@econumo.test", "secretpass1")
	repo.saves = 0
	return svc, repo, uid
}

func recipeReq(t *testing.T, r moneyfmt.Recipe, onlyIfUnset bool) model.UpdateNumberFormatRequest {
	t.Helper()
	raw := json.RawMessage(r.JSON())
	return model.UpdateNumberFormatRequest{Recipe: &raw, OnlyIfUnset: &onlyIfUnset}
}

func storedNumberFormat(res *model.UpdateNumberFormatResult) *string {
	for _, o := range res.User.Options {
		if o.Name == model.OptionNumberFormat {
			return o.Value
		}
	}
	return nil
}

var (
	recipeDE = moneyfmt.Recipe{Locale: "de-DE", Decimal: ",", Group: ".", GroupSizes: []int{3}, MinGrouping: 1, Symbol: moneyfmt.SymbolAfter, Space: true}
	recipeUS = moneyfmt.Recipe{Locale: "en-US", Decimal: ".", Group: ",", GroupSizes: []int{3}, MinGrouping: 1, Symbol: moneyfmt.SymbolBefore}
)

func TestUpdateNumberFormat_ManualSaveStoresCanonicalJSON(t *testing.T) {
	svc, _, uid := numberFormatEnv(t)
	ctx := context.Background()
	if _, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeUS, false)); err != nil {
		t.Fatal(err)
	}
	res, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeDE, false))
	if err != nil {
		t.Fatal(err)
	}
	if v := storedNumberFormat(res); v == nil || *v != recipeDE.JSON() {
		t.Fatalf("stored = %v, want %s", v, recipeDE.JSON())
	}
}

func TestUpdateNumberFormat_OnlyIfUnsetKeepsStoredAndSkipsSave(t *testing.T) {
	svc, repo, uid := numberFormatEnv(t)
	ctx := context.Background()
	if _, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeUS, true)); err != nil {
		t.Fatal(err)
	}
	if repo.saves != 1 {
		t.Fatalf("first capture saves = %d, want 1", repo.saves)
	}
	res, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeDE, true))
	if err != nil {
		t.Fatal(err)
	}
	if repo.saves != 1 {
		t.Fatalf("saves = %d, want no Save on the kept branch", repo.saves)
	}
	if v := storedNumberFormat(res); v == nil || *v != recipeUS.JSON() {
		t.Fatalf("returned = %v, want the stored %s", v, recipeUS.JSON())
	}
}

func TestUpdateNumberFormat_OnlyIfUnsetOverwritesInvalidStored(t *testing.T) {
	svc, repo, uid := numberFormatEnv(t)
	ctx := context.Background()
	u, err := repo.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	bad := `{"locale":"zz"}`
	u.Options = append(u.Options, model.NewUserOption(repo.NextIdentity(), model.OptionNumberFormat, &bad, authT0))
	if err := repo.Save(ctx, u); err != nil {
		t.Fatal(err)
	}
	res, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeDE, true))
	if err != nil {
		t.Fatal(err)
	}
	if v := storedNumberFormat(res); v == nil || *v != recipeDE.JSON() {
		t.Fatalf("stored = %v, want %s", v, recipeDE.JSON())
	}
}

func TestUpdateNumberFormat_InvalidBodyChangesNothing(t *testing.T) {
	svc, repo, uid := numberFormatEnv(t)
	ctx := context.Background()
	if _, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeUS, false)); err != nil {
		t.Fatal(err)
	}
	repo.saves = 0
	yes := true
	missingSpace := json.RawMessage(`{"locale":"de-DE","decimal":",","group":".","groupSizes":[3],"minGrouping":1,"symbol":"after"}`)
	ok := json.RawMessage(recipeDE.JSON())
	for name, c := range map[string]struct {
		req model.UpdateNumberFormatRequest
		key string
	}{
		"missing space":       {model.UpdateNumberFormatRequest{Recipe: &missingSpace, OnlyIfUnset: &yes}, "recipe"},
		"missing recipe":      {model.UpdateNumberFormatRequest{OnlyIfUnset: &yes}, "recipe"},
		"missing onlyIfUnset": {model.UpdateNumberFormatRequest{Recipe: &ok}, "onlyIfUnset"},
	} {
		ve, isVE := errs.AsValidation(c.req.Validate())
		if !isVE || len(ve.Fields) == 0 || ve.Fields[0].Key != c.key {
			t.Fatalf("%s: Validate = %+v", name, ve)
		}
		if _, err := svc.UpdateNumberFormat(context.Background(), uid, c.req); err == nil {
			t.Fatalf("%s: service accepted", name)
		}
	}
	res, err := svc.UpdateNumberFormat(ctx, uid, recipeReq(t, recipeUS, true))
	if err != nil {
		t.Fatal(err)
	}
	if repo.saves != 0 {
		t.Fatalf("saves = %d after invalid bodies", repo.saves)
	}
	if v := storedNumberFormat(res); v == nil || *v != recipeUS.JSON() {
		t.Fatalf("stored changed: %v", v)
	}
}
