package model

type AccountKind string

const (
	KindNone       AccountKind = "none"
	KindChecking   AccountKind = "checking"
	KindSavings    AccountKind = "savings"
	KindCreditCard AccountKind = "credit_card"
)

type BalanceRule int

const (
	RuleFloor BalanceRule = iota + 1
	RuleNonNegative
)

type AccountKindInfo struct {
	Key               AccountKind
	Rule              BalanceRule
	TakesLimit        bool
	WarnsWithoutLimit bool
	Region            string
	Program           string
	Enabled           bool
}

var accountKindCatalogue = []AccountKindInfo{
	{Key: KindNone, Rule: RuleFloor, WarnsWithoutLimit: true, Enabled: true},
	{Key: KindChecking, Rule: RuleFloor, TakesLimit: true, WarnsWithoutLimit: true, Enabled: true},
	{Key: KindSavings, Rule: RuleNonNegative, WarnsWithoutLimit: true, Enabled: true},
	{Key: KindCreditCard, Rule: RuleFloor, TakesLimit: true, Enabled: true},
}

// AccountKinds returns the enabled kinds in catalogue order.
func AccountKinds() []AccountKindInfo {
	out := make([]AccountKindInfo, 0, len(accountKindCatalogue))
	for _, k := range accountKindCatalogue {
		if k.Enabled {
			out = append(out, k)
		}
	}
	return out
}

// LookupAccountKind searches the whole catalogue, enabled or not.
func LookupAccountKind(k AccountKind) (AccountKindInfo, bool) {
	for _, info := range accountKindCatalogue {
		if info.Key == k {
			return info, true
		}
	}
	return AccountKindInfo{}, false
}

// KindOrNone falls back to none's info for an unknown kind.
func KindOrNone(k AccountKind) AccountKindInfo {
	if info, ok := LookupAccountKind(k); ok {
		return info
	}
	return accountKindCatalogue[0]
}
