package imports

import (
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/prompts"
)

const (
	maxPayeeCandidates = 5
	maxMerchantNames   = 4
	// the payee feature's name length, so a suggested new payee can be created
	minPayeeName = 3
	maxPayeeName = 64
)

type suggestRow struct {
	Link     model.ImportTransactionLink
	Type     model.TransactionType
	Currency string
	Account  string
	Missing  missingFields
}

type missingFields struct{ Category, Payee bool }

func (m missingFields) filledBy(o model.ImportSuggestion) bool {
	return (m.Category && o.CategoryID != nil) || (m.Payee && (o.PayeeID != nil || o.PayeeName != nil))
}

// covers: every field m lacks is set.
func (set missingFields) covers(m missingFields) bool {
	return (!m.Category || set.Category) && (!m.Payee || set.Payee)
}

// coveredBy is whether an open suggestion takes the row before the AI call.
// With whole (assignment on) it must fill every field the row lacks: a row it
// would leave half done goes to the AI, which may find the rest.
func (m missingFields) coveredBy(o model.ImportSuggestion, whole bool) bool {
	if !whole {
		return m.filledBy(o)
	}
	return m.filledBy(o) && (!m.Category || o.CategoryID != nil) && (!m.Payee || o.PayeeID != nil || o.PayeeName != nil)
}

type suggestVocabulary struct {
	Categories []model.ImportNamed
	Payees     []model.ImportNamed
	income     map[vo.Id]bool
	active     map[vo.Id]bool
	// names covers archived payees too: a new-payee name equal to one of
	// those gets no payee.
	names payeeNames
}

type validSuggestion struct {
	Row        suggestRow
	MatchField string
	MatchText  string
	CategoryID *vo.Id
	PayeeID    *vo.Id
	// PayeeName is a payee to create for a well-known merchant the owner has
	// no payee for; set only when PayeeID is nil.
	PayeeName string
	// WellKnown is the AI's word that MerchantName is a major chain or brand.
	WellKnown    bool
	MerchantName string
}

// payeeNames finds the owner's payee for a new-payee name, both compared as
// similarityText normalizes them, so "WHOLE FOODS" reuses "Whole Foods".
type payeeNames struct {
	active   map[string]vo.Id
	archived map[string]bool
	// keys is every payee's normalized name, by id
	keys map[vo.Id]string
}

func newPayeeNames(payees []model.ImportNamed) payeeNames {
	n := payeeNames{active: map[string]vo.Id{}, archived: map[string]bool{}, keys: map[vo.Id]string{}}
	for _, p := range payees {
		key := similarityText(p.Name)
		if key == "" {
			continue
		}
		if id, err := vo.ParseId(p.ID); err == nil {
			n.keys[id] = key
		}
		if p.Archived {
			n.archived[key] = true
			continue
		}
		if id, err := vo.ParseId(p.ID); err == nil {
			if _, seen := n.active[key]; !seen {
				n.active[key] = id
			}
		}
	}
	return n
}

// resolve answers the active payee of that name; with only an archived one,
// neither an id nor a new name (the user archived it on purpose); with none,
// isNew.
func (n payeeNames) resolve(name string) (id *vo.Id, isNew bool) {
	key := similarityText(name)
	if key == "" {
		return nil, false
	}
	if found, ok := n.active[key]; ok {
		return &found, false
	}
	return nil, !n.archived[key]
}

// resolveName turns a suggestion's new-payee name into the payee that now
// carries it (created by an assignment or by hand), or drops it when only an
// archived payee does.
func (n payeeNames) resolveName(o *model.ImportSuggestion) {
	if o.PayeeID != nil || o.PayeeName == nil {
		return
	}
	id, isNew := n.resolve(*o.PayeeName)
	if id != nil || !isNew {
		o.PayeeID, o.PayeeName = id, nil
	}
}

// newPayeeName is the payee a row the AI found none for may get: the first
// merchant name of a well-known brand, when the payee feature would take it.
func newPayeeName(s validSuggestion) string {
	if !s.Row.Missing.Payee || s.PayeeID != nil || !s.WellKnown {
		return ""
	}
	if n := len([]rune(s.MerchantName)); n < minPayeeName || n > maxPayeeName {
		return ""
	}
	return s.MerchantName
}

// suggestReplyRow is step 1's answer for a row. CategoryID is the id
// CategoryKey stands for (resolveCategories); PayeeID is filled from step 1's
// exact payee or step 2's decision, never read from step 1's reply. A null
// field reads as empty.
type suggestReplyRow struct {
	Key         string   `json:"key"`
	MatchText   string   `json:"matchText"`
	Merchants   []string `json:"merchants"`
	CategoryKey string   `json:"categoryKey"`
	WellKnown   bool     `json:"wellKnown"`
	CategoryID  string   `json:"-"`
	PayeeID     string   `json:"-"`
	// NoNewPayee: the row had payee candidates and step 2 did not answer
	// "none" for it at or above payeeThreshold (no decision model, a failure,
	// a low confidence, a refusal or a pick it cannot use), so the owner may
	// well have this merchant's payee.
	NoNewPayee bool `json:"-"`
}

func newSuggestVocabulary(categories, payees []model.ImportNamed) suggestVocabulary {
	v := suggestVocabulary{Categories: categories, income: map[vo.Id]bool{}, active: map[vo.Id]bool{}}
	for _, c := range categories {
		id, err := vo.ParseId(c.ID)
		if err != nil {
			continue
		}
		v.active[id] = true
		if c.Income {
			v.income[id] = true
		}
	}
	for _, p := range payees {
		if id, err := vo.ParseId(p.ID); err == nil {
			v.active[id] = true
		}
	}
	v.Payees = payees
	v.names = newPayeeNames(payees)
	return v
}

// liveOpen drops the fields of open suggestions whose category or payee the
// owner has since archived or deleted, and the suggestions left with none:
// the list read hides such a suggestion, so rows joined to it would be lost.
// A new-payee name reads as the payee that carries it by now.
func (v suggestVocabulary) liveOpen(open []model.ImportSuggestion) []model.ImportSuggestion {
	out := make([]model.ImportSuggestion, 0, len(open))
	for _, o := range open {
		if o.CategoryID != nil && !v.active[*o.CategoryID] {
			o.CategoryID = nil
		}
		if o.PayeeID != nil && !v.active[*o.PayeeID] {
			o.PayeeID = nil
		}
		v.names.resolveName(&o)
		if o.CategoryID != nil || o.PayeeID != nil || o.PayeeName != nil {
			out = append(out, o)
		}
	}
	return out
}

func (v suggestVocabulary) hasCategory(id string) (vo.Id, bool) {
	for _, c := range v.Categories {
		if c.ID == id {
			parsed, err := vo.ParseId(id)
			return parsed, err == nil
		}
	}
	return vo.Id{}, false
}

func (v suggestVocabulary) hasPayee(id string) (vo.Id, bool) {
	for _, p := range v.Payees {
		if p.ID == id {
			parsed, err := vo.ParseId(id)
			return parsed, err == nil
		}
	}
	return vo.Id{}, false
}

// buildSuggestPrompt is step 1 for the rows of one type (keys are the rows'
// indexes in rows): the categories of that type under short keys (c1, c2,
// ...), no payees. A row carries only the bank's payee text, its type, account
// name and currency: never an amount, a date or the description.
func buildSuggestPrompt(rows []suggestRow, income bool, v suggestVocabulary, language, timezone string) (system, user string, keys *ai.Keys) {
	type named struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	type promptRow struct {
		Key      string `json:"key"`
		Payee    string `json:"payee"`
		Currency string `json:"currency"`
		Type     string `json:"type"`
		Account  string `json:"account"`
	}
	payload := struct {
		Language   string      `json:"language"`
		Timezone   string      `json:"timezone"`
		Categories []named     `json:"categories"`
		Rows       []promptRow `json:"rows"`
	}{Language: language, Timezone: timezone, Categories: []named{}, Rows: []promptRow{}}
	keys = ai.NewKeys("c")
	for _, c := range v.Categories {
		if c.Income == income {
			payload.Categories = append(payload.Categories, named{Key: keys.Key(c.ID), Name: c.Name})
		}
	}
	for i, r := range rows {
		if r.Type.IsIncome() != income {
			continue
		}
		payload.Rows = append(payload.Rows, promptRow{
			Key: strconv.Itoa(i), Payee: aiPayee(r.Link), Currency: r.Currency, Type: r.Type.Alias(), Account: r.Account,
		})
	}
	b, _ := json.Marshal(payload)
	return prompts.Suggest, string(b), keys
}

// resolveCategories maps step 1's category keys back to the ids they stand
// for; a key the request never issued is dropped and counted.
func resolveCategories(rows map[string]suggestReplyRow, keys *ai.Keys) (unknown int) {
	for k, r := range rows {
		if r.CategoryKey == "" {
			continue
		}
		if id, ok := keys.ID(r.CategoryKey); ok {
			r.CategoryID = id
		} else {
			unknown++
		}
		rows[k] = r
	}
	return unknown
}

// replyJSON is the reply from its first "{" to its last "}": providers often
// wrap the JSON in a code fence or a sentence.
func replyJSON(reply string) []byte {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return []byte(reply)
	}
	return []byte(reply[start : end+1])
}

// replyError marks a reply that is not the expected JSON, so a log tells it
// from a provider failure.
type replyError struct{}

func (replyError) Error() string { return "unusable AI reply" }

// parseSuggestReply keys the rows by their key; a repeated key keeps its
// first row.
func parseSuggestReply(reply string) (map[string]suggestReplyRow, error) {
	var out struct {
		Rows []suggestReplyRow `json:"rows"`
	}
	if err := json.Unmarshal(replyJSON(reply), &out); err != nil || out.Rows == nil {
		return nil, replyError{}
	}
	rows := make(map[string]suggestReplyRow, len(out.Rows))
	for _, r := range out.Rows {
		k := strings.TrimSpace(r.Key)
		if _, seen := rows[k]; seen || k == "" {
			continue
		}
		r.Key, r.CategoryID, r.PayeeID = k, "", ""
		r.Merchants = cleanMerchants(r.Merchants)
		rows[k] = r
	}
	return rows, nil
}

// cleanMerchants trims the names, drops blanks and repeats, and keeps at most
// maxMerchantNames: the schema cannot cap the list itself.
func cleanMerchants(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		out = append(out, n)
		if len(out) == maxMerchantNames {
			break
		}
	}
	return out
}

// payeeThreshold is the lowest confidence a payee answer counts at, for a
// candidate and for "none" alike.
const payeeThreshold = 0.5

const payeeNone = "none"

type payeeState struct {
	Language string `json:"language"`
	Timezone string `json:"timezone"`
}

// buildPayeeDecision is step 2: one choice per row with candidates, over that
// row's own candidates under short keys (p1, p2, ...) unique within the
// request, so a payee that is a candidate of two rows has one key, plus
// "none". The instruction carries the row's payee text and step 1's merchant
// names.
func buildPayeeDecision(rows []suggestRow, replies map[string]suggestReplyRow, candidates map[string][]model.ImportNamed, language, timezone string) (ai.DecisionRequest, *ai.Keys) {
	keys := ai.NewKeys("p")
	questions := map[string]ai.Question{}
	for i, r := range rows {
		k := strconv.Itoa(i)
		list := candidates[k]
		if len(list) == 0 {
			continue
		}
		criteria := make(map[string]string, len(list)+1)
		for _, c := range list {
			criteria[keys.Key(c.ID)] = c.Name
		}
		criteria[payeeNone] = "none of these is the same merchant"
		payee := strconv.Quote(aiPayee(r.Link))
		merchants := make([]string, 0, len(replies[k].Merchants))
		for _, m := range replies[k].Merchants {
			merchants = append(merchants, strconv.Quote(m))
		}
		if len(merchants) == 0 {
			merchants = []string{payee}
		}
		questions[k] = ai.Question{
			Type:         ai.QuestionChoice,
			Instructions: strings.NewReplacer("{{payee}}", payee, "{{merchants}}", strings.Join(merchants, ", ")).Replace(prompts.Payee),
			Criteria:     criteria,
		}
	}
	return ai.DecisionRequest{State: payeeState{Language: language, Timezone: timezone}, Questions: questions}, keys
}

// readPayeeAnswers reads step 2's answers for the rows it asked about: picks
// holds a row's candidate chosen at or above payeeThreshold, noneOf the rows
// answered "none" at or above it. Anything else (a refusal, another type, a
// lower confidence, a missing answer) is no answer: the row is in neither. A
// row or payee key the request never issued for that row is counted.
func readPayeeAnswers(answers map[string]ai.Answer, candidates map[string][]model.ImportNamed, keys *ai.Keys) (picks map[string]string, noneOf map[string]bool, unknown int) {
	picks, noneOf = map[string]string{}, map[string]bool{}
	for k, a := range answers {
		list, asked := candidates[k]
		if !asked {
			unknown++
			continue
		}
		if a.Type != ai.QuestionChoice || a.Confidence < payeeThreshold {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(a.Choice), payeeNone) {
			noneOf[k] = true
			continue
		}
		id, ok := keys.ID(a.Choice)
		if ok && !slices.ContainsFunc(list, func(c model.ImportNamed) bool { return c.ID == id }) {
			ok = false
		}
		if !ok {
			unknown++
			continue
		}
		picks[k] = id
	}
	return picks, noneOf, unknown
}

// similarityQueries normalizes the merchant names and the match text, the
// names payees are compared with; blanks and repeats are dropped.
func similarityQueries(merchants []string, matchText string) []string {
	var queries []string
	for _, q := range append(slices.Clone(merchants), matchText) {
		if q = similarityText(q); q != "" && !slices.Contains(queries, q) {
			queries = append(queries, q)
		}
	}
	return queries
}

// exactPayee is the one payee whose name equals the first (most common)
// merchant name or the match text (as payeeCandidates normalizes them): a
// clear match needs no second request. A later merchant name can be a parent
// brand ("Yandex" for YANDEX*TAXI), so a payee equal only to one of those goes
// to the AI as a candidate. Two equal names are ambiguous and go there too.
func exactPayee(merchants []string, matchText string, payees []model.ImportNamed) (string, bool) {
	queries := similarityQueries(merchants[:min(len(merchants), 1)], matchText)
	id, n := "", 0
	for _, p := range payees {
		if name := similarityText(p.Name); slices.Contains(queries, name) {
			id, n = p.ID, n+1
		}
	}
	return id, n == 1
}

// payeeCandidates ranks the payees by how alike their names are to any of the
// merchant names or the match text (each payee by its best score): equal, one
// containing the other, a small edit distance, then a shared word of three
// letters or more. The AI only sees what this keeps, so it never needs the
// whole payee list.
func payeeCandidates(merchants []string, matchText string, payees []model.ImportNamed) []model.ImportNamed {
	queries := similarityQueries(merchants, matchText)
	type scored struct {
		p     model.ImportNamed
		score float64
	}
	var hits []scored
	for _, p := range payees {
		name := similarityText(p.Name)
		best := 0.0
		for _, q := range queries {
			if sc := nameSimilarity(q, name); sc > best {
				best = sc
			}
		}
		if best > 0 {
			hits = append(hits, scored{p, best})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := []model.ImportNamed{}
	for i := 0; i < len(hits) && i < maxPayeeCandidates; i++ {
		out = append(out, hits[i].p)
	}
	return out
}

func nameSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 4
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	if alnumCount(short) >= 3 && strings.Contains(long, short) {
		return 3
	}
	if r := editRatio(a, b); r >= 0.8 {
		return 2 + r - 0.8
	}
	words := map[string]bool{}
	for _, w := range strings.Fields(a) {
		if letterCount(w) >= 3 {
			words[w] = true
		}
	}
	for _, w := range strings.Fields(b) {
		if words[w] {
			return 1
		}
	}
	return 0
}

// similarityText lowercases, drops apostrophes ("Joe's" reads as "joes") and
// turns every other non-alphanumeric rune into a space.
func similarityText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(NormalizeText(s)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '\'' || r == '\u2019':
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func letterCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// editRatio is 1 - Levenshtein distance / the longer length, in runes. Names
// whose lengths alone rule out 0.8, or longer than 64 runes, score 0 without
// the quadratic work.
func editRatio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la > lb {
		ra, rb, la, lb = rb, ra, lb, la
	}
	if lb == 0 || lb > 64 || float64(la)/float64(lb) < 0.8 {
		return 0
	}
	prev := make([]int, la+1)
	cur := make([]int, la+1)
	for i := range prev {
		prev[i] = i
	}
	for j := 1; j <= lb; j++ {
		cur[0] = j
		for i := 1; i <= la; i++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[i] = min(prev[i]+1, cur[i-1]+1, prev[i-1]+cost)
		}
		prev, cur = cur, prev
	}
	return 1 - float64(prev[la])/float64(lb)
}

// aiPayee is the row text the AI may see: the bank's payee, unless it is a
// copy of the description (SimpleFIN fills an empty payee with the memo, cut
// to 255 characters), which never goes to the AI. "" means the row has none.
func aiPayee(link model.ImportTransactionLink) string {
	payee, description := strings.TrimSpace(link.ExternalPayee), strings.TrimSpace(link.ExternalDescription)
	if payee == "" {
		return ""
	}
	if description != "" {
		np, nd := strings.ToLower(NormalizeText(payee)), strings.ToLower(NormalizeText(description))
		if np == nd || (len([]rune(payee)) >= 255 && strings.HasPrefix(nd, np)) {
			return ""
		}
	}
	return link.ExternalPayee
}

// matchTextIn checks an AI match text against the row's payee text, the only
// row text the AI is ever shown.
func matchTextIn(link model.ImportTransactionLink, raw string) (field, normalized string, ok bool) {
	field, text := model.ImportRuleMatchFieldExternalPayee, aiPayee(link)
	if text == "" {
		return "", "", false
	}
	normalized = NormalizeText(raw)
	// A text with under three letters or digits ("SQ *") would let openFor's
	// reuse swallow unrelated rows.
	if alnumCount(normalized) < 3 || !strings.Contains(strings.ToLower(NormalizeText(text)), strings.ToLower(normalized)) {
		return "", "", false
	}
	return field, normalized, true
}

func alnumCount(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

func validateReply(rows []suggestRow, reply map[string]suggestReplyRow, v suggestVocabulary) []validSuggestion {
	var out []validSuggestion
	for i, row := range rows {
		r, found := reply[strconv.Itoa(i)]
		if !found {
			continue
		}
		field, text, ok := matchTextIn(row.Link, r.MatchText)
		if !ok {
			continue
		}
		s := validSuggestion{Row: row, MatchField: field, MatchText: text, WellKnown: r.WellKnown}
		if len(r.Merchants) > 0 {
			s.MerchantName = strings.TrimSpace(r.Merchants[0])
		}
		if row.Missing.Category && r.CategoryID != "" {
			if id, ok := v.hasCategory(r.CategoryID); ok && categoryFits(id, v.income, row.Type) {
				s.CategoryID = &id
			}
		}
		if row.Missing.Payee && r.PayeeID != "" {
			if id, ok := v.hasPayee(r.PayeeID); ok {
				s.PayeeID = &id
			}
		}
		if name := newPayeeName(s); name != "" {
			id, isNew := v.names.resolve(name)
			if id != nil {
				s.PayeeID = id
			} else if isNew && !r.NoNewPayee {
				s.PayeeName = name
			}
		}
		if s.CategoryID == nil && s.PayeeID == nil && s.PayeeName == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func idPtrKey(id *vo.Id) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func groupRows(valid []validSuggestion) []model.ImportSuggestion {
	groups, _ := groupRowsMissing(valid, nil)
	return groups
}

// groupRowsMissing also returns, parallel to each group's LinkIDs, which
// fields each row lacks, so mergeIntoOpen joins a row only to a suggestion
// that fills one of them. agrees (when given) is whether a group agrees with
// what a row carries now: a row it disagrees with (its own assigned category,
// a rule's) would be hidden by the list, so it goes round again under its own
// classification.
func groupRowsMissing(valid []validSuggestion, agrees func(link vo.Id, o model.ImportSuggestion) bool) ([]model.ImportSuggestion, [][]missingFields) {
	type bucket struct {
		field, text string
		rows        []validSuggestion
	}
	var order []string
	buckets := map[string]*bucket{}
	for _, s := range valid {
		text := strings.ToLower(s.MatchText)
		k := s.MatchField + "\x00" + text + "\x00" + strconv.FormatBool(s.Row.Type.IsIncome())
		b, ok := buckets[k]
		if !ok {
			b = &bucket{field: s.MatchField, text: s.MatchText}
			buckets[k] = b
			order = append(order, k)
		}
		b.rows = append(b.rows, s)
	}
	var out []model.ImportSuggestion
	var missing [][]missingFields
	for _, k := range order {
		b := buckets[k]
		// The classification of the most rows (ties: the newest row) takes the
		// rows it fills a field of; the others go round again under their own,
		// so no suggestion lists a row it would leave unchanged.
		for rows := b.rows; len(rows) > 0; {
			best := majority(rows)
			sug := model.ImportSuggestion{
				ID: vo.NewId(), MatchField: b.field, MatchText: b.text,
				CategoryID: best.CategoryID, PayeeID: best.PayeeID, Type: rows[0].Row.Type, Status: model.ImportSuggestionStatusOpen,
			}
			if name := best.PayeeName; name != "" {
				sug.PayeeName = &name
			}
			var m []missingFields
			var left []validSuggestion
			for _, s := range rows {
				if s.Row.Missing.filledBy(sug) && (agrees == nil || agrees(s.Row.Link.ID, sug)) {
					sug.LinkIDs = append(sug.LinkIDs, s.Row.Link.ID)
					m = append(m, s.Row.Missing)
				} else {
					left = append(left, s)
				}
			}
			if len(sug.LinkIDs) == 0 {
				// the majority's classification takes none of the rows: those
				// proposing it cannot be grouped, the others still can
				var others []validSuggestion
				for _, s := range left {
					if classification(s) != classification(best) {
						others = append(others, s)
					}
				}
				rows = others
				continue
			}
			out = append(out, sug)
			missing = append(missing, m)
			rows = left
		}
	}
	return out, missing
}

// classification keys a row's values; a new-payee name counts as a payee.
func classification(s validSuggestion) string {
	return idPtrKey(s.CategoryID) + "\x00" + idPtrKey(s.PayeeID) + "\x00" + similarityText(s.PayeeName)
}

func majority(rows []validSuggestion) validSuggestion {
	count := map[string]int{}
	for _, s := range rows {
		count[classification(s)]++
	}
	best := rows[0]
	bestN := count[classification(best)]
	for _, s := range rows[1:] {
		n := count[classification(s)]
		if n > bestN || (n == bestN && s.Row.Link.ExternalPostedAt.After(best.Row.Link.ExternalPostedAt)) {
			best, bestN = s, n
		}
	}
	return best
}

func sortedOldestFirst(open []model.ImportSuggestion) []model.ImportSuggestion {
	sorted := append([]model.ImportSuggestion(nil), open...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].CreatedAt.Before(sorted[j].CreatedAt) })
	return sorted
}

// joinPart is the rows of one group that join one open suggestion.
type joinPart struct {
	group int
	links []vo.Id
}

// groupMissing is parallel to groups (see groupRowsMissing). Each row joins
// the oldest open suggestion of its group's type whose rule ("contains <open
// text>") would match the group, that fills a field the row lacks and that
// agrees (when given) with what the row carries now; rest
// keeps, per group, the rows no open suggestion takes, still under the
// group's own classification.
func mergeIntoOpen(groups []model.ImportSuggestion, groupMissing [][]missingFields, open []model.ImportSuggestion, income map[vo.Id]bool, agrees func(link vo.Id, o model.ImportSuggestion) bool) (rest [][]vo.Id, joins map[vo.Id][]joinPart) {
	joins = map[vo.Id][]joinPart{}
	rest = make([][]vo.Id, len(groups))
	sorted := sortedOldestFirst(open)
	for i, g := range groups {
		gt := strings.ToLower(g.MatchText)
		var candidates []model.ImportSuggestion
		for _, o := range sorted {
			if o.Type != g.Type || o.MatchField != g.MatchField || !strings.Contains(gt, strings.ToLower(o.MatchText)) {
				continue
			}
			if o.CategoryID != nil && !categoryFits(*o.CategoryID, income, g.Type) {
				continue
			}
			candidates = append(candidates, o)
		}
		parts := map[vo.Id]int{}
		for r, link := range g.LinkIDs {
			joined := false
			for _, o := range candidates {
				if !groupMissing[i][r].filledBy(o) || (agrees != nil && !agrees(link, o)) {
					continue
				}
				k, ok := parts[o.ID]
				if !ok {
					k = len(joins[o.ID])
					parts[o.ID] = k
					joins[o.ID] = append(joins[o.ID], joinPart{group: i})
				}
				joins[o.ID][k].links = append(joins[o.ID][k].links, link)
				joined = true
				break
			}
			if !joined {
				rest[i] = append(rest[i], link)
			}
		}
	}
	return rest, joins
}

func openFor(row suggestRow, open []model.ImportSuggestion, income map[vo.Id]bool, whole bool) (vo.Id, bool) {
	ev := model.IngestEvent{Payee: row.Link.ExternalPayee, Description: row.Link.ExternalDescription}
	for _, o := range sortedOldestFirst(open) {
		r := model.ImportRule{MatchField: o.MatchField, MatchValue: o.MatchText, MatchType: model.ImportRuleMatchTypeContains}
		if o.Type != row.Type || !matchRule(r, ev) {
			continue
		}
		if o.CategoryID != nil && !categoryFits(*o.CategoryID, income, row.Type) {
			continue
		}
		if !row.Missing.coveredBy(o, whole) {
			continue
		}
		return o.ID, true
	}
	return vo.Id{}, false
}
