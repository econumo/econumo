// The Account entity: the Account aggregate root. The repository interfaces,
// use-case services, and their request/result DTOs stay in internal/account.
//
// The account's balance and per-user position are NOT part of the Account
// entity: the balance is computed from the transactions table and the
// position lives in a per-user options table, both resolved in the repo/api
// layers. The entity carries only the account's own columns. Folder
// membership likewise lives in a join table, not on the entity.
package model

import (
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

// Account is the account aggregate root. Fields are validated on the way in by
// the application layer; the entity holds already-valid state. Soft delete: an
// account is marked IsDeleted rather than removed. Fields are exported for
// direct read access; all writes after construction go through the mutators.
type Account struct {
	ID         vo.Id
	UserID     vo.Id
	CurrencyID vo.Id
	Name       string
	Kind       AccountKind
	// NegativeLimit is how far below zero the balance may go; nil when the
	// kind takes no limit or none is set.
	NegativeLimit *vo.DecimalNumber
	Icon          string
	IsDeleted     bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// TransactionsRevision is read-only: it moves only through the revision
	// bumper, never through Save.
	TransactionsRevision int64
}

// ImportAccountIcon is the icon the CSV import gives the accounts it creates.
const ImportAccountIcon = PlaceholderIcon

// NewAccount constructs a freshly-created account of kind none. The
// initial balance is applied separately by the service as a correction
// transaction; position is stored per-user.
func NewAccount(id, userID, currencyID vo.Id, name, icon string, now time.Time) *Account {
	return &Account{
		ID: id, UserID: userID, CurrencyID: currencyID, Name: name,
		Kind: KindNone, Icon: icon, CreatedAt: now, UpdatedAt: now,
	}
}

func (a *Account) UpdateName(name string, now time.Time) {
	if a.Name != name {
		a.Name = name
		a.UpdatedAt = now
	}
}

// SetKind stores the limit only for a kind that takes one and reports whether
// anything changed.
func (a *Account) SetKind(kind AccountKind, limit *vo.DecimalNumber, now time.Time) bool {
	if !KindOrNone(kind).TakesLimit {
		limit = nil
	}
	same := a.Kind == kind
	switch {
	case a.NegativeLimit == nil && limit == nil:
	case a.NegativeLimit != nil && limit != nil && a.NegativeLimit.Equals(*limit):
	default:
		same = false
	}
	if same {
		return false
	}
	a.Kind = kind
	a.NegativeLimit = limit
	a.UpdatedAt = now
	return true
}

func (a *Account) UpdateIcon(icon string, now time.Time) {
	if a.Icon != icon {
		a.Icon = icon
		a.UpdatedAt = now
	}
}

func (a *Account) UpdateCurrency(currencyID vo.Id, now time.Time) {
	if !a.CurrencyID.Equal(currencyID) {
		a.CurrencyID = currencyID
		a.UpdatedAt = now
	}
}

// Delete soft-deletes the account, bumping UpdatedAt only on a real change.
func (a *Account) Delete(now time.Time) {
	if !a.IsDeleted {
		a.IsDeleted = true
		a.UpdatedAt = now
	}
}

// AccountCorrection is a balance-correction transaction to insert (account
// create with non-zero balance, or update changing the balance).
type AccountCorrection struct {
	ID          vo.Id
	UserID      vo.Id
	AccountID   vo.Id
	Description string
	Type        int16 // 0 expense, 1 income
	Amount      string
	SpentAt     time.Time
	CreatedAt   time.Time
}
