package imports

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	maxBankResults = 50
	maxListedBanks = 500
	maxBankQuery   = 100
	// minRemoteQuery is the shortest query a bridge gets.
	minRemoteQuery = 3
	// minFuzzyTerm: two letters in the right order are in half of all words.
	minFuzzyTerm = 3
)

// BankMatch is one row of the bank search; Via is "" for the service itself.
type BankMatch struct {
	Target          EBridgeTarget
	Name, Via, Logo string
}

// SearchBankList finds the services of the operator's bridges, and the banks
// they reach, by a name the user typed.
func (s *Service) SearchBankList(ctx context.Context, userID vo.Id, req model.SearchBankListRequest) (*model.SearchBankListResult, error) {
	out := &model.SearchBankListResult{Items: []model.BankSearchResult{}, Links: []model.BankSearchLink{}}
	if s.ebridges == nil {
		return out, nil
	}
	targets := s.ebridges.All(ctx)
	if len(targets) == 0 {
		return out, nil
	}
	sources, err := s.repo.ListSourcesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	connected := map[string]bool{}
	for _, src := range sources {
		if src.Connected {
			connected[src.Provider] = true
		}
	}
	for _, t := range targets {
		if t.Service.BanksURL != "" {
			out.Links = append(out.Links, model.BankSearchLink{Name: t.Service.Name, Url: t.Service.BanksURL})
		}
	}
	query := strings.TrimSpace(req.Query)
	length := utf8.RuneCountInString(query)
	var found []BankMatch
	switch {
	case length > maxBankQuery:
	case length == 0:
		if !req.Remote {
			found, out.MoreBanks = listBanks(targets, connected, req.Countries)
		}
	case !req.Remote:
		found = MatchBanks(targets, query, req.Countries)
	case length >= minRemoteQuery:
		if found, err = s.searchRemote(ctx, userID, targets, query); err != nil {
			return nil, err
		}
	}
	for _, m := range found {
		out.Items = append(out.Items, model.BankSearchResult{
			Provider: m.Target.Provider(), Name: m.Name, Via: m.Via, Bridge: m.Target.Bridge.Name, Logo: m.Logo,
			NeedsNewerVersion: m.Target.Service.NeedsNewer, SignupUrl: m.Target.Service.SignupURL,
		})
	}
	return out, nil
}

// searchRemote asks every service that searches elsewhere, all at once; one
// that fails adds nothing.
func (s *Service) searchRemote(ctx context.Context, userID vo.Id, all []EBridgeTarget, query string) ([]BankMatch, error) {
	var targets []EBridgeTarget
	for _, t := range all {
		if t.Service.BankSearch && !t.Service.NeedsNewer {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return nil, nil
	}
	if err := s.countAttempt(ctx, RateScopeBridgeSearch, userID); err != nil {
		return nil, err
	}
	release, ok := s.openSearches.take(userID)
	if !ok {
		return nil, errs.NewTooManyRequests("Too many attempts. Try again later.")
	}
	defer release()
	answers := make([][]model.EBridgeBank, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Go(func() { answers[i] = s.ebridges.SearchBanks(ctx, t, query) })
	}
	wg.Wait()
	q := newBankQuery(query)
	var rows []rankedBank
	for i, banks := range answers {
		listed := map[string]bool{}
		for _, name := range targets[i].Service.Banks {
			listed[strings.ToLower(name)] = true
		}
		for _, b := range banks {
			if listed[strings.ToLower(b.Name)] {
				continue
			}
			// The bridge knows why it named a bank, so one that does not look like
			// the query is only put last.
			rank, ok := q.rank(b.Name)
			if !ok {
				rank = rankUnlike
			}
			rows = append(rows, rankedBank{BankMatch{targets[i], b.Name, targets[i].Service.Name, b.Logo}, rank, false, false})
		}
	}
	return bestBanks(rows), nil
}

// listBanks is what there is to choose from before a search: the services, then
// the banks that others list, each by name. more says that only a search finds the rest.
func listBanks(targets []EBridgeTarget, connected map[string]bool, countries []string) (rows []BankMatch, more bool) {
	type listed struct {
		BankMatch
		key string
		far bool
	}
	var services, banks []listed
	for _, t := range targets {
		far := !isNear(t.Service, countries)
		more = more || (t.Service.BankSearch && !t.Service.NeedsNewer)
		named := len(t.Service.Banks) > 0 && !t.Service.NeedsNewer
		// Its banks stand for the service, unless its users have an account there and
		// may look for it by name; a connected one is still needed for its logo.
		if !named || t.Service.SignupURL != "" || connected[t.Provider()] {
			services = append(services, listed{BankMatch{t, t.Service.Name, "", t.Service.Logo}, strings.ToLower(t.Service.Name), far})
		}
		if named {
			for _, name := range t.Service.Banks {
				banks = append(banks, listed{BankMatch{t, name, t.Service.Name, ""}, strings.ToLower(name), far})
			}
		}
	}
	order := func(a, b listed) int {
		if a.far != b.far {
			if b.far {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.key, b.key)
	}
	slices.SortStableFunc(services, order)
	slices.SortStableFunc(banks, order)
	if len(banks) > maxListedBanks {
		banks, more = banks[:maxListedBanks], true
	}
	for _, r := range append(services, banks...) {
		rows = append(rows, r.BankMatch)
	}
	return rows, more
}

func isNear(s model.EBridgeService, countries []string) bool {
	return slices.ContainsFunc(s.Countries, func(c string) bool {
		return slices.ContainsFunc(countries, func(own string) bool { return strings.EqualFold(c, own) })
	})
}

// MatchBanks searches what the bridges listed. The name of a bridge or an
// intermediary finds all that it offers, after what has such a name itself.
func MatchBanks(targets []EBridgeTarget, query string, countries []string) []BankMatch {
	q := newBankQuery(query)
	var rows []rankedBank
	for _, t := range targets {
		near := isNear(t.Service, countries)
		byBridge := q.starts(t.Bridge.Name)
		byService := byBridge || q.starts(t.Service.Name)
		if rank, ok := q.rank(append([]string{t.Service.Name}, t.Service.Aliases...)...); ok || byBridge {
			if !ok {
				rank = rankSource
			}
			rows = append(rows, rankedBank{BankMatch{t, t.Service.Name, "", t.Service.Logo}, rank, near, byBridge})
		}
		for _, name := range t.Service.Banks {
			if rank, ok := q.rank(name); ok || byService {
				if !ok {
					rank = rankSource
				}
				rows = append(rows, rankedBank{BankMatch{t, name, t.Service.Name, ""}, rank, near, byService})
			}
		}
	}
	return bestBanks(rows)
}

type rankedBank struct {
	BankMatch
	rank int
	near bool
	// bySource: the query is the start of its bridge's or intermediary's name.
	bySource bool
}

func bestBanks(rows []rankedBank) []BankMatch {
	first := func(yes bool) int {
		if yes {
			return 0
		}
		return 1
	}
	order := func(a, b rankedBank) int {
		c := cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(first(a.Via == ""), first(b.Via == "")), cmp.Compare(first(a.near), first(b.near)))
		if c == 0 && a.rank == rankSource {
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		}
		return c
	}
	slices.SortStableFunc(rows, order)
	// Past the best ones only what the source brought in stays, listed with the rest of it.
	best := min(len(rows), maxBankResults)
	rest := slices.DeleteFunc(rows[best:], func(r rankedBank) bool { return !r.bySource })
	for i := range rest {
		rest[i].rank = rankSource
	}
	rows = rows[:best+len(rest)]
	slices.SortStableFunc(rows, order)
	rows = rows[:min(len(rows), maxListedBanks)]
	out := make([]BankMatch, len(rows))
	for i, r := range rows {
		out[i] = r.BankMatch
	}
	return out
}

const (
	rankExact = iota
	rankStart
	rankWord
	rankInside
	rankFuzzy
	// rankUnlike: a bridge answered with a name that does not look like the query.
	rankUnlike
	// rankSource: only the name of the bridge or the intermediary matches.
	rankSource
)

// bankQuery ranks like the app's own search (web/src/lib/search.ts), but word
// by word: "union lake" finds Lakeside Credit Union.
type bankQuery struct {
	full  string
	terms []string
}

func newBankQuery(query string) bankQuery {
	full := strings.ToLower(strings.TrimSpace(query))
	return bankQuery{full, strings.Fields(full)}
}

func (q bankQuery) rank(names ...string) (int, bool) {
	best, found := 0, false
	for _, name := range names {
		if rank, ok := q.rankName(strings.ToLower(name)); ok && (!found || rank < best) {
			best, found = rank, true
		}
	}
	return best, found
}

func (q bankQuery) rankName(name string) (int, bool) {
	switch {
	case q.full == "" || name == q.full:
		return rankExact, true
	case strings.HasPrefix(name, q.full):
		return rankStart, true
	}
	words := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	worst := rankWord
	for _, term := range q.terms {
		rank := rankWord
		switch {
		case slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(w, term) }):
		case strings.Contains(name, term):
			rank = rankInside
		case utf8.RuneCountInString(term) >= minFuzzyTerm && slices.ContainsFunc(words, func(w string) bool { return hasLetters(w, term) }):
			rank = rankFuzzy
		default:
			return 0, false
		}
		worst = max(worst, rank)
	}
	return worst, true
}

// starts is stricter than rank, because one name brings in a whole list.
func (q bankQuery) starts(name string) bool {
	return utf8.RuneCountInString(q.full) >= minFuzzyTerm && strings.HasPrefix(strings.ToLower(name), q.full)
}

// hasLetters: the term's letters are in the word in this order.
func hasLetters(word, term string) bool {
	for _, r := range term {
		i := strings.IndexRune(word, r)
		if i < 0 {
			return false
		}
		word = word[i+utf8.RuneLen(r):]
	}
	return true
}
