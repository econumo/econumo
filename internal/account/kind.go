package account

import (
	"regexp"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// limitText is checked on the raw text because vo.NewDecimal reads anything
// malformed as 0 and truncates extra decimals; the bounds fit NUMERIC(19, 8).
var limitText = regexp.MustCompile(`^([0-9]+)(?:\.([0-9]{1,8}))?$`)

const limitMaxIntDigits = 11

func kindInvalid() error {
	return errs.NewValidation("Choose an account type from the list.",
		errs.FieldError{Key: "kind", Message: "Choose an account type from the list.", Code: errs.CodeAccountKindInvalid})
}

func limitInvalid() error {
	return errs.NewValidation("Enter a number of zero or more, like 2000.",
		errs.FieldError{Key: "negativeLimit", Message: "Enter a number of zero or more, like 2000.", Code: errs.CodeAccountLimitInvalid})
}

func limitNotAllowed() error {
	return errs.NewValidation("This account type has no overdraft or credit limit.",
		errs.FieldError{Key: "negativeLimit", Message: "This account type has no overdraft or credit limit.", Code: errs.CodeAccountLimitNotAllowed})
}

// resolveKind works out the kind and limit an account should carry after a
// create (stored nil) or update request. A stored limit the new kind cannot take
// is returned as is; SetKind drops it.
func resolveKind(stored *model.Account, reqKind model.OptionalKind, reqLimit model.OptionalDecimal) (model.AccountKind, *vo.DecimalNumber, error) {
	if reqKind.Invalid {
		return "", nil, kindInvalid()
	}
	kind := model.KindNone
	if stored != nil {
		kind = stored.Kind
	}
	if reqKind.Set {
		kind = model.AccountKind(reqKind.Value)
	}
	// A kind taken out of the picker keeps working on the accounts that have it.
	if stored == nil || kind != stored.Kind {
		if info, ok := model.LookupAccountKind(kind); !ok || !info.Enabled {
			return "", nil, kindInvalid()
		}
	}

	var limit *vo.DecimalNumber
	if stored != nil {
		limit = stored.NegativeLimit
	}
	if reqLimit.Set {
		if reqLimit.Invalid {
			return "", nil, limitInvalid()
		}
		limit = nil
		if reqLimit.Value != nil {
			m := limitText.FindStringSubmatch(*reqLimit.Value)
			if m == nil || len(strings.TrimLeft(m[1], "0")) > limitMaxIntDigits {
				return "", nil, limitInvalid()
			}
			d := vo.NewDecimal(*reqLimit.Value)
			limit = &d
			if !model.KindOrNone(kind).TakesLimit {
				return "", nil, limitNotAllowed()
			}
		}
	}
	return kind, limit, nil
}
