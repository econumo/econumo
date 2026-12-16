# CLI / management commands

The full command list with notes. Related: `mcp-oauth-server.md` and `embedded-apps.md` (`app:*`),
`user-deletion.md` (`user:mark-deleted|delete|...`), guide `docs/import-bridges.md` (`bridge:*`).

`cmd/econumo/main.go` dispatches `serve`, `healthcheck`, and `resource:action` commands in
`internal/cli` (in the image: `docker exec <container> /app/econumo user:create …`):

```
user:create|change-email|change-password|activate|deactivate|verify-email|set-access|show|mark-deleted|list-pending-deletion|delete|purge-deleted
currency:update-rates|show-rate-gaps|backfill-rates|add
connection:connect-all      # link every active verified user to every other (what ECONUMO_AUTO_CONNECT does for new users)
token:purge [days]
data:remove-salt            # decrypt legacy salted emails; run with the old salt still set
data:import-sqlite [--force] <sqlite-path>   # copy a SQLite database into PostgreSQL
app:register|list|show|update|make-global|rotate-secret|disconnect|delete|preinstall   # MCP OAuth clients
bridge:list|rename|delete   # import bridge connections; rename/delete with the server stopped (docs/import-bridges.md)
icons:reassign --categories (<email>|--all) [--dry-run]   # AI re-picks category icons
migration:*                 # idempotent boot steps, also runnable by hand
```

`app:preinstall <id> [--notifications] [--ai]` grants each optional permission only with its
flag and only when the manifest asks for it (else refused); `--ai` gives every user the app's
AI without their own consent row (they can switch it off). `app:list` shows the optional
state per permission under FOR EVERYONE (`yes (notifications allowed, AI withheld)`, or `not
asked`). `user:change-password` is the account reclaim (see `authentication.md`). `app:register` creates a
global app and prints its secret once. CLI-created users never get a trial.
