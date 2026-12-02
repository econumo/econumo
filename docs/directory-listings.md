# Directory listings

Where Econumo is listed, how each listing was submitted, and paste-ready copy for
the ones that need a person to submit them. Claude's connector directory has its own
checklist in `mcp-directory-submission.md`.

## Status (2026-11-30)

| Directory | Route | Status |
| --- | --- | --- |
| SimpleFIN ecosystem | PR to `simplefin/simplefin.github.com` | PR #60 open |
| awesome-selfhosted | YAML in `awesome-selfhosted-data` | Already listed (`software/econumo.yml`) |
| Official MCP Registry | `.github/workflows/publish-mcp-registry.yml` (GitHub OIDC) | Run the workflow by hand |
| PulseMCP | Imports from the MCP Registry | Submissions paused; picks up the Registry listing |
| Glama | "Add Server" on glama.ai/mcp/servers | Needs a login |
| mcp.so | Form at mcp.so/submit?type=remote-server | Paid only ($39) |
| Smithery | None | Shut down Oct 2026; skip |
| Claude connector directory | claude.ai/directory/manage | See `mcp-directory-submission.md` |
| AlternativeTo | Web form, account needed | Needs a person |
| SaaSHub | saashub.com/services/submit, account needed | Submitted 2026-12-01: https://www.saashub.com/econumo |
| OpenAlternative | openalternative.co/submit, sign-in needed | Needs a person |
| selfh.st/apps | Form at selfh.st/submit | Needs a person |

awesome-selfhosted bans machine-written contributions, so its listing is refreshed
only by hand. Doing it by script risks the existing entry.

## Facts every form asks for

- **Name**: Econumo
- **Website**: https://econumo.com
- **Cloud**: https://app.econumo.com ($19.99 a year per user)
- **Demo**: https://demo.econumo.com
- **Source**: https://github.com/econumo/econumo (MIT, Go + React)
- **Self-hosting**: https://econumo.com/docs/self-hosting/installation/ (Docker
  image `ghcr.io/econumo/econumo`, or a single Linux binary; SQLite or PostgreSQL)
- **Logo**: three coins, source `econumo/design/logo.psd`. Square icon:
  https://econumo.com/econumo-logo.png
- **Screenshot**: `docs/screenshots/budget.png`
- **Platforms**: Web (installable PWA on iPhone, Android and desktop), self-hosted
- **Categories**: Personal finance, Budgeting, Money management, Self-hosted
- **Alternative to**: YNAB, Monarch Money, Actual Budget, Honeydue, Spendee
  (also Firefly III, Copilot Money, Goodbudget)

## Copy

**Tagline (60):** Multi-currency budgeting for individuals and families.

**Short description (≤160):** Open-source budgeting app for individuals and families,
with multi-currency accounts, shared budgets and bank sync. Use the cloud or self-host it.

**Long description:**

> Econumo is a budgeting app for people who manage money alone or with a partner. Every
> account keeps its own currency, and the budget converts everything into one currency
> at the rates of that month, so you can plan across currencies.
>
> Plan each month with envelopes and category limits, see what is still available, and
> track savings separately from everyday spending. Share accounts and budgets with a
> partner, each with their own login and access level.
>
> Bring transactions in through SimpleFIN bank sync, Apple Pay taps from Apple Wallet,
> or CSV import, and let import rules classify them. Recurring transactions, debts,
> net-worth reports, offline entry and a PIN app lock are included. Claude and other AI
> assistants can connect through Econumo's MCP server to log spending and read budgets.
>
> Econumo is open source under the MIT licence. Use the hosted service at
> app.econumo.com or run it yourself from one Docker image with SQLite or PostgreSQL.

**Features (tags):** multi-currency, envelope budgeting, shared budgets, family
budgeting, bank sync (SimpleFIN), CSV import, Apple Pay import, recurring
transactions, debt tracking, net worth, offline PWA, MCP server, self-hosted, open
source, Docker.

### AlternativeTo

Add the app, then use "Suggest alternative" on each of the pages for YNAB, Monarch
Money, Actual Budget, Honeydue and Spendee. Licence: Open Source (MIT). Pricing: Free
(self-hosted) + Paid (cloud). Platforms: Web, Self-Hosted, PWA. One-line reason per
page:

- **YNAB**: Envelope budgeting like YNAB, free to self-host or $19.99/year hosted, with
  several currencies in one budget.
- **Monarch Money**: Household budgeting with shared accounts and bank sync, open source
  and self-hostable.
- **Actual Budget**: Open source like Actual, with built-in multi-currency budgets and
  per-user sharing without an external OIDC provider.
- **Honeydue**: A shared budget for couples, where each partner has their own login and
  access level.
- **Spendee**: Multi-currency wallets and shared budgets, with a self-hosted option and
  your data under your control.

### SaaSHub

Website URL, categories (Personal Finance, Budgeting, Self-Hosted), and competitors:
YNAB, Monarch Money, Actual Budget, Honeydue, Spendee, Firefly III. Submissions without
competitors go to the bottom of the queue, and verifying with an address on
econumo.com speeds review.

### OpenAlternative

Sign in with GitHub, submit https://github.com/econumo/econumo, and give YNAB, Monarch
Money and Spendee as the proprietary products it replaces.

### selfh.st/apps

Name, source URL, short description, category "Finance", and Docker image
`ghcr.io/econumo/econumo`.

### Glama

Sign in, choose Add Server, and add the repository. If it offers a hosted endpoint,
use `https://app.econumo.com/mcp` (OAuth, Streamable HTTP). Claim it through GitHub.

### awesome-selfhosted refresh (submit by hand)

The current entry lists only `Docker` as a platform and describes the 2024 feature
set. Here is a refresh to submit by hand as an edit to `software/econumo.yml`:

```yaml
description: Budgeting for individuals and families with multi-currency accounts, shared budgets, bank sync and CSV import (alternative to YNAB, Monarch Money).
platforms:
  - Go
  - Docker
```
