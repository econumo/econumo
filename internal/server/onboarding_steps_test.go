package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

type stepClock struct{ t time.Time }

func (c stepClock) Now() time.Time { return c.t }

type recordingCompleter struct {
	mu        sync.Mutex
	prompts   []string
	systems   []string
	schemas   []string
	deadlines []time.Time
	// reply, when set, answers instead of an empty object; bySystem,
	// when set, answers by the request's system prompt instead.
	reply    func() (string, error)
	bySystem func(system string) (string, error)
	// names, when set, lets a reply name entities by id (keyedReply).
	names func(id string) string
}

// dbNames resolves an id to the name of the category, account or payee it is.
func dbNames(db *dbtest.DB) func(string) string {
	return func(id string) string {
		var name string
		for _, table := range []string{"categories", "accounts", "payees"} {
			if err := db.Raw.QueryRow(db.Rebind(`SELECT name FROM `+table+` WHERE id = ?`), strings.ToLower(id)).Scan(&name); err == nil {
				return name
			}
		}
		return ""
	}
}

var replyIDRef = regexp.MustCompile(`(?i)"(?:(id|categoryId|payeeId)":")?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})"`)

// keyedReply lets a test reply name entities by id, as a model would mean
// them: each id becomes the key the prompt gave the entity of that name, and
// "id"/"categoryId"/"payeeId" become "key"/"categoryKey"/"payeeKey". An id the
// prompt did not offer is passed on as the key, which the server ignores.
func keyedReply(reply, prompt string, names func(string) string) string {
	keys := map[string]string{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if k, ok := x["key"].(string); ok {
				if n, ok := x["name"].(string); ok {
					keys[n] = k
				}
			}
			for _, c := range x {
				walk(c)
			}
		case []any:
			for _, c := range x {
				walk(c)
			}
		}
	}
	var doc any
	_ = json.Unmarshal([]byte(prompt), &doc)
	walk(doc)
	return replyIDRef.ReplaceAllStringFunc(reply, func(m string) string {
		sub := replyIDRef.FindStringSubmatch(m)
		val := sub[2]
		if k, ok := keys[names(val)]; ok {
			val = k
		}
		switch sub[1] {
		case "":
			return `"` + val + `"`
		case "id":
			return `"key":"` + val + `"`
		default:
			return `"` + strings.TrimSuffix(sub[1], "Id") + `Key":"` + val + `"`
		}
	})
}

func (c *recordingCompleter) Complete(ctx context.Context, _, system, user string, schema *ai.Schema) (string, error) {
	c.mu.Lock()
	deadline, _ := ctx.Deadline()
	c.deadlines = append(c.deadlines, deadline)
	c.prompts = append(c.prompts, user)
	c.systems = append(c.systems, system)
	if schema != nil {
		c.schemas = append(c.schemas, schema.Name)
	} else {
		c.schemas = append(c.schemas, "")
	}
	reply, bySystem, names := c.reply, c.bySystem, c.names
	c.mu.Unlock()
	keyed := func(r string, err error) (string, error) {
		if names != nil {
			r = keyedReply(r, user, names)
		}
		return r, err
	}
	if bySystem != nil {
		return keyed(bySystem(system))
	}
	if reply != nil {
		return keyed(reply())
	}
	return `{}`, nil
}

// recordingDecider is the onboarding decision provider: it records every
// request and answers each savings question by the account's name and each
// icon question through icons.
type recordingDecider struct {
	mu        sync.Mutex
	kinds     []string
	states    []string
	questions []map[string]ai.Question
	deadlines []time.Time
	// savings marks the named accounts savings (noul 1); every other account
	// is answered everyday (noul 0).
	savings map[string]bool
	// icons answers the icon question about the named item of a request of
	// kind "categories", "envelopes" or "accounts"; nil answers none.
	icons func(kind, name string) ai.Answer
	// fail, when set, answers a request of the kind it is given ("savings",
	// "categories" or "accounts") instead, by an error or a panic; nil goes on.
	fail func(kind string) error
}

// decisionKind tells a savings request (noul questions) from a category,
// envelope or account icon request (choice questions keyed c…, e… or a…).
func decisionKind(questions map[string]ai.Question) string {
	for key, q := range questions {
		switch {
		case q.Type == ai.QuestionNoul:
			return "savings"
		case strings.HasPrefix(key, "c"):
			return "categories"
		case strings.HasPrefix(key, "e"):
			return "envelopes"
		default:
			return "accounts"
		}
	}
	return ""
}

func (d *recordingDecider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	raw, err := json.Marshal(req.State)
	if err != nil {
		return nil, err
	}
	kind := decisionKind(req.Questions)
	d.mu.Lock()
	deadline, _ := ctx.Deadline()
	d.deadlines = append(d.deadlines, deadline)
	d.kinds = append(d.kinds, kind)
	d.states = append(d.states, string(raw))
	d.questions = append(d.questions, req.Questions)
	savings, icons, fail := d.savings, d.icons, d.fail
	d.mu.Unlock()
	if fail != nil {
		if err := fail(kind); err != nil {
			return nil, err
		}
	}
	var st struct{ Accounts, Items []struct{ Key, Name string } }
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	out := map[string]ai.Answer{}
	for _, a := range st.Accounts {
		if _, asked := req.Questions[a.Key]; asked {
			v := 0.0
			if savings[a.Name] {
				v = 1
			}
			out[a.Key] = ai.Answer{Type: ai.QuestionNoul, Noul: v}
		}
	}
	for _, it := range st.Items {
		if _, asked := req.Questions[it.Key]; asked && icons != nil {
			out[it.Key] = icons(kind, it.Name)
		}
	}
	return out, nil
}

func (d *recordingDecider) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.states)
}

// of lists the indexes of the requests of kind.
func (d *recordingDecider) of(kind string) []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []int
	for i, k := range d.kinds {
		if k == kind {
			out = append(out, i)
		}
	}
	return out
}

type onbEnv struct {
	t     *testing.T
	db    *dbtest.DB
	f     *fixture.Builder
	url   string
	user  string
	token string
	dec   *recordingDecider
	eur   string
	// beforeJob runs when a background job starts, after it was scheduled.
	beforeJob func()
	// timers hold the icon review's quiet period until flushIcons.
	timersMu sync.Mutex
	timers   []*envTimer
}

type envTimer struct {
	f       func()
	stopped bool
}

func (e *onbEnv) schedule(_ time.Duration, f func()) func() bool {
	e.timersMu.Lock()
	defer e.timersMu.Unlock()
	t := &envTimer{f: f}
	e.timers = append(e.timers, t)
	return func() bool {
		e.timersMu.Lock()
		defer e.timersMu.Unlock()
		was := !t.stopped
		t.stopped = true
		return was
	}
}

// flushIcons ends the quiet period of every pending CSV icon review.
func (e *onbEnv) flushIcons() {
	e.timersMu.Lock()
	run := e.timers
	e.timers = nil
	e.timersMu.Unlock()
	for _, t := range run {
		if !t.stopped {
			t.f()
		}
	}
}

// onbOption adjusts the configuration or the seams of an onbEnv.
type onbOption func(*config.Config, *server.Seams)

func newOnbEnv(t *testing.T, now time.Time, opts ...onbOption) *onbEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := f.User(fixture.User{Name: "Me"})
	f.DefaultOptions(user)
	token := "eco_pat_onboarding-steps-test-token-000000000000000"
	exp := now.Add(24 * time.Hour)
	f.AccessToken(fixture.AccessToken{UserID: user, Kind: "personal", TokenHash: appuser.HashAccessToken(token), ExpiresAt: &exp})
	eur := f.Currency(fixture.Currency{Code: "EUR", Symbol: "€", Name: "Euro"})
	dec := &recordingDecider{}
	e := &onbEnv{t: t, db: db, f: f, user: user, token: token, dec: dec, eur: eur}
	cfg := baseTestConfig(db.Engine)
	seams := server.Seams{
		Clock:             stepClock{t: now},
		Avatars:           appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		OnboardingDecider: dec,
		OnboardingRunner: func(job func()) {
			if e.beforeJob != nil {
				e.beforeJob()
			}
			job()
		},
		OnboardingScheduler: e.schedule,
	}
	for _, o := range opts {
		o(&cfg, &seams)
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, seams))
	t.Cleanup(ts.Close)
	e.url = ts.URL
	return e
}

func (e *onbEnv) post(path string, body any) (int, map[string]any) {
	e.t.Helper()
	return e.postKey(path, "", body)
}

// postKey sends body with idempotencyKey as the Idempotency-Key header; ""
// sends none.
func (e *onbEnv) postKey(path, idempotencyKey string, body any) (int, map[string]any) {
	e.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, e.url+path, strings.NewReader(string(raw)))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "de")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var env map[string]any
	if err := json.Unmarshal(b, &env); err != nil {
		e.t.Fatalf("%s: %s", path, b)
	}
	data, _ := env["data"].(map[string]any)
	if resp.StatusCode != http.StatusOK {
		data = env
	}
	return resp.StatusCode, data
}

func (e *onbEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.db.Raw.QueryRow(e.db.Rebind(query), args...).Scan(&n); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (e *onbEnv) str(query string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.db.Raw.QueryRow(e.db.Rebind(query), args...).Scan(&s); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return s
}

func (e *onbEnv) keyRows() int {
	return e.count(`SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?`, e.user)
}

// wantStepReplay asserts a 409 replay answer that names no resource: an onboarding
// step answers with a map, not one created entity.
func wantStepReplay(t *testing.T, status int, data map[string]any) {
	t.Helper()
	errors, _ := data["errors"].(map[string]any)
	if _, named := data["resourceId"]; status != 409 || named || data["code"] != float64(409) || errors == nil || len(errors) != 0 || data["message"] != "Der Vorgang ist gesperrt" {
		t.Fatalf("replay %d: %v", status, data)
	}
}

func (e *onbEnv) onboarding() string {
	return e.str(`SELECT value FROM users_options WHERE user_id = ? AND name = 'onboarding'`, e.user)
}

func (e *onbEnv) budgetCount() int {
	return e.count(`SELECT COUNT(*) FROM budgets WHERE user_id = ?`, e.user)
}

func stringMap(t *testing.T, v any) map[string]string {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("not a map: %#v", v)
	}
	out := map[string]string{}
	for k, val := range m {
		out[k] = val.(string)
	}
	return out
}

var stepNow = time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

func categoriesBody(rows ...[3]string) map[string]any {
	list := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		list = append(list, map[string]any{"key": r[0], "name": r[1], "type": r[2], "icon": "home"})
	}
	return map[string]any{"categories": list}
}

func TestSaveCategories_CreatesMergesAndNeedsAccountsForABudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	existing := e.f.Category(fixture.Category{UserID: e.user, Name: "Rent", Type: 0})
	body := categoriesBody([3]string{"k1", "Food", "expense"}, [3]string{"k2", " food ", "expense"}, [3]string{"k3", "rent", "expense"}, [3]string{"k4", "Food", "income"})
	status, data := e.post("/api/v1/onboarding/save-categories", body)
	if status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	got := stringMap(t, data["categories"])
	if len(got) != 4 || got["k1"] != got["k2"] || got["k3"] != existing || got["k4"] == got["k1"] {
		t.Fatalf("categories = %v", got)
	}
	if n := e.count(`SELECT COUNT(*) FROM categories WHERE user_id = ?`, e.user); n != 3 {
		t.Fatalf("categories rows = %d", n)
	}
	if data["budgetId"] != "" || e.budgetCount() != 0 {
		t.Fatalf("budget without accounts: %v / %d", data["budgetId"], e.budgetCount())
	}
	if e.onboarding() != "categories" {
		t.Fatalf("onboarding = %q", e.onboarding())
	}

	// Sent again once the step is done: the same map, no new rows.
	status, again := e.post("/api/v1/onboarding/save-categories", body)
	if status != 200 || len(stringMap(t, again["categories"])) != 4 || stringMap(t, again["categories"])["k1"] != got["k1"] {
		t.Fatalf("replay %d: %v", status, again)
	}
	// Other rows once the step is done change nothing either.
	status, done := e.post("/api/v1/onboarding/save-categories", categoriesBody([3]string{"k9", "Travel", "expense"}))
	if status != 200 || len(stringMap(t, done["categories"])) != 0 {
		t.Fatalf("done step %d: %v", status, done)
	}
	if n := e.count(`SELECT COUNT(*) FROM categories WHERE user_id = ?`, e.user); n != 3 {
		t.Fatalf("categories rows after replays = %d", n)
	}
}

func TestSaveCategories_OrderAndBudgetWhenAccountsExist(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	acc := e.f.Account(fixture.Account{UserID: e.user, Name: "Wallet"})
	gone := e.f.Account(fixture.Account{UserID: e.user, Name: "Old", Deleted: true})
	salary := e.f.Category(fixture.Category{UserID: e.user, Name: "Salary", Type: 1})
	body := categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"b", "Cafe", "expense"}, [3]string{"c", "Bonus", "income"})
	body["order"] = []string{"b", "a", "c", salary}
	status, data := e.post("/api/v1/onboarding/save-categories", body)
	if status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	ids := stringMap(t, data["categories"])
	rows, err := e.db.Raw.Query(e.db.Rebind(`SELECT id FROM categories WHERE user_id = ? AND type = 0 ORDER BY sort_key`), e.user)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		order = append(order, id)
	}
	rows.Close()
	if len(order) != 2 || order[0] != ids["b"] || order[1] != ids["a"] {
		t.Fatalf("expense order = %v, want b,a = %v", order, ids)
	}
	budgetID, _ := data["budgetId"].(string)
	if budgetID == "" || e.budgetCount() != 1 {
		t.Fatalf("budget = %q / %d", budgetID, e.budgetCount())
	}
	if name := e.str(`SELECT name FROM budgets WHERE id = ?`, budgetID); name != "Mein Budget" {
		t.Fatalf("budget name = %q", name)
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_accounts WHERE budget_id = ? AND account_id = ?`, budgetID, acc); n != 1 {
		t.Fatal("live account not a member")
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_accounts WHERE budget_id = ? AND account_id = ?`, budgetID, gone); n != 0 {
		t.Fatal("deleted account is a member")
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_elements WHERE budget_id = ? AND external_id = ?`, budgetID, ids["a"]); n != 1 {
		t.Fatal("new category has no budget element")
	}
}

func TestSaveCategories_FailureOnTheLastRowRollsEverythingBack(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.f.Account(fixture.Account{UserID: e.user, Name: "Wallet"})
	key := fixture.NewID()
	status, data := e.postKey("/api/v1/onboarding/save-categories", key, categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"b", "ab", "expense"}))
	if status != 400 {
		t.Fatalf("status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM categories WHERE user_id = ?`, e.user); n != 0 {
		t.Fatalf("categories left: %d", n)
	}
	if e.budgetCount() != 0 || e.onboarding() != "started" {
		t.Fatalf("budget %d, onboarding %q", e.budgetCount(), e.onboarding())
	}
	// Row a's create pinned the key, but the key row rolled back with the rest:
	// the corrected call under the same key goes through.
	if n := e.keyRows(); n != 0 {
		t.Fatalf("idempotency keys after the rollback = %d", n)
	}
	status, data = e.postKey("/api/v1/onboarding/save-categories", key, categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"b", "Cafe", "expense"}))
	if status != 200 || len(stringMap(t, data["categories"])) != 2 || data["budgetId"] == "" {
		t.Fatalf("retry %d: %v", status, data)
	}
	saved := stringMap(t, data["categories"])
	status, data = e.postKey("/api/v1/onboarding/save-categories", key, categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"b", "Cafe", "expense"}))
	wantStepReplay(t, status, data)
	// A fresh key (a second tab) finds the step done: the same map, no new rows.
	status, data = e.postKey("/api/v1/onboarding/save-categories", fixture.NewID(), categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"b", "Cafe", "expense"}))
	if again := stringMap(t, data["categories"]); status != 200 || again["a"] != saved["a"] || again["b"] != saved["b"] || len(again) != 2 {
		t.Fatalf("fresh key %d: %v, want %v", status, data, saved)
	}
	if n := e.count(`SELECT COUNT(*) FROM categories WHERE user_id = ?`, e.user); n != 2 || e.budgetCount() != 1 || e.onboarding() != "categories" {
		t.Fatalf("categories %d, budgets %d, onboarding %q", n, e.budgetCount(), e.onboarding())
	}
}

func TestSaveCategories_Validation(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	for name, body := range map[string]any{
		"dup key":   categoriesBody([3]string{"a", "Food", "expense"}, [3]string{"a", "Cafe", "expense"}),
		"bad type":  categoriesBody([3]string{"a", "Food", "spending"}),
		"blank key": categoriesBody([3]string{"", "Food", "expense"}),
	} {
		if status, data := e.post("/api/v1/onboarding/save-categories", body); status != 400 {
			t.Fatalf("%s: status %d: %v", name, status, data)
		}
	}
	if e.onboarding() != "started" {
		t.Fatalf("onboarding = %q", e.onboarding())
	}
}

// The body id is no longer an operation id: a body without one, or with one
// that is not a UUID, is a normal call.
func TestSaveCategories_BodyIDIsIgnored(t *testing.T) {
	for name, id := range map[string]any{"none": nil, "not a uuid": "nope"} {
		t.Run(name, func(t *testing.T) {
			e := newOnbEnv(t, stepNow)
			body := categoriesBody([3]string{"a", "Food", "expense"})
			if id != nil {
				body["id"] = id
			}
			status, data := e.post("/api/v1/onboarding/save-categories", body)
			if status != 200 || len(stringMap(t, data["categories"])) != 1 || e.onboarding() != "categories" {
				t.Fatalf("status %d: %v (%q)", status, data, e.onboarding())
			}
		})
	}
}

func accountsBody(main string, currencyIDs []string, rows ...[4]string) map[string]any {
	list := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		list = append(list, map[string]any{"key": r[0], "name": r[1], "balance": r[2], "currencyId": r[3], "icon": "wallet"})
	}
	return map[string]any{"accounts": list, "currencyIds": currencyIDs, "mainCurrencyId": main}
}

func TestSaveAccounts_AccountsFirstCreatesTheBudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	earlier := e.f.Account(fixture.Account{UserID: e.user, Name: "Earlier"})
	e.f.Folder(fixture.Folder{UserID: e.user, Name: "Mine"})
	body := accountsBody(e.eur, []string{fixture.USD},
		[4]string{"w", "Wallet", "", e.eur}, [4]string{"s", "Savings", "100.50", fixture.USD}, [4]string{"d", "Debt", "-20", e.eur})
	status, data := e.post("/api/v1/onboarding/save-accounts", body)
	if status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	ids := stringMap(t, data["accounts"])
	if len(ids) != 3 {
		t.Fatalf("accounts = %v", ids)
	}
	budgetID, _ := data["budgetId"].(string)
	if budgetID == "" || e.budgetCount() != 1 {
		t.Fatalf("budget %q / %d", budgetID, e.budgetCount())
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_accounts WHERE budget_id = ?`, budgetID); n != 4 {
		t.Fatalf("members = %d, want the earlier account plus three new", n)
	}
	if cur := e.str(`SELECT currency_id FROM budgets WHERE id = ?`, budgetID); cur != e.eur {
		t.Fatalf("budget currency = %s", cur)
	}
	if n := e.count(`SELECT COUNT(*) FROM transactions WHERE account_id IN (?, ?)`, ids["s"], ids["d"]); n != 2 {
		t.Fatalf("opening corrections = %d", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM transactions WHERE account_id = ?`, ids["w"]); n != 0 {
		t.Fatal("zero balance wrote a correction")
	}
	if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ?`, e.user); n != 1 {
		t.Fatalf("folders = %d", n)
	}
	// Onboarding never picks a kind, not even for an account named Savings.
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE id IN (?, ?, ?) AND kind = 'none' AND negative_limit IS NULL`, ids["w"], ids["s"], ids["d"]); n != 3 {
		t.Fatalf("accounts of kind none without a limit = %d, want 3", n)
	}
	user := data["user"].(map[string]any)
	if user["currency"] != "EUR" || e.onboarding() != "accounts" {
		t.Fatalf("currency %v, onboarding %q", user["currency"], e.onboarding())
	}
	// Only the new accounts reach the classifier, never the earlier one; it is
	// a decision, one question per account, and no chat prompt at all.
	if e.dec.calls() != 1 || strings.Contains(e.dec.states[0], earlier) || strings.Contains(e.dec.states[0], "Earlier") || strings.Contains(e.dec.states[0], ids["s"]) ||
		!strings.Contains(e.dec.states[0], `"name":"Savings"`) || len(e.dec.questions[0]) != 3 {
		t.Fatalf("states = %v", e.dec.states)
	}
	for key, q := range e.dec.questions[0] {
		if q.Type != ai.QuestionNoul || strings.Contains(q.Instructions, ids["s"]) || !strings.Contains(q.Instructions, key) {
			t.Fatalf("question %s = %+v", key, q)
		}
	}

	status, again := e.post("/api/v1/onboarding/save-accounts", body)
	if status != 200 || stringMap(t, again["accounts"])["s"] != ids["s"] || again["budgetId"] != budgetID {
		t.Fatalf("replay %d: %v", status, again)
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 4 || e.dec.calls() != 1 {
		t.Fatalf("accounts after replay = %d, decisions = %d", n, e.dec.calls())
	}
}

func TestSaveAccounts_FirstAccountCreatesTheFolderAndVisibleCurrencies(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	chf := e.f.Currency(fixture.Currency{Code: "CHF", Symbol: "Fr", Name: "Franc"})
	status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(e.eur, []string{chf, fixture.NewID()},
		[4]string{"a", "Wallet", "", e.eur}, [4]string{"b", "Card", "", e.eur}))
	if status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ?`, e.user); n != 1 {
		t.Fatalf("folders = %d", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts_folders`); n != 2 {
		t.Fatalf("folder members = %d", n)
	}
	hidden := e.count(`SELECT COUNT(*) FROM users_hidden_currencies WHERE user_id = ?`, e.user)
	for _, visible := range []string{e.eur, chf, fixture.USD} {
		if e.count(`SELECT COUNT(*) FROM users_hidden_currencies WHERE user_id = ? AND currency_id = ?`, e.user, visible) != 0 {
			t.Fatalf("%s hidden (%d hidden in all)", visible, hidden)
		}
	}
}

func TestSaveAccounts_AddsToTheExistingBudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	old := e.f.Account(fixture.Account{UserID: e.user, Name: "Old"})
	e.f.Folder(fixture.Folder{UserID: e.user, Name: "Mine"})
	budget := e.f.Budget(fixture.Budget{UserID: e.user})
	e.f.BudgetAccount(budget, old)
	status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(fixture.USD, nil, [4]string{"n", "New", "5", fixture.USD}))
	if status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	newID := stringMap(t, data["accounts"])["n"]
	if data["budgetId"] != budget || e.budgetCount() != 1 {
		t.Fatalf("budget %v / %d", data["budgetId"], e.budgetCount())
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_accounts WHERE budget_id = ?`, budget); n != 2 {
		t.Fatalf("members = %d", n)
	}
	if e.dec.calls() != 1 || strings.Contains(e.dec.states[0], `"name":"Old"`) || strings.Contains(e.dec.states[0], newID) || !strings.Contains(e.dec.states[0], `{"key":"a1","name":"New"`) {
		t.Fatalf("states = %v", e.dec.states)
	}
}

func TestSaveAccounts_FailureOnTheLastRowRollsEverythingBack(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	other := e.f.Account(fixture.Account{UserID: e.user, Name: "Other"})
	revision := e.count(`SELECT transactions_revision FROM accounts WHERE id = ?`, other)
	key := fixture.NewID()
	status, data := e.postKey("/api/v1/onboarding/save-accounts", key, accountsBody(e.eur, nil,
		[4]string{"a", "Wallet", "10", e.eur}, [4]string{"b", "Card", "", fixture.NewID()}))
	if status == 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 1 {
		t.Fatalf("accounts = %d", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM transactions`); n != 0 {
		t.Fatalf("transactions = %d", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ?`, e.user); n != 0 {
		t.Fatalf("folders = %d", n)
	}
	if e.budgetCount() != 0 || e.onboarding() != "started" || e.dec.calls() != 0 {
		t.Fatalf("budget %d, onboarding %q, decisions %d", e.budgetCount(), e.onboarding(), e.dec.calls())
	}
	if e.count(`SELECT transactions_revision FROM accounts WHERE id = ?`, other) != revision {
		t.Fatal("revision moved")
	}
	if cur := e.str(`SELECT value FROM users_options WHERE user_id = ? AND name = 'currency'`, e.user); cur != fixture.USD {
		t.Fatalf("profile currency = %s", cur)
	}
	// Account a's create pinned the key, but the key row rolled back with it.
	if n := e.keyRows(); n != 0 {
		t.Fatalf("idempotency keys after the rollback = %d", n)
	}
	corrected := accountsBody(e.eur, nil, [4]string{"a", "Wallet", "10", e.eur})
	status, data = e.postKey("/api/v1/onboarding/save-accounts", key, corrected)
	if status != 200 || len(stringMap(t, data["accounts"])) != 1 {
		t.Fatalf("retry %d: %v", status, data)
	}
	saved := stringMap(t, data["accounts"])
	status, data = e.postKey("/api/v1/onboarding/save-accounts", key, corrected)
	wantStepReplay(t, status, data)
	status, data = e.postKey("/api/v1/onboarding/save-accounts", fixture.NewID(), corrected)
	if again := stringMap(t, data["accounts"]); status != 200 || len(again) != 1 || again["a"] != saved["a"] {
		t.Fatalf("fresh key %d: %v, want %v", status, data, saved)
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 2 || e.budgetCount() != 1 || e.onboarding() != "accounts" {
		t.Fatalf("accounts %d, budgets %d, onboarding %q", n, e.budgetCount(), e.onboarding())
	}
	if n := e.count(`SELECT COUNT(*) FROM transactions`); n != 1 {
		t.Fatalf("transactions = %d, want the one opening correction", n)
	}
}

func TestSaveAccounts_Validation(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	for name, body := range map[string]any{
		"bad balance":  accountsBody(e.eur, nil, [4]string{"a", "Wallet", "1,5", e.eur}),
		"no main":      accountsBody("", nil, [4]string{"a", "Wallet", "", e.eur}),
		"unknown main": accountsBody(fixture.NewID(), nil, [4]string{"a", "Wallet", "", e.eur}),
		"short name":   accountsBody(e.eur, nil, [4]string{"a", "W", "", e.eur}),
	} {
		if status, data := e.post("/api/v1/onboarding/save-accounts", body); status != 400 {
			t.Fatalf("%s: status %d: %v", name, status, data)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 0 {
		t.Fatalf("accounts = %d", n)
	}
}

// A user who already has categories and accounts continues without new rows:
// the step is marked, and with no account at all no budget is created.
func TestSaveSteps_NoRows(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	status, data := e.post("/api/v1/onboarding/save-categories", map[string]any{"categories": []any{}})
	if status != 200 || data["budgetId"] != "" || e.onboarding() != "categories" {
		t.Fatalf("categories %d: %v (%q)", status, data, e.onboarding())
	}
	status, data = e.post("/api/v1/onboarding/save-accounts", accountsBody(e.eur, nil))
	if status != 200 || data["budgetId"] != "" || e.onboarding() != "categories,accounts" || e.budgetCount() != 0 {
		t.Fatalf("accounts %d: %v (%q)", status, data, e.onboarding())
	}
	if cur := e.str(`SELECT value FROM users_options WHERE user_id = ? AND name = 'currency'`, e.user); cur != e.eur {
		t.Fatalf("profile currency = %s", cur)
	}
}

func TestSavePlan_WritesTheCurrentPeriodOfAShiftedBudget(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.f.Folder(fixture.Folder{UserID: e.user, Name: "Mine"})
	acc := e.f.Account(fixture.Account{UserID: e.user, Name: "Wallet"})
	food := e.f.Category(fixture.Category{UserID: e.user, Name: "Food", Type: 0})
	salary := e.f.Category(fixture.Category{UserID: e.user, Name: "Salary", Type: 1})
	budget := e.f.Budget(fixture.Budget{UserID: e.user, StartedAt: "2026-01-01 00:00:00"})
	e.f.BudgetAccount(budget, acc)
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE budgets SET period_start_day = 15 WHERE id = ?`), budget); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE users_options SET value = ? WHERE user_id = ? AND name = 'budget'`), budget, e.user); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"amounts": []map[string]any{{"categoryId": food, "amount": "250.5"}, {"categoryId": salary, "amount": "0"}}}
	status, data := e.post("/api/v1/onboarding/save-plan", body)
	if status != 200 || data["budgetId"] != budget {
		t.Fatalf("status %d: %v", status, data)
	}
	// March 10 with months starting on the 15th is in the period keyed February.
	var periods []string
	rows, err := e.db.Raw.Query(e.db.Rebind(`SELECT l.period, l.amount FROM budgets_elements_limits l JOIN budgets_elements e ON e.id = l.element_id WHERE e.budget_id = ?`), budget)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var p, a string
		_ = rows.Scan(&p, &a)
		periods = append(periods, p[:10]+"="+a)
	}
	rows.Close()
	sort.Strings(periods)
	if len(periods) != 2 || !strings.HasPrefix(periods[0], "2026-02-01=0") || !strings.HasPrefix(periods[1], "2026-02-01=250.5") {
		t.Fatalf("limits = %v", periods)
	}
	if e.onboarding() != "plan" {
		t.Fatalf("onboarding = %q", e.onboarding())
	}
	if status, data := e.post("/api/v1/onboarding/save-plan", body); status != 200 || data["budgetId"] != budget {
		t.Fatalf("replay %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_elements_limits`); n != 2 {
		t.Fatalf("limits after replay = %d", n)
	}
}

func TestSavePlan_FailureRollsBackAndNoBudgetIsAnError(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	food := e.f.Category(fixture.Category{UserID: e.user, Name: "Food", Type: 0})
	body := map[string]any{"amounts": []map[string]any{{"categoryId": food, "amount": "10"}}}
	if status, data := e.post("/api/v1/onboarding/save-plan", body); status != 400 {
		t.Fatalf("no budget: status %d: %v", status, data)
	}
	for name, bad := range map[string]any{
		"negative":   map[string]any{"amounts": []map[string]any{{"categoryId": food, "amount": "-1"}}},
		"blank":      map[string]any{"amounts": []map[string]any{{"categoryId": food, "amount": ""}}},
		"bad budget": map[string]any{"budgetId": "nope", "amounts": []any{}},
	} {
		if status, data := e.post("/api/v1/onboarding/save-plan", bad); status != 400 {
			t.Fatalf("%s: status %d: %v", name, status, data)
		}
	}
	acc := e.f.Account(fixture.Account{UserID: e.user, Name: "Wallet"})
	budget := e.f.Budget(fixture.Budget{UserID: e.user})
	e.f.BudgetAccount(budget, acc)
	key := fixture.NewID()
	body = map[string]any{"budgetId": budget, "amounts": []map[string]any{{"categoryId": food, "amount": "10"}, {"categoryId": fixture.NewID(), "amount": "5"}}}
	if status, data := e.postKey("/api/v1/onboarding/save-plan", key, body); status == 200 {
		t.Fatalf("unknown category: status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_elements_limits`); n != 0 || e.onboarding() != "started" || e.keyRows() != 0 {
		t.Fatalf("limits = %d, onboarding %q, idempotency keys %d", n, e.onboarding(), e.keyRows())
	}
	corrected := map[string]any{"budgetId": budget, "amounts": []map[string]any{{"categoryId": food, "amount": "10"}}}
	if status, data := e.postKey("/api/v1/onboarding/save-plan", key, corrected); status != 200 || data["budgetId"] != budget {
		t.Fatalf("retry %d: %v", status, data)
	}
	status, data := e.postKey("/api/v1/onboarding/save-plan", key, corrected)
	wantStepReplay(t, status, data)
	if status, data := e.postKey("/api/v1/onboarding/save-plan", fixture.NewID(), corrected); status != 200 || data["budgetId"] != budget {
		t.Fatalf("fresh key %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM budgets_elements_limits`); n != 1 || e.onboarding() != "plan" {
		t.Fatalf("limits = %d, onboarding %q", n, e.onboarding())
	}
}

func TestSavePlan_ForeignBudgetIsRefused(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	other := e.f.User(fixture.User{Email: "other@example.test"})
	budget := e.f.Budget(fixture.Budget{UserID: other})
	body := map[string]any{"budgetId": budget, "amounts": []any{}}
	if status, data := e.post("/api/v1/onboarding/save-plan", body); status != 403 {
		t.Fatalf("status %d: %v", status, data)
	}
}

// A body id one step sent never blocks another step: the body id is ignored.
func TestSaveSteps_ABodyIDAnotherStepSentIsIgnored(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	op := fixture.NewID()
	categories := categoriesBody([3]string{"a", "Food", "expense"})
	categories["id"] = op
	if status, data := e.post("/api/v1/onboarding/save-categories", categories); status != 200 {
		t.Fatalf("categories %d: %v", status, data)
	}
	accounts := accountsBody(e.eur, nil, [4]string{"a", "Wallet", "", e.eur})
	accounts["id"] = op
	status, data := e.post("/api/v1/onboarding/save-accounts", accounts)
	if status != 200 || len(stringMap(t, data["accounts"])) != 1 {
		t.Fatalf("accounts %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 1 || e.onboarding() != "categories,accounts" {
		t.Fatalf("accounts = %d, onboarding %q", n, e.onboarding())
	}
}

func TestSaveAccounts_ReplayNeverMapsARowToAnOlderAccountOfTheSameName(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	older := e.f.Account(fixture.Account{UserID: e.user, Name: "Cash"})
	body := accountsBody(e.eur, nil, [4]string{"c", "Cash", "5", e.eur})
	status, data := e.post("/api/v1/onboarding/save-accounts", body)
	created := stringMap(t, data["accounts"])["c"]
	if status != 200 || created == "" || created == older {
		t.Fatalf("save %d: %v", status, data)
	}
	status, again := e.post("/api/v1/onboarding/save-accounts", body)
	if got := stringMap(t, again["accounts"])["c"]; status != 200 || got != created {
		t.Fatalf("replay mapped c to %s, want %s (older %s)", got, created, older)
	}
}

func TestSaveAccounts_MainCurrencyMustBeUsable(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	other := e.f.User(fixture.User{Name: "Other", Email: "other@onboarding.test"})
	foreign := e.f.Currency(fixture.Currency{Code: "XFO", Symbol: "X", UserID: other, Rate: "2.00000000"})
	gone := e.f.Currency(fixture.Currency{Code: "XGO", Symbol: "G", Deleted: true})
	for name, main := range map[string]string{"foreign custom": foreign, "deleted": gone} {
		status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(main, nil, [4]string{"a", "Wallet", "", e.eur}))
		errsMap, _ := data["errors"].(map[string]any)
		if status != 400 || errsMap["mainCurrencyId"] == nil || strings.Contains(data["message"].(string), "XFO") {
			t.Fatalf("%s: %d %v", name, status, data)
		}
	}
	if e.onboarding() != "started" {
		t.Fatalf("onboarding = %q", e.onboarding())
	}
}

func TestSaveAccounts_KeepsTheCurrenciesOfExistingAccountsVisible(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	chf := e.f.Currency(fixture.Currency{Code: "CHF", Symbol: "Fr", Name: "Franc"})
	e.f.Account(fixture.Account{UserID: e.user, Name: "Swiss", CurrencyID: chf})
	if status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(e.eur, nil, [4]string{"a", "Wallet", "", e.eur})); status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	if e.count(`SELECT COUNT(*) FROM users_hidden_currencies WHERE user_id = ? AND currency_id = ?`, e.user, chf) != 0 {
		t.Fatal("the currency of an existing account was hidden")
	}
}

func TestUpdateOnboarding_NeverReopensAStepTheServerMarked(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	if status, _ := e.post("/api/v1/onboarding/save-categories", categoriesBody([3]string{"a", "Food", "expense"})); status != 200 {
		t.Fatal("save-categories")
	}
	// a stale stepper that still shows Categories open skips it
	if status, data := e.post("/api/v1/user/update-onboarding", map[string]any{"value": "!import,!categories"}); status != 200 {
		t.Fatalf("update %d: %v", status, data)
	}
	if got := e.onboarding(); got != "!import,categories" {
		t.Fatalf("onboarding = %q", got)
	}
}

// The configured AI client is a Decider only with a decision model: the
// savings classification and the icon suggestion both need it, and a chat
// model alone stands in for neither.
func TestOnboarding_AIClientFollowsTheConfiguredModels(t *testing.T) {
	for _, tc := range []struct {
		name            string
		chat, decisions bool
	}{{"decisions only", false, true}, {"chat only", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			hits := map[string]int{}
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hits[r.URL.Path]++
				mu.Unlock()
				if r.URL.Path == "/decisions" {
					_, _ = io.WriteString(w, `{"answers":{"a1":{"type":"noul","noul":0.9},"c1":{"type":"choice","choice":"house","confidence":0.9}}}`)
					return
				}
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"{\"icon\":\"house\"}"}}]}`)
			}))
			t.Cleanup(endpoint.Close)
			e := newOnbEnv(t, stepNow, func(cfg *config.Config, s *server.Seams) {
				s.OnboardingDecider = nil
				cfg.AIDialect = config.AIDialectOpenRouter
				cfg.AIChatURL, cfg.AIDecisionsURL = endpoint.URL+"/chat", endpoint.URL+"/decisions"
				cfg.AIAPIKey = "test-key"
				if tc.chat {
					cfg.AIEnabled, cfg.AIModel = true, "chat-model"
				}
				if tc.decisions {
					cfg.AIDecisionsEnabled, cfg.AIDecisionModel = true, "decision-model"
				}
			})
			status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(e.eur, nil, [4]string{"s", "Sparbuch", "", e.eur}))
			if status != 200 {
				t.Fatalf("save-accounts %d: %v", status, data)
			}
			savings := e.isSavings(data["budgetId"].(string), stringMap(t, data["accounts"])["s"])
			status, icon := e.get(suggestIconPath("category", "Hypothek") + "&type=expense")
			if status != 200 {
				t.Fatalf("suggest-icon %d", status)
			}
			mu.Lock()
			defer mu.Unlock()
			if savings != tc.decisions || (icon["icon"] == "house") != tc.decisions || hits["/decisions"] != map[bool]int{true: 2}[tc.decisions] || hits["/chat"] != 0 {
				t.Fatalf("savings %v, icon %v, hits %v", savings, icon, hits)
			}
		})
	}
}
