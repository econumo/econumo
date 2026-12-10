// Package repo implements the user feature's persistence: Repo (the
// write-side user.Repository), ReadRepo (the CQRS read side), and
// PasswordRequestRepo (the remind/reset flow's password-request store).
package repo

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/infra/txrevision"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/user"
)

// userRow mirrors the sqlc-generated GetUserByID*Row shape (both dialects):
// the users SELECTs list columns explicitly and don't include language (it's
// write-only, see Repository.UpdateLanguage), so sqlc emits per-query row
// types instead of reusing User; this struct is the common shape both
// convert to via a plain field-for-field type conversion.
type (
	userRow struct {
		ID            string
		Email         string
		Name          string
		Avatar        string
		Password      string
		Salt          string
		CreatedAt     time.Time
		UpdatedAt     time.Time
		IsActive      bool
		Algorithm     string
		AccessLevel   string
		AccessUntil   *time.Time
		Timezone      string
		EmailVerified bool
		// Last, like the SELECT's last column: the whole-struct conversions
		// from the generated row types are positional.
		CredentialsGeneration int64
	}
	optionRow             = sqlitegen.UsersOption
	userParams            = sqlitegen.UpsertUserParams
	optionParams          = sqlitegen.UpsertUserOptionParams
	optionIfMissingParams = sqlitegen.InsertUserOptionIfMissingParams
	clearOptionParams     = sqlitegen.ClearUserOptionIfValueParams
	languageParams        = sqlitegen.UpdateUserLanguageParams
	timezoneParams        = sqlitegen.UpdateUserTimezoneParams
	passwordIfGenParams   = sqlitegen.UpdateUserPasswordIfGenerationParams
	emailIfGenParams      = sqlitegen.UpdateUserEmailIfPasswordlessAndGenerationParams
	emailGenParams        = sqlitegen.UpdateUserEmailIfGenerationParams
	emailLookupParams     = sqlitegen.GetUserByEmailParams
	userEmailRow          = sqlitegen.ListUserEmailsOldestFirstRow
	affiliateRow          = sqlitegen.ListAffiliateUsersRow
	marketingRow          = sqlitegen.ListMarketingUsersRow
	reminderRow           = sqlitegen.ListReminderCandidatesRow
	setEmailParams        = sqlitegen.SetUserEmailParams
)

type querier interface {
	GetUserByID(ctx context.Context, db backend.DBTX, id string) (userRow, error)
	GetUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (userRow, error)
	ExistsUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (bool, error)
	ListUserEmailsOldestFirst(ctx context.Context, db backend.DBTX) ([]userEmailRow, error)
	GetUserIDByExactEmail(ctx context.Context, db backend.DBTX, email string) (string, error)
	SetUserEmail(ctx context.Context, db backend.DBTX, p setEmailParams) error
	ListUserIDs(ctx context.Context, db backend.DBTX) ([]string, error)
	ListActiveUserIDsWithWritableAccounts(ctx context.Context, db backend.DBTX) ([]string, error)
	ListReminderCandidates(ctx context.Context, db backend.DBTX) ([]reminderRow, error)
	HasWritableAccount(ctx context.Context, db backend.DBTX, userID string) (bool, error)
	IsUserMarkedForDeletion(ctx context.Context, db backend.DBTX, userID string) (bool, error)
	ListActiveUserIDs(ctx context.Context, db backend.DBTX) ([]string, error)
	ListConnectableUserIDs(ctx context.Context, db backend.DBTX) ([]string, error)
	ListUserIDsMissingOption(ctx context.Context, db backend.DBTX, name string) ([]string, error)
	ListLifetimeUserIDsMissingInactivityMonths(ctx context.Context, db backend.DBTX) ([]string, error)
	InsertUserOptionIfMissing(ctx context.Context, db backend.DBTX, p optionIfMissingParams) (int64, error)
	UpsertUser(ctx context.Context, db backend.DBTX, p userParams) error
	LockUserRow(ctx context.Context, db backend.DBTX, id string) error
	BumpUserCredentialsGeneration(ctx context.Context, db backend.DBTX, userID string) (int64, error)
	UpdateUserPasswordIfGeneration(ctx context.Context, db backend.DBTX, p passwordIfGenParams) (int64, error)
	UpdateUserEmailIfPasswordlessAndGeneration(ctx context.Context, db backend.DBTX, p emailIfGenParams) (int64, error)
	UpdateUserEmailIfGeneration(ctx context.Context, db backend.DBTX, p emailGenParams) (int64, error)
	GetUserOptions(ctx context.Context, db backend.DBTX, userID string) ([]optionRow, error)
	UpsertUserOption(ctx context.Context, db backend.DBTX, p optionParams) error
	ClearUserOptionIfValue(ctx context.Context, db backend.DBTX, p clearOptionParams) (int64, error)
	ListAffiliateUsers(ctx context.Context, db backend.DBTX, program string, since time.Time, afterUserID string, limit int) ([]affiliateRow, error)
	ListMarketingUsers(ctx context.Context, db backend.DBTX, afterUserID string, limit int) ([]marketingRow, error)
	UpdateUserLanguage(ctx context.Context, db backend.DBTX, p languageParams) error
	GetUserTimezone(ctx context.Context, db backend.DBTX, id string) (string, error)
	UpdateUserTimezone(ctx context.Context, db backend.DBTX, p timezoneParams) error
	GetUserLanguage(ctx context.Context, db backend.DBTX, id string) (string, error)
}

type Repo struct {
	tx  *backend.TxManager
	q   querier
	rev *txrevision.Bumper
}

var _ user.Repository = (*Repo)(nil)

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return NewSQLiteRepo(tx)
	case "postgresql":
		return NewPgsqlRepo(tx)
	default:
		panic("userrepo: unknown database driver " + driver)
	}
}

func NewSQLiteRepo(tx *backend.TxManager) *Repo {
	return &Repo{tx: tx, q: sqliteQuerier{}, rev: txrevision.New("sqlite", tx)}
}

func NewPgsqlRepo(tx *backend.TxManager) *Repo {
	return &Repo{tx: tx, q: pgsqlQuerier{}, rev: txrevision.New("postgresql", tx)}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) NextIdentity() vo.Id { return vo.NewId() }

func (r *Repo) GetByID(ctx context.Context, id vo.Id) (*model.User, error) {
	row, err := r.q.GetUserByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("User not found")
		}
		return nil, err
	}
	return r.hydrate(ctx, row)
}

// GetHeaderByID loads ONLY a user's public display header (id, name, avatar)
// without the options rows. Owner/author embeds use this instead of GetByID so a
// list of N rows costs one user-row query per distinct user, not two (GetByID
// also issues a GetUserOptions query that those embeds never read).
func (r *Repo) GetHeaderByID(ctx context.Context, id vo.Id) (model.Header, error) {
	row, err := r.q.GetUserByID(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.Header{}, errs.NewNotFound("User not found")
		}
		return model.Header{}, err
	}
	return model.Header{
		ID: row.ID, Name: row.Name, Avatar: row.Avatar,
		AccessLevel: model.AccessLevel(row.AccessLevel), AccessUntil: row.AccessUntil,
		CreatedAt: row.CreatedAt,
	}, nil
}

func emailLookup(email string) emailLookupParams {
	return emailLookupParams{Normalized: model.NormalizeEmail(email), Exact: strings.TrimSpace(email)}
}

func (r *Repo) GetByEmail(ctx context.Context, email string) (*model.User, error) {
	row, err := r.q.GetUserByEmail(ctx, r.db(ctx), emailLookup(email))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("User not found")
		}
		return nil, err
	}
	return r.hydrate(ctx, row)
}

func (r *Repo) ExistsByEmail(ctx context.Context, email string) (bool, error) {
	return r.q.ExistsUserByEmail(ctx, r.db(ctx), emailLookup(email))
}

// ListEmailsOldestFirst returns every user's stored address, oldest account first.
func (r *Repo) ListEmailsOldestFirst(ctx context.Context) ([]user.StoredEmail, error) {
	rows, err := r.q.ListUserEmailsOldestFirst(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]user.StoredEmail, 0, len(rows))
	for _, row := range rows {
		id, perr := vo.ParseId(row.ID)
		if perr != nil {
			return nil, perr
		}
		out = append(out, user.StoredEmail{ID: id, Email: row.Email})
	}
	return out, nil
}

// HolderOfExactEmail returns the user storing exactly this address.
// Missing -> *errs.NotFoundError.
func (r *Repo) HolderOfExactEmail(ctx context.Context, email string) (vo.Id, error) {
	raw, err := r.q.GetUserIDByExactEmail(ctx, r.db(ctx), email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return vo.Id{}, errs.NewNotFound("User not found")
		}
		return vo.Id{}, err
	}
	return vo.ParseId(raw)
}

func (r *Repo) SetEmail(ctx context.Context, userID vo.Id, email string) error {
	return r.q.SetUserEmail(ctx, r.db(ctx), setEmailParams{Email: email, ID: userID.String()})
}

func (r *Repo) ListIDs(ctx context.Context) ([]vo.Id, error) {
	return parseIDs(r.q.ListUserIDs(ctx, r.db(ctx)))
}

func (r *Repo) ListActiveUserIDs(ctx context.Context) ([]vo.Id, error) {
	return parseIDs(r.q.ListActiveUserIDs(ctx, r.db(ctx)))
}

func (r *Repo) ListConnectableUserIDs(ctx context.Context) ([]vo.Id, error) {
	return parseIDs(r.q.ListConnectableUserIDs(ctx, r.db(ctx)))
}

func parseIDs(raw []string, err error) ([]vo.Id, error) {
	if err != nil {
		return nil, err
	}
	ids := make([]vo.Id, 0, len(raw))
	for _, s := range raw {
		id, perr := vo.ParseId(s)
		if perr != nil {
			return nil, perr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ListActiveIDsWithWritableAccounts returns the active users that own a live
// account or hold an accepted admin/user grant on one, except those whose
// notify_low_balance option is off.
func (r *Repo) ListActiveIDsWithWritableAccounts(ctx context.Context) ([]vo.Id, error) {
	raw, err := r.q.ListActiveUserIDsWithWritableAccounts(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	ids := make([]vo.Id, 0, len(raw))
	for _, s := range raw {
		id, perr := vo.ParseId(s)
		if perr != nil {
			return nil, perr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ListUserIDsMissingOption returns every user id with no row for the given
// option name (e.g. the analytics preference backfill).
func (r *Repo) ListUserIDsMissingOption(ctx context.Context, name string) ([]vo.Id, error) {
	raw, err := r.q.ListUserIDsMissingOption(ctx, r.db(ctx), name)
	if err != nil {
		return nil, err
	}
	ids := make([]vo.Id, 0, len(raw))
	for _, s := range raw {
		id, perr := vo.ParseId(s)
		if perr != nil {
			return nil, perr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (r *Repo) ListLifetimeUserIDsMissingInactivityMonths(ctx context.Context) ([]vo.Id, error) {
	raw, err := r.q.ListLifetimeUserIDsMissingInactivityMonths(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	ids := make([]vo.Id, 0, len(raw))
	for _, s := range raw {
		id, perr := vo.ParseId(s)
		if perr != nil {
			return nil, perr
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (r *Repo) InsertOptionIfMissing(ctx context.Context, userID vo.Id, o model.UserOption) (bool, error) {
	n, err := r.q.InsertUserOptionIfMissing(ctx, r.db(ctx), optionIfMissingParams{
		ID:        o.ID.String(),
		UserID:    userID.String(),
		Name:      o.Name,
		Value:     o.Value,
		CreatedAt: o.CreatedAt,
		UpdatedAt: o.UpdatedAt,
	})
	return n == 1, err
}

func (r *Repo) GetOptions(ctx context.Context, userID vo.Id) ([]model.UserOption, error) {
	rows, err := r.q.GetUserOptions(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	return toDomainOptions(rows)
}

// Save upserts the user row and all of its option rows. The caller runs this
// inside TxManager.WithTx so the row + options commit atomically.
//
// Name and avatar ride on every transaction the user authored, so a change to
// either moves the revision of each account holding such a transaction.
func (r *Repo) Save(ctx context.Context, u *model.User) error {
	db := r.db(ctx)
	stored, err := r.q.GetUserByID(ctx, db, u.ID.String())
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return err
	case stored.Name != u.Name || stored.Avatar != u.Avatar:
		if err := r.rev.BumpWhere(ctx, "user_id = ?", u.ID.String()); err != nil {
			return err
		}
	}
	if err := r.q.UpsertUser(ctx, db, userParams{
		ID:            u.ID.String(),
		Identifier:    u.ID.String(),
		Email:         u.Email,
		Name:          u.Name,
		Avatar:        u.Avatar,
		Password:      u.Password,
		Salt:          u.Salt,
		Algorithm:     u.Algorithm,
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
		IsActive:      u.IsActive,
		AccessLevel:   string(u.AccessLevel),
		AccessUntil:   u.AccessUntil,
		EmailVerified: u.EmailVerified,
	}); err != nil {
		return err
	}
	for _, o := range u.Options {
		if err := r.q.UpsertUserOption(ctx, db, optionParams{
			ID:        o.ID.String(),
			UserID:    u.ID.String(),
			Name:      o.Name,
			Value:     o.Value,
			CreatedAt: o.CreatedAt,
			UpdatedAt: o.UpdatedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

// LockRow takes the user row's write lock for the rest of the transaction
// (see user.Repository.LockRow); it writes nothing.
func (r *Repo) LockRow(ctx context.Context, userID vo.Id) error {
	return r.q.LockUserRow(ctx, r.db(ctx), userID.String())
}

func (r *Repo) BumpCredentialsGeneration(ctx context.Context, userID vo.Id) error {
	_, err := r.q.BumpUserCredentialsGeneration(ctx, r.db(ctx), userID.String())
	return err
}

// UpdatePasswordIfGeneration rewrites only the credential columns, and only
// while the generation still matches (see user.Repository docs).
func (r *Repo) UpdatePasswordIfGeneration(ctx context.Context, userID vo.Id, hash, salt, algorithm string, now time.Time, generation int64) (int64, error) {
	return r.q.UpdateUserPasswordIfGeneration(ctx, r.db(ctx), passwordIfGenParams{
		Password:              hash,
		Salt:                  salt,
		Algorithm:             algorithm,
		UpdatedAt:             now,
		ID:                    userID.String(),
		CredentialsGeneration: generation,
	})
}

// ReplaceEmailIfPasswordless mirrors an IdP-side address change, fenced in SQL
// (see user.Repository.ReplaceEmailIfPasswordless).
func (r *Repo) ReplaceEmailIfPasswordless(ctx context.Context, userID vo.Id, encryptedEmail string, now time.Time, generation int64) (int64, error) {
	return r.q.UpdateUserEmailIfPasswordlessAndGeneration(ctx, r.db(ctx), emailIfGenParams{
		Email:                 encryptedEmail,
		UpdatedAt:             now,
		ID:                    userID.String(),
		CredentialsGeneration: generation,
	})
}

// ReplaceEmailIfGeneration commits a confirmed email change, fenced in SQL
// (see user.Repository.ReplaceEmailIfGeneration).
func (r *Repo) ReplaceEmailIfGeneration(ctx context.Context, userID vo.Id, encryptedEmail string, now time.Time, generation int64) (int64, error) {
	return r.q.UpdateUserEmailIfGeneration(ctx, r.db(ctx), emailGenParams{
		Email:                 encryptedEmail,
		UpdatedAt:             now,
		ID:                    userID.String(),
		CredentialsGeneration: generation,
	})
}

// UpsertOption writes a single option row only — no user-row write, no other
// option touched. Narrower than Save, which upserts the whole aggregate.
func (r *Repo) UpsertOption(ctx context.Context, userID vo.Id, o model.UserOption) error {
	return r.q.UpsertUserOption(ctx, r.db(ctx), optionParams{
		ID:        o.ID.String(),
		UserID:    userID.String(),
		Name:      o.Name,
		Value:     o.Value,
		CreatedAt: o.CreatedAt,
		UpdatedAt: o.UpdatedAt,
	})
}

// ClearOptionIfValue nulls one option only while it still holds value; the
// user row and the other options are not written.
func (r *Repo) ClearOptionIfValue(ctx context.Context, userID vo.Id, name, value string, now time.Time) (int64, error) {
	return r.q.ClearUserOptionIfValue(ctx, r.db(ctx), clearOptionParams{
		UpdatedAt: now,
		UserID:    userID.String(),
		Name:      name,
		Value:     &value,
	})
}

// UpdateLanguage persists the user's last selected UI language, write-only
// (see user.Repository.UpdateLanguage). A missing id simply affects 0 rows.
func (r *Repo) UpdateLanguage(ctx context.Context, id vo.Id, language string) error {
	return r.q.UpdateUserLanguage(ctx, r.db(ctx), languageParams{
		Language: language,
		ID:       id.String(),
	})
}

func (r *Repo) GetTimezone(ctx context.Context, id vo.Id) (string, error) {
	tz, err := r.q.GetUserTimezone(ctx, r.db(ctx), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return "", errs.NewNotFound("User not found")
	}
	return tz, err
}

func (r *Repo) UpdateTimezone(ctx context.Context, id vo.Id, tz string) error {
	return r.q.UpdateUserTimezone(ctx, r.db(ctx), timezoneParams{Timezone: tz, ID: id.String()})
}

func (r *Repo) GetLanguage(ctx context.Context, id vo.Id) (string, error) {
	lang, err := r.q.GetUserLanguage(ctx, r.db(ctx), id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return "", errs.NewNotFound("User not found")
	}
	return lang, err
}

func (r *Repo) hydrate(ctx context.Context, row userRow) (*model.User, error) {
	optRows, err := r.q.GetUserOptions(ctx, r.db(ctx), row.ID)
	if err != nil {
		return nil, err
	}
	opts, err := toDomainOptions(optRows)
	if err != nil {
		return nil, err
	}
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	return &model.User{ID: id, Email: row.Email, Name: row.Name,
		Avatar: row.Avatar, Password: row.Password, Salt: row.Salt, Algorithm: row.Algorithm,
		IsActive: row.IsActive, EmailVerified: row.EmailVerified, AccessLevel: model.AccessLevel(row.AccessLevel), AccessUntil: row.AccessUntil,
		CredentialsGeneration: row.CredentialsGeneration,
		CreatedAt:             row.CreatedAt, UpdatedAt: row.UpdatedAt, Options: opts}, nil
}

func toDomainOptions(rows []optionRow) ([]model.UserOption, error) {
	opts := make([]model.UserOption, 0, len(rows))
	for _, o := range rows {
		oid, err := vo.ParseId(o.ID)
		if err != nil {
			return nil, err
		}
		opts = append(opts, model.ReconstituteUserOption(oid, o.Name, o.Value, o.CreatedAt, o.UpdatedAt))
	}
	return opts, nil
}
