-- App notifications: an install granted notifications with both switches off
-- loses the permission. The SPA now shows the permission as the two switches,
-- so both off means withdrawn; the rows were already deleted when both went off.
UPDATE oauth_app_installs
SET granted_permissions = TRIM(REPLACE(' ' || granted_permissions || ' ', ' notifications ', ' '))
WHERE notify_send = false AND notify_dot = false
  AND ' ' || granted_permissions || ' ' LIKE '% notifications %';
