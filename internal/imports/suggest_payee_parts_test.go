package imports

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type staticCompleter string

func (c staticCompleter) Complete(context.Context, string, string, string, *ai.Schema) (string, error) {
	return string(c), nil
}

type countingDecider struct {
	mu    sync.Mutex
	parts int
}

func (d *countingDecider) Decide(context.Context, string, ai.DecisionRequest) (map[string]ai.Answer, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.parts++
	return map[string]ai.Answer{}, nil
}

// offAfter reads "on" for the first n reads, then "opted out".
type offAfter struct {
	mu       sync.Mutex
	n, reads int
}

func (f *offAfter) OwnerFacts(context.Context, vo.Id) (OwnerInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return OwnerInfo{AIOff: f.reads > f.n, SuggestRules: true, SuggestFill: true}, nil
}

// The payee step re-reads the ai option before each part: an opt-out after
// the first part sends no further part.
func TestAskSuggestions_OptOutMidPayeeStepSendsNoMoreParts(t *testing.T) {
	n := ai.MaxDecisionQuestions + 1
	rows := make([]suggestRow, n)
	var reply struct {
		Rows []suggestReplyRow `json:"rows"`
	}
	for i := range rows {
		rows[i] = suggestRow{
			Link:    sLink("Blue Bottle", "", time.Now()),
			Type:    model.TransactionTypeExpense,
			Missing: missingFields{Payee: true},
		}
		reply.Rows = append(reply.Rows, suggestReplyRow{Key: strconv.Itoa(i), MatchText: "Blue Bottle", Merchants: []string{"Blue Bottle"}})
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	vocab := newSuggestVocabulary(nil, []model.ImportNamed{
		{ID: vo.NewId().String(), Name: "Blue Bottle Coffee"},
		{ID: vo.NewId().String(), Name: "Blue Bottle Tea"},
	})
	dec := &countingDecider{}
	// step 1 is the job's first call (no read); one read lets the first part go
	s := &Service{completer: staticCompleter(raw), decider: dec, facts: &offAfter{n: 1}}
	got, err := s.askSuggestions(context.Background(), vo.NewId(), rows, vocab, "en", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if dec.parts != 1 || got != nil {
		t.Fatalf("parts sent = %d, replies = %d; want only the part asked before the opt-out and no replies", dec.parts, len(got))
	}
}
