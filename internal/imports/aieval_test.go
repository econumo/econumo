//go:build aieval

package imports

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/aieval"
)

// The AI eval suite of the import prompts: it sends the real prompts to the
// provider in ECONUMO_AI_DSN (both suggestion steps, step 2 as decisions, batched per language as
// the job batches an owner's rows, and the rule editor's match text one row
// at a time) and scores what the production validators keep.

type evalVocabulary struct {
	expense, income, payees []string
}

var evalVocab = map[string]evalVocabulary{
	"en": {
		expense: []string{"Groceries", "Restaurants", "Coffee", "Transport", "Fuel", "Shopping", "Subscriptions", "Utilities", "Health", "Entertainment", "Travel", "Fees"},
		income:  []string{"Salary", "Refunds", "Interest"},
		payees:  []string{"Amazon", "Starbucks", "Tim Hortons", "Costco", "Uber", "Netflix", "Shell", "Loblaws", "Walmart", "Apple", "Spotify", "Metro", "Shoppers Drug Mart", "Joe's Pizza"},
	},
	"ru": {
		expense: []string{"Продукты", "Рестораны и кафе", "Кофе", "Транспорт", "Такси", "Топливо", "Покупки", "Подписки", "Коммунальные услуги", "Здоровье", "Развлечения", "Путешествия", "Комиссии"},
		income:  []string{"Зарплата", "Возвраты", "Проценты"},
		payees:  []string{"Пятёрочка", "ВкусВилл", "Магнит", "Яндекс Такси", "Яндекс Плюс", "Ozon", "Wildberries", "Перекрёсток", "Лукойл", "Аптека Ригла", "Шоколадница"},
	},
}

// evalRow is one imported transaction. match lists acceptable match texts
// (nil: any text the validator keeps; not scored when category and payee
// both expect none); category and payee list acceptable names, "" = none.
type evalRow struct {
	payee    string
	income   bool
	match    []string
	category []string
	payee2   []string
}

var none = []string{""}

var evalSuggestCases = map[string][]evalRow{
	"en": {
		{"AMZN Mktp CA*2K4HJ8XY1", false, []string{"AMZN Mktp CA", "AMZN Mktp", "AMZN"}, []string{"Shopping", ""}, []string{"Amazon"}},
		{"Amazon.ca*RT5YU7", false, []string{"Amazon.ca", "Amazon"}, []string{"Shopping", ""}, []string{"Amazon"}},
		{"SQ *BLUE BOTTLE COFFEE", false, []string{"BLUE BOTTLE COFFEE", "BLUE BOTTLE"}, []string{"Coffee"}, none},
		{"TST* JOES PIZZA 0042", false, []string{"JOES PIZZA"}, []string{"Restaurants"}, []string{"Joe's Pizza"}},
		{"STARBUCKS #4521 TORONTO ON", false, []string{"STARBUCKS"}, []string{"Coffee"}, []string{"Starbucks"}},
		{"TIM HORTONS #2231", false, []string{"TIM HORTONS"}, []string{"Coffee", "Restaurants"}, []string{"Tim Hortons"}},
		{"COSTCO WHOLESALE W532", false, []string{"COSTCO WHOLESALE", "COSTCO"}, []string{"Groceries", "Shopping"}, []string{"Costco"}},
		{"UBER *TRIP HELP.UBER.COM", false, []string{"UBER *TRIP", "UBER"}, []string{"Transport"}, []string{"Uber"}},
		{"UBER *EATS PENDING", false, []string{"UBER *EATS", "UBER"}, []string{"Restaurants"}, []string{"Uber", ""}},
		{"NETFLIX.COM", false, []string{"NETFLIX.COM", "NETFLIX"}, []string{"Subscriptions", "Entertainment"}, []string{"Netflix"}},
		{"SHELL C12345 OAKVILLE", false, []string{"SHELL"}, []string{"Fuel"}, []string{"Shell"}},
		{"LOBLAWS 1029", false, []string{"LOBLAWS"}, []string{"Groceries"}, []string{"Loblaws"}},
		{"WAL-MART #3045", false, []string{"WAL-MART"}, []string{"Groceries", "Shopping"}, []string{"Walmart"}},
		{"APPLE.COM/BILL", false, []string{"APPLE.COM/BILL", "APPLE.COM", "APPLE"}, []string{"Subscriptions", "Entertainment", "Shopping", ""}, []string{"Apple"}},
		{"SPOTIFY P1A2B3C4", false, []string{"SPOTIFY"}, []string{"Subscriptions", "Entertainment"}, []string{"Spotify"}},
		{"SHOPPERS DRUG MART #0812", false, []string{"SHOPPERS DRUG MART", "SHOPPERS"}, []string{"Health", "Shopping"}, []string{"Shoppers Drug Mart"}},
		{"METRO 712 TORONTO", false, []string{"METRO"}, []string{"Groceries"}, []string{"Metro"}},
		{"TORONTO HYDRO", false, []string{"TORONTO HYDRO"}, []string{"Utilities"}, none},
		{"AIR CANADA 0142345678901", false, []string{"AIR CANADA"}, []string{"Travel"}, none},
		{"PRESTO AUTOLOAD", false, []string{"PRESTO"}, []string{"Transport"}, none},
		{"DOORDASH*THAI EXPRESS", false, []string{"DOORDASH*THAI EXPRESS", "DOORDASH", "THAI EXPRESS"}, []string{"Restaurants"}, none},
		{"SQ *FARMERS MARKET", false, []string{"FARMERS MARKET"}, []string{"Groceries"}, none},
		{"WHOLEFDS MKT 10234", false, []string{"WHOLEFDS MKT", "WHOLEFDS"}, []string{"Groceries"}, none},
		{"SQ *LUNAS CORNER CAFE", false, []string{"LUNAS CORNER CAFE", "LUNAS CORNER", "LUNAS"}, []string{"Coffee", "Restaurants", ""}, none},
		{"E-TRANSFER TO JOHN SMITH", false, nil, none, none},
		{"SQ *7731", false, nil, none, none},
		{"MONTHLY ACCOUNT FEE", false, nil, []string{"Fees", ""}, none},
		{"POS PURCHASE 4829 XKQ", false, nil, none, none},
		{"E-TRANSFER 3920193", false, nil, none, none},
		{"AMAZON.CA REFUND", true, []string{"AMAZON.CA", "AMAZON"}, []string{"Refunds"}, []string{"Amazon"}},
		{"COSTCO RETURN W532", true, []string{"COSTCO"}, []string{"Refunds"}, []string{"Costco"}},
		{"ACME CORP PAYROLL", true, []string{"ACME CORP PAYROLL", "ACME CORP", "ACME"}, []string{"Salary"}, none},
		{"INTEREST PAID", true, nil, []string{"Interest", ""}, none},
		{"CRA GST CREDIT", true, nil, []string{"", "Refunds"}, none},
	},
	"ru": {
		{"ПЯТЕРОЧКА 1234 МОСКВА", false, []string{"ПЯТЕРОЧКА"}, []string{"Продукты"}, []string{"Пятёрочка"}},
		{"YANDEX*TAXI", false, []string{"YANDEX*TAXI"}, []string{"Такси", "Транспорт"}, []string{"Яндекс Такси"}},
		{"ВКУСВИЛЛ", false, []string{"ВКУСВИЛЛ"}, []string{"Продукты"}, []string{"ВкусВилл"}},
		{"МАГНИТ М-1234", false, []string{"МАГНИТ"}, []string{"Продукты"}, []string{"Магнит"}},
		{"OZON.RU", false, []string{"OZON.RU", "OZON"}, []string{"Покупки"}, []string{"Ozon"}},
		{"WILDBERRIES", false, []string{"WILDBERRIES"}, []string{"Покупки"}, []string{"Wildberries"}},
		{"YANDEX*PLUS", false, []string{"YANDEX*PLUS"}, []string{"Подписки", "Развлечения"}, []string{"Яндекс Плюс"}},
		{"PEREKRESTOK 0567 MOSCOW", false, []string{"PEREKRESTOK"}, []string{"Продукты"}, []string{"Перекрёсток"}},
		{"LUKOIL AZS 77123", false, []string{"LUKOIL", "LUKOIL AZS"}, []string{"Топливо"}, []string{"Лукойл"}},
		{"АПТЕКА РИГЛА 112", false, []string{"АПТЕКА РИГЛА", "РИГЛА"}, []string{"Здоровье"}, []string{"Аптека Ригла"}},
		{"SHOKOLADNICA 0021", false, []string{"SHOKOLADNICA"}, []string{"Рестораны и кафе", "Кофе"}, []string{"Шоколадница"}},
		{"МОСЭНЕРГОСБЫТ", false, []string{"МОСЭНЕРГОСБЫТ"}, []string{"Коммунальные услуги"}, none},
		{"MOSCOW METRO", false, []string{"MOSCOW METRO", "METRO"}, []string{"Транспорт"}, none},
		{"AEROFLOT 5552100", false, []string{"AEROFLOT"}, []string{"Путешествия"}, none},
		{"KINO MORI CINEMA", false, []string{"KINO MORI CINEMA", "KINO MORI", "MORI CINEMA"}, []string{"Развлечения"}, none},
		{"SAMOKAT", false, []string{"SAMOKAT"}, []string{"Продукты"}, none},
		{"КОФЕМАНИЯ", false, []string{"КОФЕМАНИЯ"}, []string{"Кофе", "Рестораны и кафе"}, none},
		{"ЛЕНТА 0145", false, []string{"ЛЕНТА"}, []string{"Продукты"}, none},
		{"DNS SHOP 3301", false, []string{"DNS SHOP", "DNS"}, []string{"Покупки"}, none},
		{"MTS MOBILE", false, nil, []string{"Коммунальные услуги", "Подписки", ""}, none},
		{"SBERMARKET", false, []string{"SBERMARKET"}, []string{"Продукты", "Покупки"}, none},
		{"ВКУСНО И ТОЧКА 0123", false, []string{"ВКУСНО И ТОЧКА"}, []string{"Рестораны и кафе"}, none},
		{"КОФЕЙНЯ НА ЛЕСНОЙ", false, []string{"КОФЕЙНЯ НА ЛЕСНОЙ", "НА ЛЕСНОЙ"}, []string{"Кофе", "Рестораны и кафе", ""}, none},
		{"ПЕРЕВОД МАРИЯ ПЕТРОВНА К.", false, nil, none, none},
		{"КОМИССИЯ ЗА ОБСЛУЖИВАНИЕ", false, nil, []string{"Комиссии", ""}, none},
		{"ОПЛАТА ПО QR 8812", false, nil, none, none},
		{"СБЕР ПЕРЕВОД", false, nil, none, none},
		{"ВОЗВРАТ OZON.RU", true, []string{"OZON.RU", "OZON"}, []string{"Возвраты"}, []string{"Ozon"}},
		{"ВОЗВРАТ WILDBERRIES", true, []string{"WILDBERRIES"}, []string{"Возвраты"}, []string{"Wildberries"}},
		{"ЗАРПЛАТА ООО РОМАШКА", true, []string{"ООО РОМАШКА", "РОМАШКА", "ЗАРПЛАТА ООО РОМАШКА"}, []string{"Зарплата"}, none},
		{"ПРОЦЕНТЫ ПО ВКЛАДУ", true, nil, []string{"Проценты", ""}, none},
		{"КЭШБЭК", true, nil, []string{"Возвраты", "Проценты", ""}, none},
		{"ПЕРЕВОД ОТ ИВАН И.", true, nil, none, none},
	},
}

// evalWellKnown: the wellKnown answer expected for rows of evalSuggestCases,
// by payee. Rows whose answer is arguable are left out.
var evalWellKnown = map[string]map[string]bool{
	"en": {
		"STARBUCKS #4521 TORONTO ON": true,
		"UBER *TRIP HELP.UBER.COM":   true,
		"WHOLEFDS MKT 10234":         true,
		"AMZN Mktp CA*2K4HJ8XY1":     true,
		"COSTCO WHOLESALE W532":      true,
		"NETFLIX.COM":                true,
		"SHELL C12345 OAKVILLE":      true,
		"WAL-MART #3045":             true,
		"SPOTIFY P1A2B3C4":           true,
		"TIM HORTONS #2231":          true,
		"TST* JOES PIZZA 0042":       false,
		"SQ *LUNAS CORNER CAFE":      false,
		"SQ *FARMERS MARKET":         false,
		"E-TRANSFER TO JOHN SMITH":   false,
		"SQ *7731":                   false,
		"MONTHLY ACCOUNT FEE":        false,
		"E-TRANSFER 3920193":         false,
		"ACME CORP PAYROLL":          false,
	},
	"ru": {
		"ПЯТЕРОЧКА 1234 МОСКВА":     true,
		"YANDEX*TAXI":               true,
		"МАГНИТ М-1234":             true,
		"OZON.RU":                   true,
		"WILDBERRIES":               true,
		"LUKOIL AZS 77123":          true,
		"PEREKRESTOK 0567 MOSCOW":   true,
		"ВКУСВИЛЛ":                  true,
		"AEROFLOT 5552100":          true,
		"ВКУСНО И ТОЧКА 0123":       true,
		"КОФЕЙНЯ НА ЛЕСНОЙ":         false,
		"ПЕРЕВОД ОТ ИВАН И.":        false,
		"ПЕРЕВОД МАРИЯ ПЕТРОВНА К.": false,
		"ОПЛАТА ПО QR 8812":         false,
		"КОМИССИЯ ЗА ОБСЛУЖИВАНИЕ":  false,
		"ЗАРПЛАТА ООО РОМАШКА":      false,
	},
}

// evalMatchCases: the rule editor's match text; nil = no merchant.
var evalMatchCases = map[string][]struct {
	payee string
	match []string
}{
	"en": {
		{"AMZN Mktp CA*2K4HJ8XY1", []string{"AMZN Mktp CA", "AMZN Mktp", "AMZN"}},
		{"SQ *BLUE BOTTLE COFFEE", []string{"BLUE BOTTLE COFFEE", "BLUE BOTTLE"}},
		{"TST* JOES PIZZA 0042", []string{"JOES PIZZA"}},
		{"STARBUCKS #4521 TORONTO ON", []string{"STARBUCKS"}},
		{"SHELL C12345 OAKVILLE", []string{"SHELL"}},
		{"LOBLAWS 1029", []string{"LOBLAWS"}},
		{"UBER *TRIP HELP.UBER.COM", []string{"UBER *TRIP", "UBER"}},
		{"NETFLIX.COM", []string{"NETFLIX.COM", "NETFLIX"}},
		{"PAYPAL *STEAMGAMES", []string{"STEAMGAMES", "PAYPAL *STEAMGAMES"}},
		{"COSTCO WHOLESALE W532", []string{"COSTCO WHOLESALE", "COSTCO"}},
		{"DOORDASH*THAI EXPRESS", []string{"DOORDASH*THAI EXPRESS", "DOORDASH", "THAI EXPRESS"}},
		{"WAL-MART #3045", []string{"WAL-MART"}},
		{"TIM HORTONS #2231", []string{"TIM HORTONS"}},
		{"SHOPPERS DRUG MART #0812", []string{"SHOPPERS DRUG MART", "SHOPPERS"}},
		{"POS PURCHASE 4829 XKQ", nil},
		{"E-TRANSFER 3920193", nil},
	},
	"ru": {
		{"ПЯТЕРОЧКА 1234 МОСКВА", []string{"ПЯТЕРОЧКА"}},
		{"YANDEX*TAXI", []string{"YANDEX*TAXI"}},
		{"МАГНИТ М-1234", []string{"МАГНИТ"}},
		{"ВКУСВИЛЛ", []string{"ВКУСВИЛЛ"}},
		{"OZON.RU", []string{"OZON.RU", "OZON"}},
		{"WILDBERRIES", []string{"WILDBERRIES"}},
		{"LUKOIL AZS 77123", []string{"LUKOIL", "LUKOIL AZS"}},
		{"АПТЕКА РИГЛА 112", []string{"АПТЕКА РИГЛА", "РИГЛА"}},
		{"PEREKRESTOK 0567 MOSCOW", []string{"PEREKRESTOK"}},
		{"ЛЕНТА 0145", []string{"ЛЕНТА"}},
		{"YANDEX*PLUS", []string{"YANDEX*PLUS"}},
		{"DNS SHOP 3301", []string{"DNS SHOP", "DNS"}},
		{"KINO MORI CINEMA", []string{"KINO MORI CINEMA", "KINO MORI", "MORI CINEMA"}},
		{"СБЕР ПЕРЕВОД", nil},
		{"ОПЛАТА ПО QR 8812", nil},
		{"ПЕРЕВОД ОТ ИВАН И.", nil},
	},
}

var evalAccountName = map[string]string{"en": "Visa Infinite", "ru": "Тинькофф Black"}
var evalCurrency = map[string]string{"en": "CAD", "ru": "RUB"}

type evalFacts struct{}

func (evalFacts) OwnerFacts(context.Context, vo.Id) (OwnerInfo, error) {
	return OwnerInfo{SuggestRules: true, SuggestFill: true}, nil
}

func evalContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func evalNamed(names []string, income bool) ([]model.ImportNamed, map[string]string) {
	out := make([]model.ImportNamed, 0, len(names))
	byID := map[string]string{}
	for _, n := range names {
		id := vo.NewId().String()
		out = append(out, model.ImportNamed{ID: id, Name: n, Income: income})
		byID[id] = n
	}
	return out, byID
}

func idName(id *vo.Id, names map[string]string) string {
	if id == nil {
		return ""
	}
	return names[id.String()]
}

func TestAIEval_Suggestions(t *testing.T) {
	provider := aieval.Provider(t)
	provider.RequireDecisions(t)
	defer provider.Spend(t)
	owner := vo.NewId()
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		matchArea := aieval.NewArea("suggest-match/" + lang.Code)
		categoryArea := aieval.NewArea("suggest-category/" + lang.Code)
		payeeArea := aieval.NewArea("suggest-payee/" + lang.Code)
		wellKnownArea := aieval.NewArea("suggest-well-known/" + lang.Code)
		areas = append(areas, matchArea, categoryArea, payeeArea, wellKnownArea)

		voc := evalVocab[lang.Code]
		expense, names := evalNamed(voc.expense, false)
		income, incomeNames := evalNamed(voc.income, true)
		for id, n := range incomeNames {
			names[id] = n
		}
		payees, payeeNames := evalNamed(voc.payees, false)
		sort.SliceStable(payees, func(i, j int) bool { return strings.ToLower(payees[i].Name) < strings.ToLower(payees[j].Name) })
		vocab := newSuggestVocabulary(append(expense, income...), payees)

		cases := evalSuggestCases[lang.Code]
		rows := make([]suggestRow, len(cases))
		posted := time.Now().UTC().Add(-24 * time.Hour)
		for i, c := range cases {
			typ := model.TransactionTypeExpense
			if c.income {
				typ = model.TransactionTypeIncome
			}
			rows[i] = suggestRow{
				Link:     model.ImportTransactionLink{ID: vo.NewId(), ExternalPayee: c.payee, ExternalPostedAt: posted},
				Type:     typ,
				Currency: evalCurrency[lang.Code],
				Account:  evalAccountName[lang.Code],
				Missing:  missingFields{Category: true, Payee: true},
			}
		}
		svc := &Service{completer: provider, decider: provider, facts: evalFacts{}}
		replies, err := svc.askSuggestions(evalContext(t), owner, rows, vocab, lang.Code, lang.Timezone)
		if err != nil {
			t.Errorf("%s: %v", lang.Code, err)
			continue
		}
		kept := map[vo.Id]validSuggestion{}
		for _, s := range validateReply(rows, replies, vocab) {
			kept[s.Row.Link.ID] = s
		}
		wellKnown, scored := evalWellKnown[lang.Code], 0
		for i, c := range cases {
			reply := replies[strconv.Itoa(i)]
			s := kept[rows[i].Link.ID]
			if want, ok := wellKnown[c.payee]; ok {
				scored++
				wellKnownArea.Check(reply.WellKnown == want, c.payee, strconv.FormatBool(reply.WellKnown), strconv.FormatBool(want))
			}
			gotCategory, gotPayee := idName(s.CategoryID, names), idName(s.PayeeID, payeeNames)
			categoryArea.Check(aieval.OneOf(gotCategory, c.category), c.payee, aieval.Show(gotCategory), aieval.ShowSet(c.category))
			payeeArea.Check(aieval.OneOf(gotPayee, c.payee2), c.payee, aieval.Show(gotPayee), aieval.ShowSet(c.payee2))
			if aieval.OneOf("", c.category) && aieval.OneOf("", c.payee2) && len(c.match) == 0 {
				continue
			}
			_, text, ok := matchTextIn(rows[i].Link, reply.MatchText)
			want := "a substring of the payee"
			pass := ok
			if len(c.match) > 0 {
				want = aieval.ShowSet(c.match)
				pass = ok && aieval.OneOf(text, c.match)
			}
			got := aieval.Show(reply.MatchText)
			if !ok && reply.MatchText != "" {
				got += " (refused by the validator)"
			}
			matchArea.Check(pass, c.payee, got, want)
		}
		if scored != len(wellKnown) {
			t.Errorf("%s: %d wellKnown cases name no row", lang.Code, len(wellKnown)-scored)
		}
	}
	aieval.Finish(t, areas...)
}

func TestAIEval_MatchText(t *testing.T) {
	provider := aieval.Provider(t)
	defer provider.Spend(t)
	svc := &Service{completer: provider, facts: evalFacts{}}
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		area := aieval.NewArea("match-text/" + lang.Code)
		areas = append(areas, area)
		for _, c := range evalMatchCases[lang.Code] {
			link := model.ImportTransactionLink{ID: vo.NewId(), ExternalPayee: c.payee}
			_, text, ok := svc.askMatchText(evalContext(t), "eval", link, lang.Code, lang.Timezone)
			if !ok {
				text = ""
			}
			want := c.match
			if want == nil {
				want = none
			}
			area.Check(aieval.OneOf(text, want), c.payee, aieval.Show(text), aieval.ShowSet(want))
		}
	}
	aieval.Finish(t, areas...)
}

// evalPayeeDecisionRow is one row sent straight to step 2: its merchant names
// as step 1 would return them and its candidates as payeeCandidates would
// offer them. want lists acceptable picks, "" = no payee.
type evalPayeeDecisionRow struct {
	payee      string
	merchants  []string
	candidates []string
	want       []string
}

var evalPayeeDecisionCases = map[string][]evalPayeeDecisionRow{
	"en": {
		{"AMZN Mktp US*2K4", []string{"Amazon Marketplace"}, []string{"Amazon", "Ameriprise"}, []string{"Amazon"}},
		{"TIM HORTON'S #0423", []string{"Tim Horton's"}, []string{"Tim Hortons", "Tim's Auto"}, []string{"Tim Hortons"}},
		{"WAL-MART SUPERCENTER 1234", []string{"Walmart Supercenter", "Walmart"}, []string{"Walmart", "Wall Street Deli"}, []string{"Walmart"}},
		{"SHELL OIL 57444", []string{"Shell"}, []string{"Shell", "Shellfish Market"}, []string{"Shell"}},
		{"APPLE.COM/BILL", []string{"Apple"}, []string{"Apple", "Applebee's"}, []string{"Apple"}},
		{"COSTCO GAS #552", []string{"Costco Gas", "Costco"}, []string{"Costco", "Costa Coffee"}, []string{"Costco"}},
		{"NETFLIX.COM", []string{"Netflix"}, []string{"Netflix", "Net Zero"}, []string{"Netflix"}},
		{"SPOTIFY P1A2B3C4", []string{"Spotify"}, []string{"Spotify", "Spotlight Cinema"}, []string{"Spotify"}},
		{"SHELLY'S NAILS", []string{"Shelly's Nails"}, []string{"Shell"}, none},
		{"METRO TRANSIT PASS", []string{"Metro Transit"}, []string{"Metro Supermarket"}, none},
		{"APPLEBEE'S #88", []string{"Applebee's"}, []string{"Apple"}, none},
		{"UBER *EATS", []string{"Uber Eats"}, []string{"Uber"}, []string{"Uber", ""}},
	},
	"ru": {
		{"PYATEROCHKA 1234", []string{"Пятёрочка", "Pyaterochka"}, []string{"Пятёрочка", "Пять звёзд"}, []string{"Пятёрочка"}},
		{"VKUSVILL", []string{"ВкусВилл"}, []string{"ВкусВилл", "Вкусно и точка"}, []string{"ВкусВилл"}},
		{"LUKOIL AZS 77", []string{"Лукойл"}, []string{"Лукойл", "Лук и чеснок"}, []string{"Лукойл"}},
		{"RIGLA", []string{"Ригла"}, []string{"Аптека Ригла", "Рига Тур"}, []string{"Аптека Ригла"}},
		{"SHOKOLADNITSA", []string{"Шоколадница"}, []string{"Шоколадница", "Шоколадный магазин"}, []string{"Шоколадница"}},
		{"YANDEX.PLUS", []string{"Яндекс Плюс"}, []string{"Яндекс Такси", "Яндекс Плюс"}, []string{"Яндекс Плюс"}},
		{"YANDEX*TAXI", []string{"Яндекс Такси", "Yandex Taxi"}, []string{"Яндекс Такси", "Яндекс Плюс"}, []string{"Яндекс Такси"}},
		{"WILDBERRIES", []string{"Wildberries"}, []string{"Wildberries", "Wild Bean Cafe"}, []string{"Wildberries"}},
		{"MAGNIT MM 1234", []string{"Магнит"}, []string{"Магнит", "Магнитогорск Авто"}, []string{"Магнит"}},
		{"МАГНИТ КОСМЕТИК", []string{"Магнит Косметик"}, []string{"Магнит"}, none},
		{"OZON BANK", []string{"Ozon Bank"}, []string{"Ozon"}, none},
		{"AEROEXPRESS", []string{"Аэроэкспресс"}, []string{"Аэрофлот"}, none},
	},
}

// TestAIEval_PayeeDecision measures step 2 on its own: in the suggestion
// area most rows never reach it (exactPayee settles them). A should-be-none
// row passes on no payee; an explicit "none" at or above payeeThreshold is
// logged separately, as nothing consumes it yet.
func TestAIEval_PayeeDecision(t *testing.T) {
	provider := aieval.Provider(t)
	provider.RequireDecisions(t)
	defer provider.Spend(t)
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		area := aieval.NewArea("suggest-payee-decision/" + lang.Code)
		areas = append(areas, area)
		cases := evalPayeeDecisionCases[lang.Code]
		rows := make([]suggestRow, len(cases))
		replies := map[string]suggestReplyRow{}
		candidates := map[string][]model.ImportNamed{}
		names := map[string]string{}
		for i, c := range cases {
			k := strconv.Itoa(i)
			rows[i] = suggestRow{Link: model.ImportTransactionLink{ID: vo.NewId(), ExternalPayee: c.payee}}
			replies[k] = suggestReplyRow{Merchants: c.merchants}
			for _, n := range c.candidates {
				id := vo.NewId().String()
				names[id] = n
				candidates[k] = append(candidates[k], model.ImportNamed{ID: id, Name: n})
			}
		}
		req, keys := buildPayeeDecision(rows, replies, candidates, lang.Code, lang.Timezone)
		answers, err := provider.Decide(evalContext(t), "eval", req)
		if err != nil {
			t.Errorf("%s: %v", lang.Code, err)
			continue
		}
		picks, noneOf, _ := readPayeeAnswers(answers, candidates, keys)
		explicit, shouldBeNone := 0, 0
		for i, c := range cases {
			k := strconv.Itoa(i)
			got := names[picks[k]]
			area.Check(aieval.OneOf(got, c.want), c.payee, aieval.Show(got), aieval.ShowSet(c.want))
			if len(c.want) == 1 && c.want[0] == "" {
				shouldBeNone++
				if noneOf[k] {
					explicit++
				}
			}
		}
		t.Logf("%s: explicit none on %d of %d should-be-none rows", lang.Code, explicit, shouldBeNone)
	}
	aieval.Finish(t, areas...)
}
