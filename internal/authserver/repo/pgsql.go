package repo

import (
	"context"
	"database/sql"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
)

type pgsqlQuerier struct{}

var _ querier = pgsqlQuerier{}

func (pgsqlQuerier) InsertOAuthClient(ctx context.Context, db backend.DBTX, p insertClientParams) error {
	return pgsqlgen.New(db).InsertOAuthClient(ctx, pgsqlgen.InsertOAuthClientParams(p))
}

func (pgsqlQuerier) GetOAuthClient(ctx context.Context, db backend.DBTX, id string) (clientRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthClient(ctx, id)
	return pgClientRow(row), err
}

func (pgsqlQuerier) MarkOAuthClientUsed(ctx context.Context, db backend.DBTX, p markClientUsedParams) error {
	return pgsqlgen.New(db).MarkOAuthClientUsed(ctx, pgsqlgen.MarkOAuthClientUsedParams(p))
}

func (pgsqlQuerier) PurgeExcessUnusedOAuthClients(ctx context.Context, db backend.DBTX, keep int64) (int64, error) {
	return pgsqlgen.New(db).PurgeExcessUnusedOAuthClients(ctx, int32(keep))
}

func (pgsqlQuerier) PurgeUnusedOAuthClients(ctx context.Context, db backend.DBTX, createdBefore time.Time) (int64, error) {
	return pgsqlgen.New(db).PurgeUnusedOAuthClients(ctx, createdBefore)
}

func (pgsqlQuerier) InsertOAuthCode(ctx context.Context, db backend.DBTX, p insertCodeParams) error {
	return pgsqlgen.New(db).InsertOAuthCode(ctx, pgsqlgen.InsertOAuthCodeParams(p))
}

func (pgsqlQuerier) ConsumeOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error) {
	row, err := pgsqlgen.New(db).ConsumeOAuthCode(ctx, codeHash)
	return codeRow(row), err
}

func (pgsqlQuerier) PurgeExpiredOAuthCodes(ctx context.Context, db backend.DBTX, p purgeCodesParams) (int64, error) {
	return pgsqlgen.New(db).PurgeExpiredOAuthCodes(ctx, pgsqlgen.PurgeExpiredOAuthCodesParams{Before: p.Before, MaxRows: int32(p.MaxRows)})
}

func (pgsqlQuerier) DeleteClientOAuthCodes(ctx context.Context, db backend.DBTX, clientID string) (int64, error) {
	return pgsqlgen.New(db).DeleteClientOAuthCodes(ctx, clientID)
}

func (pgsqlQuerier) DeleteClientUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteUserCodesParams) (int64, error) {
	return pgsqlgen.New(db).DeleteClientUserOAuthCodes(ctx, pgsqlgen.DeleteClientUserOAuthCodesParams(p))
}

func (pgsqlQuerier) DeleteResourceOAuthCodes(ctx context.Context, db backend.DBTX, resourceClientID *string) (int64, error) {
	return pgsqlgen.New(db).DeleteResourceOAuthCodes(ctx, resourceClientID)
}

func (pgsqlQuerier) DeleteResourceUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteResCodesParams) (int64, error) {
	return pgsqlgen.New(db).DeleteResourceUserOAuthCodes(ctx, pgsqlgen.DeleteResourceUserOAuthCodesParams(p))
}

func (pgsqlQuerier) InsertOAuthGrant(ctx context.Context, db backend.DBTX, p insertGrantParams) error {
	return pgsqlgen.New(db).InsertOAuthGrant(ctx, pgsqlgen.InsertOAuthGrantParams(p))
}

func (pgsqlQuerier) GetOAuthGrant(ctx context.Context, db backend.DBTX, id string) (grantRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthGrant(ctx, id)
	return grantRow(row), err
}

func (pgsqlQuerier) GetOAuthGrantByRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthGrantByRefreshHash(ctx, hash)
	return grantRow(row), err
}

func (pgsqlQuerier) GetOAuthGrantBySpentRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthGrantBySpentRefreshHash(ctx, hash)
	return grantRow(row), err
}

func (pgsqlQuerier) InsertOAuthSpentRefreshHash(ctx context.Context, db backend.DBTX, p insertSpentParams) error {
	return pgsqlgen.New(db).InsertOAuthSpentRefreshHash(ctx, pgsqlgen.InsertOAuthSpentRefreshHashParams(p))
}

func (pgsqlQuerier) RotateOAuthGrant(ctx context.Context, db backend.DBTX, p rotateGrantParams) (int64, error) {
	return pgsqlgen.New(db).RotateOAuthGrant(ctx, pgsqlgen.RotateOAuthGrantParams(p))
}

func (pgsqlQuerier) TouchOAuthGrant(ctx context.Context, db backend.DBTX, p touchGrantParams) (int64, error) {
	return pgsqlgen.New(db).TouchOAuthGrant(ctx, pgsqlgen.TouchOAuthGrantParams(p))
}

func (pgsqlQuerier) RevokeOAuthGrant(ctx context.Context, db backend.DBTX, p revokeGrantParams) (int64, error) {
	return pgsqlgen.New(db).RevokeOAuthGrant(ctx, pgsqlgen.RevokeOAuthGrantParams(p))
}

func (pgsqlQuerier) RevokeUserOAuthGrants(ctx context.Context, db backend.DBTX, p revokeUserGrantsParams) (int64, error) {
	return pgsqlgen.New(db).RevokeUserOAuthGrants(ctx, pgsqlgen.RevokeUserOAuthGrantsParams(p))
}

func (pgsqlQuerier) RevokeOtherOAuthGrants(ctx context.Context, db backend.DBTX, p revokeOtherGrantsParam) ([]string, error) {
	return pgsqlgen.New(db).RevokeOtherOAuthGrants(ctx, pgsqlgen.RevokeOtherOAuthGrantsParams(p))
}

func (pgsqlQuerier) ListGrantedOAuthClientIDs(ctx context.Context, db backend.DBTX, p grantedClientsParams) ([]string, error) {
	return pgsqlgen.New(db).ListGrantedOAuthClientIDs(ctx, pgsqlgen.ListGrantedOAuthClientIDsParams(p))
}

func (pgsqlQuerier) ListUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX, userID string) ([]listGrantRow, error) {
	rows, err := pgsqlgen.New(db).ListUnrevokedOAuthGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]listGrantRow, len(rows))
	for i, row := range rows {
		out[i] = listGrantRow(row)
	}
	return out, nil
}

func (pgsqlQuerier) DeleteDeadOAuthGrants(ctx context.Context, db backend.DBTX, p deleteDeadParams) (int64, error) {
	return pgsqlgen.New(db).DeleteDeadOAuthGrants(ctx, pgsqlgen.DeleteDeadOAuthGrantsParams(p))
}

func (pgsqlQuerier) ClaimOAuthClient(ctx context.Context, db backend.DBTX, p claimClientParams) (int64, error) {
	return pgsqlgen.New(db).ClaimOAuthClient(ctx, pgsqlgen.ClaimOAuthClientParams(p))
}

func (pgsqlQuerier) ListOAuthClients(ctx context.Context, db backend.DBTX) ([]clientRow, error) {
	rows, err := pgsqlgen.New(db).ListOAuthClients(ctx)
	return convertRows(rows, err, func(r pgsqlgen.ListOAuthClientsRow) clientRow { return pgClientRow(pgsqlgen.GetOAuthClientRow(r)) })
}

func (pgsqlQuerier) UpdateGlobalOAuthClient(ctx context.Context, db backend.DBTX, p updateGlobalParams) (int64, error) {
	return pgsqlgen.New(db).UpdateGlobalOAuthClient(ctx, pgsqlgen.UpdateGlobalOAuthClientParams(p))
}

func (pgsqlQuerier) MakeOAuthClientGlobal(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).MakeOAuthClientGlobal(ctx, id)
}

func (pgsqlQuerier) SetOAuthClientSecret(ctx context.Context, db backend.DBTX, p setClientSecretParams) (int64, error) {
	return pgsqlgen.New(db).SetOAuthClientSecret(ctx, pgsqlgen.SetOAuthClientSecretParams(p))
}

func (pgsqlQuerier) ShareLockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).ShareLockOAuthClient(ctx, id)
}

func (pgsqlQuerier) GetOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthCode(ctx, codeHash)
	return codeRow(row), err
}

func (pgsqlQuerier) LockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error) {
	return pgsqlgen.New(db).LockOAuthClient(ctx, id)
}

func (pgsqlQuerier) DeleteOAuthClient(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).DeleteOAuthClient(ctx, id)
}

func (pgsqlQuerier) ListOAuthClientIDsByOwner(ctx context.Context, db backend.DBTX, ownerUserID *string) ([]string, error) {
	return pgsqlgen.New(db).ListOAuthClientIDsByOwner(ctx, ownerUserID)
}

func (pgsqlQuerier) ListOAuthClientGrants(ctx context.Context, db backend.DBTX, clientID string) ([]grantRow, error) {
	rows, err := pgsqlgen.New(db).ListOAuthClientGrants(ctx, clientID)
	if err != nil {
		return nil, err
	}
	return convertGrantRows(rows), nil
}

func (pgsqlQuerier) ListAllUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX) ([]grantRow, error) {
	rows, err := pgsqlgen.New(db).ListAllUnrevokedOAuthGrants(ctx)
	if err != nil {
		return nil, err
	}
	return convertGrantRows(rows), nil
}

func (pgsqlQuerier) RevokeClientOAuthGrants(ctx context.Context, db backend.DBTX, p revokeClientParams) ([]string, error) {
	return pgsqlgen.New(db).RevokeClientOAuthGrants(ctx, pgsqlgen.RevokeClientOAuthGrantsParams(p))
}

func convertGrantRows(rows []pgsqlgen.OauthGrant) []grantRow {
	out := make([]grantRow, len(rows))
	for i, row := range rows {
		out[i] = grantRow(row)
	}
	return out
}

func (pgsqlQuerier) RevokeResourceOAuthGrants(ctx context.Context, db backend.DBTX, p revokeResourceParams) ([]string, error) {
	return pgsqlgen.New(db).RevokeResourceOAuthGrants(ctx, pgsqlgen.RevokeResourceOAuthGrantsParams(p))
}

func (pgsqlQuerier) DeleteUserOAuthCodes(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return pgsqlgen.New(db).DeleteUserOAuthCodes(ctx, userID)
}

func (pgsqlQuerier) SetOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, p setAppOriginParams) (int64, error) {
	return pgsqlgen.New(db).SetOAuthClientAppOrigin(ctx, pgsqlgen.SetOAuthClientAppOriginParams(p))
}

func (pgsqlQuerier) ClearOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, id string) (int64, error) {
	return pgsqlgen.New(db).ClearOAuthClientAppOrigin(ctx, id)
}

func (pgsqlQuerier) UpsertOAuthApp(ctx context.Context, db backend.DBTX, p upsertAppParams) error {
	return pgsqlgen.New(db).UpsertOAuthApp(ctx, pgsqlgen.UpsertOAuthAppParams(p))
}

func (pgsqlQuerier) UpsertOAuthAppKeepLogo(ctx context.Context, db backend.DBTX, p upsertAppKeepParams) error {
	return pgsqlgen.New(db).UpsertOAuthAppKeepLogo(ctx, pgsqlgen.UpsertOAuthAppKeepLogoParams(p))
}

func (pgsqlQuerier) DeleteOAuthApp(ctx context.Context, db backend.DBTX, clientID string) error {
	return pgsqlgen.New(db).DeleteOAuthApp(ctx, clientID)
}

func (pgsqlQuerier) MarkOAuthAppChecked(ctx context.Context, db backend.DBTX, p markAppCheckedParams) error {
	return pgsqlgen.New(db).MarkOAuthAppChecked(ctx, pgsqlgen.MarkOAuthAppCheckedParams(p))
}

func (pgsqlQuerier) ClaimOAuthAppCheck(ctx context.Context, db backend.DBTX, p claimAppCheckParams) (int64, error) {
	return pgsqlgen.New(db).ClaimOAuthAppCheck(ctx, pgsqlgen.ClaimOAuthAppCheckParams(p))
}

func (pgsqlQuerier) ListOAuthAppsDueForCheck(ctx context.Context, db backend.DBTX, checkedBefore *time.Time) ([]appRefRow, error) {
	rows, err := pgsqlgen.New(db).ListOAuthAppsDueForCheck(ctx, checkedBefore)
	return convertRows(rows, err, func(r pgsqlgen.ListOAuthAppsDueForCheckRow) appRefRow { return appRefRow(r) })
}

func (pgsqlQuerier) ListVisibleOAuthAppRefs(ctx context.Context, db backend.DBTX, userID string) ([]appRefRow, error) {
	rows, err := pgsqlgen.New(db).ListVisibleOAuthAppRefs(ctx, &userID)
	return convertRows(rows, err, func(r pgsqlgen.ListVisibleOAuthAppRefsRow) appRefRow { return appRefRow(r) })
}

func (pgsqlQuerier) ListOAuthAppOrigins(ctx context.Context, db backend.DBTX) ([]appOriginRow, error) {
	rows, err := pgsqlgen.New(db).ListOAuthAppOrigins(ctx)
	return convertRows(rows, err, func(r pgsqlgen.ListOAuthAppOriginsRow) appOriginRow { return appOriginRow(r) })
}

func (pgsqlQuerier) CountUserInstalledOAuthApps(ctx context.Context, db backend.DBTX, userID string) (int64, error) {
	return pgsqlgen.New(db).CountUserInstalledOAuthApps(ctx, &userID)
}

func (pgsqlQuerier) ListVisibleOAuthApps(ctx context.Context, db backend.DBTX, p visibleAppsParams) ([]visibleAppRow, error) {
	rows, err := pgsqlgen.New(db).ListVisibleOAuthApps(ctx, pgsqlgen.ListVisibleOAuthAppsParams(p))
	return convertRows(rows, err, pgVisibleAppRow)
}

func (pgsqlQuerier) GetVisibleOAuthApp(ctx context.Context, db backend.DBTX, p visibleAppParams) (visibleAppRow, error) {
	row, err := pgsqlgen.New(db).GetVisibleOAuthApp(ctx, pgsqlgen.GetVisibleOAuthAppParams(p))
	return pgVisibleAppRow(pgsqlgen.ListVisibleOAuthAppsRow(row)), err
}

func pgVisibleAppRow(r pgsqlgen.ListVisibleOAuthAppsRow) visibleAppRow {
	return visibleAppRow{
		ID: r.ID, Name: r.Name, RedirectUris: r.RedirectUris, SecretHash: r.SecretHash, CreatedAt: r.CreatedAt,
		LastUsedAt: r.LastUsedAt, OwnerUserID: r.OwnerUserID, IsGlobal: r.IsGlobal, AppOrigin: r.AppOrigin,
		AppManifest: r.AppManifest, AppLogoType: r.AppLogoType, AppManifestFetchedAt: r.AppManifestFetchedAt,
		AppManifestCheckedAt: r.AppManifestCheckedAt, AppLogo: r.AppLogo, InstallState: r.InstallState,
		InstallApprovedOrigin: r.InstallApprovedOrigin, InstallRequestedPermissions: r.InstallRequestedPermissions,
		InstallGrantedPermissions: r.InstallGrantedPermissions, InstallApprovalID: r.InstallApprovalID,
		InstallApprovedAt: r.InstallApprovedAt, InstallLauncherText: r.InstallLauncherText,
		InstallCreatedAt: r.InstallCreatedAt, InstallUpdatedAt: r.InstallUpdatedAt,
		InstallNotifySend: nullBool(r.InstallNotifySend), InstallNotifyDot: nullBool(r.InstallNotifyDot),
		InstallNotifyStatus:    nullBool(r.InstallNotifyStatus),
		InstallNotifySendSince: r.InstallNotifySendSince, AppPreinstallOrigin: r.AppPreinstallOrigin,
		AppPreinstallRequested: r.AppPreinstallRequested, AppPreinstallGranted: r.AppPreinstallGranted,
		AppPreinstalledAt: r.AppPreinstalledAt, InstallApprovedByOperator: nullBool(r.InstallApprovedByOperator),
		InstallConnectedOrigin: r.InstallConnectedOrigin,
	}
}

func pgClientRow(r pgsqlgen.GetOAuthClientRow) clientRow {
	return clientRow{
		ID: r.ID, Name: r.Name, RedirectUris: r.RedirectUris, SecretHash: r.SecretHash, CreatedAt: r.CreatedAt,
		LastUsedAt: r.LastUsedAt, OwnerUserID: r.OwnerUserID, IsGlobal: r.IsGlobal, AppOrigin: r.AppOrigin,
		AppManifest: r.AppManifest, AppLogoType: r.AppLogoType, AppManifestFetchedAt: r.AppManifestFetchedAt,
		AppManifestCheckedAt: r.AppManifestCheckedAt, AppPreinstallOrigin: r.AppPreinstallOrigin,
		AppPreinstallRequested: r.AppPreinstallRequested, AppPreinstallGranted: r.AppPreinstallGranted,
		AppPreinstalledAt: r.AppPreinstalledAt,
	}
}

func nullBool(b sql.NullBool) *bool {
	if !b.Valid {
		return nil
	}
	return &b.Bool
}

func (pgsqlQuerier) FindUserOAuthAppByOrigin(ctx context.Context, db backend.DBTX, p findAppByOriginParams) (clientRow, error) {
	row, err := pgsqlgen.New(db).FindUserOAuthAppByOrigin(ctx, pgsqlgen.FindUserOAuthAppByOriginParams(p))
	return pgClientRow(pgsqlgen.GetOAuthClientRow(row)), err
}

func (pgsqlQuerier) FindOAuthAppsByOrigin(ctx context.Context, db backend.DBTX, p findAppsByOriginParams) ([]clientRow, error) {
	rows, err := pgsqlgen.New(db).FindOAuthAppsByOrigin(ctx, pgsqlgen.FindOAuthAppsByOriginParams(p))
	return convertRows(rows, err, func(r pgsqlgen.FindOAuthAppsByOriginRow) clientRow {
		return pgClientRow(pgsqlgen.GetOAuthClientRow(r))
	})
}

func (pgsqlQuerier) GetOAuthGrantApp(ctx context.Context, db backend.DBTX, grantID string) (grantAppRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthGrantApp(ctx, grantID)
	return grantAppRow(row), err
}

func (pgsqlQuerier) GetOAuthAppInstall(ctx context.Context, db backend.DBTX, p installKeyParams) (installRow, error) {
	row, err := pgsqlgen.New(db).GetOAuthAppInstall(ctx, pgsqlgen.GetOAuthAppInstallParams(p))
	return installRow(row), err
}

func (pgsqlQuerier) ListUserOAuthAppInstalls(ctx context.Context, db backend.DBTX, userID string) ([]installRow, error) {
	rows, err := pgsqlgen.New(db).ListUserOAuthAppInstalls(ctx, userID)
	out := make([]installRow, len(rows))
	for i, r := range rows {
		out[i] = installRow(r)
	}
	return out, err
}

func (pgsqlQuerier) UpsertApprovedOAuthAppInstall(ctx context.Context, db backend.DBTX, p upsertApprovedParams) error {
	return pgsqlgen.New(db).UpsertApprovedOAuthAppInstall(ctx, pgsqlgen.UpsertApprovedOAuthAppInstallParams(p))
}

func (pgsqlQuerier) SetOAuthAppInstallUninstalled(ctx context.Context, db backend.DBTX, p setUninstalledParams) error {
	return pgsqlgen.New(db).SetOAuthAppInstallUninstalled(ctx, pgsqlgen.SetOAuthAppInstallUninstalledParams(p))
}

func (pgsqlQuerier) InsertOperatorOAuthAppInstall(ctx context.Context, db backend.DBTX, p insertOperatorParams) (int64, error) {
	return pgsqlgen.New(db).InsertOperatorOAuthAppInstall(ctx, pgsqlgen.InsertOperatorOAuthAppInstallParams(p))
}

func (pgsqlQuerier) ReinstallOAuthAppInstall(ctx context.Context, db backend.DBTX, p reinstallParams) (int64, error) {
	return pgsqlgen.New(db).ReinstallOAuthAppInstall(ctx, pgsqlgen.ReinstallOAuthAppInstallParams(p))
}

func (pgsqlQuerier) RequireClientOAuthAppConsent(ctx context.Context, db backend.DBTX, p allConsentParams) (int64, error) {
	return pgsqlgen.New(db).RequireClientOAuthAppConsent(ctx, pgsqlgen.RequireClientOAuthAppConsentParams(p))
}

func (pgsqlQuerier) RequireClientUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p clientConsentParams) (int64, error) {
	return pgsqlgen.New(db).RequireClientUserOAuthAppConsent(ctx, pgsqlgen.RequireClientUserOAuthAppConsentParams(p))
}

func (pgsqlQuerier) RequireUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p userConsentParams) (int64, error) {
	return pgsqlgen.New(db).RequireUserOAuthAppConsent(ctx, pgsqlgen.RequireUserOAuthAppConsentParams(p))
}

func (pgsqlQuerier) ClearOAuthAppPreinstall(ctx context.Context, db backend.DBTX, clientID string) (int64, error) {
	return pgsqlgen.New(db).ClearOAuthAppPreinstall(ctx, clientID)
}

func (pgsqlQuerier) ListApprovedOAuthAppInstallUsers(ctx context.Context, db backend.DBTX, clientID string) ([]string, error) {
	return pgsqlgen.New(db).ListApprovedOAuthAppInstallUsers(ctx, clientID)
}

func (pgsqlQuerier) SetOAuthAppLauncherText(ctx context.Context, db backend.DBTX, p launcherTextParams) (int64, error) {
	return pgsqlgen.New(db).SetOAuthAppLauncherText(ctx, pgsqlgen.SetOAuthAppLauncherTextParams(p))
}

func (pgsqlQuerier) SetOAuthAppGrantedPermissions(ctx context.Context, db backend.DBTX, p grantedPermsParams) (int64, error) {
	return pgsqlgen.New(db).SetOAuthAppGrantedPermissions(ctx, pgsqlgen.SetOAuthAppGrantedPermissionsParams{
		Granted: *p.Granted, NotifyAdded: p.NotifyAdded, Since: p.Since, Now: p.Now, UserID: p.UserID, ClientID: p.ClientID, ApprovalID: p.ApprovalID,
	})
}

func (pgsqlQuerier) SetOAuthAppNotifySwitches(ctx context.Context, db backend.DBTX, p notifySwitchesParams) (int64, error) {
	return pgsqlgen.New(db).SetOAuthAppNotifySwitches(ctx, pgsqlgen.SetOAuthAppNotifySwitchesParams{
		Send: p.Send, Since: *p.Since, Dot: p.Dot, Status: p.Status, Now: p.Now, UserID: p.UserID, ClientID: p.ClientID,
	})
}

func (pgsqlQuerier) ListUsersWithoutOAuthAppInstall(ctx context.Context, db backend.DBTX, clientID string) ([]string, error) {
	return pgsqlgen.New(db).ListUsersWithoutOAuthAppInstall(ctx, clientID)
}

func (pgsqlQuerier) ListUserIDsWithOAuthApps(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListUserIDsWithOAuthApps(ctx)
}

func (pgsqlQuerier) ListPreinstalledOAuthAppClientIDs(ctx context.Context, db backend.DBTX) ([]string, error) {
	return pgsqlgen.New(db).ListPreinstalledOAuthAppClientIDs(ctx)
}

func (pgsqlQuerier) SetOAuthAppInstallConnectedOrigin(ctx context.Context, db backend.DBTX, p connectedOriginParams) error {
	return pgsqlgen.New(db).SetOAuthAppInstallConnectedOrigin(ctx, pgsqlgen.SetOAuthAppInstallConnectedOriginParams(p))
}

func (pgsqlQuerier) InsertOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p insertDeletionParams) error {
	return pgsqlgen.New(db).InsertOAuthAppDataDeletion(ctx, pgsqlgen.InsertOAuthAppDataDeletionParams(p))
}

func (pgsqlQuerier) HasOpenOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p openDeletionParams) (int64, error) {
	return pgsqlgen.New(db).HasOpenOAuthAppDataDeletion(ctx, pgsqlgen.HasOpenOAuthAppDataDeletionParams(p))
}

func (pgsqlQuerier) ClaimOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p claimDeletionParams) (deletionRow, error) {
	row, err := pgsqlgen.New(db).ClaimOAuthAppDataDeletion(ctx, pgsqlgen.ClaimOAuthAppDataDeletionParams(p))
	return deletionRow(row), err
}

func (pgsqlQuerier) ConfirmOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p confirmDeletionParams) (deletionRow, error) {
	row, err := pgsqlgen.New(db).ConfirmOAuthAppDataDeletion(ctx, pgsqlgen.ConfirmOAuthAppDataDeletionParams(p))
	return deletionRow(row), err
}

func (pgsqlQuerier) FinishOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p finishDeletionParams) (int64, error) {
	return pgsqlgen.New(db).FinishOAuthAppDataDeletion(ctx, pgsqlgen.FinishOAuthAppDataDeletionParams(p))
}

func (pgsqlQuerier) RescheduleOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p rescheduleDelParams) (int64, error) {
	return pgsqlgen.New(db).RescheduleOAuthAppDataDeletion(ctx, pgsqlgen.RescheduleOAuthAppDataDeletionParams(p))
}

func (pgsqlQuerier) GiveUpOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p giveUpDeletionParams) (int64, error) {
	return pgsqlgen.New(db).GiveUpOAuthAppDataDeletion(ctx, pgsqlgen.GiveUpOAuthAppDataDeletionParams(p))
}

func (pgsqlQuerier) PurgeOAuthAppDataDeletions(ctx context.Context, db backend.DBTX, p purgeDeletionsParams) (int64, error) {
	return pgsqlgen.New(db).PurgeOAuthAppDataDeletions(ctx, pgsqlgen.PurgeOAuthAppDataDeletionsParams(p))
}
