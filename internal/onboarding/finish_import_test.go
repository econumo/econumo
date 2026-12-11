package onboarding_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type inlineTx struct{}

func (inlineTx) WithTx(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

type importUsers struct{ onboarding.UserSteps }

func (importUsers) LockForOnboarding(context.Context, vo.Id) (*model.CurrentUserResult, error) {
	v := "import,categories"
	return &model.CurrentUserResult{Options: []model.OptionResult{{Name: model.OptionOnboarding, Value: &v}}}, nil
}

type importAccounts struct{ onboarding.AccountSteps }

func (importAccounts) OwnLiveAccounts(context.Context, vo.Id) ([]model.OnboardingAccount, error) {
	return []model.OnboardingAccount{{ID: cash}, {ID: deposit}}, nil
}

// goneBudgets refuses cash as add-account does for an account deleted after
// the visible accounts were read.
type goneBudgets struct {
	onboarding.BudgetSteps
	added []string
}

func (*goneBudgets) DefaultBudget(context.Context, vo.Id, string) (vo.Id, bool, bool, error) {
	return vo.MustParseId(budgetID), true, true, nil
}

func (b *goneBudgets) AddAccount(_ context.Context, _ vo.Id, req model.AddAccountRequest) (*model.AddAccountResult, error) {
	if req.AccountId == cash {
		return nil, errs.NewValidation("Validation failed", errs.FieldError{Key: "accountId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	b.added = append(b.added, req.AccountId)
	return &model.AddAccountResult{}, nil
}

func TestFinishImport_SkipsAnAccountDeletedMeanwhile(t *testing.T) {
	budgets := &goneBudgets{}
	svc := onboarding.NewService(&fakeBudgets{}, fakeAccounts{}, fakeTimezones{})
	svc.SetSteps(onboarding.Steps{Tx: inlineTx{}, Users: importUsers{}, Accounts: importAccounts{}, Budgets: budgets})
	res, err := svc.FinishImport(context.Background(), vo.MustParseId(me), model.OnboardingFinishImportRequest{AccountIds: []string{cash, deposit}})
	if err != nil {
		t.Fatalf("FinishImport: %v", err)
	}
	if res.BudgetId != budgetID || len(budgets.added) != 1 || budgets.added[0] != deposit {
		t.Fatalf("budget %q, added %v", res.BudgetId, budgets.added)
	}
}
