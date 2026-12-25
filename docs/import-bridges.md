# Import bridges

A bridge is a small HTTP service you run next to Econumo that imports transactions from a
bank SimpleFIN does not cover. It speaks the part of the SimpleFIN protocol Econumo uses,
so Econumo treats each bridge as one more import provider: users connect it in Settings,
map its accounts, sync, see the import history and disconnect, exactly as with SimpleFIN.

Econumo ships no bank connectors. A bridge lives in its own repository. The example bridge
(`github.com/econumo/bridge-example`) serves made-up data and is the template to copy.

A second protocol, for bridges that serve many users and banks and can ask for an SMS code, is
described in [econumo-bridges.md](econumo-bridges.md). It is a draft that no released Econumo speaks
yet. This guide describes the bridges that work today; they keep working until version 2.

This guide has three parts: running bridges (operators), writing one (bridge authors), and
the maintenance commands.

## For operators

### The setting

List your bridges in `ECONUMO_IMPORT_BRIDGES`, as comma-separated `Name=URL` entries:

```sh
ECONUMO_IMPORT_BRIDGES=Monobank=http://mono-bridge:8192,City Bank=https://city-bridge.example.net
```

- At most 10 entries. Spaces around a name or URL are ignored. An empty entry (a doubled or
  trailing comma) stops the server at boot.
- **Name**: 1-32 characters, ASCII letters, digits, spaces and dashes, starting with a
  letter or digit. Users see it as you wrote it: as the Settings row, the page title and
  the source name on imported transactions.
- **Id**: Econumo derives one from the name: lowercase, spaces turned into dashes
  (`City Bank` becomes `city-bank`). Two entries may not have the same id. The id is what
  Econumo stores with each connection, and it appears in the page address
  (`/settings/bridges/city-bank`).
- **URL**: an origin only: `http` or `https`, a host name or IP address, and an optional
  port. No path (other than `/`), user, password, query or fragment. Host names may not
  contain underscores, so a Compose service called `city_bridge` cannot be used; name it
  `city-bridge`. Two entries may not point at the same origin.
- Any mistake stops the server at boot with a message such as
  `ECONUMO_IMPORT_BRIDGES: entry 2: has an invalid address`. The message gives the entry's
  position and never repeats its URL.

Plain `http://` and private or LAN addresses are allowed, because you chose them.
`ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS` is not needed and changes nothing for bridges.

Bridges work with SimpleFIN on or off (`ECONUMO_IMPORT_SIMPLEFIN=false` hides only
SimpleFIN). With the setting empty, which is the default, no bridge appears anywhere.

### Run a bridge next to Econumo with Docker Compose

Add the bridge as a service in the same Compose project as Econumo, so Econumo reaches it
by its service name. The example bridge is built from its repository:

```sh
git clone https://github.com/econumo/bridge-example
printf 'BRIDGE_TOKEN=%s\n' "$(openssl rand -hex 32)" > bridge.env
chmod 600 bridge.env
```

In `docker-compose.yml`, next to the `econumo` service:

```yaml
services:
  econumo:
    # ... unchanged ...

  example-bridge:
    build: ./bridge-example
    env_file:
      - bridge.env
    restart: unless-stopped
```

In Econumo's `.env`:

```sh
ECONUMO_IMPORT_BRIDGES=Example=http://example-bridge:8192
```

Then `docker compose up -d`: Compose builds the bridge's image the first time. After
pulling a newer bridge, rebuild it with `docker compose build example-bridge`. The bridge
publishes no port: only containers on the project's network reach it. Its token stays in
`bridge.env`, not in Econumo's `.env`.

The person whose bank the bridge reads then opens Settings, Example, and pastes the token
(the value of `BRIDGE_TOKEN`).
The rest works as SimpleFIN does: a passphrase, account mapping, Sync now, Import history.
The page needs Econumo opened over https or on localhost, as SimpleFIN does: the browser
encrypts the bridge's access URL with the user's passphrase before it is stored.

Without Docker, run the bridge on the same machine and use
`ECONUMO_IMPORT_BRIDGES=Example=http://localhost:8192`.

### Security

- **Plain `http://` sends the token in clear text** over the network between Econumo and
  the bridge, and so does every request's access password. That is fine on a Compose
  network or on one machine. Across a LAN or the internet, use `https://`.
- **Give the bridge its own origin.** A user can paste a standard setup token, whose claim
  path they choose, and Econumo will send a POST to that path on the bridge's origin. Do
  not put anything else on that scheme, host and port.
- **One bridge serves one person's bank.** Whoever holds a bridge's token reads that feed.
  Every user of the installation sees every bridge under Settings → Automatic import, but only someone with
  its token can connect. A second person's bank is a second bridge instance with its own
  token and its own entry.
- Econumo sends what a user enters for a bridge, and its access URL, only to that bridge's
  configured origin. It never follows a redirect from a bridge and uses no proxy from the
  environment.

### Names stand for one feed

Econumo keeps each user's connection, account mappings, import history and the list of
transactions it has already seen under the bridge's id.

- **Keep names stable.** If you change a name so that its id changes (`Monobank` to
  `Mono Bank`), the old connections are hidden and users must connect again. Putting the
  old name back brings them back with their mappings and history. To rename without losing
  anything, use `bridge:rename` (below).
- **A different bank needs a different id.** When you point an entry at another bank, give
  it a name with a new id. `City Bank` and `City-Bank` share the id `city-bank`, so a
  reconnect under either would keep the old bank's mappings and history.
- Changing a name in a way that keeps the id (`city bank` to `City-Bank`) changes nothing
  stored. Users see the new name once the app reads the bridge list again: at once on the
  bridge's own page, elsewhere within about 10 minutes.
- **Removing an entry** hides its Settings row and connections. An open page of it returns
  to Settings. The data stays until you delete it with `bridge:delete`, and comes back if
  the entry returns.

### What a user's Disconnect does

Disconnect in Econumo deletes that user's connection to the bridge: its account mappings,
its waiting rows and its import history. Imported transactions stay. Nothing is revoked at
the bridge or at the bank: change the bridge's token (or the bank token it uses) for that.

### Two feeds on one account

A user may map accounts of two bridges, or a bridge and SimpleFIN or Apple Wallet, to the
same Econumo account. Their rows are matched against each other like those of any two
import sources: a row that matches a transaction already on the account (one another
source imported, or one entered by hand) is adopted instead of imported again.

### Desktop app

Bridges are not available in the desktop app: its launcher clears every `ECONUMO_*`
variable, so the setting never reaches it.

## For bridge authors

A bridge answers two requests. This is all Econumo sends. Start from the example bridge,
which implements exactly this.

Building with a coding agent: the `build-econumo-bridge` skill restates this section for an
agent, with a dependency-free starter bridge and local testing steps. It lives in
[econumo/skills](https://github.com/econumo/skills), a Claude Code plugin
(`/plugin marketplace add econumo/skills`, then `/plugin install econumo@econumo`).

### Claim

```
POST <origin>/claim/<token>
Content-Length: 0
```

The body is empty. Econumo trims what the user pasted and path-escapes it once.

The answer, on success, is a 2xx with the access URL as plain text:

```
http://bridge:a1b2c3...@example-bridge:8192
```

Econumo reads up to 16 MiB of it, trims it, and requires an absolute URL that has a user
and a password, is on the bridge's configured origin, and has no query or fragment. It may
have a path. The address is usually the one the request came to (its `Host` header); a
bridge behind a TLS-terminating proxy needs the original scheme and host from the proxy.

- **403**: the token was rejected. The user reads "Example did not accept this token. Check
  that you copied the current token for Example."
- **Any other non-2xx**, or an answer Econumo cannot use (for example an access URL on
  another origin): "temporarily unavailable". The user reads "Example could not be reached.
  Try again in a few minutes." Nothing is sent to an off-origin address.

The claim needs the bridge's token, which its operator owns. It may be repeated: the
example bridge derives the access password from the token (an HMAC), so it stores nothing.

### Accounts

```
GET <access URL path>/accounts?balances-only=1
GET <access URL path>/accounts?start-date=1772341200&end-date=1772427600&pending=1
Authorization: Basic <user:password from the access URL>
Accept: application/json
```

The accounts request needs the access password the claim returned, not the token.
Econumo appends `/accounts` to the access URL's path (a trailing `/` on the path is
dropped first) and moves the user and password into the `Authorization` header.

- `balances-only=1` asks for the account list, without transactions. It never carries
  `pending`.
- A transaction fetch sends `start-date=…&end-date=…&pending=1`.
- `start-date` and `end-date` are Unix seconds. The end is exclusive. Both are the user's
  local midnights (the start of the first day, and the start of the day after the last),
  so they rarely fall on UTC midnight. The example above is 1 March 2026 in New York:
  `1772341200` is 00:00 EST (05:00 UTC), and `1772427600` is 00:00 on 2 March. Filter booked rows by their timestamp, not by their day:
  return every booked row with `start-date <= posted < end-date`. Pending rows are "now":
  return all of them whatever the range (a pending row without a time is fine). A user can ask for at most 400
  days (the example bridge refuses spans over 500 days, and an end before the start).
- **401 or 403**: the credentials no longer work. The user reads "The saved Example
  connection is not valid. Reconnect Example with a new setup token."
- **Any other non-2xx**: "temporarily unavailable", as for the claim.
- Redirects are never followed.

The answer is JSON. Econumo reads these fields and ignores everything else:

```json
{
  "errors": ["Card 1234 is temporarily unavailable"],
  "accounts": [
    {
      "org": { "name": "Example Bank" },
      "id": "checking",
      "name": "Checking",
      "currency": "USD",
      "balance": "1520.37",
      "transactions": [
        {
          "id": "checking-20260301-1",
          "posted": 1772366400,
          "amount": "-4.50",
          "description": "Card payment",
          "payee": "Corner Coffee",
          "pending": false
        }
      ]
    }
  ]
}
```

- `posted` is Unix seconds.
- `amount` is a signed decimal string: negative is an expense, positive is income.
- `pending=1` is optional. A bridge that supports it returns not-yet-booked rows in the
  same `transactions` list with `"pending": true`: `id` required, `amount` a signed decimal
  string, optionally `transacted_at` or `posted` in Unix seconds, `payee` and
  `description`. A pending row's id may differ from the settled row's, but never return
  the same id as both pending and booked in one answer. Return the holds the bank shows now:
  after a sync whose answer has no `errors` and whose range reaches now, every hold the
  bridge no longer returns disappears, whatever its date. With an `errors` entry in the
  answer holds are only added or updated, and one not returned for 14 days is dropped.
  Econumo shows them read-only on the mapped account, keeps at most 200 per mapped bank
  account (per mapping: each Econumo mapping of an external account has its own 200), and
  never counts them in balances. Each connection's page has a "Show pending transactions"
  switch, on by default; off only hides that connection's holds (syncs keep them up to
  date). A bridge without support ignores `pending=1` and returns booked rows only. Plain
  SimpleFIN is never asked.
- Strings in `errors` are listed with the sync's run in Import history.
- A booked transaction Econumo cannot read is recorded as a failed row in the run; an
  unreadable pending row is dropped silently (its booked row will come).

### Rules a bridge must follow

- **The token** is at least 32 characters, all from `A-Z a-z 0-9 . _ ~ -`. These
  characters never need escaping in a URL, so the token is one path segment and reaches
  the bridge unchanged. The example bridge refuses to start with any other token.
- **One instance serves one person's feed.** Whoever holds its token reads that feed.
- **Account ids** never change, have no leading, trailing or repeated spaces, and are
  unique ignoring case.
- **Transaction ids** never change, have no leading or trailing spaces, and are unique
  within their account. Econumo uses them to skip rows it has already seen.
- **Every transaction is inside the requested dates.**
- **Every response is under 16 MiB.**
- **No secrets** in any response or error text, other than the access URL in the claim
  answer.

### How this differs from full SimpleFIN

- Only the two requests above. Nothing else of the SimpleFIN server specification is used.
- The claim can be repeated. In SimpleFIN a setup token works once.
- `http://` is allowed for a bridge, because the operator chose its address. SimpleFIN
  itself must be `https://`.

### What the user pastes

Econumo accepts two forms:

- **The bare token**, the value of `BRIDGE_TOKEN` in the example bridge. Econumo claims it
  at `<origin>/claim/<token>`. This is the usual form.
- **A standard SimpleFIN setup token**: the claim URL encoded in Base64, which other
  SimpleFIN apps expect. Econumo uses it when the URL is on the bridge's configured origin
  and has no user or fragment, and rejects it otherwise without sending anything:

  ```sh
  printf '%s' "https://bridge.example.net/claim/$BRIDGE_TOKEN" | base64
  ```

A pasted value counts as a setup token only when it decodes from Base64 to an absolute
URL. Anything else, including a long hex token that is also valid Base64, is a bare token.

## Maintenance commands

Three CLI commands work on stored connections, for every user at once. They take bridge
names as written in the setting and derive the id the same way. They never talk to a
bridge. `bridge:list` only reads, so it works on a running server:
`docker compose exec econumo /app/econumo bridge:list`.

For `bridge:rename` and `bridge:delete`, stop the server first and start it afterwards:

```sh
# rename: run the command, then change the name in .env
docker compose stop econumo
docker compose run --rm --entrypoint /app/econumo econumo bridge:rename Monobank "Mono Bank"
# now change Monobank to "Mono Bank" in ECONUMO_IMPORT_BRIDGES in .env
docker compose up -d

# delete: remove the entry from .env, then run the command
docker compose stop econumo
# now remove "Old Bank" from ECONUMO_IMPORT_BRIDGES in .env
docker compose run --rm --entrypoint /app/econumo econumo bridge:delete "Old Bank"
docker compose up -d
```

Use `run`, not `exec`: `run` starts a fresh container that reads the edited `.env`, while
`exec` needs the server running and would see its old environment. The `--entrypoint` is
needed because the image's entrypoint is `serve`.

The CLI reads the setting from its own environment, not from a running server, so the
order of the steps below matters.

### bridge:list

One line per bridge in the setting or in stored connections:

```
$ econumo bridge:list
Monobank                          configured      2 connection(s)
City Bank                         configured      0 connection(s)
old-bank                          not configured  1 connection(s)
```

A bridge found only in stored connections shows its id and `not configured`. With no
bridges at all it prints `No bridges.`

### bridge:rename

`bridge:rename <old name> <new name>` moves every connection from the old id to the new
one, in one transaction, keeping mappings, import history, the seen transactions and the
stored credentials.

Order: **stop the server, run the command, change the name in `ECONUMO_IMPORT_BRIDGES`,
start the server.** The command prints it too:

```
$ econumo bridge:rename Monobank "Mono Bank"
Moved 2 connection(s) from bridge:monobank to bridge:mono-bank.
Order: stop the server, run this command, change the name in ECONUMO_IMPORT_BRIDGES, start the server.
```

It refuses an invalid new name (`"bad_name" is not a valid bridge name`), two names with
the same id (`both names have the id "city-bank": only the setting needs changing`), an
old id with no connection (`no connection uses bridge:nope`), and a new id that already
has connections (`bridge:old-bank already has connections`).

**Rename only the same bridge.** The stored credentials belong to the bridge they were
claimed from. Renaming onto a name the setting lists with a different address leaves
credentials that address rejects, and every user has to reconnect.

### bridge:delete

`bridge:delete <name> [--force]` deletes every user's connection to a bridge, with the same
effect as Disconnect in the app: mappings, waiting rows and import history go, imported
transactions stay.

Order: **stop the server, remove the entry from `ECONUMO_IMPORT_BRIDGES`, run the command,
start the server.** The command refuses a name still in the setting it reads
(`"City Bank" is still listed in ECONUMO_IMPORT_BRIDGES: remove the entry first`).

Without `--force` it only prints what it would do:

```
$ econumo bridge:delete "Old Bank"
1 connection(s) to bridge:old-bank will be deleted: mappings, queue and import history go, imported transactions stay.
Order: stop the server, remove the entry from ECONUMO_IMPORT_BRIDGES, run this command, start the server.
Run again with --force.
```

With `--force` it prints the same two lines, deletes, and ends with
`Deleted 1 connection(s).`
