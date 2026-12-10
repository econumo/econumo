// Package repo implements transaction.Repository over the sqlc-generated
// queries, both engines. The static queries use the canonical (sqlite-typed)
// shim; the dynamic ListByAccountIDs (variadic IN list, optional period) is
// hand-built per engine because sqlc does not handle dynamic IN sets portably.
package repo

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/infra/txorder"
	"github.com/econumo/econumo/internal/infra/txrevision"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	domtransaction "github.com/econumo/econumo/internal/transaction"
)

type (
	txRow             = sqlitegen.Transaction
	upsertParams      = sqlitegen.UpsertTransactionParams
	linkParams        = sqlitegen.LinkTransactionToRecurringParams
	exportAcctRow     = sqlitegen.ListExportAccountsForUserRow
	insertLabelParams = sqlitegen.InsertTransactionLabelParams
)

type querier interface {
	GetTransactionByID(ctx context.Context, db backend.DBTX, id string) (txRow, error)
	LockTransactionRow(ctx context.Context, db backend.DBTX, id string) error
	UpsertTransaction(ctx context.Context, db backend.DBTX, p upsertParams) error
	LinkTransactionToRecurring(ctx context.Context, db backend.DBTX, p linkParams) error
	DeleteTransaction(ctx context.Context, db backend.DBTX, id string) error
	ListTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID string) ([]txRow, error)
	ListExportAccountsForUser(ctx context.Context, db backend.DBTX, userID string) ([]exportAcctRow, error)
	DeleteTransactionLabels(ctx context.Context, db backend.DBTX, transactionID string) error
	InsertTransactionLabel(ctx context.Context, db backend.DBTX, p insertLabelParams) error
	ReassignAuthorInForeignAccounts(ctx context.Context, db backend.DBTX, userID string) error
	ListCrossOwnerTransfers(ctx context.Context, db backend.DBTX, userID string) ([]crossOwnerRow, error)
	InsertWipeCorrection(ctx context.Context, db backend.DBTX, p wipeCorrectionRow) error
	LockRecurringTemplatesForWipe(ctx context.Context, db backend.DBTX, userID string) error
	ExistsTransactionCreatedForUser(ctx context.Context, db backend.DBTX, userID string, from, until time.Time) (bool, error)
}

// ExportAccountRow is one accessible account (own + shared) with its currency
// code, for the CSV export. Field-identical across engines.
type ExportAccountRow = exportAcctRow

// ListExportAccountsForUser returns the user's accessible accounts (own + shared
// via accounts_access, not deleted) with their currency code joined.
func (r *Repo) ListExportAccountsForUser(ctx context.Context, userID vo.Id) ([]ExportAccountRow, error) {
	return r.q.ListExportAccountsForUser(ctx, r.db(ctx), userID.String())
}

// Repo implements transaction.Repository.
type Repo struct {
	tx     *backend.TxManager
	q      querier
	driver string
	rev    *txrevision.Bumper
	order  *txorder.Placer
}

var _ domtransaction.Repository = (*Repo)(nil)

// NewRepo selects the engine adapter by driver name.
func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return &Repo{tx: tx, q: sqliteQuerier{}, driver: driver, rev: txrevision.New(driver, tx), order: txorder.New(driver, tx)}
	case "postgresql":
		return &Repo{tx: tx, q: pgsqlQuerier{}, driver: driver, rev: txrevision.New(driver, tx), order: txorder.New(driver, tx)}
	default:
		panic("transactionrepo: unknown database driver " + driver)
	}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

// NextIdentity allocates a fresh transaction id.
func (r *Repo) NextIdentity() vo.Id { return vo.NewId() }

// GetByID loads a transaction by id.
func (r *Repo) GetByID(ctx context.Context, id vo.Id) (*model.Transaction, error) {
	row, err := r.q.GetTransactionByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Transaction not found")
		}
		return nil, err
	}
	return hydrate(row)
}

func (r *Repo) LockRow(ctx context.Context, id vo.Id) error {
	return r.q.LockTransactionRow(ctx, r.db(ctx), id.String())
}

// Save upserts a transaction. A re-save may move the row to other accounts, so
// the accounts it sits on now are bumped before the write and the new ones after.
func (r *Repo) Save(ctx context.Context, t *model.Transaction) error {
	if err := r.rev.BumpWhere(ctx, "id = ?", t.ID.String()); err != nil {
		return err
	}
	return r.write(ctx, t)
}

// saveNew is Save for an id from NextIdentity: no such row exists yet, so
// there are no previous accounts to look up. A CSV import writes thousands.
func (r *Repo) saveNew(ctx context.Context, t *model.Transaction) error {
	return r.write(ctx, t)
}

func (r *Repo) write(ctx context.Context, t *model.Transaction) error {
	if err := r.place(ctx, t); err != nil {
		return err
	}
	if err := r.q.UpsertTransaction(ctx, r.db(ctx), upsertParams{
		ID:                 t.ID.String(),
		UserID:             t.UserID.String(),
		AccountID:          t.AccountID.String(),
		AccountRecipientID: idPtr(t.AccountRecipID),
		CategoryID:         idPtr(t.CategoryID),
		PayeeID:            idPtr(t.PayeeID),
		TagID:              idPtr(t.TagID),
		Description:        t.Description,
		CreatedAt:          t.CreatedAt,
		UpdatedAt:          t.UpdatedAt,
		SpentAt:            t.SpentAt,
		Type:               t.Type.Int16(),
		Amount:             t.Amount,
		AmountRecipient:    t.AmountRecipient,
		RecurringID:        idPtr(t.RecurringID),
		SortKey:            t.SortKey,
		RecipientSortKey:   t.RecipientSortKey,
	}); err != nil {
		return err
	}
	recipient := ""
	if t.AccountRecipID != nil {
		recipient = t.AccountRecipID.String()
	}
	if err := r.rev.Bump(ctx, t.AccountID.String(), recipient); err != nil {
		return err
	}
	r.markBumped(ctx, t.ID.String())
	return nil
}

// place gives a row without a key on a side (new, or moved to another day or
// account by Update) the top of its day there. Every write goes through here,
// so no caller can store an unplaced row.
func (r *Repo) place(ctx context.Context, t *model.Transaction) error {
	if t.SortKey == "" {
		top, err := r.order.Top(ctx, t.AccountID.String(), t.SpentAt)
		if err != nil {
			return err
		}
		t.SortKey = top
	}
	if !t.Type.IsTransfer() || t.AccountRecipID == nil {
		t.RecipientSortKey = nil
		return nil
	}
	if t.RecipientSortKey == nil {
		top, err := r.order.Top(ctx, t.AccountRecipID.String(), t.SpentAt)
		if err != nil {
			return err
		}
		t.RecipientSortKey = &top
	}
	return nil
}

type bumpedRowsKey struct{}

type rowSet struct {
	mu  sync.Mutex
	ids map[string]struct{}
}

// Rows whose current accounts are already queued for this DB transaction's
// revision bump, so a later write to the same row need not read it again.
func (r *Repo) bumpedRows(ctx context.Context) *rowSet {
	v, inTx := r.tx.TxValue(ctx, bumpedRowsKey{}, func() any { return &rowSet{ids: map[string]struct{}{}} })
	if !inTx {
		return nil
	}
	return v.(*rowSet)
}

func (r *Repo) markBumped(ctx context.Context, id string) {
	if set := r.bumpedRows(ctx); set != nil {
		set.mu.Lock()
		set.ids[id] = struct{}{}
		set.mu.Unlock()
	}
}

func (r *Repo) isBumped(ctx context.Context, id string) bool {
	set := r.bumpedRows(ctx)
	if set == nil {
		return false
	}
	set.mu.Lock()
	defer set.mu.Unlock()
	_, ok := set.ids[id]
	return ok
}

// ReplaceLabels rewrites a transaction's label links. The caller runs this
// inside the same tx as Save, so the delete-then-insert is atomic and a
// re-save is idempotent (never duplicates a pair).
func (r *Repo) ReplaceLabels(ctx context.Context, transactionID vo.Id, labelIDs []vo.Id) error {
	if !r.isBumped(ctx, transactionID.String()) {
		if err := r.rev.BumpWhere(ctx, "id = ?", transactionID.String()); err != nil {
			return err
		}
	}
	db := r.db(ctx)
	if err := r.q.DeleteTransactionLabels(ctx, db, transactionID.String()); err != nil {
		return err
	}
	for _, id := range labelIDs {
		if err := r.q.InsertTransactionLabel(ctx, db, insertLabelParams{
			TransactionID: transactionID.String(),
			LabelID:       id.String(),
		}); err != nil {
			return err
		}
	}
	return nil
}

// labelsByTransactionIDsChunkSize bounds each round trip's IN list well under
// either engine's bind-param ceiling (SQLite 32766, PostgreSQL 65535): unlike
// the account-bounded queries elsewhere in this file, the caller here is a
// transaction count (CSV export, an unpaginated list endpoint), which is not
// naturally small, so the batch loader chunks itself rather than trusting
// every call site to pre-page its ids.
const labelsByTransactionIDsChunkSize = 500

// LabelsByTransactionIDs batch-loads label ids for many transactions, keyed by
// transaction id. hydrate is per-row and takes no ctx, so labels are attached
// after hydration by the caller; loading per row here would be an N+1 on
// every list endpoint. An empty ids is a no-op on SQLite but a syntax error on
// PostgreSQL ("IN ()"), so it short-circuits before building the query.
func (r *Repo) LabelsByTransactionIDs(ctx context.Context, ids []vo.Id) (map[string][]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out := make(map[string][]string, len(ids))
	for len(ids) > 0 {
		n := len(ids)
		if n > labelsByTransactionIDsChunkSize {
			n = labelsByTransactionIDsChunkSize
		}
		chunk := ids[:n]
		ids = ids[n:]
		if err := r.labelsByTransactionIDsChunk(ctx, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repo) labelsByTransactionIDsChunk(ctx context.Context, ids []vo.Id, out map[string][]string) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id.String()
	}
	// ORDER BY pins row order across engines (see ListByAccountIDs above for the
	// same hazard): without it, SQLite satisfies the query from the
	// (transaction_id, label_id) PK index (label_id order) while PostgreSQL
	// seq-scans a small table in insertion order, so the label slice per
	// transaction would diverge between engines.
	query := "SELECT transaction_id, label_id FROM transactions_labels WHERE transaction_id IN (" +
		placeholders(r.driver, 1, len(args)) + ") ORDER BY transaction_id, label_id"
	rows, err := r.db(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var txID, labelID string
		if err := rows.Scan(&txID, &labelID); err != nil {
			return err
		}
		out[txID] = append(out[txID], labelID)
	}
	return rows.Err()
}

// TransactionsRevisions is hand-built like ListByAccountIDs: a dynamic IN list.
func (r *Repo) TransactionsRevisions(ctx context.Context, accountIDs []vo.Id) (map[string]int64, error) {
	out := make(map[string]int64, len(accountIDs))
	if len(accountIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(accountIDs))
	for i, id := range accountIDs {
		args[i] = id.String()
	}
	query := "SELECT id, transactions_revision FROM accounts WHERE id IN (" + placeholders(r.driver, 1, len(args)) + ")"
	rows, err := r.db(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var rev int64
		if err := rows.Scan(&id, &rev); err != nil {
			return nil, err
		}
		out[id] = rev
	}
	return out, rows.Err()
}

// ImportMarks reads import_transaction_links, a table the imports feature
// owns. This is the one place the transaction feature touches it — SQL, not a
// Go import, so archtest cannot see the coupling; keep it here and nowhere
// else. Chunked like LabelsByTransactionIDs; an empty id slice never reaches the IN list.
func (r *Repo) ImportMarks(ctx context.Context, ids []vo.Id) (map[string]model.TransactionImportMark, error) {
	out := make(map[string]model.TransactionImportMark, len(ids))
	for len(ids) > 0 {
		n := len(ids)
		if n > labelsByTransactionIDsChunkSize {
			n = labelsByTransactionIDsChunkSize
		}
		chunk := ids[:n]
		ids = ids[n:]
		if err := r.importMarksChunk(ctx, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repo) importMarksChunk(ctx context.Context, ids []vo.Id, out map[string]model.TransactionImportMark) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id.String()
	}
	query := "SELECT transaction_id, MAX(CASE WHEN assigned_by = 'ai' THEN 1 ELSE 0 END) FROM import_transaction_links WHERE transaction_id IN (" +
		placeholders(r.driver, 1, len(args)) + ") GROUP BY transaction_id"
	rows, err := r.db(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var txID string
		var ai int64
		if err := rows.Scan(&txID, &ai); err != nil {
			return err
		}
		out[txID] = model.TransactionImportMark{Imported: true, AIAssigned: ai == 1}
	}
	return rows.Err()
}

// LinkRecurring stamps recurring_id on an existing transaction (Save never
// touches the column, so an explicit link needs this dedicated write).
func (r *Repo) LinkRecurring(ctx context.Context, id, recurringID vo.Id, now time.Time) error {
	if err := r.rev.BumpWhere(ctx, "id = ?", id.String()); err != nil {
		return err
	}
	rid := recurringID.String()
	return r.q.LinkTransactionToRecurring(ctx, r.db(ctx), linkParams{
		ID:          id.String(),
		RecurringID: &rid,
		UpdatedAt:   now,
	})
}

// Delete removes a transaction by id.
func (r *Repo) Delete(ctx context.Context, id vo.Id) error {
	if err := r.rev.BumpWhere(ctx, "id = ?", id.String()); err != nil {
		return err
	}
	return r.q.DeleteTransaction(ctx, r.db(ctx), id.String())
}

// ListByAccount returns transactions on an account (source or recipient).
func (r *Repo) ListByAccount(ctx context.Context, accountID vo.Id) ([]*model.Transaction, error) {
	s := accountID.String()
	rows, err := r.q.ListTransactionsByAccount(ctx, r.db(ctx), s)
	if err != nil {
		return nil, err
	}
	return hydrateAll(rows)
}

// DayKeys reads the side keys of accountID's day. A transfer with the account
// on both sides cannot exist, so each row appears once.
func (r *Repo) DayKeys(ctx context.Context, accountID vo.Id, spentAt time.Time) (map[string]string, error) {
	start, end := txorder.DayBounds(spentAt)
	from, to := start.Format(datetime.Layout), end.Format(datetime.Layout)
	q := `SELECT id, sort_key FROM transactions WHERE account_id = ` + placeholders(r.driver, 1, 1) +
		` AND spent_at >= ` + placeholders(r.driver, 2, 1) + ` AND spent_at < ` + placeholders(r.driver, 3, 1) +
		` UNION ALL SELECT id, recipient_sort_key FROM transactions WHERE account_recipient_id = ` + placeholders(r.driver, 4, 1) +
		` AND spent_at >= ` + placeholders(r.driver, 5, 1) + ` AND spent_at < ` + placeholders(r.driver, 6, 1)
	id := accountID.String()
	rows, err := r.db(ctx).QueryContext(ctx, q, id, from, to, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var txID string
		var key sql.NullString
		if err := rows.Scan(&txID, &key); err != nil {
			return nil, err
		}
		out[txID] = key.String
	}
	return out, rows.Err()
}

// SetSideKey writes the key of whichever side of id sits on accountID. The
// row's revision moves on both of its accounts: both download it.
func (r *Repo) SetSideKey(ctx context.Context, accountID, id vo.Id, key string) error {
	if err := r.rev.BumpWhere(ctx, "id = ?", id.String()); err != nil {
		return err
	}
	q := `UPDATE transactions SET
		sort_key = CASE WHEN account_id = ` + placeholders(r.driver, 1, 1) + ` THEN ` + placeholders(r.driver, 2, 1) + ` ELSE sort_key END,
		recipient_sort_key = CASE WHEN account_id <> ` + placeholders(r.driver, 3, 1) + ` AND account_recipient_id = ` + placeholders(r.driver, 4, 1) +
		` THEN ` + placeholders(r.driver, 5, 1) + ` ELSE recipient_sort_key END
		WHERE id = ` + placeholders(r.driver, 6, 1)
	a := accountID.String()
	_, err := r.db(ctx).ExecContext(ctx, q, a, key, a, a, key, id.String())
	return err
}

// ListByAccountIDs returns transactions whose source OR recipient is in
// accountIDs, bounded by filter.PeriodStart/PeriodEnd (both non-zero) and
// narrowed by filter's classification fields. Built by hand (dynamic IN +
// optional predicates); placeholders differ per engine. filter's zero value
// appends no predicate beyond the accounts, so callers that never set it (the
// account-only paths) get exactly today's query.
func (r *Repo) ListByAccountIDs(ctx context.Context, accountIDs []vo.Id, filter model.TransactionFilter) ([]*model.Transaction, error) {
	if len(accountIDs) == 0 {
		return nil, nil
	}
	ids := make([]any, len(accountIDs))
	for i, id := range accountIDs {
		ids[i] = id.String()
	}
	usePeriod := !filter.PeriodStart.IsZero() && !filter.PeriodEnd.IsZero()

	const cols = "id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id, description, created_at, updated_at, spent_at, type, amount, amount_recipient, recurring_id, sort_key, recipient_sort_key"
	var b strings.Builder
	b.WriteString("SELECT ")
	b.WriteString(cols)
	b.WriteString(" FROM transactions WHERE (account_id IN (")
	in1 := placeholders(r.driver, 1, len(ids))
	b.WriteString(in1)
	b.WriteString(") OR account_recipient_id IN (")
	in2 := placeholders(r.driver, 1+len(ids), len(ids))
	b.WriteString(in2)
	b.WriteString("))")

	args := make([]any, 0, len(ids)*2+5)
	args = append(args, ids...)
	args = append(args, ids...)
	next := 1 + 2*len(ids)
	if usePeriod {
		b.WriteString(" AND spent_at >= ")
		b.WriteString(placeholders(r.driver, next, 1))
		next++
		b.WriteString(" AND spent_at < ")
		b.WriteString(placeholders(r.driver, next, 1))
		next++
		args = append(args, filter.PeriodStart, filter.PeriodEnd)
	}
	if filter.Uncategorized {
		b.WriteString(" AND category_id IS NULL")
	} else if filter.CategoryID != nil {
		b.WriteString(" AND category_id = ")
		b.WriteString(placeholders(r.driver, next, 1))
		next++
		args = append(args, filter.CategoryID.String())
	}
	if filter.PayeeID != nil {
		b.WriteString(" AND payee_id = ")
		b.WriteString(placeholders(r.driver, next, 1))
		next++
		args = append(args, filter.PayeeID.String())
	}
	if filter.TagID != nil {
		b.WriteString(" AND tag_id = ")
		b.WriteString(placeholders(r.driver, next, 1))
		next++
		args = append(args, filter.TagID.String())
	}
	// List order, as in ListTransactionsByAccount: newest day first, then the
	// row's place in that day, then id. For one account that place is the key
	// of the row's side on it; a list over several accounts uses the source key.
	// id keeps the order identical across engines, and the CSV export serves
	// this order directly.
	day := "substr(spent_at, 1, 10)"
	if r.driver == "postgresql" {
		day = "CAST(spent_at AS date)"
	}
	b.WriteString(" ORDER BY " + day + " DESC, ")
	if len(ids) == 1 {
		b.WriteString("CASE WHEN account_id = " + placeholders(r.driver, next, 1) + " THEN sort_key ELSE recipient_sort_key END DESC, ")
		args = append(args, ids[0])
	} else {
		b.WriteString("sort_key DESC, ")
	}
	b.WriteString("id")

	rows, err := r.db(ctx).QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*model.Transaction
	for rows.Next() {
		var row txRow
		if serr := rows.Scan(
			&row.ID, &row.UserID, &row.AccountID, &row.AccountRecipientID, &row.CategoryID,
			&row.PayeeID, &row.TagID, &row.Description, &row.CreatedAt, &row.UpdatedAt,
			&row.SpentAt, &row.Type, &row.Amount, &row.AmountRecipient, &row.RecurringID,
			&row.SortKey, &row.RecipientSortKey,
		); serr != nil {
			return nil, serr
		}
		t, herr := hydrate(row)
		if herr != nil {
			return nil, herr
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// placeholders builds a comma-separated placeholder list of n params starting at
// position `start`: "?,?,..." for sqlite, "$start,$start+1,..." for pgsql.
func placeholders(driver string, start, n int) string {
	parts := make([]string, n)
	for i := 0; i < n; i++ {
		if driver == "postgresql" {
			parts[i] = "$" + itoa(start+i)
		} else {
			parts[i] = "?"
		}
	}
	return strings.Join(parts, ",")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func idPtr(id *vo.Id) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func hydrate(row txRow) (*model.Transaction, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	accountID, err := vo.ParseId(row.AccountID)
	if err != nil {
		return nil, err
	}
	recip, err := parseOpt(row.AccountRecipientID)
	if err != nil {
		return nil, err
	}
	cat, err := parseOpt(row.CategoryID)
	if err != nil {
		return nil, err
	}
	payee, err := parseOpt(row.PayeeID)
	if err != nil {
		return nil, err
	}
	tag, err := parseOpt(row.TagID)
	if err != nil {
		return nil, err
	}
	recurring, err := parseOpt(row.RecurringID)
	if err != nil {
		return nil, err
	}
	return model.FromState(model.NewState{
		ID: id, UserID: userID, Type: model.TransactionType(row.Type), AccountID: accountID,
		AccountRecipID: recip, Amount: row.Amount, AmountRecipient: row.AmountRecipient,
		CategoryID: cat, PayeeID: payee, TagID: tag, Description: row.Description,
		SpentAt: row.SpentAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		RecurringID: recurring, SortKey: row.SortKey, RecipientSortKey: row.RecipientSortKey,
	}), nil
}

func hydrateAll(rows []txRow) ([]*model.Transaction, error) {
	out := make([]*model.Transaction, 0, len(rows))
	for _, row := range rows {
		t, err := hydrate(row)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// parseOpt parses an optional id string into an optional vo.Id.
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

type sqliteQuerier struct{}

func (sqliteQuerier) GetTransactionByID(ctx context.Context, db backend.DBTX, id string) (txRow, error) {
	return sqlitegen.New(db).GetTransactionByID(ctx, id)
}
func (sqliteQuerier) LockTransactionRow(context.Context, backend.DBTX, string) error {
	return nil
}
func (sqliteQuerier) UpsertTransaction(ctx context.Context, db backend.DBTX, p upsertParams) error {
	return sqlitegen.New(db).UpsertTransaction(ctx, p)
}
func (sqliteQuerier) LinkTransactionToRecurring(ctx context.Context, db backend.DBTX, p linkParams) error {
	return sqlitegen.New(db).LinkTransactionToRecurring(ctx, p)
}
func (sqliteQuerier) DeleteTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).DeleteTransaction(ctx, id)
}
func (sqliteQuerier) ListTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID string) ([]txRow, error) {
	return sqlitegen.New(db).ListTransactionsByAccount(ctx, accountID)
}
func (sqliteQuerier) ListExportAccountsForUser(ctx context.Context, db backend.DBTX, userID string) ([]exportAcctRow, error) {
	return sqlitegen.New(db).ListExportAccountsForUser(ctx, sqlitegen.ListExportAccountsForUserParams{UserID: userID, UserID_2: userID})
}
func (sqliteQuerier) DeleteTransactionLabels(ctx context.Context, db backend.DBTX, transactionID string) error {
	return sqlitegen.New(db).DeleteTransactionLabels(ctx, transactionID)
}
func (sqliteQuerier) InsertTransactionLabel(ctx context.Context, db backend.DBTX, p insertLabelParams) error {
	return sqlitegen.New(db).InsertTransactionLabel(ctx, p)
}

type pgsqlQuerier struct{}

func (pgsqlQuerier) GetTransactionByID(ctx context.Context, db backend.DBTX, id string) (txRow, error) {
	t, err := pgsqlgen.New(db).GetTransactionByID(ctx, id)
	return txRow(t), err
}
func (pgsqlQuerier) LockTransactionRow(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).LockTransactionRow(ctx, id)
}
func (pgsqlQuerier) UpsertTransaction(ctx context.Context, db backend.DBTX, p upsertParams) error {
	return pgsqlgen.New(db).UpsertTransaction(ctx, pgsqlgen.UpsertTransactionParams(p))
}
func (pgsqlQuerier) LinkTransactionToRecurring(ctx context.Context, db backend.DBTX, p linkParams) error {
	return pgsqlgen.New(db).LinkTransactionToRecurring(ctx, pgsqlgen.LinkTransactionToRecurringParams(p))
}
func (pgsqlQuerier) DeleteTransaction(ctx context.Context, db backend.DBTX, id string) error {
	return pgsqlgen.New(db).DeleteTransaction(ctx, id)
}
func (pgsqlQuerier) ListTransactionsByAccount(ctx context.Context, db backend.DBTX, accountID string) ([]txRow, error) {
	rows, err := pgsqlgen.New(db).ListTransactionsByAccount(ctx, accountID)
	if err != nil {
		return nil, err
	}
	out := make([]txRow, len(rows))
	for i, t := range rows {
		out[i] = txRow(t)
	}
	return out, nil
}
func (pgsqlQuerier) ListExportAccountsForUser(ctx context.Context, db backend.DBTX, userID string) ([]exportAcctRow, error) {
	rows, err := pgsqlgen.New(db).ListExportAccountsForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]exportAcctRow, len(rows))
	for i, v := range rows {
		out[i] = exportAcctRow(v)
	}
	return out, nil
}
func (pgsqlQuerier) DeleteTransactionLabels(ctx context.Context, db backend.DBTX, transactionID string) error {
	return pgsqlgen.New(db).DeleteTransactionLabels(ctx, transactionID)
}
func (pgsqlQuerier) InsertTransactionLabel(ctx context.Context, db backend.DBTX, p insertLabelParams) error {
	return pgsqlgen.New(db).InsertTransactionLabel(ctx, pgsqlgen.InsertTransactionLabelParams(p))
}

// LoggedBetween reports whether a row was created in [from, until) (UTC
// bounds) that the user wrote or that sits on either side of an account the
// user owns.
func (r *Repo) LoggedBetween(ctx context.Context, userID vo.Id, from, until time.Time) (bool, error) {
	return r.q.ExistsTransactionCreatedForUser(ctx, r.db(ctx), userID.String(), from.UTC(), until.UTC())
}

func (sqliteQuerier) ExistsTransactionCreatedForUser(ctx context.Context, db backend.DBTX, userID string, from, until time.Time) (bool, error) {
	n, err := sqlitegen.New(db).ExistsTransactionCreatedForUser(ctx, sqlitegen.ExistsTransactionCreatedForUserParams{FromAt: from, UntilAt: until, UserID: userID})
	return n != 0, err
}

func (pgsqlQuerier) ExistsTransactionCreatedForUser(ctx context.Context, db backend.DBTX, userID string, from, until time.Time) (bool, error) {
	return pgsqlgen.New(db).ExistsTransactionCreatedForUser(ctx, pgsqlgen.ExistsTransactionCreatedForUserParams{FromAt: from, UntilAt: until, UserID: userID})
}
