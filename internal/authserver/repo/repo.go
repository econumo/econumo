// Package repo implements authserver.Repository.
package repo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

type (
	clientRow              = sqlitegen.GetOAuthClientRow
	installRow             = sqlitegen.OauthAppInstall
	visibleAppRow          = sqlitegen.ListVisibleOAuthAppsRow
	grantAppRow            = sqlitegen.GetOAuthGrantAppRow
	appOriginRow           = sqlitegen.ListOAuthAppOriginsRow
	appRefRow              = sqlitegen.ListVisibleOAuthAppRefsRow
	codeRow                = sqlitegen.OauthAuthorizationCode
	grantRow               = sqlitegen.OauthGrant
	listGrantRow           = sqlitegen.ListUnrevokedOAuthGrantsRow
	insertClientParams     = sqlitegen.InsertOAuthClientParams
	markClientUsedParams   = sqlitegen.MarkOAuthClientUsedParams
	insertCodeParams       = sqlitegen.InsertOAuthCodeParams
	insertGrantParams      = sqlitegen.InsertOAuthGrantParams
	rotateGrantParams      = sqlitegen.RotateOAuthGrantParams
	touchGrantParams       = sqlitegen.TouchOAuthGrantParams
	revokeGrantParams      = sqlitegen.RevokeOAuthGrantParams
	revokeUserGrantsParams = sqlitegen.RevokeUserOAuthGrantsParams
	revokeOtherGrantsParam = sqlitegen.RevokeOtherOAuthGrantsParams
	deleteDeadParams       = sqlitegen.DeleteDeadOAuthGrantsParams
	insertSpentParams      = sqlitegen.InsertOAuthSpentRefreshHashParams
	claimClientParams      = sqlitegen.ClaimOAuthClientParams
	updateGlobalParams     = sqlitegen.UpdateGlobalOAuthClientParams
	setClientSecretParams  = sqlitegen.SetOAuthClientSecretParams
	revokeClientParams     = sqlitegen.RevokeClientOAuthGrantsParams
	revokeResourceParams   = sqlitegen.RevokeResourceOAuthGrantsParams
	deleteUserCodesParams  = sqlitegen.DeleteClientUserOAuthCodesParams
	deleteResCodesParams   = sqlitegen.DeleteResourceUserOAuthCodesParams
	setAppOriginParams     = sqlitegen.SetOAuthClientAppOriginParams
	upsertAppParams        = sqlitegen.UpsertOAuthAppParams
	upsertAppKeepParams    = sqlitegen.UpsertOAuthAppKeepLogoParams
	markAppCheckedParams   = sqlitegen.MarkOAuthAppCheckedParams
	claimAppCheckParams    = sqlitegen.ClaimOAuthAppCheckParams
	visibleAppsParams      = sqlitegen.ListVisibleOAuthAppsParams
	visibleAppParams       = sqlitegen.GetVisibleOAuthAppParams
	findAppByOriginParams  = sqlitegen.FindUserOAuthAppByOriginParams
	findAppsByOriginParams = sqlitegen.FindOAuthAppsByOriginParams
	installKeyParams       = sqlitegen.GetOAuthAppInstallParams
	upsertApprovedParams   = sqlitegen.UpsertApprovedOAuthAppInstallParams
	setUninstalledParams   = sqlitegen.SetOAuthAppInstallUninstalledParams
	reinstallParams        = sqlitegen.ReinstallOAuthAppInstallParams
	clientConsentParams    = sqlitegen.RequireClientUserOAuthAppConsentParams
	allConsentParams       = sqlitegen.RequireClientOAuthAppConsentParams
	userConsentParams      = sqlitegen.RequireUserOAuthAppConsentParams
	insertOperatorParams   = sqlitegen.InsertOperatorOAuthAppInstallParams
	launcherTextParams     = sqlitegen.SetOAuthAppLauncherTextParams
	notifySwitchesParams   = sqlitegen.SetOAuthAppNotifySwitchesParams
	grantedPermsParams     = sqlitegen.SetOAuthAppGrantedPermissionsParams
	grantedClientsParams   = sqlitegen.ListGrantedOAuthClientIDsParams
	purgeCodesParams       = sqlitegen.PurgeExpiredOAuthCodesParams
	connectedOriginParams  = sqlitegen.SetOAuthAppInstallConnectedOriginParams
	deletionRow            = sqlitegen.OauthAppDataDeletion
	insertDeletionParams   = sqlitegen.InsertOAuthAppDataDeletionParams
	openDeletionParams     = sqlitegen.HasOpenOAuthAppDataDeletionParams
	claimDeletionParams    = sqlitegen.ClaimOAuthAppDataDeletionParams
	confirmDeletionParams  = sqlitegen.ConfirmOAuthAppDataDeletionParams
	finishDeletionParams   = sqlitegen.FinishOAuthAppDataDeletionParams
	rescheduleDelParams    = sqlitegen.RescheduleOAuthAppDataDeletionParams
	giveUpDeletionParams   = sqlitegen.GiveUpOAuthAppDataDeletionParams
	purgeDeletionsParams   = sqlitegen.PurgeOAuthAppDataDeletionsParams
)

type querier interface {
	InsertOAuthClient(ctx context.Context, db backend.DBTX, p insertClientParams) error
	GetOAuthClient(ctx context.Context, db backend.DBTX, id string) (clientRow, error)
	MarkOAuthClientUsed(ctx context.Context, db backend.DBTX, p markClientUsedParams) error
	PurgeUnusedOAuthClients(ctx context.Context, db backend.DBTX, createdBefore time.Time) (int64, error)
	PurgeExcessUnusedOAuthClients(ctx context.Context, db backend.DBTX, keep int64) (int64, error)
	ClaimOAuthClient(ctx context.Context, db backend.DBTX, p claimClientParams) (int64, error)
	ListOAuthClients(ctx context.Context, db backend.DBTX) ([]clientRow, error)
	UpdateGlobalOAuthClient(ctx context.Context, db backend.DBTX, p updateGlobalParams) (int64, error)
	MakeOAuthClientGlobal(ctx context.Context, db backend.DBTX, id string) (int64, error)
	SetOAuthClientSecret(ctx context.Context, db backend.DBTX, p setClientSecretParams) (int64, error)
	LockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error)
	ShareLockOAuthClient(ctx context.Context, db backend.DBTX, id string) (string, error)
	DeleteOAuthClient(ctx context.Context, db backend.DBTX, id string) (int64, error)
	SetOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, p setAppOriginParams) (int64, error)
	ClearOAuthClientAppOrigin(ctx context.Context, db backend.DBTX, id string) (int64, error)
	UpsertOAuthApp(ctx context.Context, db backend.DBTX, p upsertAppParams) error
	UpsertOAuthAppKeepLogo(ctx context.Context, db backend.DBTX, p upsertAppKeepParams) error
	DeleteOAuthApp(ctx context.Context, db backend.DBTX, clientID string) error
	MarkOAuthAppChecked(ctx context.Context, db backend.DBTX, p markAppCheckedParams) error
	ClaimOAuthAppCheck(ctx context.Context, db backend.DBTX, p claimAppCheckParams) (int64, error)
	ListOAuthAppsDueForCheck(ctx context.Context, db backend.DBTX, checkedBefore *time.Time) ([]appRefRow, error)
	ListVisibleOAuthAppRefs(ctx context.Context, db backend.DBTX, userID string) ([]appRefRow, error)
	ListOAuthAppOrigins(ctx context.Context, db backend.DBTX) ([]appOriginRow, error)
	CountUserInstalledOAuthApps(ctx context.Context, db backend.DBTX, userID string) (int64, error)
	ListVisibleOAuthApps(ctx context.Context, db backend.DBTX, p visibleAppsParams) ([]visibleAppRow, error)
	GetVisibleOAuthApp(ctx context.Context, db backend.DBTX, p visibleAppParams) (visibleAppRow, error)
	FindUserOAuthAppByOrigin(ctx context.Context, db backend.DBTX, p findAppByOriginParams) (clientRow, error)
	FindOAuthAppsByOrigin(ctx context.Context, db backend.DBTX, p findAppsByOriginParams) ([]clientRow, error)
	GetOAuthGrantApp(ctx context.Context, db backend.DBTX, grantID string) (grantAppRow, error)

	GetOAuthAppInstall(ctx context.Context, db backend.DBTX, p installKeyParams) (installRow, error)
	ListUserOAuthAppInstalls(ctx context.Context, db backend.DBTX, userID string) ([]installRow, error)
	UpsertApprovedOAuthAppInstall(ctx context.Context, db backend.DBTX, p upsertApprovedParams) error
	SetOAuthAppInstallUninstalled(ctx context.Context, db backend.DBTX, p setUninstalledParams) error
	InsertOperatorOAuthAppInstall(ctx context.Context, db backend.DBTX, p insertOperatorParams) (int64, error)
	ReinstallOAuthAppInstall(ctx context.Context, db backend.DBTX, p reinstallParams) (int64, error)
	RequireClientOAuthAppConsent(ctx context.Context, db backend.DBTX, p allConsentParams) (int64, error)
	RequireClientUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p clientConsentParams) (int64, error)
	RequireUserOAuthAppConsent(ctx context.Context, db backend.DBTX, p userConsentParams) (int64, error)
	ClearOAuthAppPreinstall(ctx context.Context, db backend.DBTX, clientID string) (int64, error)
	ListApprovedOAuthAppInstallUsers(ctx context.Context, db backend.DBTX, clientID string) ([]string, error)
	ListUsersWithoutOAuthAppInstall(ctx context.Context, db backend.DBTX, clientID string) ([]string, error)
	ListUserIDsWithOAuthApps(ctx context.Context, db backend.DBTX) ([]string, error)
	ListPreinstalledOAuthAppClientIDs(ctx context.Context, db backend.DBTX) ([]string, error)
	SetOAuthAppLauncherText(ctx context.Context, db backend.DBTX, p launcherTextParams) (int64, error)
	SetOAuthAppNotifySwitches(ctx context.Context, db backend.DBTX, p notifySwitchesParams) (int64, error)
	SetOAuthAppGrantedPermissions(ctx context.Context, db backend.DBTX, p grantedPermsParams) (int64, error)
	ListOAuthClientIDsByOwner(ctx context.Context, db backend.DBTX, ownerUserID *string) ([]string, error)
	SetOAuthAppInstallConnectedOrigin(ctx context.Context, db backend.DBTX, p connectedOriginParams) error

	InsertOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p insertDeletionParams) error
	HasOpenOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p openDeletionParams) (int64, error)
	ClaimOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p claimDeletionParams) (deletionRow, error)
	ConfirmOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p confirmDeletionParams) (deletionRow, error)
	FinishOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p finishDeletionParams) (int64, error)
	RescheduleOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p rescheduleDelParams) (int64, error)
	GiveUpOAuthAppDataDeletion(ctx context.Context, db backend.DBTX, p giveUpDeletionParams) (int64, error)
	PurgeOAuthAppDataDeletions(ctx context.Context, db backend.DBTX, p purgeDeletionsParams) (int64, error)

	InsertOAuthCode(ctx context.Context, db backend.DBTX, p insertCodeParams) error
	ConsumeOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error)
	GetOAuthCode(ctx context.Context, db backend.DBTX, codeHash string) (codeRow, error)
	PurgeExpiredOAuthCodes(ctx context.Context, db backend.DBTX, p purgeCodesParams) (int64, error)
	DeleteClientOAuthCodes(ctx context.Context, db backend.DBTX, clientID string) (int64, error)
	DeleteClientUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteUserCodesParams) (int64, error)
	DeleteResourceOAuthCodes(ctx context.Context, db backend.DBTX, resourceClientID *string) (int64, error)
	DeleteResourceUserOAuthCodes(ctx context.Context, db backend.DBTX, p deleteResCodesParams) (int64, error)
	DeleteUserOAuthCodes(ctx context.Context, db backend.DBTX, userID string) (int64, error)

	InsertOAuthGrant(ctx context.Context, db backend.DBTX, p insertGrantParams) error
	GetOAuthGrant(ctx context.Context, db backend.DBTX, id string) (grantRow, error)
	GetOAuthGrantByRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error)
	GetOAuthGrantBySpentRefreshHash(ctx context.Context, db backend.DBTX, hash string) (grantRow, error)
	InsertOAuthSpentRefreshHash(ctx context.Context, db backend.DBTX, p insertSpentParams) error
	RotateOAuthGrant(ctx context.Context, db backend.DBTX, p rotateGrantParams) (int64, error)
	TouchOAuthGrant(ctx context.Context, db backend.DBTX, p touchGrantParams) (int64, error)
	RevokeOAuthGrant(ctx context.Context, db backend.DBTX, p revokeGrantParams) (int64, error)
	RevokeUserOAuthGrants(ctx context.Context, db backend.DBTX, p revokeUserGrantsParams) (int64, error)
	RevokeOtherOAuthGrants(ctx context.Context, db backend.DBTX, p revokeOtherGrantsParam) ([]string, error)
	ListUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX, userID string) ([]listGrantRow, error)
	ListGrantedOAuthClientIDs(ctx context.Context, db backend.DBTX, p grantedClientsParams) ([]string, error)
	DeleteDeadOAuthGrants(ctx context.Context, db backend.DBTX, p deleteDeadParams) (int64, error)
	ListOAuthClientGrants(ctx context.Context, db backend.DBTX, clientID string) ([]grantRow, error)
	ListAllUnrevokedOAuthGrants(ctx context.Context, db backend.DBTX) ([]grantRow, error)
	RevokeClientOAuthGrants(ctx context.Context, db backend.DBTX, p revokeClientParams) ([]string, error)
	RevokeResourceOAuthGrants(ctx context.Context, db backend.DBTX, p revokeResourceParams) ([]string, error)
}

type Repo struct {
	tx *backend.TxManager
	q  querier
}

func NewRepo(driver string, tx *backend.TxManager) *Repo {
	switch driver {
	case "sqlite":
		return &Repo{tx: tx, q: sqliteQuerier{}}
	case "postgresql":
		return &Repo{tx: tx, q: pgsqlQuerier{}}
	default:
		panic("authserverrepo: unknown database driver " + driver)
	}
}

func (r *Repo) db(ctx context.Context) backend.DBTX { return r.tx.Querier(ctx) }

func (r *Repo) InsertClient(ctx context.Context, c *model.OAuthClient) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	return r.q.InsertOAuthClient(ctx, r.db(ctx), insertClientParams{
		ID: c.ID.String(), Name: c.Name, RedirectUris: string(uris),
		SecretHash: c.SecretHash, CreatedAt: c.CreatedAt, LastUsedAt: c.LastUsedAt,
		OwnerUserID: idPtrString(c.OwnerUserID), IsGlobal: c.IsGlobal,
	})
}

func (r *Repo) GetClient(ctx context.Context, id vo.Id) (*model.OAuthClient, error) {
	row, err := r.q.GetOAuthClient(ctx, r.db(ctx), id.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("OAuth client not found")
		}
		return nil, err
	}
	return hydrateClient(row)
}

func (r *Repo) ListClients(ctx context.Context) ([]model.OAuthClient, error) {
	rows, err := r.q.ListOAuthClients(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return hydrateClients(rows)
}

func (r *Repo) ClaimClient(ctx context.Context, id, userID vo.Id) (int64, error) {
	owner := userID.String()
	return r.q.ClaimOAuthClient(ctx, r.db(ctx), claimClientParams{OwnerUserID: &owner, ID: id.String()})
}

func (r *Repo) UpdateGlobalClient(ctx context.Context, id vo.Id, name string, redirectURIs []string) (int64, error) {
	uris, err := json.Marshal(redirectURIs)
	if err != nil {
		return 0, err
	}
	return r.q.UpdateGlobalOAuthClient(ctx, r.db(ctx), updateGlobalParams{Name: name, RedirectUris: string(uris), ID: id.String()})
}

func (r *Repo) MakeClientGlobal(ctx context.Context, id vo.Id) (int64, error) {
	return r.q.MakeOAuthClientGlobal(ctx, r.db(ctx), id.String())
}

func (r *Repo) SetClientSecret(ctx context.Context, id vo.Id, hash string) (int64, error) {
	return r.q.SetOAuthClientSecret(ctx, r.db(ctx), setClientSecretParams{SecretHash: &hash, ID: id.String()})
}

func (r *Repo) LockClient(ctx context.Context, id vo.Id) error {
	if _, err := r.q.LockOAuthClient(ctx, r.db(ctx), id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFound("OAuth client not found")
		}
		return err
	}
	return nil
}

func (r *Repo) ShareLockClient(ctx context.Context, id vo.Id) error {
	if _, err := r.q.ShareLockOAuthClient(ctx, r.db(ctx), id.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errs.NewNotFound("OAuth client not found")
		}
		return err
	}
	return nil
}

func (r *Repo) DeleteClient(ctx context.Context, id vo.Id) (int64, error) {
	return r.q.DeleteOAuthClient(ctx, r.db(ctx), id.String())
}

func (r *Repo) ListClientIDsByOwner(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	owner := userID.String()
	rows, err := r.q.ListOAuthClientIDsByOwner(ctx, r.db(ctx), &owner)
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) MarkClientUsed(ctx context.Context, id vo.Id, now time.Time) error {
	return r.q.MarkOAuthClientUsed(ctx, r.db(ctx), markClientUsedParams{LastUsedAt: &now, ID: id.String()})
}

func (r *Repo) PurgeExcessUnusedClients(ctx context.Context, keep int64) (int64, error) {
	return r.q.PurgeExcessUnusedOAuthClients(ctx, r.db(ctx), keep)
}

func (r *Repo) PurgeUnusedClients(ctx context.Context, createdBefore time.Time) (int64, error) {
	return r.q.PurgeUnusedOAuthClients(ctx, r.db(ctx), createdBefore)
}

func (r *Repo) InsertCode(ctx context.Context, c *model.OAuthAuthorizationCode) error {
	return r.q.InsertOAuthCode(ctx, r.db(ctx), insertCodeParams{
		CodeHash: c.CodeHash, ClientID: c.ClientID.String(), UserID: c.UserID.String(),
		RedirectUri: c.RedirectURI, CodeChallenge: c.CodeChallenge, Resource: c.Resource,
		CredentialsGeneration: c.CredentialsGeneration, CreatedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt,
		Scope: string(c.Scope), ApprovalID: idPtrString(c.ApprovalID),
		ResourceClientID: idPtrString(c.ResourceClientID), ResourceApprovalID: idPtrString(c.ResourceApprovalID),
	})
}

func (r *Repo) ConsumeCode(ctx context.Context, codeHash string) (*model.OAuthAuthorizationCode, error) {
	return codeFromRow(r.q.ConsumeOAuthCode(ctx, r.db(ctx), codeHash))
}

func (r *Repo) GetCode(ctx context.Context, codeHash string) (*model.OAuthAuthorizationCode, error) {
	return codeFromRow(r.q.GetOAuthCode(ctx, r.db(ctx), codeHash))
}

func codeFromRow(row codeRow, err error) (*model.OAuthAuthorizationCode, error) {
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Authorization code not found")
		}
		return nil, err
	}
	clientID, err := vo.ParseId(row.ClientID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	approvalID, err := parseIDPtr(row.ApprovalID)
	if err != nil {
		return nil, err
	}
	resourceClientID, err := parseIDPtr(row.ResourceClientID)
	if err != nil {
		return nil, err
	}
	resourceApprovalID, err := parseIDPtr(row.ResourceApprovalID)
	if err != nil {
		return nil, err
	}
	return &model.OAuthAuthorizationCode{
		CodeHash: row.CodeHash, ClientID: clientID, UserID: userID, RedirectURI: row.RedirectUri,
		CodeChallenge: row.CodeChallenge, Resource: row.Resource, CredentialsGeneration: row.CredentialsGeneration,
		CreatedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt, Scope: model.TokenScope(row.Scope), ApprovalID: approvalID,
		ResourceClientID: resourceClientID, ResourceApprovalID: resourceApprovalID,
	}, nil
}

func (r *Repo) PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error) {
	return r.q.PurgeExpiredOAuthCodes(ctx, r.db(ctx), purgeCodesParams{Before: before, MaxRows: int64(limit)})
}

func (r *Repo) DeleteUserCodes(ctx context.Context, userID vo.Id) (int64, error) {
	return r.q.DeleteUserOAuthCodes(ctx, r.db(ctx), userID.String())
}

func (r *Repo) DeleteClientCodes(ctx context.Context, clientID vo.Id, userID *vo.Id) (int64, error) {
	if userID == nil {
		return r.q.DeleteClientOAuthCodes(ctx, r.db(ctx), clientID.String())
	}
	return r.q.DeleteClientUserOAuthCodes(ctx, r.db(ctx), deleteUserCodesParams{ClientID: clientID.String(), UserID: userID.String()})
}

func (r *Repo) DeleteResourceCodes(ctx context.Context, resourceClientID vo.Id, userID *vo.Id) (int64, error) {
	client := resourceClientID.String()
	if userID == nil {
		return r.q.DeleteResourceOAuthCodes(ctx, r.db(ctx), &client)
	}
	return r.q.DeleteResourceUserOAuthCodes(ctx, r.db(ctx), deleteResCodesParams{ResourceClientID: &client, UserID: userID.String()})
}

func (r *Repo) InsertGrant(ctx context.Context, g *model.OAuthGrant) error {
	return r.q.InsertOAuthGrant(ctx, r.db(ctx), insertGrantParams{
		ID: g.ID.String(), UserID: g.UserID.String(), ClientID: g.ClientID.String(),
		RefreshTokenHash: g.RefreshTokenHash, PrevRefreshTokenHash: g.PrevRefreshTokenHash, RotatedAt: g.RotatedAt,
		CreatedAt: g.CreatedAt, LastUsedAt: g.LastUsedAt, ExpiresAt: g.ExpiresAt, RevokedAt: g.RevokedAt,
		Scope: string(g.Scope), ApprovalID: idPtrString(g.ApprovalID), Resource: g.Resource,
		ResourceClientID: idPtrString(g.ResourceClientID), ResourceApprovalID: idPtrString(g.ResourceApprovalID),
	})
}

func (r *Repo) GetGrant(ctx context.Context, id vo.Id) (*model.OAuthGrant, error) {
	row, err := r.q.GetOAuthGrant(ctx, r.db(ctx), id.String())
	return hydrateGrantResult(row, err)
}

func (r *Repo) GetGrantByRefreshHash(ctx context.Context, hash string) (*model.OAuthGrant, error) {
	row, err := r.q.GetOAuthGrantByRefreshHash(ctx, r.db(ctx), hash)
	return hydrateGrantResult(row, err)
}

func (r *Repo) GetGrantBySpentRefreshHash(ctx context.Context, hash string) (*model.OAuthGrant, error) {
	row, err := r.q.GetOAuthGrantBySpentRefreshHash(ctx, r.db(ctx), hash)
	return hydrateGrantResult(row, err)
}

func (r *Repo) InsertSpentRefreshHash(ctx context.Context, grantID vo.Id, hash string, now time.Time) error {
	return r.q.InsertOAuthSpentRefreshHash(ctx, r.db(ctx), insertSpentParams{TokenHash: hash, GrantID: grantID.String(), SpentAt: now})
}

func (r *Repo) RotateGrant(ctx context.Context, id vo.Id, oldHash, newHash string, now, expiresAt time.Time) (int64, error) {
	return r.q.RotateOAuthGrant(ctx, r.db(ctx), rotateGrantParams{
		RefreshTokenHash: newHash, RotatedAt: &now, LastUsedAt: now, ExpiresAt: expiresAt,
		ID: id.String(), RefreshTokenHash_2: oldHash,
	})
}

func (r *Repo) TouchGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error) {
	return r.q.TouchOAuthGrant(ctx, r.db(ctx), touchGrantParams{LastUsedAt: now, ID: id.String()})
}

func (r *Repo) RevokeGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error) {
	return r.q.RevokeOAuthGrant(ctx, r.db(ctx), revokeGrantParams{RevokedAt: &now, ID: id.String()})
}

func (r *Repo) RevokeUserGrants(ctx context.Context, userID vo.Id, now time.Time) (int64, error) {
	return r.q.RevokeUserOAuthGrants(ctx, r.db(ctx), revokeUserGrantsParams{RevokedAt: &now, UserID: userID.String()})
}

func (r *Repo) RevokeOtherGrants(ctx context.Context, userID, clientID, keepID vo.Id, resource string, now time.Time) ([]vo.Id, error) {
	rows, err := r.q.RevokeOtherOAuthGrants(ctx, r.db(ctx), revokeOtherGrantsParam{
		RevokedAt: &now, UserID: userID.String(), ClientID: clientID.String(), ID: keepID.String(), Resource: resource,
	})
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListGrantedClientIDs(ctx context.Context, userID vo.Id, now time.Time) ([]vo.Id, error) {
	rows, err := r.q.ListGrantedOAuthClientIDs(ctx, r.db(ctx), grantedClientsParams{UserID: userID.String(), ExpiresAt: now})
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListUnrevokedGrants(ctx context.Context, userID vo.Id) ([]model.ConnectedGrant, error) {
	rows, err := r.q.ListUnrevokedOAuthGrants(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]model.ConnectedGrant, 0, len(rows))
	for _, row := range rows {
		g, err := hydrateGrant(grantRow{
			ID: row.ID, UserID: row.UserID, ClientID: row.ClientID, RefreshTokenHash: row.RefreshTokenHash,
			PrevRefreshTokenHash: row.PrevRefreshTokenHash, RotatedAt: row.RotatedAt, CreatedAt: row.CreatedAt,
			LastUsedAt: row.LastUsedAt, ExpiresAt: row.ExpiresAt, RevokedAt: row.RevokedAt, Scope: row.Scope,
			ApprovalID: row.ApprovalID, Resource: row.Resource, ResourceClientID: row.ResourceClientID,
			ResourceApprovalID: row.ResourceApprovalID,
		})
		if err != nil {
			return nil, err
		}
		uris, err := parseURIs(row.RedirectUris)
		if err != nil {
			return nil, err
		}
		// The stored manifest's name: the client keeps the one it was
		// registered with.
		clientName, resourceName := row.Name, ""
		if row.AppName != nil {
			clientName = *row.AppName
		}
		if row.ResourceAppName != nil {
			resourceName = *row.ResourceAppName
		} else if row.ResourceName != nil {
			resourceName = *row.ResourceName
		}
		out = append(out, model.ConnectedGrant{Grant: *g, ClientName: clientName, RedirectURIs: uris, ClientIsGlobal: row.IsGlobal,
			ClientIsEmbeddable: row.AppOrigin != nil, ResourceName: resourceName,
		})
	}
	return out, nil
}

func (r *Repo) ListClientGrants(ctx context.Context, clientID vo.Id) ([]model.OAuthGrant, error) {
	rows, err := r.q.ListOAuthClientGrants(ctx, r.db(ctx), clientID.String())
	if err != nil {
		return nil, err
	}
	return hydrateGrants(rows)
}

func (r *Repo) ListAllUnrevokedGrants(ctx context.Context) ([]model.OAuthGrant, error) {
	rows, err := r.q.ListAllUnrevokedOAuthGrants(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return hydrateGrants(rows)
}

func (r *Repo) RevokeClientGrants(ctx context.Context, clientID vo.Id, now time.Time) ([]vo.Id, error) {
	rows, err := r.q.RevokeClientOAuthGrants(ctx, r.db(ctx), revokeClientParams{RevokedAt: &now, ClientID: clientID.String()})
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) RevokeResourceGrants(ctx context.Context, resourceClientID vo.Id, now time.Time) ([]vo.Id, error) {
	client := resourceClientID.String()
	rows, err := r.q.RevokeResourceOAuthGrants(ctx, r.db(ctx), revokeResourceParams{RevokedAt: &now, ResourceClientID: &client})
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) DeleteDeadGrants(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.q.DeleteDeadOAuthGrants(ctx, r.db(ctx), deleteDeadParams{RevokedAt: &cutoff, ExpiresAt: cutoff})
}

func hydrateClient(row clientRow) (*model.OAuthClient, error) {
	c, err := decodeClient(row)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", model.ErrStoredClientUnreadable, err)
	}
	return c, nil
}

func decodeClient(row clientRow) (*model.OAuthClient, error) {
	cid, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	uris, err := parseURIs(row.RedirectUris)
	if err != nil {
		return nil, err
	}
	c := &model.OAuthClient{ID: cid, Name: row.Name, RedirectURIs: uris, SecretHash: row.SecretHash,
		CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt, IsGlobal: row.IsGlobal}
	if c.OwnerUserID, err = parseIDPtr(row.OwnerUserID); err != nil {
		return nil, err
	}
	if row.AppOrigin != nil {
		if row.AppManifest == nil || row.AppManifestFetchedAt == nil {
			return nil, errAppRowMissing
		}
		app := &model.OAuthClientApp{Origin: *row.AppOrigin, HasLogo: row.AppLogoType != nil, CheckedAt: row.AppManifestCheckedAt,
			FetchedAt: *row.AppManifestFetchedAt}
		if err := json.Unmarshal([]byte(*row.AppManifest), &app.Manifest); err != nil {
			return nil, err
		}
		if row.AppPreinstalledAt != nil && row.AppPreinstallOrigin != nil {
			requested, err := parsePermissionSet(row.AppPreinstallRequested)
			if err != nil {
				return nil, err
			}
			granted, err := parsePermissionSet(row.AppPreinstallGranted)
			if err != nil {
				return nil, err
			}
			app.Preinstall = &model.AppPreinstall{Origin: *row.AppPreinstallOrigin, Requested: requested, Granted: granted,
				At: *row.AppPreinstalledAt}
		}
		c.App = app
	}
	return c, nil
}

func derefBool(b *bool) bool { return b != nil && *b }

// parsePermissionSet reads a stored set; one that is not canonical is an error,
// never a set read some other way.
func parsePermissionSet(stored *string) (model.PermissionSet, error) {
	if stored == nil {
		return "", nil
	}
	return model.ParsePermissionSet(*stored)
}

func permissionSetPtr(s model.PermissionSet) *string {
	v := string(s)
	return &v
}

// errAppRowMissing is a client with an app origin but no oauth_apps row: the
// two are written in one transaction, so the record is inconsistent and is
// refused rather than read as a plain client; the visible-app reads leave it
// out.
var errAppRowMissing = errors.New("authserverrepo: client has an app origin but no app row")

func hydrateAppRefs(rows []appRefRow) ([]model.OAuthClient, error) {
	out := make([]model.OAuthClient, 0, len(rows))
	for _, row := range rows {
		id, err := vo.ParseId(row.ID)
		if err != nil {
			return nil, err
		}
		c := model.OAuthClient{ID: id, IsGlobal: row.IsGlobal}
		if row.AppOrigin != nil {
			c.App = &model.OAuthClientApp{Origin: *row.AppOrigin}
		}
		out = append(out, c)
	}
	return out, nil
}

func hydrateClients(rows []clientRow) ([]model.OAuthClient, error) {
	out := make([]model.OAuthClient, 0, len(rows))
	for _, row := range rows {
		c, err := hydrateClient(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, nil
}

func parseIDPtr(s *string) (*vo.Id, error) {
	if s == nil {
		return nil, nil
	}
	id, err := vo.ParseId(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func idPtrString(id *vo.Id) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func parseIDs(raw []string) ([]vo.Id, error) {
	ids := make([]vo.Id, 0, len(raw))
	for _, r := range raw {
		id, err := vo.ParseId(r)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func hydrateGrants(rows []grantRow) ([]model.OAuthGrant, error) {
	out := make([]model.OAuthGrant, 0, len(rows))
	for _, row := range rows {
		g, err := hydrateGrant(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *g)
	}
	return out, nil
}

func hydrateGrantResult(row grantRow, err error) (*model.OAuthGrant, error) {
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("Grant not found")
		}
		return nil, err
	}
	return hydrateGrant(row)
}

func hydrateGrant(row grantRow) (*model.OAuthGrant, error) {
	id, err := vo.ParseId(row.ID)
	if err != nil {
		return nil, err
	}
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	clientID, err := vo.ParseId(row.ClientID)
	if err != nil {
		return nil, err
	}
	approvalID, err := parseIDPtr(row.ApprovalID)
	if err != nil {
		return nil, err
	}
	resourceClientID, err := parseIDPtr(row.ResourceClientID)
	if err != nil {
		return nil, err
	}
	resourceApprovalID, err := parseIDPtr(row.ResourceApprovalID)
	if err != nil {
		return nil, err
	}
	return &model.OAuthGrant{
		ID: id, UserID: userID, ClientID: clientID,
		RefreshTokenHash: row.RefreshTokenHash, PrevRefreshTokenHash: row.PrevRefreshTokenHash, RotatedAt: row.RotatedAt,
		CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt, ExpiresAt: row.ExpiresAt, RevokedAt: row.RevokedAt,
		Scope: model.TokenScope(row.Scope), ApprovalID: approvalID, Resource: row.Resource,
		ResourceClientID: resourceClientID, ResourceApprovalID: resourceApprovalID,
	}, nil
}

func convertRows[S, T any](rows []S, err error, conv func(S) T) ([]T, error) {
	if err != nil {
		return nil, err
	}
	out := make([]T, len(rows))
	for i, row := range rows {
		out[i] = conv(row)
	}
	return out, nil
}

func parseURIs(raw string) ([]string, error) {
	var uris []string
	if err := json.Unmarshal([]byte(raw), &uris); err != nil {
		return nil, err
	}
	return uris, nil
}

func (r *Repo) SetClientApp(ctx context.Context, id vo.Id, app model.OAuthClientApp, logo *model.AppLogo, keepLogo bool) (int64, error) {
	manifest, err := json.Marshal(app.Manifest)
	if err != nil {
		return 0, err
	}
	origin := app.Origin
	n, err := r.q.SetOAuthClientAppOrigin(ctx, r.db(ctx), setAppOriginParams{AppOrigin: &origin, ID: id.String()})
	if err != nil || n == 0 {
		return n, err
	}
	if keepLogo {
		return n, r.q.UpsertOAuthAppKeepLogo(ctx, r.db(ctx), upsertAppKeepParams{
			ClientID: id.String(), Name: app.Manifest.Name, Manifest: string(manifest), FetchedAt: app.FetchedAt, CheckedAt: app.CheckedAt,
			Issuers: issuersColumn(app.Manifest.Issuers),
		})
	}
	p := upsertAppParams{
		ClientID: id.String(), Name: app.Manifest.Name, Manifest: string(manifest), FetchedAt: app.FetchedAt, CheckedAt: app.CheckedAt,
		Issuers: issuersColumn(app.Manifest.Issuers),
	}
	if logo != nil {
		p.Logo, p.LogoType = logo.Data, &logo.Type
	}
	return n, r.q.UpsertOAuthApp(ctx, r.db(ctx), p)
}

// issuersColumn joins the manifest's issuers one per line: a validated issuer
// is an origin, which holds no newline.
func issuersColumn(issuers []string) *string {
	if issuers == nil {
		return nil
	}
	v := strings.Join(issuers, "\n")
	return &v
}

func (r *Repo) ClearClientApp(ctx context.Context, id vo.Id) (int64, error) {
	if err := r.q.DeleteOAuthApp(ctx, r.db(ctx), id.String()); err != nil {
		return 0, err
	}
	return r.q.ClearOAuthClientAppOrigin(ctx, r.db(ctx), id.String())
}

func (r *Repo) MarkClientAppChecked(ctx context.Context, id vo.Id, now time.Time) error {
	return r.q.MarkOAuthAppChecked(ctx, r.db(ctx), markAppCheckedParams{CheckedAt: &now, ClientID: id.String()})
}

func (r *Repo) ClaimAppCheck(ctx context.Context, id vo.Id, checkedBefore, now time.Time) (bool, error) {
	n, err := r.q.ClaimOAuthAppCheck(ctx, r.db(ctx), claimAppCheckParams{
		CheckedAt: &now, ClientID: id.String(), CheckedAt_2: &checkedBefore,
	})
	return n == 1, err
}

func (r *Repo) ListAppsDueForCheck(ctx context.Context, checkedBefore time.Time) ([]model.OAuthClient, error) {
	rows, err := r.q.ListOAuthAppsDueForCheck(ctx, r.db(ctx), &checkedBefore)
	if err != nil {
		return nil, err
	}
	return hydrateAppRefs(rows)
}

func (r *Repo) ListVisibleAppRefs(ctx context.Context, userID vo.Id) ([]model.OAuthClient, error) {
	rows, err := r.q.ListVisibleOAuthAppRefs(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	return hydrateAppRefs(rows)
}

func (r *Repo) ListAppOrigins(ctx context.Context, globalOnly bool) ([]string, error) {
	rows, err := r.q.ListOAuthAppOrigins(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, o := range rows {
		if o.AppOrigin == nil || globalOnly && !o.IsGlobal || slices.Contains(out, *o.AppOrigin) {
			continue
		}
		out = append(out, *o.AppOrigin)
	}
	return out, nil
}

func (r *Repo) CountUserInstalledApps(ctx context.Context, userID vo.Id) (int, error) {
	n, err := r.q.CountUserInstalledOAuthApps(ctx, r.db(ctx), userID.String())
	return int(n), err
}

func (r *Repo) ListVisibleApps(ctx context.Context, userID vo.Id) ([]model.VisibleApp, error) {
	uid := userID.String()
	rows, err := r.q.ListVisibleOAuthApps(ctx, r.db(ctx), visibleAppsParams{UserID: uid, OwnerUserID: &uid})
	if err != nil {
		return nil, err
	}
	out := make([]model.VisibleApp, 0, len(rows))
	for _, row := range rows {
		v, err := hydrateVisibleApp(uid, row)
		if errors.Is(err, errAppRowMissing) {
			// One inconsistent app must not take every viewer's list down; its
			// tokens are refused anyway (GetGrantApp).
			slog.WarnContext(ctx, "app without its app row skipped", "client_id", row.ID)
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// GetVisibleApp is one entry of ListVisibleApps (errs.NotFound when the
// client is not an app userID sees), reading only that app's logo.
func (r *Repo) GetVisibleApp(ctx context.Context, userID, clientID vo.Id) (model.VisibleApp, error) {
	uid := userID.String()
	row, err := r.q.GetVisibleOAuthApp(ctx, r.db(ctx), visibleAppParams{UserID: uid, OwnerUserID: &uid, ID: clientID.String()})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.VisibleApp{}, errs.NewNotFound("OAuth client not found")
		}
		return model.VisibleApp{}, err
	}
	v, err := hydrateVisibleApp(uid, row)
	if errors.Is(err, errAppRowMissing) {
		return model.VisibleApp{}, errs.NewNotFound("OAuth client not found")
	}
	return v, err
}

func hydrateVisibleApp(uid string, row visibleAppRow) (model.VisibleApp, error) {
	c, err := hydrateClient(clientRow{
		ID: row.ID, Name: row.Name, RedirectUris: row.RedirectUris, SecretHash: row.SecretHash, CreatedAt: row.CreatedAt,
		LastUsedAt: row.LastUsedAt, OwnerUserID: row.OwnerUserID, IsGlobal: row.IsGlobal, AppOrigin: row.AppOrigin,
		AppManifest: row.AppManifest, AppLogoType: row.AppLogoType, AppManifestFetchedAt: row.AppManifestFetchedAt,
		AppManifestCheckedAt: row.AppManifestCheckedAt, AppPreinstallOrigin: row.AppPreinstallOrigin,
		AppPreinstallRequested: row.AppPreinstallRequested, AppPreinstallGranted: row.AppPreinstallGranted,
		AppPreinstalledAt: row.AppPreinstalledAt,
	})
	if err != nil {
		return model.VisibleApp{}, err
	}
	v := model.VisibleApp{Client: *c}
	if row.AppLogoType != nil {
		v.Logo = &model.AppLogo{Type: *row.AppLogoType, Data: row.AppLogo}
	}
	if row.InstallState != nil {
		in := installRow{UserID: uid, ClientID: row.ID, State: *row.InstallState, ApprovedOrigin: row.InstallApprovedOrigin,
			RequestedPermissions: row.InstallRequestedPermissions, GrantedPermissions: row.InstallGrantedPermissions,
			ApprovalID: row.InstallApprovalID, ApprovedAt: row.InstallApprovedAt}
		if row.InstallLauncherText != nil {
			in.LauncherText = *row.InstallLauncherText
		}
		if row.InstallCreatedAt != nil {
			in.CreatedAt = *row.InstallCreatedAt
		}
		if row.InstallUpdatedAt != nil {
			in.UpdatedAt = *row.InstallUpdatedAt
		}
		if row.InstallNotifySend != nil {
			in.NotifySend = *row.InstallNotifySend
		}
		if row.InstallNotifyDot != nil {
			in.NotifyDot = *row.InstallNotifyDot
		}
		if row.InstallNotifyStatus != nil {
			in.NotifyStatus = *row.InstallNotifyStatus
		}
		in.NotifySendSince = row.InstallNotifySendSince
		in.ApprovedByOperator = derefBool(row.InstallApprovedByOperator)
		in.ConnectedOrigin = row.InstallConnectedOrigin
		if v.Install, err = hydrateInstall(in); err != nil {
			return model.VisibleApp{}, err
		}
	}
	return v, nil
}

func (r *Repo) FindUserAppByOrigin(ctx context.Context, userID vo.Id, origin string) (*model.OAuthClient, error) {
	uid := userID.String()
	row, err := r.q.FindUserOAuthAppByOrigin(ctx, r.db(ctx), findAppByOriginParams{AppOrigin: &origin, OwnerUserID: &uid})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("OAuth client not found")
		}
		return nil, err
	}
	return hydrateClient(row)
}

func (r *Repo) FindAppsByOrigin(ctx context.Context, userID vo.Id, origin string) ([]model.OAuthClient, error) {
	uid := userID.String()
	rows, err := r.q.FindOAuthAppsByOrigin(ctx, r.db(ctx), findAppsByOriginParams{AppOrigin: &origin, OwnerUserID: &uid})
	if err != nil {
		return nil, err
	}
	return hydrateClients(rows)
}

func (r *Repo) GetGrantApp(ctx context.Context, grantID vo.Id, now time.Time) (model.GrantApp, error) {
	row, err := r.q.GetOAuthGrantApp(ctx, r.db(ctx), grantID.String())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.GrantApp{}, errs.NewNotFound("Grant not found")
		}
		return model.GrantApp{}, err
	}
	clientID, err := vo.ParseId(row.ID)
	if err != nil {
		return model.GrantApp{}, err
	}
	userID, err := vo.ParseId(row.GrantUserID)
	if err != nil {
		return model.GrantApp{}, err
	}
	grantApproval, err := parseIDPtr(row.GrantApprovalID)
	if err != nil {
		return model.GrantApp{}, err
	}
	installApproval, err := parseIDPtr(row.InstallApprovalID)
	if err != nil {
		return model.GrantApp{}, err
	}
	out := model.GrantApp{ClientID: clientID, IsGlobal: row.IsGlobal, UserID: userID, Scope: model.TokenScope(row.GrantScope),
		Live: row.GrantRevokedAt == nil && row.GrantExpiresAt.After(now)}
	if out.Scope == model.TokenScopeApp && grantApproval != nil && row.InstallState != nil &&
		*row.InstallState == model.AppInstallApproved && installApproval != nil && installApproval.Equal(*grantApproval) {
		granted, err := parsePermissionSet(row.InstallGrantedPermissions)
		if err != nil {
			return model.GrantApp{}, err
		}
		out.Current, out.Granted = true, granted
	}
	appName := ""
	if row.AppOrigin != nil {
		// Without its app row the client cannot be judged (origin check,
		// inert switches): the grant is treated as gone.
		if row.AppName == nil {
			return model.GrantApp{}, errs.NewNotFound("Grant not found")
		}
		out.AppOrigin, appName = *row.AppOrigin, *row.AppName
		if row.AppIssuers != nil {
			out.Issuers = strings.Split(*row.AppIssuers, "\n")
		}
	}
	out.Name = model.AuditAppName(row.Name, appName)
	return out, nil
}

func (r *Repo) GetInstall(ctx context.Context, userID, clientID vo.Id) (*model.OAuthAppInstall, error) {
	row, err := r.q.GetOAuthAppInstall(ctx, r.db(ctx), installKeyParams{UserID: userID.String(), ClientID: clientID.String()})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("App install not found")
		}
		return nil, err
	}
	return hydrateInstall(row)
}

func (r *Repo) ListUserInstalls(ctx context.Context, userID vo.Id) ([]*model.OAuthAppInstall, error) {
	rows, err := r.q.ListUserOAuthAppInstalls(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.OAuthAppInstall, len(rows))
	for i, row := range rows {
		if out[i], err = hydrateInstall(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *Repo) ListUserInstallOrigins(ctx context.Context, userID vo.Id) ([]*model.OAuthAppInstall, error) {
	rows, err := r.q.ListUserOAuthAppInstalls(ctx, r.db(ctx), userID.String())
	if err != nil {
		return nil, err
	}
	out := make([]*model.OAuthAppInstall, 0, len(rows))
	for _, row := range rows {
		clientID, err := vo.ParseId(row.ClientID)
		if err != nil {
			return nil, err
		}
		in := &model.OAuthAppInstall{UserID: userID, ClientID: clientID, State: row.State}
		if row.ConnectedOrigin != nil {
			in.ConnectedOrigin = *row.ConnectedOrigin
		}
		out = append(out, in)
	}
	return out, nil
}

func (r *Repo) UpsertApprovedInstall(ctx context.Context, in *model.OAuthAppInstall) error {
	if in.Approved == nil || in.ApprovalID == nil {
		return errors.New("authserverrepo: an approved install needs its permissions and approval id")
	}
	origin := in.Approved.Origin
	return r.q.UpsertApprovedOAuthAppInstall(ctx, r.db(ctx), upsertApprovedParams{
		UserID: in.UserID.String(), ClientID: in.ClientID.String(), ApprovedOrigin: &origin,
		RequestedPermissions: permissionSetPtr(in.Approved.Requested), GrantedPermissions: permissionSetPtr(in.Granted),
		ApprovalID: idPtrString(in.ApprovalID), ApprovedAt: in.ApprovedAt,
		CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt, NotifySendSince: in.NotifySendSince,
		ApprovedByOperator: in.ApprovedByOperator,
	})
}

// InsertOperatorInstall stores an approval made from the operator's for a user
// with no install row, and reports whether it did.
func (r *Repo) InsertOperatorInstall(ctx context.Context, in *model.OAuthAppInstall) (bool, error) {
	if in.Approved == nil || in.ApprovalID == nil || !in.ApprovedByOperator {
		return false, errors.New("authserverrepo: an operator install needs its permissions, approval id and operator flag")
	}
	origin := in.Approved.Origin
	n, err := r.q.InsertOperatorOAuthAppInstall(ctx, r.db(ctx), insertOperatorParams{
		ID: in.UserID.String(), ClientID: in.ClientID.String(), ApprovedOrigin: &origin,
		RequestedPermissions: permissionSetPtr(in.Approved.Requested), GrantedPermissions: permissionSetPtr(in.Granted),
		ApprovalID: idPtrString(in.ApprovalID), ApprovedAt: in.ApprovedAt,
		CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt, NotifySendSince: in.NotifySendSince,
	})
	return n == 1, err
}

// ClearAppPreinstall reports how many snapshots it cleared (0 or 1).
func (r *Repo) ClearAppPreinstall(ctx context.Context, clientID vo.Id) (int64, error) {
	return r.q.ClearOAuthAppPreinstall(ctx, r.db(ctx), clientID.String())
}

func (r *Repo) SetInstallUninstalled(ctx context.Context, userID, clientID vo.Id, now time.Time) error {
	return r.q.SetOAuthAppInstallUninstalled(ctx, r.db(ctx), setUninstalledParams{
		UserID: userID.String(), ClientID: clientID.String(), CreatedAt: now, UpdatedAt: now,
	})
}

// Reinstall puts an app the user has no row for, or uninstalled, onto the
// launcher as consent_required.
func (r *Repo) Reinstall(ctx context.Context, userID, clientID vo.Id, now time.Time) (int64, error) {
	return r.q.ReinstallOAuthAppInstall(ctx, r.db(ctx), reinstallParams{UserID: userID.String(), ClientID: clientID.String(), CreatedAt: now, UpdatedAt: now})
}

// DropClientApprovals deletes the operator's approvals of the client and turns
// the users' own into consent_required, which keeps the app on their launcher;
// for one user, theirs becomes consent_required whoever gave it, so the
// operator's never applies to them again.
func (r *Repo) DropClientApprovals(ctx context.Context, clientID vo.Id, userID *vo.Id, now time.Time) (int64, error) {
	if userID == nil {
		// A legacy app:preinstall snapshot that boot has not yet turned into
		// rows (a CLI run against a database before the upgrade) goes too.
		if _, err := r.q.ClearOAuthAppPreinstall(ctx, r.db(ctx), clientID.String()); err != nil {
			return 0, err
		}
		return r.q.RequireClientOAuthAppConsent(ctx, r.db(ctx), allConsentParams{UpdatedAt: now, ClientID: clientID.String()})
	}
	return r.q.RequireClientUserOAuthAppConsent(ctx, r.db(ctx), clientConsentParams{UpdatedAt: now, ClientID: clientID.String(), UserID: userID.String()})
}

// RequireUserConsent turns every approval of the user into consent_required.
func (r *Repo) RequireUserConsent(ctx context.Context, userID vo.Id, now time.Time) (int64, error) {
	return r.q.RequireUserOAuthAppConsent(ctx, r.db(ctx), userConsentParams{UpdatedAt: now, UserID: userID.String()})
}

func (r *Repo) ListPreinstalledClientIDs(ctx context.Context) ([]vo.Id, error) {
	rows, err := r.q.ListPreinstalledOAuthAppClientIDs(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListUsersWithoutInstall(ctx context.Context, clientID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListUsersWithoutOAuthAppInstall(ctx, r.db(ctx), clientID.String())
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListUsersWithApps(ctx context.Context) ([]vo.Id, error) {
	rows, err := r.q.ListUserIDsWithOAuthApps(ctx, r.db(ctx))
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) ListApprovedInstallUsers(ctx context.Context, clientID vo.Id) ([]vo.Id, error) {
	rows, err := r.q.ListApprovedOAuthAppInstallUsers(ctx, r.db(ctx), clientID.String())
	if err != nil {
		return nil, err
	}
	return parseIDs(rows)
}

func (r *Repo) SetLauncherText(ctx context.Context, userID, clientID vo.Id, text string, now time.Time) (int64, error) {
	return r.q.SetOAuthAppLauncherText(ctx, r.db(ctx), launcherTextParams{
		LauncherText: text, UpdatedAt: now, UserID: userID.String(), ClientID: clientID.String(),
	})
}

func (r *Repo) SetNotifySwitches(ctx context.Context, userID, clientID vo.Id, sw model.AppNotificationSettings, since, now time.Time) (int64, error) {
	return r.q.SetOAuthAppNotifySwitches(ctx, r.db(ctx), notifySwitchesParams{
		Send: sw.Send, Since: &since, Dot: sw.Dot, Status: sw.Status, Now: now, UserID: userID.String(), ClientID: clientID.String(),
	})
}

func (r *Repo) SetGrantedPermissions(ctx context.Context, userID, clientID, approvalID vo.Id, granted model.PermissionSet, notifySince *time.Time, now time.Time) (int64, error) {
	approval := approvalID.String()
	return r.q.SetOAuthAppGrantedPermissions(ctx, r.db(ctx), grantedPermsParams{
		Granted: permissionSetPtr(granted), NotifyAdded: notifySince != nil, Since: notifySince, Now: now,
		UserID: userID.String(), ClientID: clientID.String(), ApprovalID: &approval,
	})
}

func hydrateInstall(row installRow) (*model.OAuthAppInstall, error) {
	userID, err := vo.ParseId(row.UserID)
	if err != nil {
		return nil, err
	}
	clientID, err := vo.ParseId(row.ClientID)
	if err != nil {
		return nil, err
	}
	approvalID, err := parseIDPtr(row.ApprovalID)
	if err != nil {
		return nil, err
	}
	in := &model.OAuthAppInstall{UserID: userID, ClientID: clientID, State: row.State, ApprovalID: approvalID,
		ApprovedAt: row.ApprovedAt, LauncherText: row.LauncherText, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		NotifySend: row.NotifySend, NotifyDot: row.NotifyDot, NotifyStatus: row.NotifyStatus, NotifySendSince: row.NotifySendSince,
		ApprovedByOperator: row.ApprovedByOperator}
	if row.ConnectedOrigin != nil {
		in.ConnectedOrigin = *row.ConnectedOrigin
	}
	requested, err := parsePermissionSet(row.RequestedPermissions)
	if err != nil {
		return nil, err
	}
	if in.Granted, err = parsePermissionSet(row.GrantedPermissions); err != nil {
		return nil, err
	}
	if row.State == model.AppInstallApproved && row.ApprovedOrigin != nil && row.RequestedPermissions != nil {
		in.Approved = &model.AppPermissions{Origin: *row.ApprovedOrigin, Requested: requested}
	}
	return in, nil
}

// SetConnectedOrigin records the origin the app signed the user in at.
func (r *Repo) SetConnectedOrigin(ctx context.Context, userID, clientID vo.Id, origin string) error {
	return r.q.SetOAuthAppInstallConnectedOrigin(ctx, r.db(ctx), connectedOriginParams{
		ConnectedOrigin: &origin, UserID: userID.String(), ClientID: clientID.String(),
	})
}

func (r *Repo) InsertDataDeletion(ctx context.Context, d model.AppDataDeletion) error {
	return r.q.InsertOAuthAppDataDeletion(ctx, r.db(ctx), insertDeletionParams{
		ID: d.ID.String(), ClientID: d.ClientID.String(), UserID: d.UserID.String(), Issuer: d.Issuer, Origin: d.Origin,
		Url: d.URL, Reason: d.Reason, TokenHash: d.TokenHash, Confirmed: d.Confirmed, Attempts: int64(d.Attempts),
		NextAttemptAt: d.NextAttemptAt, ClaimedUntil: d.ClaimedUntil, CreatedAt: d.CreatedAt,
	})
}

func (r *Repo) HasOpenDataDeletion(ctx context.Context, userID vo.Id, origin string) (bool, error) {
	n, err := r.q.HasOpenOAuthAppDataDeletion(ctx, r.db(ctx), openDeletionParams{UserID: userID.String(), Origin: origin})
	return n > 0, err
}

// ClaimDataDeletion takes the due request with attempts left that has the
// fewest attempts, then the earliest due, making tokenHash its lease until
// leaseUntil (errs.NotFound when none).
func (r *Repo) ClaimDataDeletion(ctx context.Context, now, leaseUntil time.Time, tokenHash string) (*model.AppDataDeletion, error) {
	row, err := r.q.ClaimOAuthAppDataDeletion(ctx, r.db(ctx), claimDeletionParams{
		TokenHash: tokenHash, LeaseUntil: leaseUntil, Now: now, MaxAttempts: model.AppDataDeletionMaxAttempts,
	})
	return hydrateDeletion(row, err)
}

// ConfirmDataDeletion marks the live attempt of tokenHash confirmed while its
// lease runs (errs.NotFound otherwise).
func (r *Repo) ConfirmDataDeletion(ctx context.Context, tokenHash string, clientID vo.Id, now time.Time) (*model.AppDataDeletion, error) {
	row, err := r.q.ConfirmOAuthAppDataDeletion(ctx, r.db(ctx), confirmDeletionParams{
		TokenHash: tokenHash, ClientID: clientID.String(), ClaimedUntil: now,
	})
	return hydrateDeletion(row, err)
}

func (r *Repo) FinishDataDeletion(ctx context.Context, id vo.Id, tokenHash string) (bool, error) {
	n, err := r.q.FinishOAuthAppDataDeletion(ctx, r.db(ctx), finishDeletionParams{ID: id.String(), TokenHash: tokenHash})
	return n == 1, err
}

func (r *Repo) RescheduleDataDeletion(ctx context.Context, id vo.Id, tokenHash string, next, now time.Time) (bool, error) {
	n, err := r.q.RescheduleOAuthAppDataDeletion(ctx, r.db(ctx), rescheduleDelParams{
		ClaimedUntil: now, NextAttemptAt: next, ID: id.String(), TokenHash: tokenHash,
	})
	return n == 1, err
}

func (r *Repo) GiveUpDataDeletion(ctx context.Context, id vo.Id, tokenHash string) (bool, error) {
	n, err := r.q.GiveUpOAuthAppDataDeletion(ctx, r.db(ctx), giveUpDeletionParams{ID: id.String(), TokenHash: tokenHash})
	return n == 1, err
}

// PurgeDataDeletions deletes requests created before olderThan, exhausted ones
// whose lease ended by now and, when issuer is set, those of another issuer.
func (r *Repo) PurgeDataDeletions(ctx context.Context, now, olderThan time.Time, issuer string) (int64, error) {
	return r.q.PurgeOAuthAppDataDeletions(ctx, r.db(ctx), purgeDeletionsParams{
		OlderThan: olderThan, MaxAttempts: model.AppDataDeletionMaxAttempts, Now: now, Issuer: issuer,
	})
}

func hydrateDeletion(row deletionRow, err error) (*model.AppDataDeletion, error) {
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.NewNotFound("App data deletion not found")
		}
		return nil, err
	}
	d := &model.AppDataDeletion{Issuer: row.Issuer, Origin: row.Origin, URL: row.Url, Reason: row.Reason,
		TokenHash: row.TokenHash, Confirmed: row.Confirmed, Attempts: int(row.Attempts),
		NextAttemptAt: row.NextAttemptAt, ClaimedUntil: row.ClaimedUntil, CreatedAt: row.CreatedAt}
	if d.ID, err = vo.ParseId(row.ID); err != nil {
		return nil, err
	}
	if d.ClientID, err = vo.ParseId(row.ClientID); err != nil {
		return nil, err
	}
	if d.UserID, err = vo.ParseId(row.UserID); err != nil {
		return nil, err
	}
	return d, nil
}
