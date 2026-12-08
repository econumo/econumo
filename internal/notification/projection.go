package notification

import (
	"sort"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// ProjectionInput holds one watched account's inputs. Every time is already
// in the warned user's wall clock; Today is local midnight and the window is
// [Today, Until). Kind and NegativeLimit are the account's, read with the rest.
type ProjectionInput struct {
	Kind          model.AccountKind
	NegativeLimit *vo.DecimalNumber
	Opening       vo.DecimalNumber
	Today         time.Time
	Until         time.Time
	Real          []RealTx
	Templates     []*model.RecurringTransaction
	AccountID     vo.Id
}

type RealTx struct {
	ID                        vo.Id
	Type                      model.TransactionType
	AccountID                 vo.Id
	RecipientID               *vo.Id
	Amount, AmountRecipient   vo.DecimalNumber
	SpentAt, CreatedAt        time.Time
	SortKey, RecipientSortKey string
}

// ProjectedEvent is one signed change to the account's balance. Payment marks
// an event eligible for a warning: a real row entered in advance or a template
// occurrence that is not overdue.
type ProjectedEvent struct {
	Date     time.Time
	Delta    vo.DecimalNumber
	Payment  bool
	Kind     model.PaymentKind
	ID       vo.Id
	DueAtKey string
	SortKey  string
	Amount   vo.DecimalNumber
}

type Uncovered struct {
	Kind           model.PaymentKind
	ID             vo.Id
	DueAtKey       string
	Date           time.Time
	Amount, Needed vo.DecimalNumber
}

func Project(in ProjectionInput) []Uncovered {
	events := projectEvents(in)
	sort.SliceStable(events, func(i, j int) bool { return eventLess(events[i], events[j]) })

	floor, warns := balanceFloor(in.Kind, in.NegativeLimit)
	if !warns {
		return nil
	}
	var out []Uncovered
	running := in.Opening
	for _, e := range events {
		running = running.Add(e.Delta)
		if e.Payment && running.IsLessThan(floor) {
			out = append(out, Uncovered{
				Kind: e.Kind, ID: e.ID, DueAtKey: e.DueAtKey, Date: e.Date,
				Amount: e.Amount, Needed: floor.Sub(running),
			})
		}
	}
	return out
}

// balanceFloor is the lowest balance the account's kind allows: minus its
// limit when the kind takes one and a limit is set, else zero. A kind that
// warns only against a limit (a credit card) never warns without one.
func balanceFloor(kind model.AccountKind, limit *vo.DecimalNumber) (vo.DecimalNumber, bool) {
	info := model.KindOrNone(kind)
	if !info.TakesLimit {
		limit = nil
	}
	if info.Rule == model.RuleFloor && limit == nil && !info.WarnsWithoutLimit {
		return vo.DecimalNumber{}, false
	}
	floor := vo.NewDecimal("0")
	if limit != nil {
		floor = floor.Sub(*limit)
	}
	return floor, true
}

func projectEvents(in ProjectionInput) []ProjectedEvent {
	var events []ProjectedEvent
	for _, r := range in.Real {
		date := midnight(r.SpentAt)
		if date.Before(in.Today) || !date.Before(in.Until) {
			continue
		}
		delta, sortKey := realDelta(r, in.AccountID)
		if delta.IsZero() {
			continue
		}
		enteredInAdvance := date.After(in.Today) || r.CreatedAt.Before(in.Today)
		events = append(events, ProjectedEvent{
			Date: date, Delta: delta, Payment: delta.IsNegative() && enteredInAdvance,
			Kind: model.PaymentKindTransaction, ID: r.ID, SortKey: sortKey, Amount: delta.Abs(),
		})
	}
	for _, t := range in.Templates {
		if !takesMoneyOut(t, in.AccountID) {
			continue
		}
		amount := vo.NewDecimal(t.Amount)
		if !amount.IsGreaterThan(vo.NewDecimal("0")) {
			continue
		}
		for _, o := range model.ProjectOccurrences(t, in.Today, in.Until) {
			events = append(events, ProjectedEvent{
				Date: midnight(o.FiledAt), Delta: vo.NewDecimal("0").Sub(amount), Payment: !o.IsOverdue,
				Kind: model.PaymentKindRecurring, ID: t.ID, DueAtKey: o.DueAt.Format(time.DateOnly),
				Amount: amount,
			})
		}
	}
	return events
}

// realDelta returns the row's signed effect on the account from its stored
// legs, and the account-side sort key that orders it.
func realDelta(r RealTx, account vo.Id) (vo.DecimalNumber, string) {
	zero := vo.NewDecimal("0")
	isSource := r.AccountID.Equal(account)
	switch r.Type {
	case model.TransactionTypeExpense:
		if isSource {
			return zero.Sub(r.Amount), r.SortKey
		}
	case model.TransactionTypeIncome:
		if isSource {
			return r.Amount, r.SortKey
		}
	case model.TransactionTypeTransfer:
		isRecipient := r.RecipientID != nil && r.RecipientID.Equal(account)
		switch {
		case isSource && isRecipient:
			return r.AmountRecipient.Sub(r.Amount), r.SortKey
		case isSource:
			return zero.Sub(r.Amount), r.SortKey
		case isRecipient:
			return r.AmountRecipient, r.RecipientSortKey
		}
	}
	return zero, ""
}

// takesMoneyOut keeps expense templates and transfers out to another account.
// Scheduled income is deliberately left out so the projection stays
// conservative.
func takesMoneyOut(t *model.RecurringTransaction, account vo.Id) bool {
	if !t.AccountID.Equal(account) {
		return false
	}
	switch t.Type {
	case model.TransactionTypeExpense:
		return true
	case model.TransactionTypeTransfer:
		return t.AccountRecipID == nil || !t.AccountRecipID.Equal(account)
	}
	return false
}

// Within a day: credits, then debits that are history, then real payments in
// the account's own order, then template payments. Money already gone today
// is applied before today's upcoming payments are tested.
func eventLess(a, b ProjectedEvent) bool {
	if !a.Date.Equal(b.Date) {
		return a.Date.Before(b.Date)
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra < rb
	}
	if a.DueAtKey != b.DueAtKey {
		return a.DueAtKey < b.DueAtKey
	}
	if a.SortKey != b.SortKey {
		return a.SortKey < b.SortKey
	}
	return a.ID.String() < b.ID.String()
}

const (
	rankCredit = iota
	rankHistoryDebit
	rankRealPayment
	rankTemplatePayment
)

func rank(e ProjectedEvent) int {
	switch {
	case !e.Delta.IsNegative():
		return rankCredit
	case !e.Payment:
		return rankHistoryDebit
	case e.Kind == model.PaymentKindTransaction:
		return rankRealPayment
	default:
		return rankTemplatePayment
	}
}

func midnight(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}
