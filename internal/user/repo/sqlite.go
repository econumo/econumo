package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) GetUserByID(ctx context.Context, db backend.DBTX, id string) (userRow, error) {
	row, err := sqlitegen.New(db).GetUserByID(ctx, id)
	return userRow(row), err
}

func (sqliteQuerier) GetUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (userRow, error) {
	row, err := sqlitegen.New(db).GetUserByEmail(ctx, p)
	return userRow(row), err
}

func (sqliteQuerier) ExistsUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (bool, error) {
	n, err := sqlitegen.New(db).ExistsUserByEmail(ctx, sqlitegen.ExistsUserByEmailParams(p))
	return n != 0, err
}

func (sqliteQuerier) ListUserEmailsOldestFirst(ctx context.Context, db backend.DBTX) ([]userEmailRow, error) {
	return sqlitegen.New(db).ListUserEmailsOldestFirst(ctx)
}

func (sqliteQuerier) GetUserIDByExactEmail(ctx context.Context, db backend.DBTX, email string) (string, error) {
	return sqlitegen.New(db).GetUserIDByExactEmail(ctx, email)
}

func (sqliteQuerier) SetUserEmail(ctx context.Context, db backend.DBTX, p setEmailParams) error {
	return sqlitegen.New(db).SetUserEmail(ctx, p)
}

func (sqliteQuerier) ListActiveUserIDsWithWritableAccounts(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListActiveUserIDsWithWritableAccounts(ctx)
}

func (sqliteQuerier) ListUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListUserIDs(ctx)
}

func (sqliteQuerier) ListActiveUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListActiveUserIDs(ctx)
}

func (sqliteQuerier) ListConnectableUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListConnectableUserIDs(ctx)
}

func (sqliteQuerier) ListUserIDsMissingOption(ctx context.Context, db backend.DBTX, name string) ([]string, error) {
	return sqlitegen.New(db).ListUserIDsMissingOption(ctx, name)
}

func (sqliteQuerier) UpsertUser(ctx context.Context, db backend.DBTX, p userParams) error {
	return sqlitegen.New(db).UpsertUser(ctx, p)
}

func (sqliteQuerier) GetUserOptions(ctx context.Context, db backend.DBTX, userID string) ([]optionRow, error) {
	return sqlitegen.New(db).GetUserOptions(ctx, userID)
}

func (sqliteQuerier) UpsertUserOption(ctx context.Context, db backend.DBTX, p optionParams) error {
	return sqlitegen.New(db).UpsertUserOption(ctx, p)
}

func (sqliteQuerier) ClearUserOptionIfValue(ctx context.Context, db backend.DBTX, p clearOptionParams) (int64, error) {
	return sqlitegen.New(db).ClearUserOptionIfValue(ctx, p)
}

func (sqliteQuerier) UpdateUserLanguage(ctx context.Context, db backend.DBTX, p languageParams) error {
	return sqlitegen.New(db).UpdateUserLanguage(ctx, p)
}

func (sqliteQuerier) GetUserTimezone(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).GetUserTimezone(ctx, id)
}

func (sqliteQuerier) UpdateUserTimezone(ctx context.Context, db backend.DBTX, p timezoneParams) error {
	return sqlitegen.New(db).UpdateUserTimezone(ctx, p)
}

func (sqliteQuerier) GetUserLanguage(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).GetUserLanguage(ctx, id)
}

func (sqliteQuerier) LockUserRow(ctx context.Context, db backend.DBTX, id string) error {
	return sqlitegen.New(db).LockUserRow(ctx, id)
}

func (sqliteQuerier) BumpUserCredentialsGeneration(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return sqlitegen.New(db).BumpUserCredentialsGeneration(ctx, userID)
}

func (sqliteQuerier) UpdateUserPasswordIfGeneration(ctx context.Context, db backend.DBTX, p passwordIfGenParams) (int64, error) {
	return sqlitegen.New(db).UpdateUserPasswordIfGeneration(ctx, p)
}

func (sqliteQuerier) UpdateUserEmailIfPasswordlessAndGeneration(ctx context.Context, db backend.DBTX, p emailIfGenParams) (int64, error) {
	return sqlitegen.New(db).UpdateUserEmailIfPasswordlessAndGeneration(ctx, p)
}

func (sqliteQuerier) UpdateUserEmailIfGeneration(ctx context.Context, db backend.DBTX, p emailGenParams) (int64, error) {
	return sqlitegen.New(db).UpdateUserEmailIfGeneration(ctx, p)
}

func (sqliteQuerier) ListReminderCandidates(ctx context.Context, db backend.DBTX) ([]reminderRow, error) {
	return sqlitegen.New(db).ListReminderCandidates(ctx)
}

func (sqliteQuerier) IsUserMarkedForDeletion(ctx context.Context, db backend.DBTX, userID string) (bool, error) {
	n, err := sqlitegen.New(db).IsUserMarkedForDeletion(ctx, userID)
	return n != 0, err
}

func (sqliteQuerier) HasWritableAccount(ctx context.Context, db backend.DBTX, userID string) (bool, error) {
	n, err := sqlitegen.New(db).HasWritableAccount(ctx, userID)
	return n != 0, err
}

func (sqliteQuerier) ListMarketingUsers(ctx context.Context, db backend.DBTX, afterUserID string, limit int) ([]marketingRow, error) {
	return sqlitegen.New(db).ListMarketingUsers(ctx, sqlitegen.ListMarketingUsersParams{AfterUserID: afterUserID, RowLimit: int64(limit)})
}

func (sqliteQuerier) ListAffiliateUsers(ctx context.Context, db backend.DBTX, program string, since time.Time, afterUserID string, limit int) ([]affiliateRow, error) {
	return sqlitegen.New(db).ListAffiliateUsers(ctx, sqlitegen.ListAffiliateUsersParams{Program: program, Since: since, AfterUserID: afterUserID, RowLimit: int64(limit)})
}

func (sqliteQuerier) ListLifetimeUserIDsMissingInactivityMonths(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListLifetimeUserIDsMissingInactivityMonths(ctx)
}

func (sqliteQuerier) InsertUserOptionIfMissing(ctx context.Context, db backend.DBTX, p optionIfMissingParams) (int64, error) {
	return sqlitegen.New(db).InsertUserOptionIfMissing(ctx, p)
}
