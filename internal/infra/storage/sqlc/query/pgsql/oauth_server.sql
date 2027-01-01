-- OAuth authorization server (MCP clients): clients, codes, grants.

-- name: InsertOAuthClient :exec
INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: GetOAuthClient :one
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at
FROM oauth_clients c LEFT JOIN oauth_apps a ON a.client_id = c.id WHERE c.id = $1;

-- name: MarkOAuthClientUsed :exec
UPDATE oauth_clients SET last_used_at = $1 WHERE id = $2;

-- name: PurgeUnusedOAuthClients :execrows
DELETE FROM oauth_clients WHERE last_used_at IS NULL AND is_global = false AND created_at < $1;

-- name: PurgeExcessUnusedOAuthClients :execrows
DELETE FROM oauth_clients
WHERE last_used_at IS NULL AND is_global = false AND id NOT IN (
    SELECT id FROM oauth_clients WHERE last_used_at IS NULL AND is_global = false ORDER BY created_at DESC, id DESC LIMIT $1
);

-- name: InsertOAuthCode :exec
INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id, resource_client_id, resource_approval_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: ConsumeOAuthCode :one
-- Single use: the DELETE is the read, so two concurrent exchanges of one code
-- cannot both get a row.
DELETE FROM oauth_authorization_codes WHERE code_hash = $1
RETURNING code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id, resource_client_id, resource_approval_id;

-- name: GetOAuthCode :one
SELECT code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id, resource_client_id, resource_approval_id
FROM oauth_authorization_codes WHERE code_hash = $1;

-- name: PurgeExpiredOAuthCodes :execrows
DELETE FROM oauth_authorization_codes WHERE code_hash IN (
    SELECT c.code_hash FROM oauth_authorization_codes c WHERE c.expires_at < sqlc.arg(before) LIMIT sqlc.arg(max_rows)::integer);

-- name: DeleteClientOAuthCodes :execrows
DELETE FROM oauth_authorization_codes
WHERE (client_id = sqlc.arg(client_id) OR resource_client_id = sqlc.arg(client_id));

-- name: DeleteClientUserOAuthCodes :execrows
DELETE FROM oauth_authorization_codes
WHERE (client_id = sqlc.arg(client_id) OR resource_client_id = sqlc.arg(client_id)) AND user_id = sqlc.arg(user_id);

-- name: DeleteResourceOAuthCodes :execrows
DELETE FROM oauth_authorization_codes WHERE resource_client_id = $1;

-- name: DeleteResourceUserOAuthCodes :execrows
DELETE FROM oauth_authorization_codes WHERE resource_client_id = $1 AND user_id = $2;

-- name: InsertOAuthGrant :exec
INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id, resource, resource_client_id, resource_approval_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15);

-- name: GetOAuthGrant :one
SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id, resource, resource_client_id, resource_approval_id
FROM oauth_grants WHERE id = $1;

-- name: GetOAuthGrantByRefreshHash :one
SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id, resource, resource_client_id, resource_approval_id
FROM oauth_grants WHERE refresh_token_hash = $1;

-- name: GetOAuthGrantBySpentRefreshHash :one
SELECT g.id, g.user_id, g.client_id, g.refresh_token_hash, g.prev_refresh_token_hash, g.rotated_at, g.created_at, g.last_used_at, g.expires_at, g.revoked_at, g.scope, g.approval_id, g.resource, g.resource_client_id, g.resource_approval_id
FROM oauth_refresh_tokens_spent s
JOIN oauth_grants g ON g.id = s.grant_id
WHERE s.token_hash = $1;

-- name: InsertOAuthSpentRefreshHash :exec
INSERT INTO oauth_refresh_tokens_spent (token_hash, grant_id, spent_at)
VALUES ($1, $2, $3);

-- name: RotateOAuthGrant :execrows
-- Conditional on the hash being rotated away, so of two concurrent refreshes
-- presenting the same token exactly one rotates.
UPDATE oauth_grants
SET prev_refresh_token_hash = refresh_token_hash, refresh_token_hash = $1, rotated_at = $2, last_used_at = $3, expires_at = $4
WHERE id = $5 AND refresh_token_hash = $6 AND revoked_at IS NULL;

-- name: TouchOAuthGrant :execrows
-- See the sqlite sibling.
UPDATE oauth_grants SET last_used_at = $1 WHERE id = $2 AND revoked_at IS NULL;

-- name: RevokeOAuthGrant :execrows
UPDATE oauth_grants SET revoked_at = $1 WHERE id = $2 AND revoked_at IS NULL;

-- name: RevokeUserOAuthGrants :execrows
UPDATE oauth_grants SET revoked_at = $1 WHERE user_id = $2 AND revoked_at IS NULL;

-- name: ListUnrevokedOAuthGrants :many
SELECT g.id, g.user_id, g.client_id, g.refresh_token_hash, g.prev_refresh_token_hash, g.rotated_at,
       g.created_at, g.last_used_at, g.expires_at, g.revoked_at, g.scope, g.approval_id, g.resource, g.resource_client_id, g.resource_approval_id,
       c.name, c.redirect_uris, c.is_global, c.app_origin, a.name AS app_name, rc.name AS resource_name, ra.name AS resource_app_name
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
LEFT JOIN oauth_apps a ON a.client_id = c.id
LEFT JOIN oauth_clients rc ON rc.id = g.resource_client_id
LEFT JOIN oauth_apps ra ON ra.client_id = rc.id
WHERE g.user_id = $1 AND g.revoked_at IS NULL
ORDER BY g.created_at, g.id;

-- name: ListGrantedOAuthClientIDs :many
SELECT DISTINCT client_id FROM oauth_grants
WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > $2;

-- name: DeleteDeadOAuthGrants :execrows
DELETE FROM oauth_grants
WHERE (revoked_at IS NOT NULL AND revoked_at < $1)
   OR expires_at < $2;


-- name: RevokeOtherOAuthGrants :many
-- Re-authorizing a client replaces the user's earlier connection to it: every
-- other unrevoked grant for the same (user, client, resource) goes, returning
-- the ids so their access tokens can be revoked too. An assistant may use one
-- registration for Econumo and for apps, so other resources stay.
UPDATE oauth_grants SET revoked_at = $1
WHERE user_id = $2 AND client_id = $3 AND id <> $4 AND resource = $5 AND revoked_at IS NULL
RETURNING id;

-- name: ClaimOAuthClient :execrows
UPDATE oauth_clients SET owner_user_id = $1 WHERE id = $2 AND is_global = false AND owner_user_id IS NULL;

-- name: ListOAuthClients :many
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at
FROM oauth_clients c LEFT JOIN oauth_apps a ON a.client_id = c.id ORDER BY c.created_at, c.id;

-- name: UpdateGlobalOAuthClient :execrows
UPDATE oauth_clients SET name = $1, redirect_uris = $2 WHERE id = $3 AND is_global = true;

-- name: MakeOAuthClientGlobal :execrows
UPDATE oauth_clients SET is_global = true, owner_user_id = NULL WHERE id = $1 AND is_global = false;

-- name: SetOAuthClientSecret :execrows
UPDATE oauth_clients SET secret_hash = $1 WHERE id = $2 AND secret_hash IS NOT NULL;

-- name: LockOAuthClient :one
-- Plain FOR UPDATE is required: it is the only mode that conflicts with the KEY SHARE
-- lock a concurrent grant INSERT takes on this row through its foreign key.
SELECT id FROM oauth_clients WHERE id = $1
FOR UPDATE;

-- name: ShareLockOAuthClient :one
-- KEY SHARE conflicts only with the FOR UPDATE of LockOAuthClient (and a
-- DELETE), so concurrent exchanges of one client do not wait on each other.
SELECT id FROM oauth_clients WHERE id = $1 FOR KEY SHARE;

-- name: DeleteOAuthClient :execrows
DELETE FROM oauth_clients WHERE id = $1;

-- name: ListOAuthClientGrants :many
SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id, resource, resource_client_id, resource_approval_id
FROM oauth_grants
WHERE (client_id = sqlc.arg(client_id) OR resource_client_id = sqlc.arg(client_id)) AND revoked_at IS NULL
ORDER BY created_at, id;

-- name: ListAllUnrevokedOAuthGrants :many
SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id, resource, resource_client_id, resource_approval_id
FROM oauth_grants WHERE revoked_at IS NULL
ORDER BY client_id, created_at, id;

-- name: RevokeClientOAuthGrants :many
UPDATE oauth_grants SET revoked_at = sqlc.arg(revoked_at)
WHERE (client_id = sqlc.arg(client_id) OR resource_client_id = sqlc.arg(client_id)) AND revoked_at IS NULL
RETURNING id;

-- name: RevokeResourceOAuthGrants :many
UPDATE oauth_grants SET revoked_at = $1 WHERE resource_client_id = $2 AND revoked_at IS NULL
RETURNING id;

-- name: SetOAuthClientAppOrigin :execrows
UPDATE oauth_clients SET app_origin = $1 WHERE id = $2;

-- name: UpsertOAuthApp :exec
INSERT INTO oauth_apps (client_id, name, manifest, logo_type, fetched_at, checked_at, logo, issuers)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (client_id) DO UPDATE SET name = excluded.name, manifest = excluded.manifest, logo_type = excluded.logo_type,
    fetched_at = excluded.fetched_at, checked_at = excluded.checked_at, logo = excluded.logo, issuers = excluded.issuers;

-- name: UpsertOAuthAppKeepLogo :exec
INSERT INTO oauth_apps (client_id, name, manifest, fetched_at, checked_at, issuers)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (client_id) DO UPDATE SET name = excluded.name, manifest = excluded.manifest,
    fetched_at = excluded.fetched_at, checked_at = excluded.checked_at, issuers = excluded.issuers;

-- name: ClearOAuthClientAppOrigin :execrows
UPDATE oauth_clients SET app_origin = NULL WHERE id = $1;

-- name: DeleteOAuthApp :exec
DELETE FROM oauth_apps WHERE client_id = $1;

-- name: MarkOAuthAppChecked :exec
UPDATE oauth_apps SET checked_at = $1 WHERE client_id = $2;

-- name: ClaimOAuthAppCheck :execrows
-- Conditional, so of two processes polling in the same cycle exactly one fetches.
UPDATE oauth_apps SET checked_at = $1
WHERE client_id = $2 AND (checked_at IS NULL OR checked_at < $3);

-- name: ListOAuthAppsDueForCheck :many
SELECT c.id, c.is_global, c.app_origin
FROM oauth_clients c
JOIN oauth_apps a ON a.client_id = c.id
WHERE c.app_origin IS NOT NULL AND (a.checked_at IS NULL OR a.checked_at < $1)
ORDER BY c.created_at, c.id;

-- name: ListOAuthAppOrigins :many
SELECT DISTINCT app_origin, is_global FROM oauth_clients WHERE app_origin IS NOT NULL ORDER BY app_origin, is_global;

-- name: ListVisibleOAuthApps :many
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at, a.logo AS app_logo,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at,
       i.state AS install_state, i.approved_origin AS install_approved_origin, i.requested_permissions AS install_requested_permissions,
       i.granted_permissions AS install_granted_permissions, i.approval_id AS install_approval_id,
       i.approved_at AS install_approved_at, i.launcher_text AS install_launcher_text,
       i.created_at AS install_created_at, i.updated_at AS install_updated_at,
       i.notify_send AS install_notify_send, i.notify_dot AS install_notify_dot, i.notify_status AS install_notify_status, i.notify_send_since AS install_notify_send_since,
       i.approved_by_operator AS install_approved_by_operator, i.connected_origin AS install_connected_origin
FROM oauth_clients c
LEFT JOIN oauth_apps a ON a.client_id = c.id
LEFT JOIN oauth_app_installs i ON i.client_id = c.id AND i.user_id = $1
WHERE c.app_origin IS NOT NULL AND (c.is_global = true OR c.owner_user_id = $2)
ORDER BY c.created_at, c.id;

-- name: GetVisibleOAuthApp :one
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at, a.logo AS app_logo,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at,
       i.state AS install_state, i.approved_origin AS install_approved_origin, i.requested_permissions AS install_requested_permissions,
       i.granted_permissions AS install_granted_permissions, i.approval_id AS install_approval_id,
       i.approved_at AS install_approved_at, i.launcher_text AS install_launcher_text,
       i.created_at AS install_created_at, i.updated_at AS install_updated_at,
       i.notify_send AS install_notify_send, i.notify_dot AS install_notify_dot, i.notify_status AS install_notify_status, i.notify_send_since AS install_notify_send_since,
       i.approved_by_operator AS install_approved_by_operator, i.connected_origin AS install_connected_origin
FROM oauth_clients c
LEFT JOIN oauth_apps a ON a.client_id = c.id
LEFT JOIN oauth_app_installs i ON i.client_id = c.id AND i.user_id = $1
WHERE c.app_origin IS NOT NULL AND (c.is_global = true OR c.owner_user_id = $2) AND c.id = $3;

-- name: ListVisibleOAuthAppRefs :many
SELECT id, is_global, app_origin FROM oauth_clients
WHERE app_origin IS NOT NULL AND (is_global = true OR owner_user_id = $1)
ORDER BY created_at, id;

-- name: FindUserOAuthAppByOrigin :one
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at
FROM oauth_clients c
LEFT JOIN oauth_apps a ON a.client_id = c.id
WHERE c.app_origin = $1 AND (c.is_global = true OR c.owner_user_id = $2)
ORDER BY c.is_global DESC, c.created_at, c.id
LIMIT 1;

-- name: FindOAuthAppsByOrigin :many
SELECT c.id, c.name, c.redirect_uris, c.secret_hash, c.created_at, c.last_used_at, c.owner_user_id, c.is_global, c.app_origin,
       a.manifest AS app_manifest, a.logo_type AS app_logo_type, a.fetched_at AS app_manifest_fetched_at, a.checked_at AS app_manifest_checked_at,
       a.preinstall_origin AS app_preinstall_origin, a.preinstall_requested AS app_preinstall_requested, a.preinstall_granted AS app_preinstall_granted, a.preinstalled_at AS app_preinstalled_at
FROM oauth_clients c
LEFT JOIN oauth_apps a ON a.client_id = c.id
WHERE c.app_origin = $1 AND (c.is_global = true OR c.owner_user_id = $2)
ORDER BY c.created_at, c.id;

-- name: CountUserInstalledOAuthApps :one
SELECT COUNT(*) FROM oauth_clients WHERE owner_user_id = $1 AND is_global = false AND app_origin IS NOT NULL;

-- name: GetOAuthGrantApp :one
-- The install is joined only for an app grant: a redirect grant never reads it.
SELECT c.id, c.app_origin, c.is_global, c.name, a.name AS app_name, a.issuers AS app_issuers,
       g.user_id AS grant_user_id, g.scope AS grant_scope, g.expires_at AS grant_expires_at, g.revoked_at AS grant_revoked_at,
       g.approval_id AS grant_approval_id, i.state AS install_state, i.approval_id AS install_approval_id,
       i.granted_permissions AS install_granted_permissions
FROM oauth_grants g
JOIN oauth_clients c ON c.id = g.client_id
LEFT JOIN oauth_apps a ON a.client_id = c.id
LEFT JOIN oauth_app_installs i ON g.approval_id IS NOT NULL AND i.user_id = g.user_id AND i.client_id = g.client_id
WHERE g.id = $1;

-- name: GetOAuthAppInstall :one
SELECT user_id, client_id, state, approved_origin, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send, notify_dot, notify_send_since,
       approved_by_operator, requested_permissions, granted_permissions, notify_status, connected_origin
FROM oauth_app_installs WHERE user_id = $1 AND client_id = $2;

-- name: ListUserOAuthAppInstalls :many
SELECT user_id, client_id, state, approved_origin, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send, notify_dot, notify_send_since,
       approved_by_operator, requested_permissions, granted_permissions, notify_status, connected_origin
FROM oauth_app_installs WHERE user_id = $1 ORDER BY client_id;

-- name: UpsertApprovedOAuthAppInstall :exec
-- Re-approving under the same approval id keeps the app's launcher text and
-- notification switches; a new approval starts without a launcher text, with
-- every switch on and Send bounded by the given time.
INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send_since, approved_by_operator)
VALUES ($1, $2, 'approved', $3, $4, $5, $6, $7, '', $8, $9, $10, $11)
ON CONFLICT (user_id, client_id) DO UPDATE SET
    state = 'approved',
    approved_origin = excluded.approved_origin,
    requested_permissions = excluded.requested_permissions,
    granted_permissions = excluded.granted_permissions,
    launcher_text = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.launcher_text ELSE '' END,
    notify_send = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_send ELSE true END,
    notify_dot = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_dot ELSE true END,
    notify_status = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_status ELSE true END,
    notify_send_since = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_send_since ELSE excluded.notify_send_since END,
    approval_id = excluded.approval_id,
    approved_at = excluded.approved_at,
    approved_by_operator = excluded.approved_by_operator,
    updated_at = excluded.updated_at;

-- name: InsertOperatorOAuthAppInstall :execrows
-- An approval from the operator's, only for an active user not marked for
-- deletion (re-checked here: a user app:install listed may have changed before
-- its lock, or be gone) with no install
-- row: one the user uninstalled or must approve again is never overwritten.
INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send_since, approved_by_operator)
SELECT u.id, $1, 'approved', $2, $3, $4, $5, $6, '', $7, $8, $9, true
FROM users u
WHERE u.id = $10 AND u.is_active = true AND u.deletion_marked_at IS NULL
ON CONFLICT (user_id, client_id) DO NOTHING;

-- name: SetOAuthAppInstallUninstalled :exec
INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
VALUES ($1, $2, 'uninstalled', '', $3, $4)
ON CONFLICT (user_id, client_id) DO UPDATE SET
    state = 'uninstalled',
    approved_origin = NULL,
    requested_permissions = NULL,
    granted_permissions = NULL,
    approval_id = NULL,
    approved_at = NULL,
    launcher_text = '',
    notify_send = true,
    notify_dot = true,
    notify_status = true,
    notify_send_since = NULL,
    approved_by_operator = false,
    updated_at = excluded.updated_at;

-- name: ReinstallOAuthAppInstall :execrows
-- Onto the launcher, approved by the user only: never again by the operator.
-- Writes a row only for a user with none (an official app is opt-in) or with
-- an uninstalled mark; one on the launcher already is left as it is.
INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
VALUES ($1, $2, 'consent_required', '', $3, $4)
ON CONFLICT (user_id, client_id) DO UPDATE SET state = 'consent_required', updated_at = excluded.updated_at
WHERE oauth_app_installs.state = 'uninstalled';

-- name: RequireClientOAuthAppConsent :execrows
-- Every approval, the operator's too, keeps the app on the user's launcher: an
-- official app is opt-in, so a deleted row would take it off.
UPDATE oauth_app_installs SET state = 'consent_required',
    approved_origin = NULL,
    requested_permissions = NULL,
    granted_permissions = NULL,
    approval_id = NULL,
    approved_at = NULL,
    launcher_text = '',
    notify_send = true,
    notify_dot = true,
    notify_status = true,
    notify_send_since = NULL,
    approved_by_operator = false,
    updated_at = $1
WHERE client_id = $2 AND state = 'approved';

-- name: RequireClientUserOAuthAppConsent :execrows
UPDATE oauth_app_installs SET state = 'consent_required',
    approved_origin = NULL,
    requested_permissions = NULL,
    granted_permissions = NULL,
    approval_id = NULL,
    approved_at = NULL,
    launcher_text = '',
    notify_send = true,
    notify_dot = true,
    notify_status = true,
    notify_send_since = NULL,
    approved_by_operator = false,
    updated_at = $1
WHERE client_id = $2 AND user_id = $3 AND state = 'approved';

-- name: RequireUserOAuthAppConsent :execrows
UPDATE oauth_app_installs SET state = 'consent_required',
    approved_origin = NULL,
    requested_permissions = NULL,
    granted_permissions = NULL,
    approval_id = NULL,
    approved_at = NULL,
    launcher_text = '',
    notify_send = true,
    notify_dot = true,
    notify_status = true,
    notify_send_since = NULL,
    approved_by_operator = false,
    updated_at = $1
WHERE user_id = $2 AND state = 'approved';

-- name: ListPreinstalledOAuthAppClientIDs :many
SELECT client_id FROM oauth_apps WHERE preinstalled_at IS NOT NULL ORDER BY client_id;

-- name: ClearOAuthAppPreinstall :execrows
-- Only migration:materialize-app-preinstalls reads and clears the snapshot.
UPDATE oauth_apps SET preinstall_origin = NULL, preinstall_requested = NULL, preinstall_granted = NULL,
    preinstalled_at = NULL
WHERE client_id = $1 AND preinstalled_at IS NOT NULL;

-- name: ListUsersWithoutOAuthAppInstall :many
SELECT u.id FROM users u
LEFT JOIN oauth_app_installs i ON i.user_id = u.id AND i.client_id = $1
WHERE i.user_id IS NULL AND u.is_active = true AND u.deletion_marked_at IS NULL
ORDER BY u.created_at, u.id;

-- name: ListUserIDsWithOAuthApps :many
SELECT id FROM users
WHERE id IN (SELECT user_id FROM oauth_app_installs)
   OR id IN (SELECT owner_user_id FROM oauth_clients WHERE owner_user_id IS NOT NULL AND app_origin IS NOT NULL)
ORDER BY id;

-- name: ListApprovedOAuthAppInstallUsers :many
SELECT user_id FROM oauth_app_installs WHERE client_id = $1 AND state = 'approved' ORDER BY user_id;

-- name: SetOAuthAppLauncherText :execrows
UPDATE oauth_app_installs SET launcher_text = $1, updated_at = $2
WHERE user_id = $3 AND client_id = $4 AND state = 'approved';

-- name: SetOAuthAppNotifySwitches :execrows
-- notify_send_since moves only when Send goes from off to on.
UPDATE oauth_app_installs
SET notify_send_since = CASE WHEN notify_send = false AND sqlc.arg(send)::boolean = true THEN sqlc.arg(since)::timestamp ELSE notify_send_since END,
    notify_send = sqlc.arg(send)::boolean, notify_dot = sqlc.arg(dot), notify_status = sqlc.arg(status), updated_at = sqlc.arg(now)
WHERE user_id = sqlc.arg(user_id) AND client_id = sqlc.arg(client_id) AND state = 'approved';

-- name: SetOAuthAppGrantedPermissions :execrows
-- Changes what an approval grants without a new approval. A since is given
-- only when notifications are added: every switch goes on, Send bounded by it.
UPDATE oauth_app_installs
SET granted_permissions = sqlc.arg(granted)::text,
    notify_send = CASE WHEN sqlc.arg(notify_added)::boolean THEN true ELSE notify_send END,
    notify_dot = CASE WHEN sqlc.arg(notify_added)::boolean THEN true ELSE notify_dot END,
    notify_status = CASE WHEN sqlc.arg(notify_added)::boolean THEN true ELSE notify_status END,
    notify_send_since = CASE WHEN sqlc.arg(notify_added)::boolean THEN sqlc.narg(since)::timestamp ELSE notify_send_since END,
    updated_at = sqlc.arg(now)
WHERE user_id = sqlc.arg(user_id) AND client_id = sqlc.arg(client_id) AND state = 'approved'
  AND approval_id = sqlc.arg(approval_id);

-- name: DeleteUserOAuthCodes :execrows
DELETE FROM oauth_authorization_codes WHERE user_id = $1;

-- name: ListOAuthClientIDsByOwner :many
SELECT id FROM oauth_clients WHERE owner_user_id = $1 ORDER BY id;

-- name: SetOAuthAppInstallConnectedOrigin :exec
UPDATE oauth_app_installs SET connected_origin = $1 WHERE user_id = $2 AND client_id = $3;

-- name: InsertOAuthAppDataDeletion :exec
INSERT INTO oauth_app_data_deletions (id, client_id, user_id, issuer, origin, url, reason, token_hash, confirmed, attempts, next_attempt_at, claimed_until, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: HasOpenOAuthAppDataDeletion :one
SELECT COUNT(*) FROM oauth_app_data_deletions WHERE user_id = $1 AND origin = $2;

-- name: ClaimOAuthAppDataDeletion :one
-- The token hash is the lease: every later write is conditioned on it, so a
-- worker whose lease expired cannot touch the attempt that replaced it.
-- Fewest attempts first: an app that keeps failing cannot hold back the
-- first attempt of anyone else's request.
UPDATE oauth_app_data_deletions
SET token_hash = sqlc.arg(token_hash), confirmed = false, attempts = attempts + 1, claimed_until = sqlc.arg(lease_until)
WHERE id = (
    SELECT d.id FROM oauth_app_data_deletions d
    WHERE d.next_attempt_at <= sqlc.arg(now) AND d.claimed_until <= sqlc.arg(now) AND d.attempts < sqlc.arg(max_attempts)::bigint
    ORDER BY d.attempts, d.next_attempt_at, d.id
    LIMIT 1
    FOR UPDATE SKIP LOCKED)
  AND claimed_until <= sqlc.arg(now)
RETURNING id, client_id, user_id, issuer, origin, url, reason, token_hash, confirmed, attempts, next_attempt_at, claimed_until, created_at;

-- name: ConfirmOAuthAppDataDeletion :one
UPDATE oauth_app_data_deletions SET confirmed = true
WHERE token_hash = $1 AND token_hash <> '' AND client_id = $2 AND claimed_until > $3
RETURNING id, client_id, user_id, issuer, origin, url, reason, token_hash, confirmed, attempts, next_attempt_at, claimed_until, created_at;

-- name: FinishOAuthAppDataDeletion :execrows
DELETE FROM oauth_app_data_deletions WHERE id = $1 AND token_hash = $2 AND token_hash <> '' AND confirmed = true;

-- name: RescheduleOAuthAppDataDeletion :execrows
UPDATE oauth_app_data_deletions SET token_hash = '', confirmed = false, claimed_until = $1, next_attempt_at = $2
WHERE id = $3 AND token_hash = $4 AND token_hash <> '';

-- name: GiveUpOAuthAppDataDeletion :execrows
DELETE FROM oauth_app_data_deletions WHERE id = $1 AND token_hash = $2 AND token_hash <> '';

-- name: PurgeOAuthAppDataDeletions :execrows
-- Also a row whose last attempt crashed: exhausted, its lease expired.
DELETE FROM oauth_app_data_deletions
WHERE created_at < sqlc.arg(older_than)
   OR (attempts >= sqlc.arg(max_attempts)::bigint AND claimed_until <= sqlc.arg(now))
   OR (sqlc.arg(issuer)::text <> '' AND issuer <> sqlc.arg(issuer)::text);
