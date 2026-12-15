-- Embedded apps: an app's code and grant carry scope app and the approval they
-- were issued under; a code or grant without an approval is the redirect
-- flow's (mcp or read). Scope write is no longer minted. Rows minted between
-- 20261222000000 and this version are fenced first: app codes are deleted, and
-- write grants and tokens and the read ones of embeddable clients are revoked.
-- Every write grant, revoked ones included, becomes a dead read grant, so the
-- new CHECK holds for every row. A grant of any other scope (only a hand
-- edit makes one) is revoked with its tokens and becomes a dead mcp grant.
-- The ALTERs take ACCESS EXCLUSIVE on oauth_grants and
-- oauth_authorization_codes. A session already holding either table must fail
-- this migration fast (it is retried at the next boot) instead of queueing
-- every other reader and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
DELETE FROM oauth_authorization_codes WHERE approval_id IS NOT NULL;

UPDATE access_tokens SET revoked_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE revoked_at IS NULL AND kind = 'oauth' AND (scope = 'write' OR (scope = 'read' AND grant_id IN (
    SELECT g.id FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id WHERE c.app_origin IS NOT NULL)));
UPDATE oauth_grants SET revoked_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE revoked_at IS NULL AND (scope = 'write' OR (scope = 'read' AND client_id IN (
    SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL)));
UPDATE oauth_grants SET scope = 'read' WHERE scope = 'write';
UPDATE access_tokens SET revoked_at = (now() AT TIME ZONE 'UTC')::timestamp(0)
WHERE revoked_at IS NULL AND kind = 'oauth' AND grant_id IN (
    SELECT id FROM oauth_grants WHERE scope NOT IN ('mcp', 'read'));
UPDATE oauth_grants SET revoked_at = COALESCE(revoked_at, (now() AT TIME ZONE 'UTC')::timestamp(0)), scope = 'mcp'
WHERE scope NOT IN ('mcp', 'read');

ALTER TABLE oauth_grants ADD COLUMN approval_id UUID DEFAULT NULL
    CONSTRAINT oauth_grants_approval_scope_check
    CHECK ((approval_id IS NULL AND scope IN ('mcp', 'read')) OR (approval_id IS NOT NULL AND scope = 'app'));

ALTER TABLE oauth_authorization_codes DROP CONSTRAINT oauth_authorization_codes_approval_scope_check;
ALTER TABLE oauth_authorization_codes ADD CONSTRAINT oauth_authorization_codes_approval_scope_check
    CHECK ((approval_id IS NULL AND scope IN ('mcp', 'read')) OR (approval_id IS NOT NULL AND scope = 'app'));
