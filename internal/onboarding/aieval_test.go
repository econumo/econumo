//go:build aieval

package onboarding

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/icons"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/aieval"
)

// The AI eval suite of the onboarding AI calls: it sends the real decision
// requests to the provider in ECONUMO_AI_DSN, batched per area and language as
// production does, and scores what the production thresholds keep.

type evalAccount struct {
	en, ru, currency string
	savings          bool
}

var evalSavingsCases = []evalAccount{
	{"FHSA", "Накопительный счёт", "CAD", true},
	{"TFSA", "Вклад Сбер", "CAD", true},
	{"RRSP", "ИИС", "CAD", true},
	{"RESP", "Брокерский счёт", "CAD", true},
	{"LIRA", "Копилка", "CAD", true},
	{"HISA", "Т-Банк Накопительный", "CAD", true},
	{"Wealthsimple TFSA", "Подушка безопасности", "CAD", true},
	{"Questrade RRSP", "Вклад ВТБ", "CAD", true},
	{"EQ Bank Savings", "Накопления на отпуск", "CAD", true},
	{"Tangerine Savings", "Инвесткопилка", "CAD", true},
	{"401k", "Долларовый вклад", "USD", true},
	{"Roth IRA", "Пенсионные накопления", "USD", true},
	{"HSA", "Сбережения", "USD", true},
	{"Ally Savings", "Тинькофф Инвестиции", "USD", true},
	{"CD 12-month", "Резервный фонд", "USD", true},
	{"Emergency Fund", "Вклад «Лучший %»", "CAD", true},
	{"Vanguard Brokerage", "БКС Брокер", "USD", true},
	{"Tagesgeld", "Накопительный Альфа", "EUR", true},
	{"Livret A", "Вклад на 6 месяцев", "EUR", true},
	{"Stocks and Shares ISA", "Копилка на машину", "GBP", true},
	{"RBC Chequing", "Сбер Дебетовая", "CAD", false},
	{"Chase Checking", "Тинькофф Black", "USD", false},
	{"Amex Gold", "Кредитная карта", "CAD", false},
	{"Visa Infinite", "Альфа Кредитка", "CAD", false},
	{"Mastercard", "Зарплатная карта ВТБ", "CAD", false},
	{"Cash", "Наличные", "CAD", false},
	{"Line of Credit", "Кредитная линия", "CAD", false},
	{"Mortgage", "Ипотека", "CAD", false},
	{"Car Loan", "Автокредит", "CAD", false},
	{"PayPal", "ЮMoney", "USD", false},
	{"Wallet", "Кошелёк", "CAD", false},
	{"Debit Card", "Карта Мир", "CAD", false},
}

type evalIconCase struct {
	en, ru, kind string // kind: "expense"/"income" for categories, the currency for accounts
	icons        []string
}

var evalCategoryIconCases = []evalIconCase{
	{"Coffee", "Кофе", "expense", []string{"local_cafe", "coffee"}},
	{"Hydro", "Электричество", "expense", []string{"bolt", "power", "electric_bolt", "lightbulb"}},
	{"Groceries", "Продукты", "expense", []string{"local_grocery_store", "shopping_cart", "shopping_basket", "trolley", "store", "shopping_bag", "local_convenience_store", "storefront"}},
	{"Rent", "Аренда", "expense", []string{"home", "apartment", "home_work", "house", "real_estate_agent", "cottage", "villa", "location_city"}},
	{"Restaurants", "Рестораны", "expense", []string{"restaurant", "restaurant_menu", "local_dining", "lunch_dining", "fastfood", "set_meal", "local_pizza", "room_service", "dinner_dining"}},
	{"Gas", "Бензин", "expense", []string{"local_gas_station", "ev_station", "directions_car"}},
	{"Public transit", "Общественный транспорт", "expense", []string{"directions_bus", "train", "subway", "tram", "commute", "airport_shuttle"}},
	{"Taxi", "Такси", "expense", []string{"local_taxi", "directions_car", "commute", "electric_car"}},
	{"Car insurance", "Автострахование", "expense", []string{"directions_car", "security", "health_and_safety", "car_repair", "electric_car", "umbrella", "local_police", "car_crash"}},
	{"Internet", "Интернет", "expense", []string{"wifi", "cloud", "computer"}},
	{"Mobile phone", "Мобильная связь", "expense", []string{"smartphone", "phone_iphone"}},
	{"Streaming", "Онлайн-кинотеатры", "expense", []string{"subscriptions", "movie", "theaters", "videocam", "music_note", "local_activity", "tv", "local_movies"}},
	{"Gym", "Спортзал", "expense", []string{"fitness_center", "sports_gymnastics", "self_improvement", "directions_run", "sports_martial_arts"}},
	{"Pharmacy", "Аптека", "expense", []string{"local_pharmacy", "medication", "medical_services", "medical_information", "local_hospital", "health_and_safety", "emergency"}},
	{"Dentist", "Стоматология", "expense", []string{"dentistry", "medical_services", "local_hospital", "medical_information", "health_and_safety", "emergency", "sentiment_satisfied_alt"}},
	{"Pets", "Домашние животные", "expense", []string{"pets", "cruelty_free"}},
	{"Childcare", "Детский сад", "expense", []string{"child_care", "child_friendly", "bedroom_baby", "crib", "toys", "school", "stroller", "family_restroom"}},
	{"Tuition", "Обучение", "expense", []string{"school", "menu_book", "book", "science"}},
	{"Clothing", "Одежда", "expense", []string{"checkroom", "shopping_bag", "local_mall", "store"}},
	{"Travel", "Путешествия", "expense", []string{"flight", "flight_takeoff", "luggage", "airplane_ticket", "local_airport", "beach_access", "hotel", "backpack", "explore", "map", "nights_stay"}},
	{"Gifts", "Подарки", "expense", []string{"redeem", "celebration", "volunteer_activism", "cake", "loyalty", "local_florist", "favorite", "star", "card_giftcard"}},
	{"Charity", "Благотворительность", "expense", []string{"volunteer_activism", "favorite", "front_hand", "church", "loyalty", "support"}},
	{"Alcohol", "Алкоголь", "expense", []string{"wine_bar", "local_bar", "local_drink", "nightlife", "liquor"}},
	{"Haircut", "Парикмахерская", "expense", []string{"content_cut", "spa", "face", "self_improvement"}},
	{"Books", "Книги", "expense", []string{"menu_book", "book", "newspaper"}},
	{"Home improvement", "Ремонт", "expense", []string{"handyman", "construction", "home_repair_service", "tools_power_drill", "carpenter", "imagesearch_roller", "house", "home_work", "chair", "plumbing", "electrical_services"}},
	{"Parking", "Парковка", "expense", []string{"local_parking", "directions_car"}},
	{"Bank fees", "Банковские комиссии", "expense", []string{"account_balance", "receipt", "receipt_long", "paid", "payments", "credit_score", "currency_exchange", "atm", "request_quote"}},
	{"Video games", "Видеоигры", "expense", []string{"sports_esports", "smart_toy", "toys"}},
	{"Water", "Водоснабжение", "expense", []string{"water_drop", "water", "local_drink"}},
	{"Salary", "Зарплата", "income", []string{"payments", "paid", "account_balance_wallet", "wallet", "account_balance", "work", "monetization_on", "attach_money"}},
	{"Interest", "Проценты по вкладам", "income", []string{"trending_up", "savings", "account_balance", "paid", "payments", "currency_exchange", "account_balance_wallet", "show_chart", "monetization_on"}},
	{"Freelance", "Фриланс", "income", []string{"computer", "desktop_mac", "desktop_windows", "payments", "paid", "engineering", "account_balance_wallet", "work", "monetization_on", "attach_money"}},
}

var evalAccountIconCases = []evalIconCase{
	{"Visa Infinite", "Кредитная карта Альфа", "CAD", []string{"credit_card", "credit_score", "payments", "account_balance_wallet", "contactless"}},
	{"Debit Card", "Тинькофф Black", "CAD", []string{"credit_card", "account_balance", "account_balance_wallet", "payments", "wallet", "paid", "contactless", "local_atm"}},
	{"RBC Chequing", "Сбер Дебетовая", "CAD", []string{"account_balance", "credit_card", "account_balance_wallet", "payments", "wallet", "paid"}},
	{"Wealthsimple TFSA", "ИИС", "CAD", []string{"savings", "trending_up", "bar_chart", "account_balance", "account_balance_wallet", "wallet", "currency_exchange", "paid", "show_chart", "pie_chart"}},
	{"Cash", "Наличные", "CAD", []string{"wallet", "payments", "account_balance_wallet", "paid", "local_atm", "attach_money"}},
	{"Savings Account", "Накопительный счёт", "CAD", []string{"savings", "account_balance", "trending_up", "wallet", "account_balance_wallet", "paid", "payments"}},
	{"Brokerage", "Брокерский счёт", "USD", []string{"trending_up", "bar_chart", "savings", "account_balance", "account_balance_wallet", "wallet", "currency_exchange", "paid", "show_chart", "pie_chart"}},
	{"Bitcoin Wallet", "Криптокошелёк", "USD", []string{"currency_bitcoin", "wallet", "account_balance_wallet", "currency_exchange", "paid"}},
	{"PayPal", "ЮMoney", "USD", []string{"account_balance_wallet", "wallet", "payments", "paid", "smartphone", "credit_card", "account_balance", "currency_exchange", "qr_code", "phone_iphone", "send_money"}},
	{"Mortgage", "Ипотека", "CAD", []string{"home", "house", "apartment", "real_estate_agent", "account_balance", "cottage", "villa", "home_work", "credit_score", "payments"}},
	{"Car Loan", "Автокредит", "CAD", []string{"directions_car", "credit_score", "account_balance", "electric_car", "payments", "paid"}},
	{"Euro Account", "Евровый счёт", "EUR", []string{"euro", "euro_symbol", "account_balance", "currency_exchange", "paid", "payments", "wallet", "account_balance_wallet"}},
	{"Emergency Fund", "Подушка безопасности", "CAD", []string{"savings", "health_and_safety", "security", "emergency", "account_balance", "umbrella", "lock", "support", "wallet", "account_balance_wallet", "paid"}},
	{"Line of Credit", "Кредитная линия", "CAD", []string{"credit_score", "credit_card", "account_balance", "payments", "paid", "account_balance_wallet", "currency_exchange"}},
	{"RESP", "Копилка для детей", "CAD", []string{"savings", "child_care", "child_friendly", "school", "account_balance", "toys", "bedroom_baby"}},
	{"Mastercard", "Карта Мир", "CAD", []string{"credit_card", "credit_score", "payments", "account_balance_wallet", "account_balance", "contactless"}},
}

var evalEnvelopeIconCases = []evalIconCase{
	{"Food", "Еда", "", []string{"restaurant", "local_grocery_store", "shopping_cart", "lunch_dining", "local_dining", "restaurant_menu", "dinner_dining", "set_meal", "fastfood", "shopping_basket", "egg", "kitchen"}},
	{"Housing", "Жильё", "", []string{"home", "house", "apartment", "home_work", "cottage", "villa", "real_estate_agent", "location_city"}},
	{"Transport", "Транспорт", "", []string{"directions_car", "directions_bus", "commute", "train", "subway", "tram", "local_taxi", "electric_car", "airport_shuttle", "local_gas_station"}},
	{"Fun", "Развлечения", "", []string{"celebration", "local_activity", "sports_esports", "theaters", "theater_comedy", "movie", "nightlife", "music_note", "sentiment_very_satisfied", "sentiment_satisfied_alt", "local_movies"}},
	{"Kids", "Дети", "", []string{"child_care", "child_friendly", "toys", "bedroom_baby", "stroller", "crib", "family_restroom", "school"}},
	{"Health", "Здоровье", "", []string{"medical_services", "local_hospital", "health_and_safety", "local_pharmacy", "medication", "favorite", "medical_information", "emergency", "spa", "self_improvement"}},
	{"Bills", "Счета", "", []string{"receipt", "receipt_long", "request_quote", "payments", "paid", "bolt", "account_balance", "credit_card", "calendar_month"}},
	{"Travel", "Путешествия", "", []string{"flight", "flight_takeoff", "luggage", "airplane_ticket", "local_airport", "beach_access", "hotel", "backpack", "explore", "map", "nights_stay"}},
	{"Pets", "Питомцы", "", []string{"pets", "cruelty_free"}},
	{"Savings goals", "Цели накоплений", "", []string{"savings", "flag", "emoji_events", "trending_up", "account_balance", "star", "paid", "account_balance_wallet"}},
	{"Shopping", "Покупки", "", []string{"shopping_bag", "shopping_cart", "local_mall", "store", "storefront", "checkroom", "shopping_basket"}},
	{"Education", "Образование", "", []string{"school", "menu_book", "book", "science"}},
}

func (c evalIconCase) name(lang string) string {
	if lang == "ru" {
		return c.ru
	}
	return c.en
}

func TestAIEval_FixturesUseCatalogueIcons(t *testing.T) {
	for _, set := range [][]evalIconCase{evalCategoryIconCases, evalAccountIconCases, evalEnvelopeIconCases} {
		for _, c := range set {
			for _, icon := range c.icons {
				if !iconSet[icon] {
					t.Errorf("%s: %q is not in icons/icons.json", c.en, icon)
				}
			}
		}
	}
}

var evalUser = vo.MustParseId("019a0000-0000-7000-8000-00000000e001")

type evalAccounts struct{ rows []model.OnboardingAccount }

func (f evalAccounts) AccountsByIDs(context.Context, []vo.Id) ([]model.OnboardingAccount, error) {
	return f.rows, nil
}

type evalBudgets struct{ picked []vo.Id }

func (f *evalBudgets) MarkSavingsMembers(_ context.Context, _, _ vo.Id, ids []vo.Id) error {
	f.picked = append(f.picked, ids...)
	return nil
}

// evalIcons records the icons the review writes; an item it leaves alone
// keeps its old icon.
type evalIcons struct {
	mu  sync.Mutex
	set map[string]string
}

func (f *evalIcons) record(id vo.Id, to string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set[strings.ToLower(id.String())] = to
}

type evalCategorySteps struct {
	CategorySteps
	*evalIcons
	rows []model.CategoryResult
}

func (f evalCategorySteps) OwnCategories(context.Context, vo.Id) ([]model.CategoryResult, error) {
	return f.rows, nil
}

func (f evalCategorySteps) ReplaceIcon(_ context.Context, _, id vo.Id, _, to string) (bool, error) {
	f.record(id, to)
	return true, nil
}

type evalAccountSteps struct {
	AccountSteps
	*evalIcons
	rows []model.OnboardingAccount
}

func (f evalAccountSteps) OwnLiveAccounts(context.Context, vo.Id) ([]model.OnboardingAccount, error) {
	return f.rows, nil
}

func (f evalAccountSteps) ReplaceIcon(_ context.Context, _, id vo.Id, _, to string) (bool, error) {
	f.record(id, to)
	return true, nil
}

// evalCurrency moves the Canadian cases to roubles for the Russian run.
func evalCurrency(lang, currency string) string {
	if lang == "ru" && currency == "CAD" {
		return "RUB"
	}
	return currency
}

func evalContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func TestAIEval_Savings(t *testing.T) {
	provider := aieval.Provider(t)
	provider.RequireDecisions(t)
	defer provider.Spend(t)
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		area := aieval.NewArea("savings/" + lang.Code)
		areas = append(areas, area)
		var rows []model.OnboardingAccount
		byID := map[string]evalAccount{}
		ids := []vo.Id{}
		for _, c := range evalSavingsCases {
			id := vo.NewId()
			name := c.en
			if lang.Code == "ru" {
				name = c.ru
			}
			rows = append(rows, model.OnboardingAccount{ID: id.String(), OwnerID: evalUser.String(), Name: name, CurrencyCode: evalCurrency(lang.Code, c.currency)})
			byID[id.String()] = c
			ids = append(ids, id)
		}
		budgets := &evalBudgets{}
		svc := &Service{accounts: evalAccounts{rows}, budgets: budgets, decider: provider}
		if err := svc.classify(evalContext(t), evalUser, vo.NewId(), ids, promptFacts{Language: lang.Code, Timezone: lang.Timezone}); err != nil {
			t.Errorf("%s: %v", area.Name, err)
			continue
		}
		picked := map[string]bool{}
		for _, id := range budgets.picked {
			picked[id.String()] = true
		}
		for _, r := range rows {
			want := byID[r.ID].savings
			area.Check(picked[r.ID] == want, r.Name, yesNo(picked[r.ID]), yesNo(want))
		}
	}
	aieval.Finish(t, areas...)
}

func yesNo(b bool) string {
	if b {
		return "savings"
	}
	return "everyday"
}

// The category and account icon areas score each item's own top pick, as
// pickedIcon reads it, without the review's distinct assignment.
func TestAIEval_CategoryIcons(t *testing.T) {
	evalTopPicks(t, "category-icons", model.SuggestIconCategory, evalCategoryIconCases)
}

func TestAIEval_AccountIcons(t *testing.T) {
	evalTopPicks(t, "account-icons", model.SuggestIconAccount, evalAccountIconCases)
}

func TestAIEval_EnvelopeIcons(t *testing.T) {
	evalTopPicks(t, "envelope-icons", model.SuggestIconEnvelope, evalEnvelopeIconCases)
}

func evalIconItems(lang, kind string, cases []evalIconCase) []iconItem {
	items := make([]iconItem, 0, len(cases))
	for i, c := range cases {
		switch kind {
		case model.SuggestIconCategory:
			items = append(items, iconItem{Key: "c" + strconv.Itoa(i+1), Name: c.name(lang), Type: c.kind})
		case model.SuggestIconEnvelope:
			items = append(items, iconItem{Key: "e" + strconv.Itoa(i+1), Name: c.name(lang)})
		default:
			items = append(items, iconItem{Key: "a" + strconv.Itoa(i+1), Name: c.name(lang), Currency: evalCurrency(lang, c.kind)})
		}
	}
	return items
}

func evalTopPicks(t *testing.T, name, kind string, cases []evalIconCase) {
	provider := aieval.Provider(t)
	provider.RequireDecisions(t)
	defer provider.Spend(t)
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		area := aieval.NewArea(name + "/" + lang.Code)
		areas = append(areas, area)
		svc := &Service{decider: provider}
		items := evalIconItems(lang.Code, kind, cases)
		answers, err := svc.askIcons(evalContext(t), evalUser, promptFacts{Language: lang.Code, Timezone: lang.Timezone}, items, kind)
		if err != nil {
			t.Errorf("%s: %v", area.Name, err)
			continue
		}
		for i, it := range items {
			got := pickedIcon(answers[it.Key])
			if got == "" {
				got = icons.Placeholder
			}
			want := cases[i].icons
			area.Check(aieval.OneOf(got, want), it.Name, aieval.Show(got), aieval.ShowSet(want))
		}
	}
	aieval.Finish(t, areas...)
}

var evalDistinctCategoryCases = []evalIconCase{
	{"Groceries", "Продукты", "expense", []string{"local_grocery_store", "shopping_cart", "shopping_basket", "store", "egg", "local_convenience_store", "storefront", "kitchen"}},
	{"Supermarket", "Супермаркет", "expense", []string{"local_grocery_store", "shopping_cart", "shopping_basket", "store", "storefront", "local_convenience_store", "local_mall", "shopping_bag"}},
	{"Restaurants", "Рестораны", "expense", []string{"restaurant", "restaurant_menu", "local_dining", "dinner_dining", "set_meal", "room_service", "lunch_dining"}},
	{"Cafe", "Кафе", "expense", []string{"local_cafe", "coffee", "bakery_dining", "restaurant", "local_dining", "restaurant_menu", "set_meal", "lunch_dining"}},
	{"Coffee", "Кофе", "expense", []string{"local_cafe", "coffee"}},
	{"Takeout", "Еда навынос", "expense", []string{"fastfood", "local_pizza", "lunch_dining", "local_shipping", "set_meal", "restaurant", "local_dining"}},
}

// The distinct-icons areas run the whole import review over categories that
// compete for the same icons and score what it writes: a category scores when
// its icon is one it accepts and no other category of the area got it (the
// placeholder is a miss). Accounts may share icons, so they have no such area.
func TestAIEval_DistinctIcons(t *testing.T) {
	provider := aieval.Provider(t)
	provider.RequireDecisions(t)
	defer provider.Spend(t)
	var areas []*aieval.Area
	for _, lang := range aieval.Languages {
		area := aieval.NewArea("distinct-category-icons/" + lang.Code)
		areas = append(areas, area)
		cases := evalDistinctCategoryCases
		cats := evalCategorySteps{evalIcons: &evalIcons{set: map[string]string{}}}
		only := map[string]bool{}
		ids := make([]string, len(cases))
		for i, c := range cases {
			ids[i] = strings.ToLower(vo.NewId().String())
			only[ids[i]] = true
			cats.rows = append(cats.rows, model.CategoryResult{Id: ids[i], Name: c.name(lang.Code), Type: c.kind, Icon: model.ImportCategoryIcon})
		}
		svc := &Service{decider: provider, steps: Steps{Categories: cats}}
		if err := svc.reviewCategoryIcons(evalContext(t), evalUser, promptFacts{Language: lang.Code, Timezone: lang.Timezone}, only); err != nil {
			t.Errorf("%s: %v", area.Name, err)
			continue
		}
		given := map[string]int{}
		for _, icon := range cats.set {
			given[icon]++
		}
		for i, c := range cases {
			got, ok := cats.set[ids[i]]
			if !ok {
				got = icons.Placeholder
			}
			area.Check(aieval.OneOf(got, c.icons) && given[got] == 1, c.name(lang.Code), aieval.Show(got), aieval.ShowSet(c.icons))
		}
	}
	aieval.Finish(t, areas...)
}

func TestAIEval_DistinctFixturesUseCatalogueIcons(t *testing.T) {
	for _, c := range evalDistinctCategoryCases {
		for _, icon := range c.icons {
			if !iconSet[icon] {
				t.Errorf("%s: %q is not an AI icon", c.en, icon)
			}
		}
	}
}
