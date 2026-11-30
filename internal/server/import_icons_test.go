package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/fixture"
)

const iconsMapping = `{"account":"Account","date":"Date","amount":"Amount","category":"Category","description":"Note","payee":"Payee","tag":null}`

// importCSV posts a CSV to the transaction import, fails unless it imported,
// and lets the icon review's quiet period end.
func (e *onbEnv) importCSV(csv string) {
	e.t.Helper()
	e.importChunk(csv)
	e.flushIcons()
}

// importChunk posts one request of an import, leaving the quiet period running.
func (e *onbEnv) importChunk(csv string) {
	e.t.Helper()
	e.importChunkWith(csv, nil)
}

func (e *onbEnv) importChunkWith(csv string, fields map[string]string) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "import.csv")
	_, _ = fw.Write([]byte(csv))
	_ = mw.WriteField("mapping", iconsMapping)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, e.url+"/api/v1/transaction/import-transaction-list", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Accept-Language", "de")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct {
		Data struct{ Imported int } `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil || resp.StatusCode != 200 || env.Data.Imported == 0 {
		e.t.Fatalf("import: status %d, %+v, %v", resp.StatusCode, env, err)
	}
}

// The existing world: a category and an account still on a default icon that
// this import does not create, so they are never asked about.
type iconWorld struct{ salary, giro string }

func seedIconWorld(e *onbEnv) iconWorld {
	folder := e.f.Folder(fixture.Folder{UserID: e.user, Name: "Main"})
	w := iconWorld{
		salary: e.f.Category(fixture.Category{UserID: e.user, Name: "Gehalt", Type: 1, Icon: model.DefaultIcon}),
		giro:   e.f.Account(fixture.Account{UserID: e.user, Name: "Girokonto", CurrencyID: e.eur, Icon: model.ImportAccountIcon}),
	}
	e.f.AccountInFolder(folder, w.giro)
	return w
}

// New: the Visa account, the Lebensmittel (expense) and Bonus (income)
// categories. Existing: Girokonto and Gehalt.
const iconsCSV = "Date,Account,Amount,Category,Payee,Note\n" +
	"2026-11-01,Visa,-12.50,Lebensmittel,,\n" +
	"2026-11-02,Girokonto,3000,Gehalt,,\n" +
	"2026-11-03,Girokonto,200,Bonus,,\n"

func (e *onbEnv) idByName(table, name string) string {
	return e.str(`SELECT id FROM `+table+` WHERE user_id = ? AND name = ?`, e.user, name)
}

// iconAsked is one item an icon request asks about.
type iconAsked struct{ Key, Name, Type, Currency string }

type iconRequest struct {
	Timezone, Language string
	Asked              []iconAsked
}

// iconRequests are the icon decision requests by kind ("categories",
// "accounts"), each with the items its questions ask about.
func (e *onbEnv) iconRequests() map[string][]iconRequest {
	e.t.Helper()
	out := map[string][]iconRequest{}
	for _, kind := range []string{"categories", "accounts"} {
		for _, i := range e.dec.of(kind) {
			var st struct {
				Timezone, Language string
				Items              []iconAsked
			}
			if err := json.Unmarshal([]byte(e.dec.states[i]), &st); err != nil {
				e.t.Fatal(err)
			}
			r := iconRequest{Timezone: st.Timezone, Language: st.Language}
			for _, it := range st.Items {
				if _, ok := e.dec.questions[i][it.Key]; ok {
					r.Asked = append(r.Asked, it)
				}
			}
			out[kind] = append(out[kind], r)
		}
	}
	return out
}

func (e *onbEnv) iconCalls() int {
	return len(e.dec.of("categories")) + len(e.dec.of("accounts"))
}

func pick(icon string) ai.Answer {
	return ai.Answer{Type: ai.QuestionChoice, Choice: icon, Confidence: 0.4}
}

func TestCSVImport_ReviewsTheIconsOfWhatItCreated(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	w := seedIconWorld(e)
	if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE users SET timezone = ? WHERE id = ?`), "Europe/Berlin", e.user); err != nil {
		t.Fatal(err)
	}
	e.dec.icons = func(_, name string) ai.Answer {
		return map[string]ai.Answer{
			"Lebensmittel": pick("shopping_cart"), "Bonus": pick("not_an_icon"), "Gehalt": pick("payments"),
			"Visa": pick("credit_card"), "Girokonto": pick("savings"),
		}[name]
	}
	e.importCSV(iconsCSV)
	food, bonus, visa := e.idByName("categories", "Lebensmittel"), e.idByName("categories", "Bonus"), e.idByName("accounts", "Visa")

	reqs := e.iconRequests()
	if e.iconCalls() != 2 || len(reqs["categories"]) != 1 || len(reqs["accounts"]) != 1 {
		t.Fatalf("requests = %v, want one category and one account request", e.dec.kinds)
	}
	cats, accts := reqs["categories"][0], reqs["accounts"][0]
	if len(cats.Asked) != 2 || len(accts.Asked) != 1 || accts.Asked[0].Name != "Visa" || accts.Asked[0].Key != "a1" || accts.Asked[0].Currency != "USD" {
		t.Fatalf("requests = %+v", reqs)
	}
	for _, r := range []iconRequest{cats, accts} {
		if r.Language != "de" || r.Timezone != "Europe/Berlin" {
			t.Fatalf("request facts = %+v", r)
		}
	}
	for _, kind := range []string{"categories", "accounts"} {
		for _, i := range e.dec.of(kind) {
			if strings.Contains(e.dec.states[i], "Gehalt") || strings.Contains(e.dec.states[i], "Girokonto") {
				t.Fatalf("request asks about an item the import did not create: %s", e.dec.states[i])
			}
			for _, q := range e.dec.questions[i] {
				if q.Type != ai.QuestionChoice || len(q.Criteria) != 255 {
					t.Fatalf("question = %s with %d options", q.Type, len(q.Criteria))
				}
			}
			if left := time.Until(e.dec.deadlines[i]); left < 60*time.Second {
				t.Fatalf("request %d has %s left, want its own 90 s budget", i, left)
			}
		}
	}
	if e.icon("categories", food) != "shopping_cart" || e.icon("categories", bonus) != model.ImportCategoryIcon || e.icon("accounts", visa) != "credit_card" {
		t.Fatalf("created icons: food %s, bonus %s, visa %s", e.icon("categories", food), e.icon("categories", bonus), e.icon("accounts", visa))
	}
	if e.icon("categories", w.salary) != model.DefaultIcon || e.icon("accounts", w.giro) != model.ImportAccountIcon {
		t.Fatal("an item the import did not create was repainted")
	}

	// a second import that creates nothing asks nothing
	e.importCSV("Date,Account,Amount,Category,Payee,Note\n2026-11-04,Visa,-3,Lebensmittel,,\n")
	if e.iconCalls() != 2 {
		t.Fatalf("requests = %d after an import that created nothing", e.iconCalls())
	}
}

// The CSV wizard creates its new accounts itself before the import and names
// them in reviewAccountIds: they are reviewed with what the import created.
// Only the caller's own live accounts still on the placeholder are asked
// about; anything else in the list is ignored.
func TestCSVImport_ReviewsTheAccountsTheClientCreated(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	w := seedIconWorld(e)
	picked := e.f.Account(fixture.Account{UserID: e.user, Name: "Sparbuch", CurrencyID: e.eur, Icon: "savings"})
	other := e.f.User(fixture.User{Name: "Other", Email: "other@example.test"})
	theirs := e.f.Account(fixture.Account{UserID: other, Name: "Theirs", CurrencyID: e.eur, Icon: model.ImportAccountIcon})
	e.dec.icons = func(_, name string) ai.Answer {
		return map[string]ai.Answer{"Girokonto": pick("account_balance"), "Sparbuch": pick("home"), "Theirs": pick("home")}[name]
	}
	ids := strings.Join([]string{w.giro, picked, theirs, "nope", strings.ToUpper(w.giro)}, ",")
	e.importChunkWith("Date,Account,Amount,Category,Payee,Note\n2026-11-02,Girokonto,3000,Gehalt,,\n", map[string]string{"reviewAccountIds": ids})
	e.flushIcons()
	reqs := e.iconRequests()
	if e.iconCalls() != 1 || len(reqs["accounts"]) != 1 || len(reqs["accounts"][0].Asked) != 1 || reqs["accounts"][0].Asked[0].Name != "Girokonto" {
		t.Fatalf("requests = %+v", reqs)
	}
	if e.icon("accounts", w.giro) != "account_balance" || e.icon("accounts", picked) != "savings" || e.icon("accounts", theirs) != model.ImportAccountIcon {
		t.Fatalf("icons: giro %s, picked %s, theirs %s", e.icon("accounts", w.giro), e.icon("accounts", picked), e.icon("accounts", theirs))
	}
}

// A file sent in chunks is reviewed once, over everything the chunks created.
func TestCSVImport_ChunksAreReviewedOnce(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	seedIconWorld(e)
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-01,Visa,-12.50,Lebensmittel,,\n")
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-02,Girokonto,200,Bonus,,\n")
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-03,Cash,-5,Kino,,\n")
	if e.iconCalls() != 0 {
		t.Fatalf("requests = %d before the import went quiet", e.iconCalls())
	}
	e.flushIcons()
	reqs := e.iconRequests()
	if e.iconCalls() != 2 || len(reqs["categories"][0].Asked) != 3 || len(reqs["accounts"][0].Asked) != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
}

// Chunks that create nothing keep the review waiting: a slow import whose
// middle requests only add rows to existing accounts is still reviewed once,
// after its last request, over the first and the last chunk's new items.
func TestCSVImport_EmptyChunksKeepOneReview(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	seedIconWorld(e)
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-01,Visa,-12.50,Lebensmittel,,\n")
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-02,Girokonto,3000,Gehalt,,\n")
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-03,Visa,-4,Lebensmittel,,\n")
	e.importChunk("Date,Account,Amount,Category,Payee,Note\n2026-11-04,Cash,-5,Kino,,\n")
	e.timersMu.Lock()
	live := 0
	for _, tm := range e.timers {
		if !tm.stopped {
			live++
		}
	}
	scheduled := len(e.timers)
	e.timersMu.Unlock()
	if live != 1 || scheduled != 4 {
		t.Fatalf("timers: %d live of %d, want every chunk to reset one", live, scheduled)
	}
	e.flushIcons()
	reqs := e.iconRequests()
	if e.iconCalls() != 2 || len(reqs["categories"][0].Asked) != 2 || len(reqs["accounts"][0].Asked) != 2 {
		t.Fatalf("requests = %+v", reqs)
	}
}

func TestCSVImport_OptedOutUserGetsNoIconReview(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.f.Option(e.user, model.OptionAI, ptr("0"))
	seedIconWorld(e)
	e.importCSV(iconsCSV)
	if e.dec.calls() != 0 {
		t.Fatalf("requests = %d", e.dec.calls())
	}
	if e.icon("accounts", e.idByName("accounts", "Visa")) != model.ImportAccountIcon {
		t.Fatal("icon changed")
	}
}

// Opting out between the import and the provider call sends nothing.
func TestCSVImport_OptOutBeforeTheCallSendsNothing(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	seedIconWorld(e)
	e.beforeJob = func() {
		e.f.Option(e.user, model.OptionAI, ptr("0"))
		e.beforeJob = nil
	}
	e.importCSV(iconsCSV)
	if e.dec.calls() != 0 {
		t.Fatalf("requests = %d", e.dec.calls())
	}
}

// Without a decision model an import asks for no icons.
func TestCSVImport_NoDeciderAsksNoIcons(t *testing.T) {
	e := newOnbEnv(t, stepNow, func(_ *config.Config, s *server.Seams) { s.OnboardingDecider = nil })
	seedIconWorld(e)
	e.dec.icons = func(string, string) ai.Answer { return pick("credit_card") }
	e.importCSV(iconsCSV)
	if e.dec.calls() != 0 || e.icon("accounts", e.idByName("accounts", "Visa")) != model.ImportAccountIcon {
		t.Fatalf("requests = %d", e.dec.calls())
	}
}

// An icon the user picks while the AI answers wins; a failed compare writes
// nothing at all.
func TestCSVImport_UserPickedIconWinsOverTheAI(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	seedIconWorld(e)
	e.dec.icons = func(_, name string) ai.Answer {
		repaint := map[string]struct{ sql, table string }{
			"Lebensmittel": {`UPDATE categories SET icon = 'pets', updated_at = '2001-01-01 00:00:00' WHERE id = ?`, "categories"},
			"Visa":         {`UPDATE accounts SET icon = 'face', updated_at = '2001-01-01 00:00:00' WHERE id = ?`, "accounts"},
		}
		if q, ok := repaint[name]; ok {
			if _, err := e.db.Raw.Exec(e.db.Rebind(q.sql), e.idByName(q.table, name)); err != nil {
				t.Error(err)
			}
		}
		return map[string]ai.Answer{"Lebensmittel": pick("shopping_cart"), "Bonus": pick("payments"), "Visa": pick("credit_card")}[name]
	}
	e.importCSV(iconsCSV)
	food, bonus, visa := e.idByName("categories", "Lebensmittel"), e.idByName("categories", "Bonus"), e.idByName("accounts", "Visa")
	if e.icon("categories", food) != "pets" || e.icon("accounts", visa) != "face" || e.icon("categories", bonus) != "payments" {
		t.Fatalf("icons: food %s, visa %s, bonus %s", e.icon("categories", food), e.icon("accounts", visa), e.icon("categories", bonus))
	}
	for table, id := range map[string]string{"categories": food, "accounts": visa} {
		if got := e.str(`SELECT updated_at FROM `+table+` WHERE id = ?`, id); !strings.HasPrefix(got, "2001-01-01") {
			t.Fatalf("%s updated_at = %s", table, got)
		}
	}
}

// Each icon request stands alone: one that fails, panics or is refused leaves
// the other to apply, and the import itself never fails.
func TestCSVImport_EachIconPartAppliesWhenTheOtherFails(t *testing.T) {
	for _, broken := range []string{"categories", "accounts"} {
		for _, how := range []string{"error", "refusal", "panic"} {
			t.Run(broken+"_"+how, func(t *testing.T) {
				e := newOnbEnv(t, stepNow)
				seedIconWorld(e)
				e.dec.fail = func(kind string) error {
					if kind != broken {
						return nil
					}
					switch how {
					case "error":
						return errors.New("provider down")
					case "panic":
						panic("boom")
					}
					return nil
				}
				e.dec.icons = func(kind, name string) ai.Answer {
					if kind == broken {
						return ai.Answer{Type: "refusal"}
					}
					return map[string]ai.Answer{"Lebensmittel": pick("shopping_cart"), "Visa": pick("credit_card")}[name]
				}
				e.importCSV(iconsCSV)
				if got := e.icon("categories", e.idByName("categories", "Lebensmittel")) == "shopping_cart"; got != (broken != "categories") {
					t.Fatalf("category icon applied = %v", got)
				}
				if got := e.icon("accounts", e.idByName("accounts", "Visa")) == "credit_card"; got != (broken != "accounts") {
					t.Fatalf("account icon applied = %v", got)
				}
			})
		}
	}
}

// During onboarding the CSV import asks for the icons and finish-import only
// for the savings: the icons are never asked for twice.
func TestCSVImport_InOnboardingIconsAreAskedOnce(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	seedIconWorld(e)
	e.importCSV(iconsCSV)
	if e.iconCalls() != 2 || e.dec.calls() != 2 {
		t.Fatalf("requests after the import = %v", e.dec.kinds)
	}
	if status, data := e.post("/api/v1/onboarding/finish-import", map[string]any{"id": fixture.NewID()}); status != 200 {
		t.Fatalf("finish-import %d: %v", status, data)
	}
	savings := e.dec.of("savings")
	if e.iconCalls() != 2 || len(savings) != 1 || len(e.dec.questions[savings[0]]) != 2 {
		t.Fatalf("requests = %v", e.dec.kinds)
	}
}

func ptr(s string) *string { return &s }
