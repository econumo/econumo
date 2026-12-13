package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// mcp calls one MCP tool as the env's user and fails unless it succeeded.
func (e *onbEnv) mcp(tool string, args map[string]any) {
	e.t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	req, _ := http.NewRequest(http.MethodPost, e.url+"/mcp", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+e.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(b), `"isError":true`) || strings.Contains(string(b), `"error":`) {
		e.t.Fatalf("%s: %d %s", tool, resp.StatusCode, b)
	}
}

func (e *onbEnv) createCategory(name string, icon *string) {
	e.t.Helper()
	body := map[string]any{"id": fixture.NewID(), "name": name, "type": "expense"}
	if icon != nil {
		body["icon"] = *icon
	}
	if status, data := e.post("/api/v1/category/create-category", body); status != 200 {
		e.t.Fatalf("create-category %d: %v", status, data)
	}
}

func (e *onbEnv) categoryIcon(name string) string {
	return e.str(`SELECT icon FROM categories WHERE user_id = ? AND name = ?`, e.user, name)
}

// askedNames lists the item names the requests of kind asked about, in order.
func (e *onbEnv) askedNames(kind string) []string {
	e.t.Helper()
	var out []string
	for _, i := range e.dec.of(kind) {
		var st struct{ Items []iconAsked }
		if err := json.Unmarshal([]byte(e.dec.states[i]), &st); err != nil {
			e.t.Fatal(err)
		}
		for _, it := range st.Items {
			if _, ok := e.dec.questions[i][it.Key]; ok {
				out = append(out, it.Name)
			}
		}
	}
	return out
}

func probs(p map[string]float64) ai.Answer {
	top, best := "", 0.0
	for icon, v := range p {
		if v > best {
			top, best = icon, v
		}
	}
	return ai.Answer{Type: ai.QuestionChoice, Choice: top, Confidence: best, Probabilities: p}
}

// A category created on the placeholder gets the best icon no other category
// of the user's shows.
func TestCreatedIcons_RESTCategoryGetsAFreeIcon(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.exec(`UPDATE users SET language = ? WHERE id = ?`, "de", e.user)
	e.f.Category(fixture.Category{UserID: e.user, Name: "Shop", Type: 0, Icon: "shopping_cart"})
	e.dec.icons = func(_, name string) ai.Answer {
		return probs(map[string]float64{"shopping_cart": 0.7, "local_grocery_store": 0.3})
	}
	e.createCategory("Groceries", nil)
	if got := e.categoryIcon("Groceries"); got != "local_grocery_store" {
		t.Fatalf("icon = %q", got)
	}
	if asked := e.askedNames("categories"); !slices.Equal(asked, []string{"Groceries"}) {
		t.Fatalf("asked = %v", asked)
	}
	if !strings.Contains(e.dec.states[0], `"language":"de"`) {
		t.Fatalf("state = %s", e.dec.states[0])
	}

	picked := "pets"
	e.createCategory("Dog", &picked)
	if e.dec.calls() != 1 || e.categoryIcon("Dog") != "pets" {
		t.Fatalf("a picked icon was asked about: %d calls, icon %q", e.dec.calls(), e.categoryIcon("Dog"))
	}
}

func TestCreatedIcons_RESTAccountMayShareAnIcon(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	folder := e.f.Folder(fixture.Folder{UserID: e.user, Name: "Main"})
	e.f.AccountInFolder(folder, e.f.Account(fixture.Account{UserID: e.user, Name: "Amex", CurrencyID: e.eur, Icon: "credit_card"}))
	e.dec.icons = func(string, string) ai.Answer {
		return probs(map[string]float64{"credit_card": 0.9, "contactless": 0.1})
	}
	status, data := e.post("/api/v1/account/create-account", map[string]any{
		"id": fixture.NewID(), "name": "Visa", "currencyId": e.eur, "folderId": folder, "balance": "0", "icon": model.PlaceholderIcon,
	})
	if status != 200 {
		t.Fatalf("create-account %d: %v", status, data)
	}
	if got := e.str(`SELECT icon FROM accounts WHERE user_id = ? AND name = ?`, e.user, "Visa"); got != "credit_card" {
		t.Fatalf("icon = %q", got)
	}
}

// An envelope avoids the icons of its own budget's envelopes, not another
// budget's.
func TestCreatedIcons_RESTEnvelopeIsDistinctWithinItsBudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	mine := e.f.Budget(fixture.Budget{UserID: e.user, StartedAt: "2026-01-01 00:00:00"})
	other := e.f.Budget(fixture.Budget{UserID: e.user, StartedAt: "2026-01-01 00:00:00"})
	e.f.BudgetEnvelope(fixture.BudgetEnvelope{BudgetID: mine, Name: "Restaurants", Icon: "restaurant"})
	e.f.BudgetEnvelope(fixture.BudgetEnvelope{BudgetID: other, Name: "Dinners", Icon: "dinner_dining"})
	e.dec.icons = func(string, string) ai.Answer {
		return probs(map[string]float64{"restaurant": 0.5, "dinner_dining": 0.3, "local_cafe": 0.2})
	}
	status, data := e.post("/api/v1/budget/create-envelope", map[string]any{
		"budgetId": mine, "id": fixture.NewID(), "name": "Eating out", "icon": model.PlaceholderIcon, "currencyId": e.eur, "categories": []string{},
	})
	if status != 200 {
		t.Fatalf("create-envelope %d: %v", status, data)
	}
	if got := e.str(`SELECT icon FROM budgets_envelopes WHERE budget_id = ? AND name = ?`, mine, "Eating out"); got != "dinner_dining" {
		t.Fatalf("icon = %q", got)
	}
	if asked := e.askedNames("envelopes"); !slices.Equal(asked, []string{"Eating out"}) {
		t.Fatalf("asked = %v", asked)
	}
}

// A partner adding an envelope to the owner's budget: the owner's settings,
// language and time zone apply, not the partner's request.
func TestCreatedIcons_EnvelopeByAPartnerUsesTheOwnersFacts(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.exec(`UPDATE users SET language = ?, timezone = ? WHERE id = ?`, "fr", "Europe/Paris", e.user)
	partner := e.f.User(fixture.User{Name: "Partner", Email: "partner@example.test"})
	partnerToken := "eco_pat_created-icons-partner-token-000000000000000"
	exp := stepNow.Add(24 * time.Hour)
	e.f.AccessToken(fixture.AccessToken{UserID: partner, Kind: "personal", TokenHash: appuser.HashAccessToken(partnerToken), ExpiresAt: &exp})
	budget := e.f.Budget(fixture.Budget{UserID: e.user, StartedAt: "2026-01-01 00:00:00"})
	e.f.BudgetAccess(budget, partner, int(model.BudgetRoleAdmin), true)
	e.dec.icons = func(string, string) ai.Answer { return pick("restaurant") }

	raw, _ := json.Marshal(map[string]any{"budgetId": budget, "id": fixture.NewID(), "name": "Essen", "icon": model.PlaceholderIcon, "currencyId": e.eur, "categories": []string{}})
	req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/budget/create-envelope", strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+partnerToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "de")
	req.Header.Set("X-Timezone", "Asia/Tokyo")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("create-envelope: %d", resp.StatusCode)
	}
	if got := e.str(`SELECT icon FROM budgets_envelopes WHERE budget_id = ?`, budget); got != "restaurant" {
		t.Fatalf("icon = %q", got)
	}
	if n := len(e.dec.states); n != 1 || !strings.Contains(e.dec.states[0], `"language":"fr"`) || !strings.Contains(e.dec.states[0], `"timezone":"Europe/Paris"`) {
		t.Fatalf("states = %v", e.dec.states)
	}
}

func TestCreatedIcons_MCPCreatesGetAnIcon(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.dec.icons = func(_, name string) ai.Answer {
		return map[string]ai.Answer{"Groceries": pick("local_grocery_store"), "Wallet": pick("wallet")}[name]
	}
	e.mcp("create_category", map[string]any{"name": "Groceries", "type": "expense"})
	if got := e.categoryIcon("Groceries"); got != "local_grocery_store" {
		t.Fatalf("category icon = %q", got)
	}
	e.mcp("create_account", map[string]any{"name": "Wallet", "currency_id": e.eur})
	if got := e.str(`SELECT icon FROM accounts WHERE user_id = ? AND name = ?`, e.user, "Wallet"); got != "wallet" {
		t.Fatalf("account icon = %q", got)
	}
}

// An icon the user picks while the AI is answering wins: the write only
// replaces the placeholder.
func TestCreatedIcons_IconPickedMeanwhileIsKept(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.dec.icons = func(_, name string) ai.Answer {
		if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE categories SET icon = ? WHERE name = ?`), "pets", name); err != nil {
			t.Error(err)
		}
		return pick("local_grocery_store")
	}
	e.createCategory("Groceries", nil)
	if e.dec.calls() != 1 || e.categoryIcon("Groceries") != "pets" {
		t.Fatalf("calls %d, icon %q", e.dec.calls(), e.categoryIcon("Groceries"))
	}
}

func TestCreatedIcons_NothingAskedWhileTheGateIsClosed(t *testing.T) {
	no := "0"
	for name, setup := range map[string]func(e *onbEnv){
		"icons off": func(e *onbEnv) { e.f.Option(e.user, model.OptionAISuggestIcons, &no) },
		"ai off":    func(e *onbEnv) { e.f.Option(e.user, model.OptionAI, &no) },
		// read-only callers cannot create; a user who turns read-only after
		// the create is caught by the job's own check
		"readonly": func(e *onbEnv) {
			e.beforeJob = func() {
				if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE users SET access_level = ? WHERE id = ?`), string(model.AccessLevelReadonly), e.user); err != nil {
					e.t.Error(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newOnbEnv(t, stepNow)
			setup(e)
			e.dec.icons = func(string, string) ai.Answer { return pick("local_grocery_store") }
			e.createCategory("Groceries", nil)
			if e.dec.calls() != 0 || e.categoryIcon("Groceries") != model.PlaceholderIcon {
				t.Fatalf("calls %d, icon %q", e.dec.calls(), e.categoryIcon("Groceries"))
			}
		})
	}
	t.Run("no decision model", func(t *testing.T) {
		e := newOnbEnv(t, stepNow, func(_ *config.Config, s *server.Seams) { s.OnboardingDecider = nil })
		e.createCategory("Groceries", nil)
		if e.categoryIcon("Groceries") != model.PlaceholderIcon {
			t.Fatalf("icon %q", e.categoryIcon("Groceries"))
		}
	})
}

// An onboarding step creates its rows in one transaction; their icons are
// asked for in one request after it commits.
func TestCreatedIcons_OnboardingStepAsksOnceForItsPlaceholderRows(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.dec.icons = func(_, name string) ai.Answer {
		return map[string]ai.Answer{"Food": pick("restaurant"), "Fun": pick("celebration")}[name]
	}
	body := map[string]any{"id": fixture.NewID(), "categories": []map[string]any{
		{"key": "k1", "name": "Food", "type": "expense", "icon": model.PlaceholderIcon},
		{"key": "k2", "name": "Fun", "type": "expense", "icon": model.PlaceholderIcon},
		{"key": "k3", "name": "Rent", "type": "expense", "icon": "home"},
	}}
	if status, data := e.post("/api/v1/onboarding/save-categories", body); status != 200 {
		t.Fatalf("save-categories %d: %v", status, data)
	}
	if n := len(e.dec.of("categories")); n != 1 {
		t.Fatalf("category requests = %d", n)
	}
	asked := e.askedNames("categories")
	slices.Sort(asked)
	if !slices.Equal(asked, []string{"Food", "Fun"}) {
		t.Fatalf("asked = %v", asked)
	}
	if e.categoryIcon("Food") != "restaurant" || e.categoryIcon("Fun") != "celebration" || e.categoryIcon("Rent") != "home" {
		t.Fatalf("icons = %s %s %s", e.categoryIcon("Food"), e.categoryIcon("Fun"), e.categoryIcon("Rent"))
	}
}

// A CSV import into a partner's shared account creates the category for the
// partner; the import's own review covers only the importer's items, so the
// partner's category gets its icon from the on-create assignment.
func TestCreatedIcons_ImportCategoryForASharedAccountOwner(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	partner := e.f.User(fixture.User{Name: "Partner", Email: "partner@example.test"})
	e.f.Connect(e.user, partner)
	joint := e.f.Account(fixture.Account{UserID: partner, Name: "Joint", CurrencyID: e.eur, Icon: "savings"})
	e.f.AccountInFolder(e.f.Folder(fixture.Folder{UserID: partner, Name: "Main"}), joint)
	e.f.AccountAccess(joint, e.user, int(model.RoleAdmin))
	e.dec.icons = func(_, name string) ai.Answer {
		return map[string]ai.Answer{"Kino": pick("local_movies"), "Lebensmittel": pick("shopping_cart")}[name]
	}
	e.importCSV("Date,Account,Amount,Category,Payee,Note\n" +
		"2026-11-01,Joint,-12.50,Kino,,\n" +
		"2026-11-02,Girokonto,-30,Lebensmittel,,\n")

	if got := e.str(`SELECT icon FROM categories WHERE user_id = ? AND name = ?`, partner, "Kino"); got != "local_movies" {
		t.Fatalf("partner's category icon = %q", got)
	}
	if got := e.categoryIcon("Lebensmittel"); got != "shopping_cart" {
		t.Fatalf("importer's category icon = %q", got)
	}
	asked := e.askedNames("categories")
	slices.Sort(asked)
	if !slices.Equal(asked, []string{"Kino", "Lebensmittel"}) {
		t.Fatalf("asked = %v, want each category once", asked)
	}
}

func (e *onbEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Raw.Exec(e.db.Rebind(query), args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}
