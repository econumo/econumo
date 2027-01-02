package imports_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func searchHarness(t *testing.T, services ...model.EBridgeService) (*harness, *fakeEBridges) {
	t.Helper()
	h, f := setup(t), &fakeEBridges{targets: map[string]imports.EBridgeTarget{}}
	for _, s := range services {
		e := imports.EBridgeTarget{Bridge: model.EBridge{ID: "example", Name: "Example"}, Service: s, Ready: true}
		f.targets[e.Provider()] = e
	}
	h.svc.SetEBridges(f, simplefin.Parser{}, ebCallback)
	return h, f
}

func search(t *testing.T, h *harness, query string, over ...func(*model.SearchBankListRequest)) *model.SearchBankListResult {
	t.Helper()
	req := model.SearchBankListRequest{Query: query}
	for _, f := range over {
		f(&req)
	}
	return must(h.svc.SearchBankList(context.Background(), vo.MustParseId(userA), req))
}

func remote(r *model.SearchBankListRequest) { r.Remote = true }

func shown(res *model.SearchBankListResult) string {
	var rows []string
	for _, i := range res.Items {
		row := i.Name
		if i.Via != "" {
			row += " via " + i.Via
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, ", ")
}

var searchServices = []model.EBridgeService{
	{ID: "a-hub", Name: "Fake Hub", Banks: []string{"Lakeside Credit Union", "Lakeside Bank", "Northern Bank"},
		BanksURL: "https://hub.example/search", SignupURL: "https://hub.example"},
	{ID: "b-lakeside", Name: "Lakeside Bank", Countries: []string{"IE"}},
	{ID: "c-river", Name: "River Bank", Aliases: []string{"Речной банк"}, Countries: []string{"DE"}, NeedsNewer: true},
}

func TestSearchBankList(t *testing.T) {
	h, _ := searchHarness(t, searchServices...)
	for query, want := range map[string]string{
		"lake":           "Lakeside Bank, Lakeside Credit Union via Fake Hub, Lakeside Bank via Fake Hub",
		" LAKESIDE BANK": "Lakeside Bank, Lakeside Bank via Fake Hub",
		"union lake":     "Lakeside Credit Union via Fake Hub",
		"речной":         "River Bank",
		"hub":            "Fake Hub",
		"fake":           "Fake Hub, Lakeside Bank via Fake Hub, Lakeside Credit Union via Fake Hub, Northern Bank via Fake Hub",
		"side cr":        "Lakeside Credit Union via Fake Hub",
		"nrthrn":         "Northern Bank via Fake Hub",
		"zzz":            "",
	} {
		if got := shown(search(t, h, query)); got != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
	}
	res := search(t, h, "zzz")
	if res.Items == nil || len(res.Links) != 1 || res.Links[0] != (model.BankSearchLink{Name: "Fake Hub", Url: "https://hub.example/search"}) {
		t.Errorf("nothing found: %+v", res)
	}
	hub := search(t, h, "northern").Items[0]
	if hub.Provider != "ebridge:example:a-hub" || hub.SignupUrl != "https://hub.example" || hub.NeedsNewerVersion {
		t.Errorf("a bank via the hub = %+v", hub)
	}
	if river := search(t, h, "river").Items[0]; !river.NeedsNewerVersion || river.Provider != "ebridge:example:c-river" {
		t.Errorf("a service for a newer Econumo = %+v", river)
	}
}

// A row says which bridge it comes from, so typing that name finds all of them.
func TestSearchBankList_ByTheBridge(t *testing.T) {
	services := []model.EBridgeService{{ID: "a-exam", Name: "Exam Bank"}}
	for i := range 65 {
		services = append(services, model.EBridgeService{ID: fmt.Sprintf("b%02d", i), Name: fmt.Sprintf("Lake %02d", i)})
	}
	h, _ := searchHarness(t, services...)
	for _, query := range []string{"example", "exam"} {
		res := search(t, h, query)
		if len(res.Items) != 66 {
			t.Errorf("%q finds %d", query, len(res.Items))
		}
		if res.Items[0].Bridge != "Example" {
			t.Errorf("%q: %+v", query, res.Items[0])
		}
	}
	if got := search(t, h, "exam").Items[0].Name; got != "Exam Bank" {
		t.Errorf("a service's own name comes before its bridge's, got %q", got)
	}
	// Two letters, or letters from the middle, are in too many banks' names.
	for _, query := range []string{"ex", "ample"} {
		if got := shown(search(t, h, query)); strings.Contains(got, "Lake") {
			t.Errorf("%q: %q", query, got)
		}
	}
}

func TestSearchBankList_ByAnIntermediaryWithManyNamesLikeIt(t *testing.T) {
	var banks []string
	for i := range 80 {
		banks = append(banks, fmt.Sprintf("Lake Bank %02d", i), fmt.Sprintf("Lake Union %02d", i))
	}
	h, _ := searchHarness(t, model.EBridgeService{ID: "hub", Name: "Bank Hub", Banks: banks})
	if n := len(search(t, h, "bank").Items); n != 161 {
		t.Errorf("the start of its name finds %d", n)
	}
	for _, query := range []string{"hub", "b h"} {
		if got := search(t, h, query).Items; len(got) != 1 {
			t.Errorf("%q finds %d", query, len(got))
		}
	}
}

func TestSearchBankList_TheUsersCountriesComeFirst(t *testing.T) {
	h, _ := searchHarness(t, searchServices...)
	in := func(c ...string) func(*model.SearchBankListRequest) {
		return func(r *model.SearchBankListRequest) { r.Countries = c }
	}
	if got := shown(search(t, h, "", in("de"))); !strings.HasPrefix(got, "River Bank, Fake Hub, Lakeside Bank, ") {
		t.Errorf("for DE: %q", got)
	}
	// A better match beats the country.
	if got := shown(search(t, h, "lakeside bank", in("DE"))); got != "Lakeside Bank, Lakeside Bank via Fake Hub" {
		t.Errorf("a better match: %q", got)
	}
}

func TestSearchBankList_WithoutAQuery(t *testing.T) {
	h, _ := searchHarness(t, append([]model.EBridgeService{
		{ID: "d-newer", Name: "Newer Hub", Banks: []string{"Hidden Bank"}, NeedsNewer: true},
		{ID: "e-irish", Name: "Irish Hub", Banks: []string{"Zenith Bank", "abbey bank"}, Countries: []string{"IE"}},
	}, searchServices...)...)
	const hub = "Lakeside Bank via Fake Hub, Lakeside Credit Union via Fake Hub, Northern Bank via Fake Hub"
	res := search(t, h, "")
	if got := shown(res); got != "Fake Hub, Irish Hub, Lakeside Bank, Newer Hub, River Bank, abbey bank via Irish Hub, "+hub+", Zenith Bank via Irish Hub" {
		t.Errorf("rows = %q", got)
	}
	if res.MoreBanks {
		t.Error("every bank is listed")
	}
	irish := func(r *model.SearchBankListRequest) { r.Countries = []string{"IE"} }
	if got := shown(search(t, h, "", irish)); got != "Irish Hub, Lakeside Bank, Fake Hub, Newer Hub, River Bank, abbey bank via Irish Hub, Zenith Bank via Irish Hub, "+hub {
		t.Errorf("for IE: %q", got)
	}
}

func TestSearchBankList_SaysWhenOnlyASearchFindsTheRest(t *testing.T) {
	var banks []string
	for i := range 600 {
		banks = append(banks, fmt.Sprintf("Lake Bank %03d", i))
	}
	services := []model.EBridgeService{{ID: "hub", Name: "Hub", Banks: banks}}
	for i := range 60 {
		services = append(services, model.EBridgeService{ID: fmt.Sprintf("s%d", i), Name: fmt.Sprintf("Bank %d", i)})
	}
	t.Run("a long list", func(t *testing.T) {
		h, _ := searchHarness(t, services...)
		if res := search(t, h, ""); len(res.Items) != 61+500 || !res.MoreBanks {
			t.Errorf("%d items, more = %v", len(res.Items), res.MoreBanks)
		}
	})
	t.Run("a service that only searches", func(t *testing.T) {
		h, _ := searchHarness(t, model.EBridgeService{ID: "finder", Name: "Finder", BankSearch: true})
		if res := search(t, h, ""); shown(res) != "Finder" || !res.MoreBanks {
			t.Errorf("%q, more = %v", shown(res), res.MoreBanks)
		}
	})
}

func TestSearchBankList_AtMostFifty(t *testing.T) {
	var banks []string
	for i := range 200 {
		banks = append(banks, fmt.Sprintf("Lake Bank %d", i))
	}
	h, _ := searchHarness(t, model.EBridgeService{ID: "hub", Name: "Hub", Banks: banks})
	if n := len(search(t, h, "lake").Items); n != 50 {
		t.Fatalf("%d items", n)
	}
}

// It may reach a bank that it does not list, so it can be chosen itself, and the
// page shows it apart from the banks.
func TestSearchBankList_AnIntermediaryIsAlwaysListed(t *testing.T) {
	h, _ := searchHarness(t,
		model.EBridgeService{ID: "bank", Name: "River Bank", Banks: nil},
		model.EBridgeService{ID: "finder", Name: "Finder", BankSearch: true},
		model.EBridgeService{ID: "hub", Name: "Hub", Banks: []string{"Lake Bank"}},
		model.EBridgeService{ID: "site", Name: "Site", BanksURL: "https://site.example/banks"},
	)
	res := search(t, h, "")
	if got := shown(res); got != "Finder, Hub, River Bank, Site, Lake Bank via Hub" {
		t.Errorf("listed: %q", got)
	}
	for _, i := range res.Items {
		if want := i.Via == "" && i.Name != "River Bank"; i.Hub != want {
			t.Errorf("%s: hub = %v", i.Name, i.Hub)
		}
	}
	if got := search(t, h, "hub").Items; len(got) != 2 || !got[0].Hub || got[1].Hub {
		t.Errorf("searched: %+v", got)
	}
}

func TestSearchBankList_WithoutBridges(t *testing.T) {
	h := setup(t)
	if res := search(t, h, "lake", remote); res.Items == nil || res.Links == nil || len(res.Items)+len(res.Links) != 0 {
		t.Fatalf("res = %+v", res)
	}
}

func TestSearchBankList_Remote(t *testing.T) {
	h, f := searchHarness(t,
		model.EBridgeService{ID: "a-slow", Name: "Slow Hub", BankSearch: true},
		model.EBridgeService{ID: "b-hub", Name: "Hub", BankSearch: true, Banks: []string{"Lake One"}, BanksURL: "https://hub.example"},
		model.EBridgeService{ID: "c-newer", Name: "Newer", BankSearch: true, NeedsNewer: true},
		model.EBridgeService{ID: "d-plain", Name: "Lake Plain"},
	)
	var mu sync.Mutex
	var asked []string
	both := make(chan struct{})
	f.banks = func(ctx context.Context, e imports.EBridgeTarget, query string) []model.EBridgeBank {
		mu.Lock()
		if asked = append(asked, e.Service.ID+"="+query); len(asked) == 2 {
			close(both)
		}
		mu.Unlock()
		select {
		case <-both:
		case <-time.After(2 * time.Second):
			t.Error("the services were not asked at once")
		}
		if e.Service.ID == "a-slow" {
			return nil
		}
		return []model.EBridgeBank{{Name: "Lake One"}, {Name: "Lake Two", Logo: "data:image/png;base64,AA=="}}
	}
	res := search(t, h, "  lak ", remote)
	// Lake One is already in the first answer.
	if got := shown(res); got != "Lake Two via Hub" || res.Items[0].Logo == "" || res.Items[0].Provider != "ebridge:example:b-hub" {
		t.Errorf("remote = %q %+v", got, res.Items)
	}
	slices.Sort(asked)
	if want := []string{"a-slow=lak", "b-hub=lak"}; !slices.Equal(asked, want) {
		t.Errorf("asked %v, want %v", asked, want)
	}
	if len(res.Links) != 1 {
		t.Errorf("links = %+v", res.Links)
	}

	f.banks = func(context.Context, imports.EBridgeTarget, string) []model.EBridgeBank {
		t.Error("a bridge was asked")
		return nil
	}
	for _, q := range []string{"", "ла", strings.Repeat("b", 101)} {
		if res := search(t, h, q, remote); len(res.Items) != 0 {
			t.Errorf("%q: %+v", q, res.Items)
		}
	}
	search(t, h, "lake")
}

func BenchmarkSearchBankList(b *testing.B) {
	banks := make([]string, 20000)
	for i := range banks {
		banks[i] = fmt.Sprintf("Community Savings Bank of District %d", i)
	}
	targets := []imports.EBridgeTarget{{Service: model.EBridgeService{ID: "hub", Name: "Hub", Banks: banks}}}
	for b.Loop() {
		imports.MatchBanks(targets, "savngs distr", nil)
	}
}

func TestSearchBankList_Limits(t *testing.T) {
	h, f := searchHarness(t, model.EBridgeService{ID: "hub", Name: "Hub", BankSearch: true, Banks: []string{strings.Repeat("a", 200)}})
	if res := search(t, h, strings.Repeat("a", 101)); len(res.Items) != 0 {
		t.Errorf("a query over the limit found %d", len(res.Items))
	}
	l := &bridgeLimiter{counts: map[string]int{}}
	h.withEBridgeLimiter(l, f)
	started, release := make(chan struct{}, 3), make(chan struct{})
	f.banks = func(context.Context, imports.EBridgeTarget, string) []model.EBridgeBank {
		started <- struct{}{}
		<-release
		return nil
	}
	ask := func() error {
		_, err := h.svc.SearchBankList(context.Background(), vo.MustParseId(userA), model.SearchBankListRequest{Query: "lake", Remote: true})
		return err
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := ask(); err != nil {
				t.Errorf("a search within the limit: %v", err)
			}
		})
	}
	for range 3 {
		<-started
	}
	if err := ask(); !isTooMany(err) {
		t.Errorf("a fourth search at once: %v", err)
	}
	close(release)
	wg.Wait()
	// Only what reaches a bridge counts.
	l.counts = map[string]int{}
	search(t, h, "lake")
	search(t, h, "la", remote)
	if l.counts[imports.RateScopeBridgeSearch] != 0 {
		t.Errorf("counted %v", l.counts)
	}
	l.deny = imports.RateScopeBridgeSearch
	if err := ask(); !isTooMany(err) {
		t.Errorf("over the limit: %v", err)
	}
}
