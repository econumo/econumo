package repo

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
)

type sqliteQuerier struct{}

var _ querier = sqliteQuerier{}

func (sqliteQuerier) InsertOAuthClient(ctx context.Context, db backend.DBTX, p insertClientParams) error {
	return sqlitegen.New(db).InsertOAuthClient(ctx, p)
}

func (sqliteQuerier) GetOAuthClient(ctx context.Context, db backend.DBTX, id string) (clientRow, error) {
	return sqlitegen.New(db).GetOAuthClient(ctx, id)
}

func (sqliteQuerier) MarkOAuthClientUsed(ctx context.Context, db backend.DBTX, p markClientUsedParams) error {
	return sqlitegen.New(db).MarkOAuthClientUsed(ctx, p)
}

func (sqliteQuerier) PurgeExcessUnusedOAuthClients(ctx context.Context, db backend.DBTX, keep int64) (int64, error) {
	return sqlitegen.New(db).PurgeExcessUnusedOAuthClients(ctx, keep)
}

func (sqliteQuerier) PurgeUnusedOAuthClients(ctx context.Context, db backend.DBTX, createdBefore time.Time) (int64, error) {
	return sqlitegen.New(db).PurgeUnusedOAuthClients(ctx, createdBefore)
}

func (sqliteQuerier) InsertOAuthCode(ctx context.Context, db backend.DBTX, p insertCodeParams) error {
	return sqlitegen.New(db).InsertOAuthCode(ctx, p)
}

func (sqliteQuerier) ConsumeOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error) {
	return sqlitegen.New(db).ConsumeOAuthCode(ctx, codeHash)
}

func (sqliteQuerier) PurgeExpiredOAuthCodes(ctx context.Context, db backend.DBTX, p purgeCodesParams) (int64, error) {
	return sqlitegen.New(db).PurgeExpiredOAuthCodes(ctx, p)
}

func (sqliteQuerier) DeleteClientOAuthCodes(ctx context.Context, db backend.DBTX, clientID string) (int64, error) {
	return sqlitegen.New(db).DeleteClientOAuthCodes(ctx, clientID)
}

func (sqliteQuerier) DeleteClientUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteUserCodesParams) (int64, error) {
	return sqlitegen.New(db).DeleteClientUserOAuthCodes(ctx, p)
}

func (sqliteQuerier) DeleteResourceOAuthCodes(ctx context.Context, db backend.DBTX, resourceClientID *string) (int64, error) {
	return sqlitegen.New(db).DeleteResourceOAuthCodes(ctx, resourceClientID)
}

func (sqliteQuerier) DeleteResourceUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteResCodesParams) (int64, error) {
	return sqlitegen.New(db).DeleteResourceUserOAuthCodes(ctx, p)
}

func (sqliteQuerier) InsertOAuthGrant(ctx context.Context, db backend.DBTX, p insertGrantParams) error {
	return sqlitegen.New(db).InsertOAuthGrant(ctx, p)
}

func (sqliteQuerier) GetOAuthGrant(ctx context.Context, db backend.DBTX, id string) (grantRow, error) {
	return sqlitegen.New(db).GetOAuthGrant(ctx, id)
}

func (sqliteQuerier) GetOAuthGrantByRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error) {
	return sqlitegen.New(db).GetOAuthGrantByRefreshHash(ctx, hash)
}

func (sqliteQuerier) GetOAuthGrantBySpentRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error) {
	return sqlitegen.New(db).GetOAuthGrantBySpentRefreshHash(ctx, hash)
}

func (sqliteQuerier) InsertOAuthSpentRefreshHash(ctx context.Context, db backend.DBTX, p insertSpentParams) error {
	return sqlitegen.New(db).InsertOAuthSpentRefreshHash(ctx, p)
}

func (sqliteQuerier) RotateOAuthGrant(ctx context.Context, db backend.DBTX, p rotateGrantParams) (int64, error) {
	return sqlitegen.New(db).RotateOAuthGrant(ctx, p)
}

func (sqliteQuerier) TouchOAuthGrant(ctx context.Context, db backend.DBTX, p touchGrantParams) (int64, error) {
	return sqlitegen.New(db).TouchOAuthGrant(ctx, p)
}

func (sqliteQuerier) RevokeOAuthGrant(ctx context.Context, db backend.DBTX, p revokeGrantParams) (int64, error) {
	return sqlitegen.New(db).RevokeOAuthGrant(ctx, p)
}

func (sqliteQuerier) RevokeUserOAuthGrants(ctx context.Context, db backend.DBTX, p revokeUserGrantsParams) (int64, error) {
	return sqlitegen.New(db).RevokeUserOAuthGrants(ctx, p)
}

func (sqliteQuerier) RevokeOtherOAuthGrants(ctx context.Context, db backend.DBTX, p revokeOtherGrantsParam) ([]string, error) {
	return sqlitegen.New(db).RevokeOtherOAuthGrants(ctx, p)
}

func (sqliteQuerier) ListGrantedOAuthClientIDs(ctx context.Context, db backend.DBTX, p grantedClientsParams) ([]string, error) {
	return sqlitegen.New(db).ListGrantedOAuthClientIDs(ctx, p)
}

func (sqliteQuerier) ListUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX, userID string) ([]listGrantRow, error) {
	return sqlitegen.New(db).ListUnrevokedOAuthGrants(ctx, userID)
}

func (sqliteQuerier) DeleteDeadOAuthGrants(ctx context.Context, db backend.DBTX, p deleteDeadParams) (int64, error) {
	return sqlitegen.New(db).DeleteDeadOAuthGrants(ctx, p)
}

func (sqliteQuerier) ClaimOAuthClient(ctx context.Context, db backend.DBTX, p claimClientParams) (int64, error) {
	return sqlitegen.New(db).ClaimOAuthClient(ctx, p)
}

func (sqliteQuerier) ListOAuthClients(ctx context.Context, db backend.DBTX) ([]clientRow, error) {
	rows, err := sqlitegen.New(db).ListOAuthClients(ctx)
	return convertRows(rows, err, func(r sqlitegen.ListOAuthClientsRow) clientRow { return clientRow(r) })
}

func (sqliteQuerier) UpdateGlobalOAuthClient(ctx context.Context, db backend.DBTX, p updateGlobalParams) (int64, error) {
	return sqlitegen.New(db).UpdateGlobalOAuthClient(ctx, p)
}

func (sqliteQuerier) MakeOAuthClientGlobal(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return sqlitegen.New(db).MakeOAuthClientGlobal(ctx, id)
}

func (sqliteQuerier) SetOAuthClientSecret(ctx context.Context, db backend.DBTX, p setClientSecretParams) (int64, error) {
	return sqlitegen.New(db).SetOAuthClientSecret(ctx, p)
}

func (sqliteQuerier) ShareLockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).ShareLockOAuthClient(ctx, id)
}

func (sqliteQuerier) GetOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error) {
	return sqlitegen.New(db).GetOAuthCode(ctx, codeHash)
}

func (sqliteQuerier) LockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return sqlitegen.New(db).LockOAuthClient(ctx, id)
}

func (sqliteQuerier) DeleteOAuthClient(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return sqlitegen.New(db).DeleteOAuthClient(ctx, id)
}

func (sqliteQuerier) ListOAuthClientIDsByOwner(ctx context.Context, db backend.DBTX, ownerUserID *string) ([]string, error) {
	return sqlitegen.New(db).ListOAuthClientIDsByOwner(ctx, ownerUserID)
}

func (sqliteQuerier) ListOAuthClientGrants(ctx context.Context, db backend.DBTX, clientID string) ([]grantRow, error) {
	return sqlitegen.New(db).ListOAuthClientGrants(ctx, clientID)
}

func (sqliteQuerier) ListAllUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX) ([]grantRow, error) {
	return sqlitegen.New(db).ListAllUnrevokedOAuthGrants(ctx)
}

func (sqliteQuerier) RevokeClientOAuthGrants(ctx context.Context, db backend.DBTX, p revokeClientParams) ([]string, error) {
	return sqlitegen.New(db).RevokeClientOAuthGrants(ctx, p)
}

func (sqliteQuerier) RevokeResourceOAuthGrants(ctx context.Context, db backend.DBTX, p revokeResourceParams) ([]string, error) {
	return sqlitegen.New(db).RevokeResourceOAuthGrants(ctx, p)
}

func (sqliteQuerier) DeleteUserOAuthCodes(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return sqlitegen.New(db).DeleteUserOAuthCodes(ctx, userID)
}

func (sqliteQuerier) SetOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, p setAppOriginParams) (int64, error) {
	return sqlitegen.New(db).SetOAuthClientAppOrigin(ctx, p)
}

func (sqliteQuerier) ClearOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return sqlitegen.New(db).ClearOAuthClientAppOrigin(ctx, id)
}

func (sqliteQuerier) UpsertOAuthApp(ctx context.Context, db backend.DBTX, p upsertAppParams) error {
	return sqlitegen.New(db).UpsertOAuthApp(ctx, p)
}

func (sqliteQuerier) UpsertOAuthAppKeepLogo(ctx context.Context, db backend.DBTX, p upsertAppKeepParams) error {
	return sqlitegen.New(db).UpsertOAuthAppKeepLogo(ctx, p)
}

func (sqliteQuerier) DeleteOAuthApp(ctx context.Context, db backend.DBTX, clientID string) error {
	return sqlitegen.New(db).DeleteOAuthApp(ctx, clientID)
}

func (sqliteQuerier) MarkOAuthAppChecked(ctx context.Context, db backend.DBTX, p markAppCheckedParams) error {
	return sqlitegen.New(db).MarkOAuthAppChecked(ctx, p)
}

func (sqliteQuerier) ClaimOAuthAppCheck(ctx context.Context, db backend.DBTX, p claimAppCheckParams) (int64, error) {
	return sqlitegen.New(db).ClaimOAuthAppCheck(ctx, p)
}

func (sqliteQuerier) ListOAuthAppsDueForCheck(ctx context.Context, db backend.DBTX, checkedBefore *time.Time) ([]appRefRow, error) {
	rows, err := sqlitegen.New(db).ListOAuthAppsDueForCheck(ctx, checkedBefore)
	return convertRows(rows, err, func(r sqlitegen.ListOAuthAppsDueForCheckRow) appRefRow { return appRefRow(r) })
}

func (sqliteQuerier) ListVisibleOAuthAppRefs(ctx context.Context, db backend.DBTX, userID string) ([]appRefRow, error) {
	return sqlitegen.New(db).ListVisibleOAuthAppRefs(ctx, &userID)
}

func (sqliteQuerier) ListOAuthAppOrigins(ctx context.Context, db backend.DBTX) ([]appOriginRow, error) {
	return sqlitegen.New(db).ListOAuthAppOrigins(ctx)
}

func (sqliteQuerier) CountUserInstalledOAuthApps(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return sqlitegen.New(db).CountUserInstalledOAuthApps(ctx, &userID)
}

func (sqliteQuerier) GetVisibleOAuthApp(ctx context.Context, db backend.DBTX, p visibleAppParams) (visibleAppRow, error) {
	row, err := sqlitegen.New(db).GetVisibleOAuthApp(ctx, p)
	return visibleAppRow(row), err
}

func (sqliteQuerier) ListVisibleOAuthApps(ctx context.Context, db backend.DBTX, p visibleAppsParams) ([]visibleAppRow, error) {
	return sqlitegen.New(db).ListVisibleOAuthApps(ctx, p)
}

func (sqliteQuerier) FindUserOAuthAppByOrigin(ctx context.Context, db backend.DBTX, p findAppByOriginParams) (clientRow, error) {
	row, err := sqlitegen.New(db).FindUserOAuthAppByOrigin(ctx, p)
	return clientRow(row), err
}

func (sqliteQuerier) FindOAuthAppsByOrigin(ctx context.Context, db backend.DBTX, p findAppsByOriginParams) ([]clientRow, error) {
	rows, err := sqlitegen.New(db).FindOAuthAppsByOrigin(ctx, p)
	return convertRows(rows, err, func(r sqlitegen.FindOAuthAppsByOriginRow) clientRow { return clientRow(r) })
}

func (sqliteQuerier) GetOAuthGrantApp(ctx context.Context, db backend.DBTX, grantID string) (grantAppRow, error) {
	return sqlitegen.New(db).GetOAuthGrantApp(ctx, grantID)
}

func (sqliteQuerier) ListUserOAuthAppInstalls(ctx context.Context, db backend.DBTX, userID string) ([]installRow, error) {
	return sqlitegen.New(db).ListUserOAuthAppInstalls(ctx, userID)
}

func (sqliteQuerier) GetOAuthAppInstall(ctx context.Context, db backend.DBTX, p installKeyParams) (installRow, error) {
	return sqlitegen.New(db).GetOAuthAppInstall(ctx, p)
}

func (sqliteQuerier) UpsertApprovedOAuthAppInstall(ctx context.Context, db backend.DBTX, p upsertApprovedParams) error {
	return sqlitegen.New(db).UpsertApprovedOAuthAppInstall(ctx, p)
}

func (sqliteQuerier) SetOAuthAppInstallUninstalled(ctx context.Context, db backend.DBTX, p setUninstalledParams) error {
	return sqlitegen.New(db).SetOAuthAppInstallUninstalled(ctx, p)
}

func (sqliteQuerier) InsertOperatorOAuthAppInstall(ctx context.Context, db backend.DBTX, p insertOperatorParams) (int64, error) {
	return sqlitegen.New(db).InsertOperatorOAuthAppInstall(ctx, p)
}

func (sqliteQuerier) ReinstallOAuthAppInstall(ctx context.Context, db backend.DBTX, p reinstallParams) (int64, error) {
	return sqlitegen.New(db).ReinstallOAuthAppInstall(ctx, p)
}

func (sqliteQuerier) RequireClientOAuthAppConsent(ctx context.Context, db backend.DBTX, p allConsentParams) (int64, error) {
	return sqlitegen.New(db).RequireClientOAuthAppConsent(ctx, p)
}

func (sqliteQuerier) RequireClientUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p clientConsentParams) (int64, error) {
	return sqlitegen.New(db).RequireClientUserOAuthAppConsent(ctx, p)
}

func (sqliteQuerier) RequireUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p userConsentParams) (int64, error) {
	return sqlitegen.New(db).RequireUserOAuthAppConsent(ctx, p)
}

func (sqliteQuerier) ClearOAuthAppPreinstall(ctx context.Context, db backend.DBTX, clientID string) (int64, error) {
	return sqlitegen.New(db).ClearOAuthAppPreinstall(ctx, clientID)
}

func (sqliteQuerier) ListApprovedOAuthAppInstallUsers(ctx context.Context, db backend.DBTX, clientID string) ([]string, error) {
	return sqlitegen.New(db).ListApprovedOAuthAppInstallUsers(ctx, clientID)
}

func (sqliteQuerier) SetOAuthAppLauncherText(ctx context.Context, db backend.DBTX, p launcherTextParams) (int64, error) {
	return sqlitegen.New(db).SetOAuthAppLauncherText(ctx, p)
}

func (sqliteQuerier) SetOAuthAppGrantedPermissions(ctx context.Context, db backend.DBTX, p grantedPermsParams) (int64, error) {
	return sqlitegen.New(db).SetOAuthAppGrantedPermissions(ctx, p)
}

func (sqliteQuerier) SetOAuthAppNotifySwitches(ctx context.Context, db backend.DBTX, p notifySwitchesParams) (int64, error) {
	return sqlitegen.New(db).SetOAuthAppNotifySwitches(ctx, p)
}

func (sqliteQuerier) ListUsersWithoutOAuthAppInstall(ctx context.Context, db backend.DBTX, clientID string) ([]string, error) {
	return sqlitegen.New(db).ListUsersWithoutOAuthAppInstall(ctx, clientID)
}

func (sqliteQuerier) ListUserIDsWithOAuthApps(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListUserIDsWithOAuthApps(ctx)
}

func (sqliteQuerier) ListPreinstalledOAuthAppClientIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return sqlitegen.New(db).ListPreinstalledOAuthAppClientIDs(ctx)
}

func (sqliteQuerier) SetOAuthAppInstallConnectedOrigin(ctx context.Context, db backend.DBTX, p connectedOriginParams) error {
	return sqlitegen.New(db).SetOAuthAppInstallConnectedOrigin(ctx, p)
}

func (sqliteQuerier) InsertOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p insertDeletionParams) error {
	return sqlitegen.New(db).InsertOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) HasOpenOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p openDeletionParams) (int64, error) {
	return sqlitegen.New(db).HasOpenOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) ClaimOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p claimDeletionParams) (deletionRow, error) {
	return sqlitegen.New(db).ClaimOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) ConfirmOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p confirmDeletionParams) (deletionRow, error) {
	return sqlitegen.New(db).ConfirmOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) FinishOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p finishDeletionParams) (int64, error) {
	return sqlitegen.New(db).FinishOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) RescheduleOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p rescheduleDelParams) (int64, error) {
	return sqlitegen.New(db).RescheduleOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) GiveUpOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p giveUpDeletionParams) (int64, error) {
	return sqlitegen.New(db).GiveUpOAuthAppDataDeletion(ctx, p)
}

func (sqliteQuerier) PurgeOAuthAppDataDeletions(ctx context.Context, db backend.DBTX, p purgeDeletionsParams) (int64, error) {
	return sqlitegen.New(db).PurgeOAuthAppDataDeletions(ctx, p)
}
