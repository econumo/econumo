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
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	maxBankResults = 50
	// The query a bridge may get, in characters.
	minRemoteQuery, maxRemoteQuery = 3, 100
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
	connected := map[string]string{}
	for _, src := range sources {
		if src.Connected {
			connected[src.Provider] = src.ID.String()
		}
	}
	for _, t := range targets {
		if t.Service.BanksURL != "" {
			out.Links = append(out.Links, model.BankSearchLink{Name: t.Service.Name, Url: t.Service.BanksURL})
		}
	}
	query := strings.TrimSpace(req.Query)
	var found []BankMatch
	if req.Remote {
		found = s.searchRemote(ctx, targets, query)
	} else {
		found = MatchBanks(targets, query, req.Countries)
	}
	for _, m := range found {
		provider := m.Target.Provider()
		out.Items = append(out.Items, model.BankSearchResult{
			Provider: provider, Name: m.Name, Via: m.Via, Logo: m.Logo,
			NeedsNewerVersion: m.Target.Service.NeedsNewer, ConnectedSourceId: connected[provider], SignupUrl: m.Target.Service.SignupURL,
		})
	}
	return out, nil
}

// searchRemote asks every service that searches elsewhere, all at once; one
// that fails adds nothing.
func (s *Service) searchRemote(ctx context.Context, targets []EBridgeTarget, query string) []BankMatch {
	if n := utf8.RuneCountInString(query); n < minRemoteQuery || n > maxRemoteQuery {
		return nil
	}
	answers := make([][]model.EBridgeBank, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		if t.Service.BankSearch && !t.Service.NeedsNewer {
			wg.Go(func() { answers[i] = s.ebridges.SearchBanks(ctx, t, query) })
		}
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
				rank = rankFuzzy + 1
			}
			rows = append(rows, rankedBank{BankMatch{targets[i], b.Name, targets[i].Service.Name, b.Logo}, rank, false})
		}
	}
	return bestBanks(rows)
}

// MatchBanks searches what the bridges listed. An empty query returns the
// services themselves.
func MatchBanks(targets []EBridgeTarget, query string, countries []string) []BankMatch {
	q := newBankQuery(query)
	var rows []rankedBank
	for _, t := range targets {
		near := slices.ContainsFunc(t.Service.Countries, func(c string) bool {
			return slices.ContainsFunc(countries, func(own string) bool { return strings.EqualFold(c, own) })
		})
		if rank, ok := q.rank(append([]string{t.Service.Name}, t.Service.Aliases...)...); ok {
			rows = append(rows, rankedBank{BankMatch{t, t.Service.Name, "", t.Service.Logo}, rank, near})
		}
		if q.full == "" {
			continue
		}
		for _, name := range t.Service.Banks {
			if rank, ok := q.rank(name); ok {
				rows = append(rows, rankedBank{BankMatch{t, name, t.Service.Name, ""}, rank, near})
			}
		}
	}
	return bestBanks(rows)
}

type rankedBank struct {
	BankMatch
	rank int
	near bool
}

func bestBanks(rows []rankedBank) []BankMatch {
	first := func(yes bool) int {
		if yes {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(rows, func(a, b rankedBank) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(first(a.Via == ""), first(b.Via == "")), cmp.Compare(first(a.near), first(b.near)))
	})
	rows = rows[:min(len(rows), maxBankResults)]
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
