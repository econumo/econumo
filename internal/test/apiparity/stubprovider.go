package apiparity

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
)

// stubProvider is the pull provider the parity harness wires in place of the
// real SimpleFIN client: deterministic, offline, and keyed on the access URL
// so one scenario can exercise both the healthy and the failing bridge.
//
//   - access URL "https://u:p@bridge.example/simplefin"  -> two accounts, three rows
//   - access URL "https://u:p@bridge.example/pending"    -> two accounts, no booked rows, two holds
//   - access URL "https://u:p@bridge.example/down"       -> ErrProviderUnavailable
//   - anything else                                       -> ErrCredentialInvalid
//   - setup token "used"                                  -> ErrSetupTokenRejected
type stubProvider struct{}

const (
	stubAccessURL  = "https://u:p@bridge.example/simplefin"
	stubDownURL    = "https://u:p@bridge.example/down"
	stubPendingURL = "https://u:p@bridge.example/pending"
)

func stubAccounts() []model.ExternalAccount {
	return []model.ExternalAccount{
		{ID: "ACT-CHK", Name: "Checking", Currency: "USD", Balance: "1250.10", OrgName: "Example Bank"},
		{ID: "ACT-SAV", Name: "Savings", Currency: "USD", Balance: "9000", OrgName: "Example Bank"},
	}
}

func stubRow(account, id, amount string, posted int64, payee string) model.ExternalTransaction {
	raw, _ := json.Marshal(map[string]any{"id": id, "posted": posted, "amount": amount, "payee": payee, "description": payee, "pending": false})
	return model.ExternalTransaction{ExternalAccountID: account, ID: id, Amount: amount, Posted: posted, Payee: payee, Description: payee, Raw: raw}
}

func (stubProvider) ListAccounts(_ context.Context, cred imports.Credential) ([]model.ExternalAccount, error) {
	switch cred.AccessURL {
	case stubAccessURL, stubPendingURL:
		return stubAccounts(), nil
	case stubDownURL:
		return nil, imports.ErrProviderUnavailable
	}
	return nil, imports.ErrCredentialInvalid
}

func (stubProvider) FetchTransactions(_ context.Context, cred imports.Credential, _ imports.FetchRequest) (*imports.FetchResult, error) {
	switch cred.AccessURL {
	case stubAccessURL:
		// ClockTime is time.Now() (harness.go), so posted dates are relative to
		// it: inside the scenario's [ClockTime-30d, ClockTime] range.
		return &imports.FetchResult{
			Accounts: stubAccounts(),
			Transactions: []model.ExternalTransaction{
				stubRow("ACT-CHK", "chk-1", "-12.50", ClockTime.AddDate(0, 0, -3).Unix(), "Blue Bottle"),
				stubRow("ACT-CHK", "chk-2", "2500", ClockTime.AddDate(0, 0, -2).Unix(), "Payroll"),
				stubRow("ACT-SAV", "sav-1", "-100", ClockTime.AddDate(0, 0, -3).Unix(), "Transfer"),
			},
			Warnings: []string{"Connection to Example Bank may need attention"},
		}, nil
	case stubPendingURL:
		at := ClockTime.Add(-2 * time.Hour).UTC().Truncate(time.Second)
		return &imports.FetchResult{
			Accounts:     stubAccounts(),
			Transactions: []model.ExternalTransaction{},
			PendingAsked: true,
			Pending: []model.ExternalPendingTransaction{
				{ExternalAccountID: "ACT-CHK", ID: "chk-p1", Amount: "-4.50", Payee: "Corner Coffee", Description: "Corner Coffee", At: &at},
				{ExternalAccountID: "ACT-CHK", ID: "chk-p2", Amount: "-62.18", Payee: "Green Grocer", Description: "Green Grocer"},
			},
		}, nil
	case stubDownURL:
		return nil, imports.ErrProviderUnavailable
	}
	return nil, imports.ErrCredentialInvalid
}

func (stubProvider) ClaimSetupToken(_ context.Context, token string) (string, error) {
	if token == "used" {
		return "", imports.ErrSetupTokenRejected
	}
	return stubAccessURL, nil
}

// stubAI is the app AI routes' provider in a WithAppAI harness: ask answers
// a fixed text, or {"ok":true} when a schema is sent; a decision answers 0.9
// to every yes/no question and the first option key, in sorted order, to
// every choice.
type stubAI struct{}

func (stubAI) AskStrict(_ context.Context, _, _, _ string, schema *ai.Schema, _ int) (string, error) {
	if schema != nil {
		return `{"ok":true}`, nil
	}
	return "Stub answer", nil
}

func (stubAI) Decide(_ context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	out := make(map[string]ai.Answer, len(req.Questions))
	for id, q := range req.Questions {
		if q.Type == ai.QuestionNoul {
			out[id] = ai.Answer{Type: ai.QuestionNoul, Noul: 0.9, HasNoul: true, Confidence: 0.8}
			continue
		}
		keys := slices.Sorted(maps.Keys(q.Criteria))
		out[id] = ai.Answer{Type: ai.QuestionChoice, Choice: keys[0], Confidence: 0.7, Probabilities: map[string]float64{keys[0]: 0.7}}
	}
	return out, nil
}
