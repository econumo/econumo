package apiparity

import (
	"context"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
)

const (
	stubEBridgeProvider = "ebridge:example:citybank"
	stubEBridgeSession  = "Jx0vYQ1m5sT8uW2zB4cD6e"
)

// stubEBridge is a bridge with one service. What it answers follows the
// request alone: a first request gets a question, the right code the accounts,
// connection "down" the error try_later.
type stubEBridge struct{}

func (stubEBridge) target() imports.EBridgeTarget {
	return imports.EBridgeTarget{
		Bridge:    model.EBridge{ID: "example", Name: "Example bridge", Address: "https://ebridge.example"},
		Service:   model.EBridgeService{ID: "citybank", Name: "City Bank", Countries: []string{"US"}, Background: true, MaxDays: 90},
		Ready:     true,
		AnswerKey: "c3R1Yi1icmlkZ2Uta2V5",
	}
}

func (s stubEBridge) Find(_ context.Context, provider string) (imports.EBridgeTarget, bool) {
	t := s.target()
	return t, provider == t.Provider()
}

func (s stubEBridge) Get(ctx context.Context, provider string) (imports.EBridgeTarget, bool) {
	return s.Find(ctx, provider)
}

func (s stubEBridge) All(context.Context) []imports.EBridgeTarget {
	hub := s.target()
	hub.Service = model.EBridgeService{ID: "hub", Name: "Bank Hub", Banks: []string{"City Bank", "Lakeside Bank"}, BankSearch: true,
		BanksURL: "https://hub.example/search", SignupURL: "https://hub.example"}
	return []imports.EBridgeTarget{hub, s.target()}
}

func (stubEBridge) Refresh(context.Context, string) {}

func (stubEBridge) Cancel(context.Context, imports.EBridgeTarget, string, string) {}

func (stubEBridge) Disconnect(context.Context, string, string, string) error { return nil }

func (stubEBridge) SearchBanks(context.Context, imports.EBridgeTarget, string) []model.EBridgeBank {
	return []model.EBridgeBank{{Name: "City Savings", Logo: "data:image/png;base64,iVBORw0KGgo="}}
}

func (stubEBridge) Call(_ context.Context, _ imports.EBridgeTarget, r imports.EBridgeRequest) (imports.EBridgeAnswer, error) {
	question := &model.EBridgeQuestion{ID: "code", Title: "City Bank", Text: "Type the code we sent you.", Resend: true,
		Fields: []model.EBridgeField{{ID: "code", Type: "code", Label: "Code", Options: []model.EBridgeOption{}}}}
	switch {
	case r.Connection != nil && *r.Connection == "down":
		return imports.EBridgeAnswer{Error: model.EBridgeErrorTryLater, RetryAfter: 60}, nil
	case r.Connection == nil && r.Answers["code"] == "":
		return imports.EBridgeAnswer{Ask: question}, nil
	case r.Connection == nil && r.Answers["code"] != "004217":
		question.Error = "The code is wrong."
		return imports.EBridgeAnswer{Ask: question}, nil
	}
	out := imports.EBridgeAnswer{Accounts: &imports.FetchResult{Accounts: stubAccounts()}, Connection: "stub-connection"}
	if !r.BalancesOnly {
		out.Accounts.PendingAsked = true
		out.Accounts.Transactions = []model.ExternalTransaction{
			stubRow("ACT-CHK", "chk-1", "-12.50", ClockTime.AddDate(0, 0, -3).Unix(), "Blue Bottle"),
		}
	}
	return out, nil
}
