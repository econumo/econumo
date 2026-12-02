// Package repo implements budget.Repository over the sqlc-generated
// queries. The exception to the usual whole-struct shim is BudgetsElementsLimit,
// whose column order diverges across engines (the sqlite table was rebuilt by a
// later migration), so its rows/params are mapped field-by-field.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	dombudget "github.com/econumo/econumo/internal/budget"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	budgetRow            = sqlitegen.Budget
	accessRow            = sqlitegen.BudgetsAccess
	folderRow            = sqlitegen.BudgetsFolder
	envelopeRow          = sqlitegen.BudgetsEnvelope
	elementRow           = sqlitegen.BudgetsElement
	limitRow             = sqlitegen.BudgetsElementsLimit
	upBudgetP            = sqlitegen.UpsertBudgetParams
	insBudgetP           = sqlitegen.InsertBudgetIfAbsentParams
	upAccessP            = sqlitegen.UpsertBudgetAccessParams
	upFolderP            = sqlitegen.UpsertBudgetFolderParams
	upEnvelopeP          = sqlitegen.UpsertBudgetEnvelopeParams
	replaceEnvelopeIconP = sqlitegen.ReplaceBudgetEnvelopeIconParams
	upElementP           = sqlitegen.UpsertBudgetElementParams
	upLimitP             = sqlitegen.UpsertBudgetLimitParams

	commentRow    = sqlitegen.BudgetsElementsComment
	commentJoined = sqlitegen.ListBudgetCommentsForWindowRow
	inCommentP    = sqlitegen.InsertBudgetCommentParams
)

type Repo struct {
	tx *backend.TxManager
	q  querier
}

var _ dombudget.Repository = (*Repo)(nil)

// NewRepo selects the engine adapter by driver name.
func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return &Repo{tx: tx, q: sqliteQuerier{}}
	case "postgresql":
		return &Repo{tx: tx, q: pgsqlQuerier{}}
	default:
		panic("budgetrepo: unknown database driver " + driver)
	}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) NextIdentity() vo.Id { return vo.NewId() }

func (r *Repo) GetByID(ctx context.Context, id vo.Id) (*model.Budget, error) {
	row, err := r.q.GetBudget(ctx, r.db(ctx), id.String())
	if err != nil {
		return nil, mapNotFound(err, "Budget not found")
	}
	return hydrateBudget(row)
}

func (r *Repo) ListForUser(ctx context.Context, userID vo.Id) ([]*model.Budget, error) {
	rows, err := r.q.ListBudgetsForUser(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.Budget, 0, len(rows))
	for _, row := range rows {
		b, herr := hydrateBudget(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, b)
	}
	return out, nil
}

func (r *Repo) Save(ctx context.Context, b *model.Budget) error {
	return r.q.UpsertBudget(ctx, r.db(ctx), upBudgetP{
		ID: b.ID.String(), CurrencyID: b.CurrencyID.String(), UserID: b.UserID.String(),
		Name: b.Name, StartedAt: b.StartedAt, EndedAt: b.EndedAt, IsArchived: b.IsArchived,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt, PeriodStartDay: int16(b.PeriodStartDay),
	})
}

func (r *Repo) InsertIfAbsent(ctx context.Context, b *model.Budget) (bool, error) {
	n, err := r.q.InsertBudgetIfAbsent(ctx, r.db(ctx), insBudgetP{
		ID: b.ID.String(), CurrencyID: b.CurrencyID.String(), UserID: b.UserID.String(),
		Name: b.Name, StartedAt: b.StartedAt, EndedAt: b.EndedAt, IsArchived: b.IsArchived,
		CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt, PeriodStartDay: int16(b.PeriodStartDay),
	})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *Repo) Delete(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudget(ctx, r.db(ctx), id.String())
}

func (r *Repo) ListOwnedIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListBudgetIDsByOwner(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) MemberAccounts(ctx context.Context, budgetID vo.Id) ([]model.BudgetAccount, error) {
	rows, err := r.q.ListBudgetAccounts(ctx, r.db(ctx), budgetID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.BudgetAccount, 0, len(rows))
	for _, row := range rows {
		id, perr := vo.ParseId(row.AccountID)
		if perr != nil {
			return nil, perr
		}
		out = append(out, model.BudgetAccount{AccountID: id, IsSavings: row.IsSavings, CreatedAt: row.CreatedAt})
	}
	return out, nil
}

func (r *Repo) AddAccount(ctx context.Context, budgetID, accountID vo.Id, isSavings bool, now time.Time) error {
	return r.q.AddBudgetAccount(ctx, r.db(ctx), sqlitegen.AddBudgetAccountParams{
		BudgetID: budgetID.String(), AccountID: accountID.String(), IsSavings: isSavings, CreatedAt: now,
	})
}

func (r *Repo) SetAccountSavings(ctx context.Context, budgetID, accountID vo.Id, isSavings bool) error {
	return r.q.SetBudgetAccountSavings(ctx, r.db(ctx), budgetID.String(), accountID.String(), isSavings)
}

func (r *Repo) LockSavingsElement(ctx context.Context, budgetID, accountID vo.Id) error {
	return r.q.LockSavingsElement(ctx, r.db(ctx), budgetID.String(), accountID.String())
}

func (r *Repo) SavingsElementHasData(ctx context.Context, budgetID, accountID vo.Id) (bool, error) {
	return r.q.SavingsElementHasData(ctx, r.db(ctx), budgetID.String(), accountID.String())
}

func (r *Repo) RemoveAccount(ctx context.Context, budgetID, accountID vo.Id) error {
	return r.q.RemoveBudgetAccount(ctx, r.db(ctx), budgetID.String(), accountID.String())
}

func (r *Repo) RemoveAccountsOwnedBy(ctx context.Context, budgetID, ownerID vo.Id) error {
	return r.q.RemoveBudgetAccountsOwnedBy(ctx, r.db(ctx), budgetID.String(), ownerID.String())
}

func (r *Repo) ListAccess(ctx context.Context, budgetID vo.Id) ([]*model.BudgetAccess, error) {
	rows, err := r.q.ListBudgetAccess(ctx, r.db(ctx), budgetID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetAccess, 0, len(rows))
	for _, row := range rows {
		a, herr := hydrateAccess(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, a)
	}
	return out, nil
}

func (r *Repo) GetAccess(ctx context.Context, budgetID, userID vo.Id) (*model.BudgetAccess, error) {
	row, err := r.q.GetBudgetAccess(ctx, r.db(ctx), budgetID.String(), userID.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetAccess not found")
	}
	return hydrateAccess(row)
}

func (r *Repo) SaveAccess(ctx context.Context, a *model.BudgetAccess) error {
	return r.q.UpsertBudgetAccess(ctx, r.db(ctx), upAccessP{
		BudgetID: a.BudgetID.String(), UserID: a.UserID.String(), Role: a.Role.Int16(),
		IsAccepted: a.IsAccepted, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	})
}

func (r *Repo) DeleteAccess(ctx context.Context, budgetID, userID vo.Id) error {
	return r.q.DeleteBudgetAccess(ctx, r.db(ctx), budgetID.String(), userID.String())
}

func (r *Repo) ListMemberIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListBudgetIDsByAccessUser(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListFolders(ctx context.Context, budgetID vo.Id) ([]*model.BudgetFolder, error) {
	rows, err := r.q.ListBudgetFolders(ctx, r.db(ctx), budgetID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetFolder, 0, len(rows))
	for _, row := range rows {
		f, herr := hydrateFolder(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, f)
	}
	return out, nil
}

func (r *Repo) GetFolder(ctx context.Context, id vo.Id) (*model.BudgetFolder, error) {
	row, err := r.q.GetBudgetFolder(ctx, r.db(ctx), id.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetFolder not found")
	}
	return hydrateFolder(row)
}

func (r *Repo) SaveFolder(ctx context.Context, f *model.BudgetFolder) error {
	return r.q.UpsertBudgetFolder(ctx, r.db(ctx), upFolderP{
		ID: f.ID.String(), BudgetID: f.BudgetID.String(), Name: f.Name, Side: string(f.Side), SortKey: string(f.SortKey), CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt,
	})
}

func (r *Repo) DeleteFolder(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudgetFolder(ctx, r.db(ctx), id.String())
}

func (r *Repo) ListEnvelopes(ctx context.Context, budgetID vo.Id) ([]*model.BudgetEnvelope, error) {
	rows, err := r.q.ListBudgetEnvelopes(ctx, r.db(ctx), budgetID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetEnvelope, 0, len(rows))
	for _, row := range rows {
		e, herr := hydrateEnvelope(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Repo) GetEnvelope(ctx context.Context, id vo.Id) (*model.BudgetEnvelope, error) {
	row, err := r.q.GetBudgetEnvelope(ctx, r.db(ctx), id.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetEnvelope not found")
	}
	return hydrateEnvelope(row)
}

func (r *Repo) SaveEnvelope(ctx context.Context, e *model.BudgetEnvelope) error {
	return r.q.UpsertBudgetEnvelope(ctx, r.db(ctx), upEnvelopeP{
		ID: e.ID.String(), BudgetID: e.BudgetID.String(), Name: strPtr(e.Name),
		Icon: strPtr(e.Icon), IsArchived: e.IsArchived, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	})
}

func (r *Repo) ReplaceEnvelopeIcon(ctx context.Context, budgetID, id vo.Id, from, to string, now time.Time) (bool, error) {
	n, err := r.q.ReplaceBudgetEnvelopeIcon(ctx, r.db(ctx), replaceEnvelopeIconP{
		Icon: &to, UpdatedAt: now, ID: id.String(), BudgetID: budgetID.String(), Icon_2: &from,
	})
	return n > 0, err
}

func (r *Repo) DeleteEnvelope(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudgetEnvelope(ctx, r.db(ctx), id.String())
}

func (r *Repo) EnvelopeCategoryIDs(ctx context.Context, envelopeID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListEnvelopeCategoryIDs(ctx, r.db(ctx), envelopeID.String())
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) AddEnvelopeCategory(ctx context.Context, envelopeID, categoryID vo.Id) error {
	return r.q.AddEnvelopeCategory(ctx, r.db(ctx), envelopeID.String(), categoryID.String())
}

func (r *Repo) RemoveEnvelopeCategory(ctx context.Context, envelopeID, categoryID vo.Id) error {
	return r.q.RemoveEnvelopeCategory(ctx, r.db(ctx), envelopeID.String(), categoryID.String())
}

func (r *Repo) ListElements(ctx context.Context, budgetID vo.Id) ([]*model.BudgetElement, error) {
	rows, err := r.q.ListBudgetElements(ctx, r.db(ctx), budgetID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetElement, 0, len(rows))
	for _, row := range rows {
		e, herr := hydrateElement(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Repo) GetElement(ctx context.Context, id vo.Id) (*model.BudgetElement, error) {
	row, err := r.q.GetBudgetElement(ctx, r.db(ctx), id.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetElement not found")
	}
	return hydrateElement(row)
}

func (r *Repo) GetElementByExternal(ctx context.Context, budgetID, externalID vo.Id) (*model.BudgetElement, error) {
	row, err := r.q.GetBudgetElementByExternal(ctx, r.db(ctx), budgetID.String(), externalID.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetElement not found")
	}
	return hydrateElement(row)
}

func (r *Repo) GetElementByExternalForWrite(ctx context.Context, budgetID, externalID vo.Id) (*model.BudgetElement, error) {
	row, err := r.q.GetBudgetElementByExternalForWrite(ctx, r.db(ctx), budgetID.String(), externalID.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetElement not found")
	}
	return hydrateElement(row)
}

func (r *Repo) SaveElement(ctx context.Context, e *model.BudgetElement) error {
	return r.q.UpsertBudgetElement(ctx, r.db(ctx), upElementP{
		ID: e.ID.String(), BudgetID: e.BudgetID.String(), CurrencyID: idPtr(e.CurrencyID),
		FolderID: idPtr(e.FolderID), ExternalID: e.ExternalID.String(), Type: e.Type.Int16(),
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, SortKey: string(e.SortKey),
	})
}

func (r *Repo) ListElementsByExternal(ctx context.Context, externalID vo.Id) ([]*model.BudgetElement, error) {
	rows, err := r.q.ListBudgetElementsByExternal(ctx, r.db(ctx), externalID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetElement, 0, len(rows))
	for _, row := range rows {
		e, herr := hydrateElement(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, e)
	}
	return out, nil
}

func (r *Repo) RepointElement(ctx context.Context, id, externalID vo.Id, updatedAt time.Time) error {
	return r.q.RepointBudgetElement(ctx, r.db(ctx), id.String(), externalID.String(), updatedAt)
}

func (r *Repo) DeleteElement(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudgetElement(ctx, r.db(ctx), id.String())
}

func (r *Repo) ListLimitsForPeriod(ctx context.Context, budgetID vo.Id, period time.Time) ([]*model.BudgetElementLimit, error) {
	rows, err := r.q.ListBudgetLimitsForPeriod(ctx, r.db(ctx), budgetID.String(), period)
	if err != nil {
		return nil, err
	}
	return hydrateLimits(rows)
}

// ListLimitsFrom returns every limit of a budget's elements at or after `from`
// (clone copies forward-looking plans only).
func (r *Repo) ListLimitsFrom(ctx context.Context, budgetID vo.Id, from time.Time) ([]*model.BudgetElementLimit, error) {
	rows, err := r.q.ListBudgetLimitsFrom(ctx, r.db(ctx), budgetID.String(), from)
	if err != nil {
		return nil, err
	}
	return hydrateLimits(rows)
}

func (r *Repo) ListLimitsByElement(ctx context.Context, elementID vo.Id) ([]*model.BudgetElementLimit, error) {
	rows, err := r.q.ListBudgetLimitsByElement(ctx, r.db(ctx), elementID.String())
	if err != nil {
		return nil, err
	}
	return hydrateLimits(rows)
}

func hydrateLimits(rows []limitRow) ([]*model.BudgetElementLimit, error) {
	out := make([]*model.BudgetElementLimit, 0, len(rows))
	for _, row := range rows {
		l, herr := hydrateLimit(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, l)
	}
	return out, nil
}

func (r *Repo) GetLimit(ctx context.Context, elementID vo.Id, period time.Time) (*model.BudgetElementLimit, error) {
	row, err := r.q.GetBudgetLimit(ctx, r.db(ctx), elementID.String(), period)
	if err != nil {
		return nil, mapNotFound(err, "BudgetElementLimit not found")
	}
	return hydrateLimit(row)
}

func (r *Repo) SaveLimit(ctx context.Context, l *model.BudgetElementLimit) error {
	return r.q.UpsertBudgetLimit(ctx, r.db(ctx), upLimitP{
		ID: l.ID.String(), ElementID: l.ElementID.String(), Period: l.Period,
		CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt, Amount: l.Amount.String(),
	})
}

func (r *Repo) DeleteLimit(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudgetLimit(ctx, r.db(ctx), id.String())
}

func (r *Repo) DeleteLimitsByBudget(ctx context.Context, budgetID vo.Id) error {
	return r.q.DeleteBudgetLimitsByBudget(ctx, r.db(ctx), budgetID.String())
}

func (r *Repo) ListCommentsForWindow(ctx context.Context, budgetID vo.Id, from, to time.Time, limit int) ([]model.BudgetCommentRow, error) {
	rows, err := r.q.ListBudgetCommentsForWindow(ctx, r.db(ctx), budgetID.String(), from, to, limit)
	if err != nil {
		return nil, err
	}
	out := make([]model.BudgetCommentRow, 0, len(rows))
	for _, row := range rows {
		hydrated, herr := hydrateCommentRow(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, *hydrated)
	}
	return out, nil
}

func (r *Repo) GetCommentRow(ctx context.Context, id vo.Id) (*model.BudgetCommentRow, error) {
	row, err := r.q.GetBudgetComment(ctx, r.db(ctx), id.String())
	if err != nil {
		return nil, mapNotFound(err, "BudgetElementComment not found")
	}
	return hydrateCommentRow(row)
}

func (r *Repo) InsertComment(ctx context.Context, c *model.BudgetElementComment) error {
	return r.q.InsertBudgetComment(ctx, r.db(ctx), inCommentP{
		ID: c.ID.String(), ElementID: c.ElementID.String(), Period: c.Period, UserID: c.UserID.String(),
		Comment: c.Comment, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	})
}

func (r *Repo) UpdateCommentText(ctx context.Context, c *model.BudgetElementComment) error {
	return r.q.UpdateBudgetCommentText(ctx, r.db(ctx), c.ID.String(), c.Comment, c.UpdatedAt)
}

func (r *Repo) DeleteComment(ctx context.Context, id vo.Id) error {
	return r.q.DeleteBudgetComment(ctx, r.db(ctx), id.String())
}

// ListCommentsFrom returns the comments at or after a month (clone).
func (r *Repo) ListCommentsFrom(ctx context.Context, budgetID vo.Id, from time.Time) ([]*model.BudgetElementComment, error) {
	rows, err := r.q.ListBudgetCommentsFrom(ctx, r.db(ctx), budgetID.String(), from)
	if err != nil {
		return nil, err
	}
	out := make([]*model.BudgetElementComment, 0, len(rows))
	for _, row := range rows {
		c, herr := hydrateComment(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, c)
	}
	return out, nil
}

func (r *Repo) RepointComments(ctx context.Context, srcElementID, dstElementID vo.Id) error {
	return r.q.RepointBudgetComments(ctx, r.db(ctx), dstElementID.String(), srcElementID.String())
}

func (r *Repo) DeleteCommentsByBudget(ctx context.Context, budgetID vo.Id) error {
	return r.q.DeleteBudgetCommentsByBudget(ctx, r.db(ctx), budgetID.String())
}

func hydrateBudget(row budgetRow) (*model.Budget, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	currencyID, err := vo.ParseId(row.CurrencyID)
	if err != nil {
		return nil, err
	}
	return &model.Budget{ID: id, UserID: userID, Name: row.Name, CurrencyID: currencyID, StartedAt: row.StartedAt, EndedAt: row.EndedAt, IsArchived: row.IsArchived, PeriodStartDay: int(row.PeriodStartDay), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateAccess(row accessRow) (*model.BudgetAccess, error) {
	budgetID, err := vo.ParseId(row.BudgetID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	// BudgetAccess has no separate id column (PK is budget+user); ID is a
	// stand-in equal to BudgetID (the access entity's ID is unused on the wire).
	return &model.BudgetAccess{ID: budgetID, BudgetID: budgetID, UserID: userID, Role: model.BudgetRole(row.Role), IsAccepted: row.IsAccepted, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateFolder(row folderRow) (*model.BudgetFolder, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	budgetID, err := vo.ParseId(row.BudgetID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetFolder{ID: id, BudgetID: budgetID, Name: row.Name, Side: model.FolderSide(row.Side), SortKey: sortkey.Key(row.SortKey), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateEnvelope(row envelopeRow) (*model.BudgetEnvelope, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	budgetID, err := vo.ParseId(row.BudgetID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetEnvelope{ID: id, BudgetID: budgetID, Name: derefStr(row.Name), Icon: derefStr(row.Icon), IsArchived: row.IsArchived, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateElement(row elementRow) (*model.BudgetElement, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	budgetID, err := vo.ParseId(row.BudgetID)
	if err != nil {
		return nil, err
	}
	externalID, err := vo.ParseId(row.ExternalID)
	if err != nil {
		return nil, err
	}
	currencyID, err := parseOpt(row.CurrencyID)
	if err != nil {
		return nil, err
	}
	folderID, err := parseOpt(row.FolderID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetElement{ID: id, BudgetID: budgetID, ExternalID: externalID, Type: model.ElementType(row.Type), CurrencyID: currencyID, FolderID: folderID, SortKey: sortkey.Key(row.SortKey), CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateLimit(row limitRow) (*model.BudgetElementLimit, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	elementID, err := vo.ParseId(row.ElementID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetElementLimit{ID: id, ElementID: elementID, Amount: vo.NewDecimal(row.Amount), Period: row.Period, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}, nil
}

func hydrateComment(row commentRow) (*model.BudgetElementComment, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	elementID, err := vo.ParseId(row.ElementID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetElementComment{
		ID: id, ElementID: elementID, Period: row.Period, UserID: userID, Comment: row.Comment,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}, nil
}

func hydrateCommentRow(row commentJoined) (*model.BudgetCommentRow, error) {
	c, err := hydrateComment(commentRow{
		ID: row.ID, ElementID: row.ElementID, Period: row.Period, UserID: row.UserID, Comment: row.Comment,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	})
	if err != nil {
		return nil, err
	}
	budgetID, err := vo.ParseId(row.BudgetID)
	if err != nil {
		return nil, err
	}
	externalID, err := vo.ParseId(row.ExternalID)
	if err != nil {
		return nil, err
	}
	return &model.BudgetCommentRow{
		Comment: *c, BudgetID: budgetID, ExternalID: externalID,
		AuthorName: row.AuthorName, AuthorAvatar: row.AuthorAvatar,
	}, nil
}

func mapNotFound(err error, msg string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errs.NewNotFound(msg)
	}
	return err
}

func parseIDs(ss []string) ([]vo.Id, error) {
	out := make([]vo.Id, 0, len(ss))
	for _, s := range ss {
		id, err := vo.ParseId(s)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func parseOpt(s *string) (*vo.Id, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := vo.ParseId(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func idPtr(id *vo.Id) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func strPtr(s string) *string { return &s }

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
