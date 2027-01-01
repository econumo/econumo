<p align="center">
    <picture>
        <img src="https://github.com/econumo/.github/raw/master/profile/econumo.png" width="194">
    </picture>
</p>

<p align="center">
    A getting started guide to self-hosting <a href="https://econumo.com/docs/edition" target="_blank">Econumo</a> — a personal finance & budgeting app
</p>

---

Econumo ships as a single, self-contained Go binary in a distroless Docker image.
It serves both the API and the web app, runs database migrations automatically on
boot, and works with SQLite (default) or PostgreSQL.

<p align="center">
    <img src="docs/screenshots/budget.png" alt="Econumo budget — income, savings and expenses for the month with planned, actual and available amounts" width="800">
</p>

> [!IMPORTANT]
> The Docker image is now published to the **GitHub Container Registry**:
> `ghcr.io/econumo/econumo`. The old Docker Hub image (`econumo/econumo-ce`)
> belongs to v0.x and is no longer updated — update your `docker-compose.yml`
> or pull references accordingly.

### Quick start

You'll need [Docker](https://docs.docker.com/engine/install/) with
[Compose](https://docs.docker.com/compose/install/). The app itself is
lightweight — it consumes up to 10 MB of RAM.

```console
$ git clone --single-branch https://github.com/econumo/econumo
$ cd econumo
$ cp .env.example .env
$ docker compose pull && docker compose up -d
```

Then visit `http://localhost:8181` and create the first user.

> [!NOTE]
> To build the image from source instead of pulling, run
> `docker compose up -d --build` (the `Dockerfile` is in
> [`deployment/docker/`](deployment/docker/Dockerfile)). Health is reported
> at `/health`: `200`, or `503` when the database is unavailable.

### Configuration

Everything is configured through environment variables in `.env`.
[`.env.example`](.env.example) holds the settings most setups need (database,
port, registration, currencies, update check, bank sync, single sign-on), and the
defaults work out of the box: SQLite storage and registration enabled.
[`docs/full.env.example`](docs/full.env.example) is the full, commented
reference for every other setting (email, sign-in options, imports, AI, rate
limits, logging, ...).

CLI commands (create users, update currency rates, …) run through the binary
inside the container, e.g.:

```console
$ docker compose exec econumo /app/econumo user:create "Name" user@example.com password
```

### Connect a bank Econumo does not support

Econumo syncs transactions through [SimpleFIN Bridge](https://bridge.simplefin.org/).
For a bank it does not cover, run a **bridge**: a small server of your own that
reads the bank and answers in the SimpleFIN protocol. List your bridges in
`.env`, and each one shows up in Settings next to SimpleFIN, with its own
account mapping and import history:

```ini
ECONUMO_IMPORT_BRIDGES=Monobank=http://localhost:8192,Citybank=http://localhost:8193
```

Start from [econumo/bridge-example](https://github.com/econumo/bridge-example)
(a template in Go), and see [docs/import-bridges.md](docs/import-bridges.md)
for the setup guide.

### Community bridges

Bridges people have written for real banks:

- None yet.

Wrote one? Make sure the
[checker](https://github.com/econumo/bridge-example#check-your-bridge) passes,
then [open an issue](https://github.com/econumo/econumo/issues/new?title=Community%20bridge%3A%20&body=Bank%20or%20service%3A%0ACountry%3A%0ARepository%3A%0A) with the bank or service, the country, and a link
to your repository, and we'll add it here.

### Run without Docker (single binary)

Prefer not to use Docker? Every release also ships self-contained Linux
binaries with the web UI embedded, runnable under systemd on a single host.
See [docs/run-without-docker.md](docs/run-without-docker.md) for the full
walkthrough.

### Localization

All translations live in [`locales/`](locales/) — one JSON catalogue per
language, shared by the backend and the web app and managed right in the
repository (no external translation platform). To contribute a language, copy
[`locales/en.json`](locales/en.json), translate the values, and open a pull
request — the test suite verifies key and placeholder parity between
catalogues automatically.

### Upgrading from v0.x (PHP)

v1.x is a full rewrite — the PHP backend became the Go binary and the Vue.js
frontend became a React app. The result: memory consumption dropped from
~200 MB to ~10 MB, the app is much faster, and the new UI is a big step up.
Your database is reused in place — accounts, passwords, and data keep
working. See the
**[migration guide](docs/migration-v0-to-v1.md)** for the step-by-step
walkthrough (backup, new image, `.env` mapping, and the gotchas).

### Next steps

Everything else — self-hosting (multi-currency, backups, CLI commands,
debugging), the API, MCP, and the user guide — lives in the
**[Econumo documentation](https://econumo.com/docs)**.

To connect Claude or Codex to your instance over MCP with a browser sign-in,
see **[docs/mcp-setup.md](docs/mcp-setup.md)**.

### Contact

- For release announcements, please check [GitHub Releases](https://github.com/econumo/econumo/releases) or [Econumo Website](https://econumo.com/tags/release/).
- For questions, issue reporting, or advice, please use [GitHub Issues](https://github.com/econumo/econumo/issues).

---
> [!NOTE]
> Econumo is funded by our `GitHub Sponsors` and `Econumo` (cloud) subscribers.
>
> If you know someone who might [find Econumo useful](https://econumo.com/), we'd appreciate if you'd let them know.
