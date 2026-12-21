package server

import (
	"context"
	"testing"
	"time"

	appcurrency "github.com/econumo/econumo/internal/currency"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type stubAccounts struct {
	owner    vo.Id
	deleted  bool
	currency vo.Id
	err      error
}

func (s stubAccounts) AccountOwner(context.Context, vo.Id) (vo.Id, error)  { return s.owner, s.err }
func (s stubAccounts) AccountDeleted(context.Context, vo.Id) (bool, error) { return s.deleted, s.err }
func (s stubAccounts) AccountCurrency(context.Context, vo.Id) (vo.Id, error) {
	return s.currency, s.err
}
func (s stubAccounts) AccountListForUser(context.Context, vo.Id) ([]model.AccountResult, error) {
	return nil, s.err
}

type stubCurrencyByID struct {
	views map[string]currencyrepo.CurrencyView
}

func (s stubCurrencyByID) GetByID(_ context.Context, id string) (currencyrepo.CurrencyView, error) {
	v, ok := s.views[id]
	if !ok {
		return currencyrepo.CurrencyView{}, errs.NewNotFound("Currency not found")
	}
	return v, nil
}

type stubCodeLookup struct{ ids map[string]string }

func (s stubCodeLookup) GetIDByCodeForUser(_ context.Context, _ string, code string) (string, error) {
	id, ok := s.ids[code]
	if !ok {
		return "", errs.NewNotFound("Currency not found")
	}
	return id, nil
}

type stubRates struct {
	base      vo.Id
	rates     []model.FullRate
	snapStart time.Time
	snapEnd   time.Time
}

func (s stubRates) BaseCurrencyID(context.Context) (vo.Id, error) { return s.base, nil }
func (s stubRates) StoredRates(context.Context, time.Time, time.Time) ([]model.FullRate, error) {
	return s.rates, nil
}

// SnappedRatePeriod defaults to echoing the requested period (same month as
// the caller's `at`) unless a test overrides it to simulate a stale rate.
func (s stubRates) SnappedRatePeriod(_ context.Context, start, end time.Time) (time.Time, time.Time, error) {
	if s.snapStart.IsZero() {
		return start, end, nil
	}
	return s.snapStart, s.snapEnd, nil
}

type stubConvertor struct{ factor string }

func (s stubConvertor) Convert(_ context.Context, _, _ time.Time, _, _ vo.Id, sum vo.DecimalNumber) (vo.DecimalNumber, error) {
	return sum.Mul(vo.NewDecimal(s.factor)), nil
}

func TestImportsAccountReader_CurrencyCode(t *testing.T) {
	usd := vo.NewId()
	r := NewImportsAccountReader(stubAccounts{currency: usd}, nil, stubCurrencyByID{views: map[string]currencyrepo.CurrencyView{usd.String(): {ID: usd.String(), Code: "USD"}}})
	code, err := r.AccountCurrencyCode(context.Background(), vo.NewId())
	if err != nil || code != "USD" {
		t.Fatalf("code = %q, %v", code, err)
	}
	id, err := r.AccountCurrencyID(context.Background(), vo.NewId())
	if err != nil || !id.Equal(usd) {
		t.Fatalf("id = %s, %v", id, err)
	}
}

func TestImportsCurrencyConverter(t *testing.T) {
	usd, eur, gbp := vo.NewId(), vo.NewId(), vo.NewId()
	lookup := stubCodeLookup{ids: map[string]string{"USD": usd.String(), "EUR": eur.String(), "GBP": gbp.String()}}
	rates := stubRates{base: usd, rates: []model.FullRate{{CurrencyID: eur, Rate: vo.NewDecimal("0.9")}}}
	c := NewImportsCurrencyConverter(lookup, rates, stubConvertor{factor: "1.10"})
	at := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	got, ok, err := c.Convert(context.Background(), vo.NewId(), "EUR", usd, "10", at)
	if err != nil || !ok || !vo.NewDecimal(got).Equals(vo.NewDecimal("11")) {
		t.Fatalf("EUR->USD = %q, %v, %v", got, ok, err)
	}
	// the base currency needs no rate row
	if _, ok, err := c.Convert(context.Background(), vo.NewId(), "USD", eur, "10", at); err != nil || !ok {
		t.Errorf("USD->EUR must be ok: %v, %v", ok, err)
	}
	// GBP has no rate: the shared convertor would silently go 1:1, so the adapter must say no
	if _, ok, err := c.Convert(context.Background(), vo.NewId(), "GBP", usd, "10", at); err != nil || ok {
		t.Errorf("GBP without a rate must be ok=false: %v, %v", ok, err)
	}
	// unknown code
	if _, ok, err := c.Convert(context.Background(), vo.NewId(), "XXX", usd, "10", at); err != nil || ok {
		t.Errorf("unknown code must be ok=false: %v, %v", ok, err)
	}
}

func TestImportsCurrencyConverter_StaleSnappedMonth(t *testing.T) {
	usd, eur := vo.NewId(), vo.NewId()
	lookup := stubCodeLookup{ids: map[string]string{"USD": usd.String(), "EUR": eur.String()}}
	at := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	// the only rate on file snaps to July: it must not be used to convert an August tap
	prevMonth := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	rates := stubRates{
		base: usd, rates: []model.FullRate{{CurrencyID: eur, Rate: vo.NewDecimal("0.9")}},
		snapStart: prevMonth, snapEnd: prevMonth.AddDate(0, 1, 0),
	}
	c := NewImportsCurrencyConverter(lookup, rates, stubConvertor{factor: "1.10"})
	if _, ok, err := c.Convert(context.Background(), vo.NewId(), "EUR", usd, "10", at); err != nil || ok {
		t.Errorf("a rate snapped to a month other than the event's must be ok=false: %v, %v", ok, err)
	}
}

// Rates that reports fill in for a gap must not let an import through: a tap in a
// month with rates for other currencies only, or before its currency's first
// rate, queues as no-rate.
func TestImportsCurrencyConverter_StaggeredRatesQueue(t *testing.T) {
	ctx := context.Background()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	eur := f.Currency(fixture.Currency{Code: "EUR", Symbol: "E"})
	cad := f.Currency(fixture.Currency{Code: "CAD", Symbol: "C"})
	f.Rate(fixture.Rate{CurrencyID: eur, BaseCurrencyID: fixture.USD, Rate: "0.90", PublishedAt: "2026-06-10"})
	f.Rate(fixture.Rate{CurrencyID: cad, BaseCurrencyID: fixture.USD, Rate: "1.40", PublishedAt: "2026-08-10"})

	lookup := currencyrepo.New("sqlite", db.TX)
	rateProvider := currencyrepo.NewRateProvider("sqlite", db.TX, lookup, fixture.USD)
	c := NewImportsCurrencyConverter(lookup, rateProvider, appcurrency.NewConvertor(rateProvider))
	userID := vo.NewId()

	august := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	if _, ok, err := c.Convert(ctx, userID, "CAD", vo.MustParseId(fixture.USD), "10", august); err != nil || !ok {
		t.Errorf("CAD has an August rate: ok=%v err=%v", ok, err)
	}
	if _, ok, err := c.Convert(ctx, userID, "EUR", vo.MustParseId(fixture.USD), "10", august); err != nil || ok {
		t.Errorf("EUR's last rate is from June, must queue: ok=%v err=%v", ok, err)
	}
	beforeAny := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)
	if _, ok, err := c.Convert(ctx, userID, "EUR", vo.MustParseId(fixture.USD), "10", beforeAny); err != nil || ok {
		t.Errorf("before the first rate, must queue: ok=%v err=%v", ok, err)
	}
}

// TestImportsCurrencyConverter_RealProvider wires the real currency/repo
// provider (the stub above hides bugs in its own snap logic) to prove the
// month-scoped no-rate guard holds end to end: a rate published in the
// event's month converts, but one whose only rate is two months stale must
// queue as no-rate rather than convert at that stale average.
func TestImportsCurrencyConverter_RealProvider(t *testing.T) {
	ctx := context.Background()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	eurID := f.Currency(fixture.Currency{Code: "EUR", Symbol: "E"})
	f.Rate(fixture.Rate{CurrencyID: eurID, BaseCurrencyID: fixture.USD, Rate: "0.90", PublishedAt: "2026-08-10"})

	lookup := currencyrepo.New("sqlite", db.TX)
	rateProvider := currencyrepo.NewRateProvider("sqlite", db.TX, lookup, fixture.USD)
	convertor := appcurrency.NewConvertor(rateProvider)
	c := NewImportsCurrencyConverter(lookup, rateProvider, convertor)
	userID := vo.NewId()

	// same month as the only rate row -> converts
	inMonth := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	got, ok, err := c.Convert(ctx, userID, "EUR", vo.MustParseId(fixture.USD), "10", inMonth)
	if err != nil || !ok {
		t.Fatalf("EUR->USD in the rate's month must convert: ok=%v err=%v", ok, err)
	}
	if want := vo.NewDecimal("10").Div(vo.NewDecimal("0.90")).Round(2); !vo.NewDecimal(got).Equals(want) {
		t.Errorf("converted = %q, want %s", got, want.String())
	}

	// two months after the only rate row -> no rate for THIS event's month
	twoMonthsLater := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	if _, ok, err := c.Convert(ctx, userID, "EUR", vo.MustParseId(fixture.USD), "10", twoMonthsLater); err != nil || ok {
		t.Errorf("a rate stale by two months must be ok=false: ok=%v err=%v", ok, err)
	}
}

type stubNamedSource struct {
	items []model.ImportNamed
	err   error
}

func (s stubNamedSource) byOwner(context.Context, vo.Id) ([]model.ImportNamed, error) {
	return s.items, s.err
}

func TestImportsClassificationLister(t *testing.T) {
	ctx, owner := context.Background(), vo.NewId()
	named := func(name string) stubNamedSource {
		return stubNamedSource{items: []model.ImportNamed{{ID: vo.NewId().String(), Name: name, OwnerID: owner.String()}}}
	}
	cats, payees, tags := named("cat"), named("payee"), named("tag")
	labels := stubNamedSource{err: errs.NewNotFound("boom")}
	l := NewImportsClassificationLister(cats.byOwner, payees.byOwner, tags.byOwner, labels.byOwner)

	for _, tc := range []struct {
		want string
		call func() ([]model.ImportNamed, error)
	}{
		{"cat", func() ([]model.ImportNamed, error) { return l.CategoriesByOwner(ctx, owner) }},
		{"payee", func() ([]model.ImportNamed, error) { return l.PayeesByOwner(ctx, owner) }},
		{"tag", func() ([]model.ImportNamed, error) { return l.TagsByOwner(ctx, owner) }},
	} {
		got, err := tc.call()
		if err != nil || len(got) != 1 || got[0].Name != tc.want {
			t.Errorf("%s list = %+v, %v", tc.want, got, err)
		}
	}
	if _, err := l.LabelsByOwner(ctx, owner); err == nil {
		t.Error("a source error must propagate")
	}
}

type stubTxSource struct {
	tx     *model.Transaction
	labels map[string][]string
	getErr error
	lblErr error
}

func (s stubTxSource) ListByAccountIDs(context.Context, []vo.Id, model.TransactionFilter) ([]*model.Transaction, error) {
	return nil, nil
}

func (s stubTxSource) GetByID(context.Context, vo.Id) (*model.Transaction, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	clone := *s.tx
	return &clone, nil
}

func (s stubTxSource) LabelsByTransactionIDs(context.Context, []vo.Id) (map[string][]string, error) {
	return s.labels, s.lblErr
}

func TestImportsTransactionLister_GetByID(t *testing.T) {
	ctx := context.Background()
	id, label := vo.NewId(), vo.NewId()
	// a stale LabelIDs on the row must be replaced, not appended to
	src := stubTxSource{
		tx:     &model.Transaction{ID: id, LabelIDs: []vo.Id{vo.NewId()}},
		labels: map[string][]string{id.String(): {label.String()}},
	}
	got, err := NewImportsTransactionLister(src).GetByID(ctx, id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if len(got.LabelIDs) != 1 || !got.LabelIDs[0].Equal(label) {
		t.Fatalf("LabelIDs = %v, want [%s]", got.LabelIDs, label)
	}

	// no labels on file -> empty set
	bare := stubTxSource{tx: &model.Transaction{ID: id, LabelIDs: []vo.Id{vo.NewId()}}, labels: map[string][]string{}}
	got, err = NewImportsTransactionLister(bare).GetByID(ctx, id)
	if err != nil || len(got.LabelIDs) != 0 {
		t.Fatalf("labelless GetByID = %v, %v", got.LabelIDs, err)
	}

	if _, err := NewImportsTransactionLister(stubTxSource{getErr: errs.NewNotFound("Transaction not found")}).GetByID(ctx, id); err == nil {
		t.Error("a missing transaction must propagate not-found")
	}
	if _, err := NewImportsTransactionLister(stubTxSource{tx: &model.Transaction{ID: id}, lblErr: errs.NewNotFound("boom")}).GetByID(ctx, id); err == nil {
		t.Error("a label read error must propagate")
	}
}

type stubTxWriter struct{ calls []string }

func (s *stubTxWriter) CreateTransaction(context.Context, vo.Id, model.CreateTransactionRequest) (*model.CreateTransactionResult, error) {
	s.calls = append(s.calls, "create")
	return &model.CreateTransactionResult{}, nil
}

func (s *stubTxWriter) AutomatedUpdateTransaction(context.Context, vo.Id, model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	s.calls = append(s.calls, "update")
	return &model.UpdateTransactionResult{}, nil
}

func (s *stubTxWriter) AutomatedUpdateTransactionPreservingLabels(context.Context, vo.Id, model.UpdateTransactionRequest) (*model.UpdateTransactionResult, error) {
	s.calls = append(s.calls, "preserving")
	return &model.UpdateTransactionResult{}, nil
}

// The two update paths must not collapse into one: an amount fix keeps the
// user's labels, while applying a rule replaces them. Both are the automated
// variants, never a hand edit that would clear assigned_by.
func TestImportsTransactionWriter_UpdateVariants(t *testing.T) {
	ctx, svc := context.Background(), &stubTxWriter{}
	w := NewImportsTransactionWriter(svc)
	if _, err := w.UpdateTransaction(ctx, vo.NewId(), model.UpdateTransactionRequest{}); err != nil {
		t.Fatalf("UpdateTransaction: %v", err)
	}
	if _, err := w.UpdateTransactionReplacingLabels(ctx, vo.NewId(), model.UpdateTransactionRequest{}); err != nil {
		t.Fatalf("UpdateTransactionReplacingLabels: %v", err)
	}
	if want := []string{"preserving", "update"}; len(svc.calls) != 2 || svc.calls[0] != want[0] || svc.calls[1] != want[1] {
		t.Errorf("calls = %v, want %v", svc.calls, want)
	}
}

type stubCategoryLister []*model.Category

func (s stubCategoryLister) ListByOwner(context.Context, vo.Id) ([]*model.Category, error) {
	return s, nil
}

// The rules engine holds a rule's category off transactions of the other
// kind, which it can only do if the listing says which categories are income.
func TestTransactionImportCategories_MarksIncomeCategories(t *testing.T) {
	owner := vo.NewId()
	list := stubCategoryLister{
		{ID: vo.NewId(), UserID: owner, Name: "Food", Type: model.TypeExpense},
		{ID: vo.NewId(), UserID: owner, Name: "Salary", Type: model.TypeIncome},
	}
	got, err := NewTransactionImportCategories(nil, list).CategoriesByOwner(context.Background(), owner)
	if err != nil || len(got) != 2 || got[0].Income || !got[1].Income {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestImportsOwnerFacts(t *testing.T) {
	ctx := context.Background()
	db := dbtest.NewSQLite(t)
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	f := fixture.New(t, db).At(now)
	expired := now.Add(-time.Hour)
	lapsed := f.User(fixture.User{Email: "lapsed@example.test", AccessUntil: &expired})
	active := f.User(fixture.User{Email: "active@example.test"})
	if _, err := db.Raw.Exec(db.Rebind(`UPDATE users SET language = ?, timezone = ? WHERE id = ?`), "de", "Europe/Berlin", lapsed); err != nil {
		t.Fatal(err)
	}
	facts := NewImportsOwnerFacts(userrepo.NewRepo("sqlite", db.TX), fixedImportsClock{now})

	off := "0"
	optedOut := f.User(fixture.User{Email: "optout@example.test"})
	f.Option(optedOut, model.OptionAI, &off)

	o, err := facts.OwnerFacts(ctx, vo.MustParseId(lapsed))
	if err != nil || o.Language != "de" || o.Timezone != "Europe/Berlin" || !o.Readonly || o.AIOff {
		t.Fatalf("lapsed = %+v %v", o, err)
	}
	if o, err := facts.OwnerFacts(ctx, vo.MustParseId(active)); err != nil || o.Readonly || o.AIOff {
		t.Fatalf("active = %+v %v", o, err)
	}
	if o, err := facts.OwnerFacts(ctx, vo.MustParseId(optedOut)); err != nil || !o.AIOff {
		t.Fatalf("opted out = %+v %v", o, err)
	}
	if o, _ := facts.OwnerFacts(ctx, vo.MustParseId(active)); !o.SuggestRules || !o.SuggestFill {
		t.Fatalf("default suggestion switches = %+v", o)
	}
	f.Option(optedOut, model.OptionAISuggestRules, &off)
	if o, err := facts.OwnerFacts(ctx, vo.MustParseId(optedOut)); err != nil || o.SuggestRules || !o.SuggestFill {
		t.Fatalf("switches = %+v %v", o, err)
	}
}

type fixedImportsClock struct{ t time.Time }

func (c fixedImportsClock) Now() time.Time { return c.t }

// A user's custom EUR next to the global EUR must not hijack an import into
// an account held in the global EUR: the target is the account's currency id.
func TestImportsCurrencyConverter_AccountCurrencyIDNotCode(t *testing.T) {
	ctx := context.Background()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	uid := f.User(fixture.User{ID: "a1000000-0000-7000-8000-000000000001", Name: "A"})
	globalEUR := f.Currency(fixture.Currency{ID: "e1000000-0000-7000-8000-000000000001", Code: "EUR", Symbol: "E"})
	f.Currency(fixture.Currency{ID: "e2000000-0000-7000-8000-000000000002", Code: "EUR", Symbol: "E", UserID: uid, Rate: "0.90"})
	f.Rate(fixture.Rate{CurrencyID: globalEUR, BaseCurrencyID: fixture.USD, Rate: "0.92", PublishedAt: "2026-08-10"})

	lookup := currencyrepo.New("sqlite", db.TX)
	rateProvider := currencyrepo.NewRateProvider("sqlite", db.TX, lookup, fixture.USD)
	c := NewImportsCurrencyConverter(lookup, rateProvider, appcurrency.NewConvertor(rateProvider))
	accounts := NewImportsAccountReader(stubAccounts{currency: vo.MustParseId(globalEUR)}, nil, lookup)
	to, err := accounts.AccountCurrencyID(ctx, vo.NewId())
	if err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	got, ok, err := c.Convert(ctx, vo.MustParseId(uid), "USD", to, "100", at)
	if err != nil || !ok {
		t.Fatalf("USD->EUR must convert: ok=%v err=%v", ok, err)
	}
	if !vo.NewDecimal(got).Equals(vo.NewDecimal("92")) {
		t.Errorf("converted = %q, want 92 (the global EUR's rate)", got)
	}
}
