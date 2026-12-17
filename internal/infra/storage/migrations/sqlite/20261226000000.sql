-- Official apps become opt-in: without an install row a user has an official
-- app on the launcher only while the operator preinstalls it. Every existing
-- user keeps the official apps they had, for their own approval, as Install
-- would put one there.
INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
SELECT u.id, c.id, 'consent_required', '', strftime('%Y-%m-%d %H:%M:%S', 'now'), strftime('%Y-%m-%d %H:%M:%S', 'now')
FROM users u
JOIN oauth_clients c ON c.is_global = true AND c.app_origin IS NOT NULL
LEFT JOIN oauth_apps a ON a.client_id = c.id
WHERE (a.preinstalled_at IS NULL OR a.preinstall_origin IS NULL)
  AND NOT EXISTS (SELECT 1 FROM oauth_app_installs i WHERE i.user_id = u.id AND i.client_id = c.id);
