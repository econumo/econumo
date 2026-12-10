package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) GetUserByID(ctx context.Context, db backend.DBTX, id string) (userRow, error) {
	u, err := pgsqlgen.New(db).GetUserByID(ctx, id)
	return userRow(u), err
}

func (pgsqlQuerier) GetUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (userRow, error) {
	u, err := pgsqlgen.New(db).GetUserByEmail(ctx, pgsqlgen.GetUserByEmailParams(p))
	return userRow(u), err
}

func (pgsqlQuerier) ExistsUserByEmail(ctx context.Context, db backend.DBTX, p emailLookupParams) (bool, error) {
	return pgsqlgen.New(db).ExistsUserByEmail(ctx, pgsqlgen.ExistsUserByEmailParams(p))
}

func (pgsqlQuerier) ListUserEmailsOldestFirst(ctx context.Context, db backend.DBTX) ([]userEmailRow, error) {
	rows, err := pgsqlgen.New(db).ListUserEmailsOldestFirst(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]userEmailRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, userEmailRow(row))
	}
	return out, nil
}

func (pgsqlQuerier) GetUserIDByExactEmail(ctx context.Context, db backend.DBTX, email string) (string, error) {
	return pgsqlgen.New(db).GetUserIDByExactEmail(ctx, email)
}

func (pgsqlQuerier) SetUserEmail(ctx context.Context, db backend.DBTX, p setEmailParams) error {
	return pgsqlgen.New(db).SetUserEmail(ctx, pgsqlgen.SetUserEmailParams(p))
}

func (pgsqlQuerier) ListActiveUserIDsWithWritableAccounts(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListActiveUserIDsWithWritableAccounts(ctx)
}

func (pgsqlQuerier) ListUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListUserIDs(ctx)
}

func (pgsqlQuerier) ListActiveUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListActiveUserIDs(ctx)
}

func (pgsqlQuerier) ListConnectableUserIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListConnectableUserIDs(ctx)
}

func (pgsqlQuerier) ListUserIDsMissingOption(ctx context.Context, db backend.DBTX, name string) ([]string, error) {
	return pgsqlgen.New(db).ListUserIDsMissingOption(ctx, name)
}

func (pgsqlQuerier) UpsertUser(ctx context.Context, db backend.DBTX, p userParams) error {
	return pgsqlgen.New(db).UpsertUser(ctx, pgsqlgen.UpsertUserParams(p))
}

func (pgsqlQuerier) GetUserOptions(ctx context.Context, db backend.DBTX, userID string) ([]optionRow, error) {
	rows, err := pgsqlgen.New(db).GetUserOptions(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]optionRow, len(rows))
	for i, o := range rows {
		out[i] = optionRow(o)
	}
	return out, nil
}

func (pgsqlQuerier) UpsertUserOption(ctx context.Context, db backend.DBTX, p optionParams) error {
	return pgsqlgen.New(db).UpsertUserOption(ctx, pgsqlgen.UpsertUserOptionParams(p))
}

func (pgsqlQuerier) ClearUserOptionIfValue(ctx context.Context, db backend.DBTX, p clearOptionParams) (int64, error) {
	return pgsqlgen.New(db).ClearUserOptionIfValue(ctx, pgsqlgen.ClearUserOptionIfValueParams(p))
}

func (pgsqlQuerier) UpdateUserLanguage(ctx context.Context, db backend.DBTX, p languageParams) error {
	return pgsqlgen.New(db).UpdateUserLanguage(ctx, pgsqlgen.UpdateUserLanguageParams(p))
}

func (pgsqlQuerier) GetUserTimezone(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).GetUserTimezone(ctx, id)
}

func (pgsqlQuerier) UpdateUserTimezone(ctx context.Context, db backend.DBTX, p timezoneParams) error {
	return pgsqlgen.New(db).UpdateUserTimezone(ctx, pgsqlgen.UpdateUserTimezoneParams(p))
}

func (pgsqlQuerier) GetUserLanguage(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).GetUserLanguage(ctx, id)
}

func (pgsqlQuerier) LockUserRow(ctx context.Context, db backend.DBTX, id string) error {
	_, err := pgsqlgen.New(db).LockUserRow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func (pgsqlQuerier) BumpUserCredentialsGeneration(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return pgsqlgen.New(db).BumpUserCredentialsGeneration(ctx, userID)
}

func (pgsqlQuerier) UpdateUserPasswordIfGeneration(ctx context.Context, db backend.DBTX, p passwordIfGenParams) (int64, error) {
	return pgsqlgen.New(db).UpdateUserPasswordIfGeneration(ctx, pgsqlgen.UpdateUserPasswordIfGenerationParams(p))
}

func (pgsqlQuerier) UpdateUserEmailIfPasswordlessAndGeneration(ctx context.Context, db backend.DBTX, p emailIfGenParams) (int64, error) {
	return pgsqlgen.New(db).UpdateUserEmailIfPasswordlessAndGeneration(ctx, pgsqlgen.UpdateUserEmailIfPasswordlessAndGenerationParams(p))
}

func (pgsqlQuerier) UpdateUserEmailIfGeneration(ctx context.Context, db backend.DBTX, p emailGenParams) (int64, error) {
	return pgsqlgen.New(db).UpdateUserEmailIfGeneration(ctx, pgsqlgen.UpdateUserEmailIfGenerationParams(p))
}

func (pgsqlQuerier) ListReminderCandidates(ctx context.Context, db backend.DBTX) ([]reminderRow, error) {
	rows, err := pgsqlgen.New(db).ListReminderCandidates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]reminderRow, len(rows))
	for i, r := range rows {
		out[i] = reminderRow(r)
	}
	return out, nil
}

func (pgsqlQuerier) IsUserMarkedForDeletion(ctx context.Context, db backend.DBTX, userID string) (bool, error) {
	return pgsqlgen.New(db).IsUserMarkedForDeletion(ctx, userID)
}

func (pgsqlQuerier) HasWritableAccount(ctx context.Context, db backend.DBTX, userID string) (bool, error) {
	return pgsqlgen.New(db).HasWritableAccount(ctx, userID)
}

func (pgsqlQuerier) ListMarketingUsers(ctx context.Context, db backend.DBTX, afterUserID string, limit int) ([]marketingRow, error) {
	rows, err := pgsqlgen.New(db).ListMarketingUsers(ctx, pgsqlgen.ListMarketingUsersParams{AfterUserID: afterUserID, RowLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]marketingRow, len(rows))
	for i, r := range rows {
		out[i] = marketingRow(r)
	}
	return out, nil
}

func (pgsqlQuerier) ListAffiliateUsers(ctx context.Context, db backend.DBTX, program string, since time.Time, afterUserID string, limit int) ([]affiliateRow, error) {
	rows, err := pgsqlgen.New(db).ListAffiliateUsers(ctx, pgsqlgen.ListAffiliateUsersParams{Program: program, Since: since, AfterUserID: afterUserID, RowLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]affiliateRow, len(rows))
	for i, r := range rows {
		out[i] = affiliateRow(r)
	}
	return out, nil
}

func (pgsqlQuerier) ListLifetimeUserIDsMissingInactivityMonths(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListLifetimeUserIDsMissingInactivityMonths(ctx)
}

func (pgsqlQuerier) InsertUserOptionIfMissing(ctx context.Context, db backend.DBTX, p optionIfMissingParams) (int64, error) {
	return pgsqlgen.New(db).InsertUserOptionIfMissing(ctx, pgsqlgen.InsertUserOptionIfMissingParams(p))
}
