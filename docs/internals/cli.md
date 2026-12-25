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
app:register|list|show|update|make-global|rotate-secret|disconnect|delete|install   # MCP OAuth clients
bridge:list                 # both kinds of import bridges and their connections
bridge:add <name> <address> # a bridge of the Econumo bridge protocol; the secret on standard input (docs/econumo-bridges.md)
bridge:remove <name>        # hides it and signs its users out; accounts and history stay
bridge:rename|delete        # today's bridges (ECONUMO_IMPORT_BRIDGES); with the server stopped (docs/import-bridges.md)
icons:reassign --categories (<email>|--all) [--dry-run]   # AI re-picks category icons
migration:*                 # idempotent boot steps, also runnable by hand
```

Rates: `currency:update-rates [YYYY-MM-DD]` loads one date's rates from the configured provider
(`ECONUMO_CURRENCY_DSN`, or `OPEN_EXCHANGE_RATES_TOKEN`, see `configuration.md`) against
`ECONUMO_CURRENCY_BASE`; only a run for today's UTC date that stored a rate records
`rates.last_fetch_at`, so the in-process updater skips that day, while a past date is history
and leaves the schedule alone. A fetch for today (that run, and the in-process updater's) stores
every row under today's date, whatever date the provider gave it, so a month starting on a
weekend has a rate of its own; a past date and the backfill keep the provider's dates. `currency:show-rate-gaps [start] [end] [--daily]` lists the months
(or days) a currency in use has no rate; `currency:backfill-rates <start> [end] [--daily]` loads
those from the configured provider and never touches `rates.last_fetch_at`. A day without a fix
of its own (with the ECB: weekends and TARGET holidays) keeps the latest earlier fix under that
fix's own date, printed as `<date>  no fix of its own; kept <earlier date>'s rates` (or
`stored N rate(s); kept <earlier date>'s rates for EUR, GBP` when only some codes lack one; codes
kept from different days are grouped by day, `kept 2026-01-09's rates for EUR; kept 2026-01-08's
rates for GBP`), so
the `--daily` gap report keeps listing such days; the monthly report, which conversion uses, does
not. In the desktop app a terminal run passes only `OPEN_EXCHANGE_RATES_TOKEN` through (no DSN).

`app:install <id> [--notifications] [--ai]` installs and approves a global app once, for the
active users who have no install row then; a user with a row (installed, uninstalled, owing an
approval) keeps it, and users created later install the app themselves. It grants each
optional permission only with its flag and only when the manifest asks for it (else refused);
`--ai` gives those users the app's AI without their own consent (they can switch it off). It
replaced `app:preinstall`, whose standing approval
`migration:materialize-app-preinstalls` turns into install rows. `user:change-password` is the account reclaim (see `authentication.md`). `app:register` creates a
global app and prints its secret once. CLI-created users never get a trial.

`bridge:add` asks the bridge for `/v1/services`, prints the services and whether answers are
encrypted, and saves only then. The bridge's id is its name in lower case with dashes, so the same
name again replaces the address and the secret, and brings back the sources of a removed bridge, signed
out. After `bridge:remove` the server still tells the bridge which connections are over, if it asked for that
(disconnect tickets): keep it running until `bridge:list` shows none left.
A bridge that had an answer key and offers none now is refused until `bridge:remove`. The secret is never an argument (`ps` would show it): pipe it,
`printf %s "$BRIDGE_SECRET" | docker exec -i <container> /app/econumo bridge:add "Example"
http://example-bridge:8192`. No restart is needed: a running server reads `import_bridges` at most
once a minute.
