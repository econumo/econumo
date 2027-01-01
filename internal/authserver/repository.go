// Package authserver is the OAuth 2.1 authorization server that lets MCP clients obtain tokens for /mcp.
package authserver

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Repository interface {
	InsertClient(ctx context.Context, c *model.OAuthClient) error
	GetClient(ctx context.Context, id vo.Id) (*model.OAuthClient, error) // errs.NotFound when absent
	MarkClientUsed(ctx context.Context, id vo.Id, now time.Time) error
	PurgeUnusedClients(ctx context.Context, createdBefore time.Time) (int64, error)
	// PurgeExcessUnusedClients keeps only the newest never-approved clients.
	PurgeExcessUnusedClients(ctx context.Context, keep int64) (int64, error)
	// ClaimClient sets the owner of a user app that has none yet; 0 rows for an owned or global app.
	ClaimClient(ctx context.Context, id, userID vo.Id) (int64, error)
	ListClients(ctx context.Context) ([]model.OAuthClient, error)
	UpdateGlobalClient(ctx context.Context, id vo.Id, name string, redirectURIs []string) (int64, error)
	MakeClientGlobal(ctx context.Context, id vo.Id) (int64, error)
	// SetClientSecret replaces the secret of a confidential client only; a public client matches nothing.
	SetClientSecret(ctx context.Context, id vo.Id, hash string) (int64, error)
	// LockClient takes a row lock on the client (errs.NotFound when absent).
	LockClient(ctx context.Context, id vo.Id) error
	// ShareLockClient takes a lock that conflicts only with LockClient (errs.NotFound when absent).
	ShareLockClient(ctx context.Context, id vo.Id) error
	DeleteClient(ctx context.Context, id vo.Id) (int64, error)
	// SetClientApp stores the app copy; keepLogo leaves the stored logo untouched.
	SetClientApp(ctx context.Context, id vo.Id, app model.OAuthClientApp, logo *model.AppLogo, keepLogo bool) (int64, error)
	ClearClientApp(ctx context.Context, id vo.Id) (int64, error)
	MarkClientAppChecked(ctx context.Context, id vo.Id, now time.Time) error
	// ClaimAppCheck stamps the check time only when it is unset or older than
	// checkedBefore; true when this call won.
	ClaimAppCheck(ctx context.Context, id vo.Id, checkedBefore, now time.Time) (bool, error)
	ListAppsDueForCheck(ctx context.Context, checkedBefore time.Time) ([]model.OAuthClient, error)
	ListAppOrigins(ctx context.Context, globalOnly bool) ([]string, error)
	// CountUserInstalledApps counts the embeddable, non-global clients userID owns.
	CountUserInstalledApps(ctx context.Context, userID vo.Id) (int, error)
	// ListVisibleApps lists the embeddable clients that are global or owned by
	// userID, with their logos and userID's install rows.
	ListVisibleApps(ctx context.Context, userID vo.Id) ([]model.VisibleApp, error)
	// GetVisibleApp is one ListVisibleApps entry (errs.NotFound when absent).
	GetVisibleApp(ctx context.Context, userID, clientID vo.Id) (model.VisibleApp, error)
	// ListVisibleAppRefs is ListVisibleApps without the manifest and logo:
	// each client carries only its id, IsGlobal and App.Origin.
	ListVisibleAppRefs(ctx context.Context, userID vo.Id) ([]model.OAuthClient, error)
	// FindUserAppByOrigin prefers a global app over the user's own (errs.NotFound when absent).
	FindUserAppByOrigin(ctx context.Context, userID vo.Id, origin string) (*model.OAuthClient, error)
	// FindAppsByOrigin lists the apps at origin that are global or owned by
	// userID: nothing keeps two of them from sharing one. It fails closed: one
	// unreadable match fails the call (model.ErrStoredClientUnreadable), since
	// leaving it out could make an address look like another app's.
	FindAppsByOrigin(ctx context.Context, userID vo.Id, origin string) ([]model.OAuthClient, error)
	// GetGrantApp judges the grant's liveness at now; errs.NotFound when the grant is gone.
	GetGrantApp(ctx context.Context, grantID vo.Id, now time.Time) (model.GrantApp, error)

	GetInstall(ctx context.Context, userID, clientID vo.Id) (*model.OAuthAppInstall, error) // errs.NotFound when absent
	// ListUserInstalls lists every install row of the user, in client id order.
	ListUserInstalls(ctx context.Context, userID vo.Id) ([]*model.OAuthAppInstall, error)
	// ListUserInstallOrigins lists the user's install rows with only the
	// client, state and connected origin read: a row whose permissions no
	// longer decode still lists.
	ListUserInstallOrigins(ctx context.Context, userID vo.Id) ([]*model.OAuthAppInstall, error)
	// UpsertApprovedInstall keeps the launcher text and the notification
	// switches only when the approval id is unchanged; a new approval turns both
	// switches on and stores in.NotifySendSince.
	UpsertApprovedInstall(ctx context.Context, in *model.OAuthAppInstall) error
	SetInstallUninstalled(ctx context.Context, userID, clientID vo.Id, now time.Time) error
	// InsertOperatorInstall stores an approval made from the operator's only
	// for a user with no install row; it reports whether it did.
	InsertOperatorInstall(ctx context.Context, in *model.OAuthAppInstall) (bool, error)
	// Reinstall writes consent_required for a user with no install row or an
	// uninstalled mark, and leaves any other row as it is.
	Reinstall(ctx context.Context, userID, clientID vo.Id, now time.Time) (int64, error)
	// DropClientApprovals turns the client's approvals, only userID's when it
	// is set, into consent_required. Uninstalled marks stay. Client-wide, it
	// also clears a legacy app:preinstall snapshot.
	DropClientApprovals(ctx context.Context, clientID vo.Id, userID *vo.Id, now time.Time) (int64, error)
	// RequireUserConsent turns every approved install of the user into consent_required.
	RequireUserConsent(ctx context.Context, userID vo.Id, now time.Time) (int64, error)
	// ClearAppPreinstall clears the legacy app:preinstall snapshot.
	ClearAppPreinstall(ctx context.Context, clientID vo.Id) (int64, error)
	// ListUsersWithoutInstall lists the active users, not marked for
	// deletion, who have no install row for the client.
	ListUsersWithoutInstall(ctx context.Context, clientID vo.Id) ([]vo.Id, error)
	// ListUsersWithApps lists every user, inactive ones too, who has an install
	// row, an uninstalled mark included, or owns an app.
	ListUsersWithApps(ctx context.Context) ([]vo.Id, error)
	// ListPreinstalledClientIDs lists the clients holding a legacy
	// app:preinstall snapshot, reading nothing else of them.
	ListPreinstalledClientIDs(ctx context.Context) ([]vo.Id, error)
	ListApprovedInstallUsers(ctx context.Context, clientID vo.Id) ([]vo.Id, error)
	SetLauncherText(ctx context.Context, userID, clientID vo.Id, text string, now time.Time) (int64, error)
	// SetNotifySwitches changes the switches of an approved install (0 rows
	// otherwise); since is stored only when Send goes from off to on.
	SetNotifySwitches(ctx context.Context, userID, clientID vo.Id, sw model.AppNotificationSettings, since, now time.Time) (int64, error)
	// SetGrantedPermissions changes what an approved install grants while its
	// approval id is approvalID (0 rows otherwise); notifySince is given only
	// when notifications are added, and turns both switches on.
	SetGrantedPermissions(ctx context.Context, userID, clientID, approvalID vo.Id, granted model.PermissionSet, notifySince *time.Time, now time.Time) (int64, error)
	// ListClientIDsByOwner lists the user apps the user owns, in id order.
	ListClientIDsByOwner(ctx context.Context, userID vo.Id) ([]vo.Id, error)
	// SetConnectedOrigin records the origin the app signed the user in at;
	// nothing else writes or clears it.
	SetConnectedOrigin(ctx context.Context, userID, clientID vo.Id, origin string) error

	InsertDataDeletion(ctx context.Context, d model.AppDataDeletion) error
	// HasOpenDataDeletion reports whether a request for the user at origin is stored.
	HasOpenDataDeletion(ctx context.Context, userID vo.Id, origin string) (bool, error)
	// ClaimDataDeletion takes the due request with attempts left that has the
	// fewest attempts, then the earliest due: a new token hash, unconfirmed,
	// one more attempt, leased until leaseUntil (errs.NotFound when none).
	// Every later write is conditioned on the hash.
	ClaimDataDeletion(ctx context.Context, now, leaseUntil time.Time, tokenHash string) (*model.AppDataDeletion, error)
	// ConfirmDataDeletion confirms the live attempt of tokenHash for clientID
	// while its lease runs past now (errs.NotFound otherwise).
	ConfirmDataDeletion(ctx context.Context, tokenHash string, clientID vo.Id, now time.Time) (*model.AppDataDeletion, error)
	// FinishDataDeletion deletes a confirmed attempt; false for a stale hash or no confirmation.
	FinishDataDeletion(ctx context.Context, id vo.Id, tokenHash string) (bool, error)
	// RescheduleDataDeletion ends the attempt (no token, lease ended at now) for a next one at next.
	RescheduleDataDeletion(ctx context.Context, id vo.Id, tokenHash string, next, now time.Time) (bool, error)
	GiveUpDataDeletion(ctx context.Context, id vo.Id, tokenHash string) (bool, error)
	// PurgeDataDeletions deletes requests created before olderThan, exhausted
	// ones whose lease ended by now and, when issuer is set, other issuers'.
	PurgeDataDeletions(ctx context.Context, now, olderThan time.Time, issuer string) (int64, error)

	InsertCode(ctx context.Context, c *model.OAuthAuthorizationCode) error
	ConsumeCode(ctx context.Context, codeHash string) (*model.OAuthAuthorizationCode, error) // DELETE ... RETURNING; errs.NotFound when absent
	GetCode(ctx context.Context, codeHash string) (*model.OAuthAuthorizationCode, error)     // errs.NotFound when absent
	// PurgeExpiredCodes deletes at most limit codes that expired before before.
	PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error)
	// DeleteClientCodes drops the outstanding codes issued to the client or, when
	// it is an app, to assistants for it; only userID's when it is set.
	DeleteClientCodes(ctx context.Context, clientID vo.Id, userID *vo.Id) (int64, error)
	// DeleteResourceCodes drops only the assistants' codes for the app.
	DeleteResourceCodes(ctx context.Context, resourceClientID vo.Id, userID *vo.Id) (int64, error)
	DeleteUserCodes(ctx context.Context, userID vo.Id) (int64, error)

	InsertGrant(ctx context.Context, g *model.OAuthGrant) error
	GetGrant(ctx context.Context, id vo.Id) (*model.OAuthGrant, error)
	GetGrantByRefreshHash(ctx context.Context, hash string) (*model.OAuthGrant, error)
	// GetGrantBySpentRefreshHash finds the grant that rotated the token away,
	// however many rotations ago (errs.NotFound when never spent).
	GetGrantBySpentRefreshHash(ctx context.Context, hash string) (*model.OAuthGrant, error)
	InsertSpentRefreshHash(ctx context.Context, grantID vo.Id, hash string, now time.Time) error
	RotateGrant(ctx context.Context, id vo.Id, oldHash, newHash string, now, expiresAt time.Time) (int64, error)
	// TouchGrant records a use without prolonging the grant; 0 rows once it is revoked.
	TouchGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error)
	RevokeGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error)
	RevokeUserGrants(ctx context.Context, userID vo.Id, now time.Time) (int64, error)
	// RevokeOtherGrants revokes the user's unrevoked grants of the client for
	// the same resource except keepID, returning the ids it revoked.
	RevokeOtherGrants(ctx context.Context, userID, clientID, keepID vo.Id, resource string, now time.Time) ([]vo.Id, error)
	ListUnrevokedGrants(ctx context.Context, userID vo.Id) ([]model.ConnectedGrant, error)
	// ListGrantedClientIDs is the clients of the user's unrevoked grants that expire after now.
	ListGrantedClientIDs(ctx context.Context, userID vo.Id, now time.Time) ([]vo.Id, error)
	// ListClientGrants lists the unrevoked grants of the client and, when it is
	// an app, the assistants' grants for it.
	ListClientGrants(ctx context.Context, clientID vo.Id) ([]model.OAuthGrant, error)
	ListAllUnrevokedGrants(ctx context.Context) ([]model.OAuthGrant, error)
	// RevokeClientGrants revokes every grant ListClientGrants lists, returning the ids it revoked.
	RevokeClientGrants(ctx context.Context, clientID vo.Id, now time.Time) ([]vo.Id, error)
	// RevokeResourceGrants revokes only the assistants' grants for the app,
	// returning the ids it revoked.
	RevokeResourceGrants(ctx context.Context, resourceClientID vo.Id, now time.Time) ([]vo.Id, error)
	DeleteDeadGrants(ctx context.Context, cutoff time.Time) (int64, error)
}
