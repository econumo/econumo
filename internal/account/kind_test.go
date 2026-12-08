package account

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func optKind(k string) model.OptionalKind { return model.OptionalKind{Set: true, Value: k} }

func optLimit(v string) model.OptionalDecimal {
	return model.OptionalDecimal{Set: true, Value: &v}
}

func storedAccount(kind model.AccountKind, limit string) *model.Account {
	a := &model.Account{Kind: kind}
	if limit != "" {
		d := vo.NewDecimal(limit)
		a.NegativeLimit = &d
	}
	return a
}

func requireFieldCode(t *testing.T, err error, key, code string) {
	t.Helper()
	ve, ok := errs.AsValidation(err)
	if !ok {
		t.Fatalf("err = %v, want a validation error %s/%s", err, key, code)
	}
	for _, f := range ve.Fields {
		if f.Key == key && f.Code == code {
			return
		}
	}
	t.Fatalf("fields = %+v, want %s/%s", ve.Fields, key, code)
}

func TestResolveKind(t *testing.T) {
	cases := []struct {
		name      string
		stored    *model.Account
		kind      model.OptionalKind
		limit     model.OptionalDecimal
		wantKind  model.AccountKind
		wantLimit string // "" = nil
		errKey    string
		errCode   string
	}{
		{name: "create defaults to none", wantKind: model.KindNone},
		{name: "create checking", kind: optKind("checking"), wantKind: model.KindChecking},
		{name: "create credit card with limit", kind: optKind("credit_card"), limit: optLimit("2000"), wantKind: model.KindCreditCard, wantLimit: "2000"},
		{name: "zero is a limit", kind: optKind("checking"), limit: optLimit("0"), wantKind: model.KindChecking, wantLimit: "0"},
		{name: "two decimals", kind: optKind("checking"), limit: optLimit("12.34"), wantKind: model.KindChecking, wantLimit: "12.34"},
		{name: "three decimals", kind: optKind("checking"), limit: optLimit("1000.125"), wantKind: model.KindChecking, wantLimit: "1000.125"},
		{name: "eight decimals", kind: optKind("checking"), limit: optLimit("0.00000001"), wantKind: model.KindChecking, wantLimit: "0.00000001"},
		{name: "just below 10^11", kind: optKind("checking"), limit: optLimit("99999999999.99999999"), wantKind: model.KindChecking, wantLimit: "99999999999.99999999"},
		{name: "null limit on create", kind: optKind("checking"), limit: model.OptionalDecimal{Set: true}, wantKind: model.KindChecking},
		{name: "negative", kind: optKind("checking"), limit: optLimit("-5"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "not a number", kind: optKind("checking"), limit: optLimit("abc"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "scientific", kind: optKind("checking"), limit: optLimit("1e12"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "nine decimals", kind: optKind("checking"), limit: optLimit("0.000000001"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "10^11", kind: optKind("checking"), limit: optLimit("100000000000"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "empty string", kind: optKind("checking"), limit: optLimit(""), errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "invalid json type", kind: optKind("checking"), limit: model.OptionalDecimal{Set: true, Invalid: true}, errKey: "negativeLimit", errCode: errs.CodeAccountLimitInvalid},
		{name: "savings takes no limit", kind: optKind("savings"), limit: optLimit("10"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitNotAllowed},
		{name: "none takes no limit", limit: optLimit("10"), errKey: "negativeLimit", errCode: errs.CodeAccountLimitNotAllowed},
		{name: "null limit allowed on savings", kind: optKind("savings"), limit: model.OptionalDecimal{Set: true}, wantKind: model.KindSavings},
		{name: "unknown kind", kind: optKind("tfsa"), errKey: "kind", errCode: errs.CodeAccountKindInvalid},
		{name: "kind wrong json type", kind: model.OptionalKind{Set: true, Invalid: true}, errKey: "kind", errCode: errs.CodeAccountKindInvalid},
		{name: "update keeps stored kind and limit", stored: storedAccount(model.KindCreditCard, "500"), wantKind: model.KindCreditCard, wantLimit: "500"},
		{name: "update clears limit", stored: storedAccount(model.KindCreditCard, "500"), limit: model.OptionalDecimal{Set: true}, wantKind: model.KindCreditCard},
		{name: "update changes limit", stored: storedAccount(model.KindCreditCard, "500"), limit: optLimit("750.5"), wantKind: model.KindCreditCard, wantLimit: "750.5"},
		{name: "update to savings carries stored limit", stored: storedAccount(model.KindCreditCard, "500"), kind: optKind("savings"), wantKind: model.KindSavings, wantLimit: "500"},
		{name: "stored disabled kind kept", stored: storedAccount("ca_tfsa", ""), wantKind: "ca_tfsa"},
		{name: "stored disabled kind resent", stored: storedAccount("ca_tfsa", ""), kind: optKind("ca_tfsa"), wantKind: "ca_tfsa"},
		{name: "switching to unknown kind", stored: storedAccount(model.KindNone, ""), kind: optKind("ca_tfsa"), errKey: "kind", errCode: errs.CodeAccountKindInvalid},
		{name: "update kind null", stored: storedAccount(model.KindChecking, ""), kind: model.OptionalKind{Set: true, Invalid: true}, errKey: "kind", errCode: errs.CodeAccountKindInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			kind, limit, err := resolveKind(c.stored, c.kind, c.limit)
			if c.errCode != "" {
				requireFieldCode(t, err, c.errKey, c.errCode)
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if kind != c.wantKind {
				t.Fatalf("kind = %q, want %q", kind, c.wantKind)
			}
			switch {
			case c.wantLimit == "" && limit != nil:
				t.Fatalf("limit = %s, want nil", limit.String())
			case c.wantLimit != "" && limit == nil:
				t.Fatalf("limit = nil, want %s", c.wantLimit)
			case c.wantLimit != "" && limit.String() != c.wantLimit:
				t.Fatalf("limit = %s, want %s", limit.String(), c.wantLimit)
			}
		})
	}
}

func TestResolveKind_SavingsDropsCarriedLimit(t *testing.T) {
	acct := storedAccount(model.KindCreditCard, "500")
	kind, limit, err := resolveKind(acct, optKind("savings"), model.OptionalDecimal{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if limit == nil || limit.String() != "500" {
		t.Fatalf("resolved limit = %v, want the stored 500 carried forward", limit)
	}
	if !acct.SetKind(kind, limit, time.Now()) {
		t.Fatal("SetKind reported no change")
	}
	if acct.Kind != model.KindSavings || acct.NegativeLimit != nil {
		t.Fatalf("account = %s/%v, want savings with no limit", acct.Kind, acct.NegativeLimit)
	}
}
