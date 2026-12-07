package onboarding_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	cat4 = "019a0000-0000-7000-8000-0000000000c4"
	cat5 = "019a0000-0000-7000-8000-0000000000c5"
)

type writableCategories struct {
	onboarding.CategorySteps
	mu     sync.Mutex
	rows   []model.CategoryResult
	writes []replacement
	// failOnce makes the first write for an id fail; beforeWrite runs under
	// no lock before every write.
	failOnce    map[string]bool
	beforeWrite func(n int)
}

func (f *writableCategories) OwnCategories(context.Context, vo.Id) ([]model.CategoryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rows), nil
}

func (f *writableCategories) ReplaceIcon(_ context.Context, _, id vo.Id, from, to string) (bool, error) {
	f.mu.Lock()
	n := len(f.writes)
	hook := f.beforeWrite
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, replacement{id.String(), from, to})
	if f.failOnce[id.String()] {
		delete(f.failOnce, id.String())
		return false, errors.New("write failed")
	}
	f.writes = f.writes[:len(f.writes)-1]
	f.writes = append(f.writes, replacement{id.String(), from, to})
	for i := range f.rows {
		if f.rows[i].Id == id.String() && f.rows[i].Icon == from {
			f.rows[i].Icon = to
			return true, nil
		}
	}
	return false, nil
}

func (f *writableCategories) icon(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.rows {
		if r.Id == id {
			return r.Icon
		}
	}
	return ""
}

func newReassignSvc(users onboarding.UserFacts, rows []model.CategoryResult, answer func(string) ai.Answer) (*onboarding.Service, *iconDecider, *writableCategories) {
	dec := &iconDecider{answer: answer}
	cats := &writableCategories{rows: rows}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, users)
	svc.SetDecider(dec, &countingLimiter{})
	svc.SetSteps(onboarding.Steps{Categories: cats})
	return svc, dec, cats
}

func cr(id, name, icon string, archived int) model.CategoryResult {
	return model.CategoryResult{Id: id, Name: name, Type: "expense", Icon: icon, IsArchived: archived}
}

func TestReassignCategoryIcons_OverwritesPickedIcons(t *testing.T) {
	svc, dec, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0), cr(cat3, "Gym", "fitness_center", 1),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8), "Gym": choice("pets", 0.7)}[name]
	})
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.IconReassignChange{
		{ID: cat1, From: "restaurant", To: "shopping_cart"},
		{ID: cat2, From: "home", To: "house"},
		{ID: cat3, From: "fitness_center", To: "pets"},
	}
	if res.Skipped || res.Kept != 0 || !slices.Equal(res.Changes, want) {
		t.Fatalf("result = %+v", res)
	}
	if cats.icon(cat1) != "shopping_cart" || cats.icon(cat2) != "house" || cats.icon(cat3) != "pets" {
		t.Fatalf("rows = %+v", cats.rows)
	}
	reqs := dec.requests()
	if len(reqs) != 1 || !slices.Equal(reqs[0].asked(), []string{"Food", "Gym", "Rent"}) {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestReassignCategoryIcons_NoDuplicates(t *testing.T) {
	rows := []model.CategoryResult{cr(cat1, "Food", "restaurant", 0), cr(cat2, "Groceries", "home", 0)}
	svc, dec, cats := newReassignSvc(fakeTimezones{}, rows, nil)
	dec.mu.Lock()
	dec.answer = func(name string) ai.Answer {
		first := map[string]float64{"Food": 0.9, "Groceries": 0.8}[name]
		return ai.Answer{Type: ai.QuestionChoice, Choice: "shopping_cart", Confidence: first,
			Probabilities: map[string]float64{"shopping_cart": first, "pets": 0.5}}
	}
	dec.mu.Unlock()
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 2 || cats.icon(cat1) != "shopping_cart" || cats.icon(cat2) != "pets" {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_BelowThresholdKeepsOrPlaceholder(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "A", "cake", 0),
		cr(cat2, "B", "pets", 0),
		cr(cat3, "C", "home", 0),
		cr(cat4, "D", "payments", 0),
		cr(cat5, "E", "payments", 0),
	}, func(name string) ai.Answer {
		if name == "C" {
			return choice("pets", 0.9)
		}
		return choice("credit_card", 0.05)
	})
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{cats.icon(cat1), cats.icon(cat2), cats.icon(cat3), cats.icon(cat4), cats.icon(cat5)}
	want := []string{"cake", model.PlaceholderIcon, "pets", "payments", model.PlaceholderIcon}
	if !slices.Equal(got, want) {
		t.Fatalf("icons = %v, want %v (result %+v)", got, want, res)
	}
	if len(res.Changes) != 3 || res.Kept != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestReassignCategoryIcons_GateOffSkips(t *testing.T) {
	svc, dec, cats := newReassignSvc(fakeTimezones{iconsOff: true}, []model.CategoryResult{cr(cat1, "Food", "restaurant", 0)},
		func(string) ai.Answer { return choice("pets", 0.9) })
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Skipped || len(res.Changes) != 0 || len(dec.requests()) != 0 || len(cats.writes) != 0 {
		t.Fatalf("result = %+v requests = %d writes = %d", res, len(dec.requests()), len(cats.writes))
	}
}

func TestReassignCategoryIcons_UserEditWins(t *testing.T) {
	svc, dec, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	dec.afterDecide = func() {
		cats.mu.Lock()
		cats.rows[1].Icon = "cake"
		cats.mu.Unlock()
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(cats.writes) != 1 || cats.icon(cat2) != "cake" || len(res.Changes) != 1 || res.Kept != 1 {
		t.Fatalf("result = %+v writes = %+v", res, cats.writes)
	}
}

func TestReassignCategoryIcons_DryRunWritesNothing(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{cr(cat1, "Food", "restaurant", 0)},
		func(string) ai.Answer { return choice("shopping_cart", 0.9) })
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 1 || res.Changes[0].To != "shopping_cart" || len(cats.writes) != 0 || cats.icon(cat1) != "restaurant" {
		t.Fatalf("result = %+v writes = %+v", res, cats.writes)
	}
}

type failingDecider struct{}

func (failingDecider) Decide(context.Context, string, ai.DecisionRequest) (map[string]ai.Answer, error) {
	return nil, errors.New("boom")
}

func TestReassignCategoryIcons_AIErrorWritesNothing(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{cr(cat1, "Food", "restaurant", 0)}, nil)
	svc.SetDecider(failingDecider{}, &countingLimiter{})
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err == nil || res != nil || len(cats.writes) != 0 {
		t.Fatalf("res = %+v err = %v writes = %d", res, err, len(cats.writes))
	}
}

func TestReassignCategoryIcons_NoCategories(t *testing.T) {
	svc, dec, _ := newReassignSvc(fakeTimezones{}, nil, func(string) ai.Answer { return choice("pets", 0.9) })
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped || len(res.Changes) != 0 || res.Kept != 0 || len(dec.requests()) != 0 {
		t.Fatalf("result = %+v", res)
	}
}

type erroringUsers struct{ fakeTimezones }

func (erroringUsers) IconAIInactive(context.Context, vo.Id) (bool, error) {
	return false, errors.New("read failed")
}

func TestReassignCategoryIcons_GateReadErrorIsAnError(t *testing.T) {
	svc, dec, cats := newReassignSvc(erroringUsers{}, []model.CategoryResult{cr(cat1, "Food", "restaurant", 0)},
		func(string) ai.Answer { return choice("pets", 0.9) })
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err == nil || res != nil || len(dec.requests()) != 0 || len(cats.writes) != 0 {
		t.Fatalf("res = %+v err = %v", res, err)
	}
}

func TestReassignCategoryIcons_CategoryCreatedMidRunKeepsItsIcon(t *testing.T) {
	svc, dec, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{cr(cat1, "Food", "restaurant", 0)},
		func(string) ai.Answer { return choice("shopping_cart", 0.9) })
	dec.afterDecide = func() {
		cats.mu.Lock()
		cats.rows = append(cats.rows, cr(cat2, "New", "shopping_cart", 0))
		cats.mu.Unlock()
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if cats.icon(cat1) != "restaurant" || cats.icon(cat2) != "shopping_cart" || len(res.Changes) != 0 || res.Kept != 1 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_ConditionalMissCountsKept(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.beforeWrite = func(n int) {
		if n == 0 {
			cats.mu.Lock()
			cats.rows[1].Icon = "cake"
			cats.mu.Unlock()
		}
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changes) != 1 || res.Kept != 1 || cats.icon(cat2) != "cake" {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_WriteErrorTriesTheRest(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.failOnce = map[string]bool{cat1: true}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err == nil || res == nil {
		t.Fatalf("res = %+v err = %v", res, err)
	}
	if cats.icon(cat1) != "restaurant" || cats.icon(cat2) != "house" || len(res.Changes) != 1 || res.Changes[0].ID != cat2 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_FailedWriteLeavesNoDuplicate(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("home", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.failOnce = map[string]bool{cat2: true}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err == nil {
		t.Fatal("want the write error")
	}
	want := []model.IconReassignChange{
		{ID: cat1, From: "restaurant", To: "home"},
		{ID: cat2, From: "home", To: model.PlaceholderIcon},
	}
	if cats.icon(cat1) != "home" || cats.icon(cat2) != model.PlaceholderIcon || !slices.Equal(res.Changes, want) || res.Kept != 0 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_SweepKeepsCategoryAddedAfterWrites(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.beforeWrite = func(n int) {
		if n == 1 {
			cats.mu.Lock()
			cats.rows = append(cats.rows, cr(cat3, "New", "house", 0))
			cats.mu.Unlock()
		}
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.IconReassignChange{
		{ID: cat1, From: "restaurant", To: "shopping_cart"},
		{ID: cat2, From: "home", To: model.PlaceholderIcon},
	}
	if cats.icon(cat2) != model.PlaceholderIcon || cats.icon(cat3) != "house" || !slices.Equal(res.Changes, want) || res.Kept+len(res.Changes) != 2 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_SweepKeepsCategoryEditedAfterReRead(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.beforeWrite = func(n int) {
		if n == 0 {
			cats.mu.Lock()
			cats.rows[1].Icon = "shopping_cart"
			cats.mu.Unlock()
		}
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.IconReassignChange{{ID: cat1, From: "restaurant", To: model.PlaceholderIcon}}
	if cats.icon(cat2) != "shopping_cart" || cats.icon(cat1) != model.PlaceholderIcon || !slices.Equal(res.Changes, want) || res.Kept != 1 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

type omittingDecider struct {
	inner *iconDecider
	name  string
}

func (d omittingDecider) Decide(ctx context.Context, u string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	out, err := d.inner.Decide(ctx, u, req)
	for k, q := range req.Questions {
		_ = q
		for _, it := range d.inner.requests() {
			for _, i := range it.state.Items {
				if i.Key == k && i.Name == d.name {
					delete(out, k)
				}
			}
		}
	}
	return out, err
}

func TestReassignCategoryIcons_UnansweredCategoryWritesNothing(t *testing.T) {
	svc, dec, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(string) ai.Answer { return choice("pets", 0.9) })
	svc.SetDecider(omittingDecider{dec, "Rent"}, &countingLimiter{})
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err == nil || res != nil || len(cats.writes) != 0 {
		t.Fatalf("res = %+v err = %v writes = %d", res, err, len(cats.writes))
	}
}

func TestReassignCategoryIcons_SweepDropsChangeTheUserOverwrote(t *testing.T) {
	svc, _, cats := newReassignSvc(fakeTimezones{}, []model.CategoryResult{
		cr(cat1, "Food", "restaurant", 0), cr(cat2, "Rent", "home", 0),
	}, func(name string) ai.Answer {
		return map[string]ai.Answer{"Food": choice("shopping_cart", 0.9), "Rent": choice("house", 0.8)}[name]
	})
	cats.beforeWrite = func(n int) {
		if n == 1 {
			cats.mu.Lock()
			cats.rows[0].Icon = "cake"
			cats.mu.Unlock()
		}
	}
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.IconReassignChange{{ID: cat2, From: "home", To: "house"}}
	if cats.icon(cat1) != "cake" || !slices.Equal(res.Changes, want) || res.Kept+len(res.Changes) != 2 {
		t.Fatalf("result = %+v rows = %+v", res, cats.rows)
	}
}

func TestReassignCategoryIcons_OptOutBetweenPartsSkips(t *testing.T) {
	var rows []model.CategoryResult
	for i := range 26 {
		rows = append(rows, cr(fmt.Sprintf("019a0000-0000-7000-8000-%012x", i+1), fmt.Sprintf("C%d", i), "restaurant", 0))
	}
	svc, _, cats := newReassignSvc(&optOutAfter{n: 2}, rows, func(string) ai.Answer { return choice("pets", 0.9) })
	res, err := svc.ReassignCategoryIcons(context.Background(), vo.MustParseId(me), false)
	if err != nil || res == nil || !res.Skipped || len(cats.writes) != 0 {
		t.Fatalf("res = %+v err = %v writes = %d", res, err, len(cats.writes))
	}
}
