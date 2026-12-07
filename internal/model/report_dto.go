package model

type GetFlowReportRequest struct {
	LabelIds    string `json:"labelIds"`
	BudgetId    string `json:"budgetId"`
	From        string `json:"from"`
	To          string `json:"to"`
	Step        string `json:"step"`
	CompareYear string `json:"compareYear"`
	GroupBy     string `json:"groupBy"`
}

// ReportRow is one expense/income/savings row of the flow report. Amounts[i]
// is in the report currency for Months[i]; Planned has the same length in
// budget scope ("" = no plan) and is empty in the my-accounts scope.
type ReportRow struct {
	FolderId    string           `json:"-"`
	FolderName  string           `json:"-"`
	Id          string           `json:"id"`
	Kind        string           `json:"kind"`
	Name        string           `json:"name"`
	Icon        string           `json:"icon"`
	IsArchived  int              `json:"isArchived"`
	OwnerUserId *string          `json:"ownerUserId"`
	Amounts     []string         `json:"amounts"`
	Planned     []string         `json:"planned"`
	Children    []ReportChildRow `json:"children"`
}

type ReportChildRow struct {
	OwnerUserId string   `json:"-"`
	Id          string   `json:"id"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Icon        string   `json:"icon"`
	IsArchived  int      `json:"isArchived"`
	Amounts     []string `json:"amounts"`
}

type FlowReportResult struct {
	// Present on label-filtered requests so a restored tab can drop obsolete IDs.
	LabelIds     []string        `json:"labelIds,omitzero"`
	Spending     *SpendingResult `json:"spending,omitempty"`
	CurrencyId   string          `json:"currencyId"`
	Months       []string        `json:"months"`
	Expense      []ReportRow     `json:"expense"`
	Income       []ReportRow     `json:"income"`
	TransfersIn  []string        `json:"transfersIn"`
	TransfersOut []string        `json:"transfersOut"`
	Savings      []ReportRow     `json:"savings"`
}

type GetFlowReportResult struct {
	Item FlowReportResult `json:"item"`
}

type GetNetWorthReportRequest struct {
	BudgetId string `json:"budgetId"`
	From     string `json:"from"`
	To       string `json:"to"`
}

// NetWorthAccountRow is one account's balance at the END of each month,
// converted to the report currency with that month's average rate.
type NetWorthAccountRow struct {
	Id          string   `json:"id"`
	Name        string   `json:"name"`
	Icon        string   `json:"icon"`
	CurrencyId  string   `json:"currencyId"`
	OwnerUserId string   `json:"ownerUserId"`
	IsSavings   int      `json:"isSavings"`
	Balances    []string `json:"balances"`
}

type NetWorthReportResult struct {
	CurrencyId string               `json:"currencyId"`
	Months     []string             `json:"months"`
	Accounts   []NetWorthAccountRow `json:"accounts"`
}

type GetNetWorthReportResult struct {
	Item NetWorthReportResult `json:"item"`
}

type SpendingResult struct {
	ComparisonKind string `json:"comparisonKind,omitempty"`
	LaterFrom      string `json:"laterFrom,omitempty"`
	LaterTo        string `json:"laterTo,omitempty"`
	// Completed reporting months used for the final bucket's estimate. Zero when only actuals are available.
	EstimateMonths  int          `json:"estimateMonths"`
	Step            string       `json:"step"`
	Through         string       `json:"through,omitempty"`
	PreviousThrough string       `json:"previousThrough,omitempty"`
	From            string       `json:"from"`
	To              string       `json:"to"`
	PreviousFrom    string       `json:"previousFrom"`
	PreviousTo      string       `json:"previousTo"`
	Comparable      bool         `json:"comparable"`
	Expense         SpendingSide `json:"expense"`
	Income          SpendingSide `json:"income"`
}

type SpendingSide struct {
	Summary SpendingReportRow   `json:"summary"`
	Rows    []SpendingReportRow `json:"rows"`
	Other   SpendingReportRow   `json:"other"`
}

type SpendingReportRow struct {
	ComparisonTotal string              `json:"comparisonTotal,omitempty"`
	OwnerUserId     *string             `json:"ownerUserId,omitempty"`
	Id              string              `json:"id"`
	Kind            string              `json:"kind"`
	Name            string              `json:"name"`
	Icon            string              `json:"icon"`
	FolderId        string              `json:"folderId,omitempty"`
	FolderName      string              `json:"folderName,omitempty"`
	Total           string              `json:"total"`
	Previous        string              `json:"previous"`
	Change          string              `json:"change"`
	Pct             *float64            `json:"pct"`
	Share           float64             `json:"share"`
	MonthlyAvg      string              `json:"monthlyAvg"`
	Buckets         []SpendingBucket    `json:"buckets"`
	Children        []SpendingReportRow `json:"children"`
}

type SpendingBucket struct {
	YearChange *string  `json:"yearChange,omitempty"`
	YearPct    *float64 `json:"yearPct,omitempty"`
	First      string   `json:"first"`
	Last       string   `json:"last"`
	Total      string   `json:"total"`
	Previous   string   `json:"previous"`
	Projected  *string  `json:"projected"`
	Planned    *string  `json:"planned"`
}
