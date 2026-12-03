//go:build aieval

package transaction_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/aieval"
	apptransaction "github.com/econumo/econumo/internal/transaction"
)

// The AI eval suite of statement reading: synthetic statements
// (testdata/statements, rendered by generate.mjs) go to the provider in
// ECONUMO_AI_DSN through the production use case. Each fixture is an area; its
// checks are the row count, every expected row (date and amount), the currency
// and, for the card, the foreign purchase's original amount in its description.
// A row the statement does not carry (a balance line read as a transaction, a
// duplicate) fails one check each; a missing row is already its own check.

type statementExpectation struct {
	Rows     [][2]string `json:"rows"`
	Currency string      `json:"currency"`
	Foreign  *struct {
		Date     string `json:"date"`
		Amount   string `json:"amount"`
		Original string `json:"original"`
	} `json:"foreign"`
}

var statementLanguages = map[string]string{"text_ru.pdf": "ru"}

func sameAmount(got, want string) bool {
	g, err := strconv.ParseFloat(strings.TrimSpace(got), 64)
	if err != nil {
		return false
	}
	w, err := strconv.ParseFloat(want, 64)
	return err == nil && math.Abs(g-w) < 0.005
}

func TestAIEvalReadStatement(t *testing.T) {
	provider := aieval.Provider(t)
	defer provider.Spend(t)

	dir := filepath.Join("testdata", "statements")
	raw, err := os.ReadFile(filepath.Join(dir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]statementExpectation
	if err := json.Unmarshal(raw, &expected); err != nil {
		t.Fatal(err)
	}

	var areas []*aieval.Area
	for _, name := range []string{"text_en.pdf", "text_ru.pdf", "scan_en.pdf", "photo_en.jpg", "credit_card_en.pdf", "plain_en.txt"} {
		want, ok := expected[name]
		if !ok {
			t.Fatalf("%s has no entry in expected.json", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		area := aieval.NewArea("read-statement/" + name)
		areas = append(areas, area)

		language := statementLanguages[name]
		if language == "" {
			language = "en"
		}
		svc := apptransaction.NewService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		svc.SetStatementReader(provider, columnsFacts{info: apptransaction.AIFactsInfo{Language: language}}, nil)

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		res, err := svc.ReadStatement(ctx, columnsUser, model.ReadStatementRequest{Data: data})
		cancel()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}

		used := make([]bool, len(res.Rows))
		matched := map[string]int{}
		for _, w := range want.Rows {
			found := false
			for i, r := range res.Rows {
				if !used[i] && r[0] == w[0] && sameAmount(r[2], w[1]) {
					used[i], found = true, true
					matched[w[0]+" "+w[1]] = i
					break
				}
			}
			area.Check(found, name+" row "+w[0]+" "+w[1], "missing", "present")
		}
		for i, r := range res.Rows {
			if !used[i] {
				area.Check(false, name+" extra row", fmt.Sprintf("%v", r), "no such row")
			}
		}
		gotCurrency := ""
		if res.Currency != nil {
			gotCurrency = *res.Currency
		}
		area.Check(gotCurrency == want.Currency, name+" currency", aieval.Show(gotCurrency), aieval.Show(want.Currency))
		if want.Foreign != nil {
			original := ""
			if i, ok := matched[want.Foreign.Date+" "+want.Foreign.Amount]; ok {
				original = res.Rows[i][1]
			}
			area.Check(strings.Contains(original, want.Foreign.Original), name+" foreign original", aieval.Show(original), "contains "+aieval.Show(want.Foreign.Original))
		}
	}
	aieval.Finish(t, areas...)
}
