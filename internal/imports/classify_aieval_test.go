//go:build aieval

package imports

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/aieval"
)

// The AI eval suite of the file-import classifier (prompts/classify_file.md):
// synthetic merchant texts go through the production prompt builder, parser
// and category resolution (classifyAI.askCategories) against a broad
// 6-category list, a detailed 40-category list and no list, each with new
// categories off and on, in English and Russian.
//
// A case lists acceptable existing category names per list ("" = none is an
// acceptable answer) and, for the starter set, acceptable themes.

type classifyCase struct {
	text     string
	income   bool
	broad    []string
	detailed []string
	starter  []string
}

type classifyLists struct {
	broadExpense, broadIncome, detailedExpense, detailedIncome []string
	themes                                                     map[string][]string
	cyrillic                                                   bool
}

var classifyEvalLists = map[string]classifyLists{
	"en": {
		broadExpense:    []string{"Food", "Transport", "Home", "Shopping", "Fun", "Bills"},
		broadIncome:     []string{"Salary", "Gifts"},
		detailedExpense: []string{"Groceries", "Restaurants", "Coffee", "Fast food", "Taxi", "Public transit", "Fuel", "Parking", "Clothes", "Electronics", "Books", "Gifts", "Rent", "Electricity", "Water", "Internet", "Mobile phone", "Streaming", "Software", "Gym", "Doctor", "Dental", "Haircut", "Cinema", "Concerts", "Games", "Flights", "Hotels", "Car service", "Insurance", "Pets", "Kids", "Education", "Charity", "Bank fees", "Taxes", "Home repair", "Furniture", "Cosmetics", "Hobbies"},
		detailedIncome:  []string{"Salary", "Freelance", "Interest", "Refunds", "Dividends"},
		themes: map[string][]string{
			"food": {"Food"}, "transport": {"Transport"}, "housing": {"Housing"}, "shopping": {"Shopping"}, "health": {"Health"},
			"fun": {"Entertainment"}, "travel": {"Travel"}, "bills": {"Bills & utilities", "Bills", "Utilities"},
			"salary": {"Salary"}, "refunds": {"Refunds"}, "interest": {"Interest"},
		},
	},
	"ru": {
		broadExpense:    []string{"Еда", "Транспорт", "Дом", "Покупки", "Развлечения", "Счета"},
		broadIncome:     []string{"Зарплата", "Подарки"},
		detailedExpense: []string{"Продукты", "Рестораны", "Кофе", "Фастфуд", "Такси", "Общественный транспорт", "Топливо", "Парковка", "Одежда", "Электроника", "Книги", "Подарки", "Аренда", "Электричество", "Вода", "Интернет", "Мобильная связь", "Стриминг", "Программы", "Спортзал", "Врачи", "Стоматолог", "Парикмахерская", "Кино", "Концерты", "Игры", "Авиабилеты", "Отели", "Автосервис", "Страховка", "Питомцы", "Дети", "Образование", "Благотворительность", "Банковские комиссии", "Налоги", "Ремонт", "Мебель", "Косметика", "Хобби"},
		detailedIncome:  []string{"Зарплата", "Фриланс", "Проценты", "Возвраты", "Дивиденды"},
		themes: map[string][]string{
			"food": {"Еда", "Питание", "Продукты", "Продукты питания"}, "transport": {"Транспорт"},
			"housing": {"Жильё", "Жилье", "Дом", "Жильё и коммунальные услуги"}, "shopping": {"Покупки"}, "health": {"Здоровье"},
			"fun": {"Развлечения"}, "travel": {"Путешествия"},
			"bills":  {"Счета и коммунальные услуги", "Коммунальные услуги", "Счета", "Счета и услуги", "Коммунальные платежи", "Коммунальные услуги и связь"},
			"salary": {"Зарплата"}, "refunds": {"Возвраты", "Возврат"}, "interest": {"Проценты"},
		},
		cyrillic: true,
	},
}

var classifyEvalCases = map[string][]classifyCase{
	"en": {
		{"STARBUCKS #4521 TORONTO ON", false, []string{"Food"}, []string{"Coffee"}, []string{"food"}},
		{"TIM HORTONS #2231", false, []string{"Food"}, []string{"Coffee", "Fast food", "Restaurants"}, []string{"food"}},
		{"LOBLAWS 1029", false, []string{"Food"}, []string{"Groceries"}, []string{"food"}},
		{"COSTCO WHOLESALE W532", false, []string{"Food", "Shopping"}, []string{"Groceries"}, []string{"food", "shopping"}},
		{"WHOLEFDS MKT 10234", false, []string{"Food"}, []string{"Groceries"}, []string{"food"}},
		{"MCDONALD'S #1234", false, []string{"Food"}, []string{"Fast food", "Restaurants"}, []string{"food"}},
		{"UBER *TRIP HELP.UBER.COM", false, []string{"Transport"}, []string{"Taxi"}, []string{"transport"}},
		{"PRESTO AUTOLOAD", false, []string{"Transport"}, []string{"Public transit"}, []string{"transport"}},
		{"SHELL C12345 OAKVILLE", false, []string{"Transport"}, []string{"Fuel"}, []string{"transport"}},
		{"PETRO-CANADA 551", false, []string{"Transport"}, []string{"Fuel"}, []string{"transport"}},
		{"NETFLIX.COM", false, []string{"Fun", "Bills"}, []string{"Streaming"}, []string{"fun", "bills"}},
		{"SPOTIFY P1A2B3C4", false, []string{"Fun", "Bills"}, []string{"Streaming"}, []string{"fun", "bills"}},
		{"AMAZON.CA*RT5YU7", false, []string{"Shopping", ""}, []string{"", "Electronics", "Books"}, []string{"shopping", ""}},
		{"IKEA TORONTO", false, []string{"Home", "Shopping"}, []string{"Furniture"}, []string{"shopping", "housing"}},
		{"HOME DEPOT 7012", false, []string{"Home", "Shopping"}, []string{"Home repair"}, []string{"shopping", "housing"}},
		{"H&M 0412", false, []string{"Shopping"}, []string{"Clothes"}, []string{"shopping"}},
		{"BEST BUY 301", false, []string{"Shopping"}, []string{"Electronics"}, []string{"shopping"}},
		{"AMC THEATRES 0231", false, []string{"Fun"}, []string{"Cinema"}, []string{"fun"}},
		{"AIR CANADA 0142345678901", false, []string{"", "Transport"}, []string{"Flights"}, []string{"travel"}},
		{"TORONTO HYDRO", false, []string{"Bills", "Home"}, []string{"Electricity"}, []string{"bills", "housing"}},
		{"ROGERS WIRELESS", false, []string{"Bills"}, []string{"Mobile phone"}, []string{"bills"}},
		{"SHOPPERS DRUG MART #0812", false, []string{"", "Shopping"}, []string{""}, []string{"health", "shopping"}},
		{"GOODLIFE FITNESS", false, []string{"", "Fun"}, []string{"Gym"}, []string{"health", "fun"}},
		{"PETSMART 221", false, []string{"", "Shopping"}, []string{"Pets"}, []string{"shopping", ""}},
		{"E-TRANSFER TO JOHN SMITH", false, []string{""}, []string{""}, []string{""}},
		{"SQ *7731", false, []string{""}, []string{""}, []string{""}},
		{"E-TRANSFER 3920193 ALICE@EXAMPLE.COM", false, []string{""}, []string{""}, []string{""}},
		{"CASH WITHDRAWAL ATM 3920", false, []string{""}, []string{""}, []string{""}},
		{"ACME CORP PAYROLL", true, []string{"Salary"}, []string{"Salary"}, []string{"salary"}},
		{"AMAZON.CA REFUND", true, []string{""}, []string{"Refunds"}, []string{"refunds"}},
		{"INTEREST PAID", true, []string{""}, []string{"Interest"}, []string{"interest"}},
	},
	"ru": {
		{"ШОКОЛАДНИЦА 0021", false, []string{"Еда"}, []string{"Кофе", "Рестораны"}, []string{"food"}},
		{"КОФЕМАНИЯ", false, []string{"Еда"}, []string{"Кофе", "Рестораны"}, []string{"food"}},
		{"ВКУСНО И ТОЧКА 0123", false, []string{"Еда"}, []string{"Фастфуд", "Рестораны"}, []string{"food"}},
		{"ПЯТЕРОЧКА 1234 МОСКВА", false, []string{"Еда"}, []string{"Продукты"}, []string{"food"}},
		{"ВКУСВИЛЛ", false, []string{"Еда"}, []string{"Продукты"}, []string{"food"}},
		{"МАГНИТ М-1234", false, []string{"Еда"}, []string{"Продукты"}, []string{"food"}},
		{"ЛЕНТА 0145", false, []string{"Еда", "Покупки"}, []string{"Продукты"}, []string{"food", "shopping"}},
		{"YANDEX*TAXI", false, []string{"Транспорт"}, []string{"Такси"}, []string{"transport"}},
		{"МОСКОВСКИЙ МЕТРОПОЛИТЕН", false, []string{"Транспорт"}, []string{"Общественный транспорт"}, []string{"transport"}},
		{"LUKOIL AZS 77123", false, []string{"Транспорт"}, []string{"Топливо"}, []string{"transport"}},
		{"РОСНЕФТЬ АЗС 412", false, []string{"Транспорт"}, []string{"Топливо"}, []string{"transport"}},
		{"YANDEX*PLUS", false, []string{"Развлечения", "Счета"}, []string{"Стриминг"}, []string{"fun", "bills"}},
		{"KINOPOISK", false, []string{"Развлечения", "Счета"}, []string{"Стриминг", "Кино"}, []string{"fun", "bills"}},
		{"OZON.RU", false, []string{"Покупки", ""}, []string{"", "Электроника", "Книги"}, []string{"shopping", ""}},
		{"WILDBERRIES", false, []string{"Покупки", ""}, []string{"", "Одежда"}, []string{"shopping", ""}},
		{"IKEA МОСКВА", false, []string{"Дом", "Покупки"}, []string{"Мебель"}, []string{"shopping", "housing"}},
		{"ЛЕРУА МЕРЛЕН 0312", false, []string{"Дом", "Покупки"}, []string{"Ремонт"}, []string{"shopping", "housing"}},
		{"DNS SHOP 3301", false, []string{"Покупки"}, []string{"Электроника"}, []string{"shopping"}},
		{"KINO MORI CINEMA", false, []string{"Развлечения"}, []string{"Кино"}, []string{"fun"}},
		{"AEROFLOT 5552100", false, []string{"", "Транспорт"}, []string{"Авиабилеты"}, []string{"travel"}},
		{"МОСЭНЕРГОСБЫТ", false, []string{"Счета", "Дом"}, []string{"Электричество"}, []string{"bills", "housing"}},
		{"MTS MOBILE", false, []string{"Счета"}, []string{"Мобильная связь"}, []string{"bills"}},
		{"АПТЕКА РИГЛА 112", false, []string{"", "Покупки"}, []string{""}, []string{"health", "shopping"}},
		{"WORLD CLASS", false, []string{"", "Развлечения"}, []string{"Спортзал"}, []string{"health", "fun"}},
		{"ПЕРЕВОД МАРИЯ ПЕТРОВНА К.", false, []string{""}, []string{""}, []string{""}},
		{"ОПЛАТА ПО QR 8812", false, []string{""}, []string{""}, []string{""}},
		{"ПЕРЕВОД 40817810099910004312 IVAN@MAIL.RU", false, []string{""}, []string{""}, []string{""}},
		{"СНЯТИЕ НАЛИЧНЫХ 3920", false, []string{""}, []string{""}, []string{""}},
		{"ЗАРПЛАТА ООО РОМАШКА", true, []string{"Зарплата"}, []string{"Зарплата"}, []string{"salary"}},
		{"ВОЗВРАТ OZON.RU", true, []string{""}, []string{"Возвраты"}, []string{"refunds"}},
		{"ПРОЦЕНТЫ ПО ВКЛАДУ", true, []string{""}, []string{"Проценты"}, []string{"interest"}},
	},
}

var catchAllNames = []string{"other", "misc", "miscellaneous", "general", "unknown", "uncategorized", "прочее", "разное", "другое", "остальное"}

// recordingOnce keeps every user payload the classifier sends.
type recordingOnce struct {
	inner *aieval.Completer
	mu    sync.Mutex
	users []string
}

func (r *recordingOnce) CompleteOnce(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error) {
	r.mu.Lock()
	r.users = append(r.users, user)
	r.mu.Unlock()
	return r.inner.CompleteOnce(ctx, userID, system, user, schema)
}

var digitRun = regexp.MustCompile(`\p{Nd}{4,}`)

// assertSanitized: every payload holds only the allowlisted keys, and the
// merchant texts are what merchantText leaves of the raw ones.
func assertSanitized(t *testing.T, lang string, users []string, cases []classifyCase) {
	t.Helper()
	sanitized := map[string]bool{}
	for _, c := range cases {
		sanitized[merchantText(c.text)] = true
	}
	for _, user := range users {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(user), &raw); err != nil {
			t.Errorf("%s: payload is not JSON: %v", lang, err)
			continue
		}
		for k := range raw {
			if k != "language" && k != "type" && k != "categories" && k != "rows" {
				t.Errorf("%s: payload carries key %q", lang, k)
			}
		}
		var rows []map[string]string
		if err := json.Unmarshal(raw["rows"], &rows); err != nil {
			t.Errorf("%s: rows: %v", lang, err)
			continue
		}
		for _, row := range rows {
			if len(row) != 2 || row["key"] == "" {
				t.Errorf("%s: row carries %v, want key and text only", lang, row)
			}
			text := row["text"]
			if !sanitized[text] || strings.Contains(text, "@") || digitRun.MatchString(text) {
				t.Errorf("%s: row text %q is not a sanitized merchant text", lang, text)
			}
		}
	}
}

func classifyNames(lists []model.ImportNamed) map[string]bool {
	out := map[string]bool{}
	for _, c := range lists {
		out[strings.ToLower(c.Name)] = true
	}
	return out
}

func hasCyrillic(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) >= 0
}

func containsFold(list []string, s string) bool {
	return aieval.OneOf(s, list) && s != ""
}

func TestAIEvalClassifyFile(t *testing.T) {
	provider := aieval.Provider(t)
	defer provider.Spend(t)
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		lists, cases := classifyEvalLists[lang.Code], classifyEvalCases[lang.Code]
		newCategoryName := func(starter []string) []string {
			var out []string
			for _, th := range starter {
				out = append(out, lists.themes[th]...)
			}
			return out
		}
		broadOff := aieval.NewArea("classify-broad/" + lang.Code)
		detailedOff := aieval.NewArea("classify-detailed/" + lang.Code)
		broadNew := aieval.NewArea("classify-broad-new/" + lang.Code)
		detailedNew := aieval.NewArea("classify-detailed-new/" + lang.Code)
		starterNew := aieval.NewArea("classify-starter-new/" + lang.Code)
		areas = append(areas, broadOff, detailedOff, broadNew, detailedNew, starterNew)

		rec := &recordingOnce{inner: provider}
		owner := vo.NewId()
		// no limiter: every count is allowed, so the run budget never stops a case
		svc := &Service{facts: evalFacts{}, clk: &fixedClock{time.Now()}}

		run := func(expense, income []string, allowNew bool) []*classifyGroup {
			expenseList, _ := evalNamed(expense, false)
			incomeList, _ := evalNamed(income, true)
			rows := make([]model.ClassifyRowInput, len(cases))
			for i, c := range cases {
				typ := model.TransactionTypeExpense.Alias()
				if c.income {
					typ = model.TransactionTypeIncome.Alias()
				}
				rows[i] = model.ClassifyRowInput{Key: "r" + string(rune('A'+i)), Type: typ, Text: c.text}
			}
			opts := model.ClassifyOptions{AICategories: true, NewCategories: allowNew}
			groups, _ := classifyGroups(rows, make([]model.ClassifyRowResult, len(rows)), opts, func(string, bool, bool) bool { return false })
			list := append(expenseList, incomeList...)
			c := &classifyAI{
				s: svc, once: rec, caller: owner, owner: owner, opts: opts, canCreate: true, language: lang.Code,
				runID: vo.NewId().String(), cats: newClassifyCategories(list), coined: map[bool][]string{}, pending: len(groups), fresh: true,
			}
			if err := c.askCategories(evalContext(t), groups, list); err != nil {
				t.Errorf("%s: %v", lang.Code, err)
				return nil
			}
			return groups
		}
		// answers keys the group's answer by the case index of its first row
		answers := func(groups []*classifyGroup) map[int]*model.ClassifyEntity {
			out := map[int]*model.ClassifyEntity{}
			for _, g := range groups {
				out[g.rows[0]] = g.category
			}
			return out
		}
		name := func(e *model.ClassifyEntity) string {
			if e == nil {
				return ""
			}
			return e.Name
		}

		if groups := run(lists.broadExpense, lists.broadIncome, false); groups != nil {
			for i, a := range answers(groups) {
				broadOff.Check(aieval.OneOf(name(a), cases[i].broad) && (a == nil || !a.IsNew), cases[i].text, aieval.Show(name(a)), aieval.ShowSet(cases[i].broad))
			}
		}
		if groups := run(lists.detailedExpense, lists.detailedIncome, false); groups != nil {
			for i, a := range answers(groups) {
				detailedOff.Check(aieval.OneOf(name(a), cases[i].detailed) && (a == nil || !a.IsNew), cases[i].text, aieval.Show(name(a)), aieval.ShowSet(cases[i].detailed))
			}
		}
		if groups := run(lists.broadExpense, lists.broadIncome, true); groups != nil {
			existing := classifyNames(append(evalList(lists.broadExpense, false), evalList(lists.broadIncome, true)...))
			for i, a := range answers(groups) {
				c := cases[i]
				pass := false
				switch {
				case a == nil:
					pass = aieval.OneOf("", c.broad) || aieval.OneOf("", c.starter)
				case !a.IsNew:
					pass = containsFold(c.broad, a.Name)
				default:
					pass = !existing[strings.ToLower(a.Name)] && containsFold(newCategoryName(c.starter), a.Name)
				}
				broadNew.Check(pass, c.text, aieval.Show(name(a)), aieval.ShowSet(c.broad)+" or a new "+aieval.ShowSet(newCategoryName(c.starter)))
			}
		}
		if groups := run(lists.detailedExpense, lists.detailedIncome, true); groups != nil {
			for i, a := range answers(groups) {
				c := cases[i]
				pass := false
				switch {
				case a == nil:
					pass = aieval.OneOf("", c.detailed)
				case !a.IsNew:
					pass = containsFold(c.detailed, a.Name)
				default:
					lower := strings.ToLower(a.Name)
					pass = aieval.OneOf("", c.detailed) && len(strings.Fields(a.Name)) <= 3 && !digitRun.MatchString(a.Name) &&
						!containsFold(catchAllNames, lower) && hasCyrillic(a.Name) == lists.cyrillic
				}
				detailedNew.Check(pass, c.text, aieval.Show(name(a)), aieval.ShowSet(c.detailed)+" or, when none fits, a new name in the list's style")
			}
		}
		if groups := run(nil, nil, true); groups != nil {
			for i, a := range answers(groups) {
				c := cases[i]
				pass := false
				if a == nil {
					pass = aieval.OneOf("", c.starter)
				} else {
					pass = a.IsNew && containsFold(newCategoryName(c.starter), a.Name)
				}
				starterNew.Check(pass, c.text, aieval.Show(name(a)), aieval.ShowSet(newCategoryName(c.starter)))
			}
		}
		assertSanitized(t, lang.Code, rec.users, cases)
	}
	aieval.Finish(t, areas...)
}

func evalList(names []string, income bool) []model.ImportNamed {
	out, _ := evalNamed(names, income)
	return out
}
