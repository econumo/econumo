-- An embedded app may run its own MCP server, which an assistant signs in to
-- through Econumo: such a code and grant carry scope app_mcp, the app's
-- address, the app's client and the approval of the app they were issued
-- under. A grant with an empty resource is for Econumo's own /mcp, as every
-- grant stored before this version is.
-- The ALTERs take ACCESS EXCLUSIVE on oauth_grants and
-- oauth_authorization_codes, and their foreign keys SHARE ROW EXCLUSIVE on
-- oauth_clients. A session already holding one of them must fail this
-- migration fast (it is retried at the next boot) instead of queueing every
-- other reader and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
ALTER TABLE oauth_authorization_codes
    ADD COLUMN resource_client_id UUID DEFAULT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
    ADD COLUMN resource_approval_id UUID DEFAULT NULL;
ALTER TABLE oauth_authorization_codes DROP CONSTRAINT oauth_authorization_codes_approval_scope_check;
ALTER TABLE oauth_authorization_codes ADD CONSTRAINT oauth_authorization_codes_approval_scope_check
    CHECK ((scope IN ('mcp', 'read') AND approval_id IS NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app' AND approval_id IS NOT NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app_mcp' AND approval_id IS NULL AND resource <> '' AND resource_client_id IS NOT NULL AND resource_approval_id IS NOT NULL));
CREATE INDEX IDX_oauth_codes_resource_client ON oauth_authorization_codes (resource_client_id, user_id);

ALTER TABLE oauth_grants
    ADD COLUMN resource TEXT NOT NULL DEFAULT '',
    ADD COLUMN resource_client_id UUID DEFAULT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
    ADD COLUMN resource_approval_id UUID DEFAULT NULL;
ALTER TABLE oauth_grants DROP CONSTRAINT oauth_grants_approval_scope_check;
ALTER TABLE oauth_grants ADD CONSTRAINT oauth_grants_approval_scope_check
    CHECK ((scope IN ('mcp', 'read') AND approval_id IS NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app' AND approval_id IS NOT NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app_mcp' AND approval_id IS NULL AND resource <> '' AND resource_client_id IS NOT NULL AND resource_approval_id IS NOT NULL));
CREATE INDEX IDX_oauth_grants_resource_client ON oauth_grants (resource_client_id, revoked_at);
