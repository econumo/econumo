-- Embedded apps: one permission list replaces access and notifications. An
-- install and an operator approval store two sets, each the names sorted and
-- space-joined: what the manifest asked for and what was granted. The consent
-- text changes, so every approval is reset to consent_required, every operator
-- approval is cleared, and the grants, tokens and codes of embeddable clients
-- are revoked, except the mcp ones: the embedded flow never minted mcp, and a
-- client given an app URL keeps its redirect-flow MCP connections. The stored
-- manifests are rewritten to the new field. Altered in
-- place: the rows are reset while the old CHECKs still hold, and dropping a
-- column drops the unnamed CHECKs that name it, so the new ones are named.
-- The ALTERs take ACCESS EXCLUSIVE on oauth_app_installs and oauth_apps. A
-- session already holding either table must fail this migration fast (it is
-- retried at the next boot) instead of queueing every other reader and writer
-- behind the waiting lock.
SET LOCAL lock_timeout = '5s';
DELETE FROM notification_deliveries WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'app');
DELETE FROM notifications WHERE kind = 'app';

UPDATE oauth_app_installs SET state = 'consent_required',
    approved_origin = NULL,
    approved_access = NULL,
    approved_notifications = false,
    approval_id = NULL,
    approved_at = NULL,
    launcher_text = '',
    notify_send = true,
    notify_dot = true,
    notify_send_since = NULL,
    approved_by_operator = false,
    operator_notifications_requested = false,
    updated_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE state = 'approved';
ALTER TABLE oauth_app_installs ADD COLUMN requested_permissions TEXT DEFAULT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN granted_permissions TEXT DEFAULT NULL;
ALTER TABLE oauth_app_installs DROP COLUMN approved_access;
ALTER TABLE oauth_app_installs DROP COLUMN approved_notifications;
ALTER TABLE oauth_app_installs DROP COLUMN operator_notifications_requested;
-- Both sides spelled out: a NULL inside IN () makes a CHECK unknown, which passes.
ALTER TABLE oauth_app_installs ADD CONSTRAINT oauth_app_installs_approval_check CHECK (
    (state = 'approved' AND approved_origin IS NOT NULL AND approved_origin <> ''
        AND requested_permissions IS NOT NULL AND requested_permissions <> ''
        AND granted_permissions IS NOT NULL AND granted_permissions <> ''
        AND approval_id IS NOT NULL AND approved_at IS NOT NULL)
    OR (state IN ('uninstalled', 'consent_required') AND approved_origin IS NULL
        AND requested_permissions IS NULL AND granted_permissions IS NULL
        AND approval_id IS NULL AND approved_at IS NULL AND launcher_text = ''
        AND approved_by_operator = false));
-- A notifying approval always bounds Send: NULL would deliver a backlog.
ALTER TABLE oauth_app_installs ADD CONSTRAINT oauth_app_installs_notify_bound_check CHECK (
    state <> 'approved' OR granted_permissions NOT LIKE '%notifications%' OR notify_send_since IS NOT NULL);

UPDATE oauth_apps SET preinstall_origin = NULL, preinstall_access = NULL, preinstall_notifications_requested = false,
    preinstall_notifications_granted = false, preinstalled_at = NULL;
ALTER TABLE oauth_apps ADD COLUMN preinstall_requested TEXT DEFAULT NULL;
ALTER TABLE oauth_apps ADD COLUMN preinstall_granted TEXT DEFAULT NULL;
ALTER TABLE oauth_apps DROP COLUMN preinstall_access;
ALTER TABLE oauth_apps DROP COLUMN preinstall_notifications_requested;
ALTER TABLE oauth_apps DROP COLUMN preinstall_notifications_granted;
ALTER TABLE oauth_apps ADD CONSTRAINT oauth_apps_preinstall_check CHECK (
    (preinstall_origin IS NULL AND preinstall_requested IS NULL AND preinstall_granted IS NULL AND preinstalled_at IS NULL)
    OR (preinstall_origin IS NOT NULL AND preinstall_origin <> ''
        AND preinstall_requested IS NOT NULL AND preinstall_requested <> ''
        AND preinstall_granted IS NOT NULL AND preinstall_granted <> '' AND preinstalled_at IS NOT NULL));
-- The stored copy is unmarshalled on read without validation: access write
-- becomes read write import, access read becomes read, notifications true adds
-- notifications, in the display order the server stores.
UPDATE oauth_apps SET manifest = (
    (manifest::jsonb - 'access' - 'notifications')
    || jsonb_build_object('permissions',
        CASE WHEN manifest::jsonb ->> 'access' = 'write' THEN
            CASE WHEN manifest::jsonb -> 'notifications' = 'true'::jsonb THEN '["read","write","import","notifications"]'::jsonb ELSE '["read","write","import"]'::jsonb END
        ELSE
            CASE WHEN manifest::jsonb -> 'notifications' = 'true'::jsonb THEN '["read","notifications"]'::jsonb ELSE '["read"]'::jsonb END
        END))::text;

UPDATE access_tokens SET revoked_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE revoked_at IS NULL AND grant_id IN (
    SELECT g.id FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id
    WHERE c.app_origin IS NOT NULL AND g.scope <> 'mcp');
UPDATE oauth_grants SET revoked_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE revoked_at IS NULL AND scope <> 'mcp' AND client_id IN (SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL);
DELETE FROM oauth_authorization_codes WHERE scope <> 'mcp' AND client_id IN (SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL);
