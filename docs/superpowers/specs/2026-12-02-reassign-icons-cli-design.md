# Reassign icons from the CLI

Status: approved (Dmitry, 2026-12-01/02).

## Intent

An operator command that throws away a user's category icons and has the AI assign a fresh,
distinct set, for one user or every active user. Existing users carry duplicates and old
defaults from before distinct icons (#524) and server-side assignment (#533); this resets
them. Categories first; accounts and envelopes come later through the same command.

## Goals

- `icons:reassign --categories <email> | --all [--dry-run]`. `--categories` is required (the
  kind selector: `--accounts`, `--envelopes` are added later as siblings); without a kind the
  command fails with its usage line.
- Every own category of the user, archived included, is reassigned from scratch: nothing
  counts as taken, and no two categories get the same icon.
- Overwrites icons the user picked: this command is the one deliberate exception to "never
  repaint a user's icon".

## Non-goals

- Accounts and envelopes (later, same command, new flags).
- An HTTP route or UI.
- Changing the catalogue, the threshold (0.1) or the assignment algorithm.

## Anti-goals

- Sending names to the AI for a user who turned it off.
- Two categories ending up with the same icon after a run.
- Overwriting an icon the user changed while the run was in flight.

## Approaches

1. **In-process CLI calling a new onboarding service method (chosen).** Reuses `askIcons`
   (25 questions per request), `assignIcons` (distinct greedy assignment from probabilities),
   the per-user category icon lock and the `mayAskIcons` gate. Synchronous, reports per user.
2. Reset every icon to the placeholder and let the #533 on-create filler repaint. Rejected:
   background, no report, users see empty rings meanwhile.
3. An admin HTTP route. Rejected: more surface than an operator task needs.

## Design

- **Command** in `internal/cli` (new file), registered like the other `resource:action`
  commands: `icons:reassign --categories (<email> | --all) [--dry-run]`.
  - `<email>` resolves through the normalized email, like `user:show`.
  - `--all`: every active user, one at a time; one line per user,
    `<user id>: N changed, M kept` / `skipped (AI off)` / `failed (<err_type>[, status <http status>])`, with ` after N changed, M kept` when some writes applied before the error. No emails or
    names in the output for `--all` (ids only); a single-user run may echo the email the
    operator typed.
  - `--dry-run`: asks the AI and prints `old -> new` per category, writes nothing; the
    per-user and final lines say `would change` instead of `changed`.
  - Exit code non-zero when any user failed; skipped users are not a failure.
- **Service method** on `internal/onboarding.Service`, e.g.
  `ReassignCategoryIcons(ctx, userID, dryRun) (ReassignResult, error)`:
  - Gate: `mayAskIcons` (decision model configured, AI active, "Suggest icons" on, not
    readonly). Off = skipped, no AI call; an error reading the gate is returned (the CLI counts the user
    failed), never reported as skipped.
  - Items: all `OwnCategories` (archived included), name + type, keys `c1..cN`.
  - Ask with `askIcons` outside the lock; then take the category icon lock and re-read the
    categories.
  - Assign with `assignIcons(order, answers, taken = {}, iconThreshold)`.
  - **Below threshold** (my call): an unassigned category keeps its old icon if no other
    category was just assigned that icon (and no other unassigned category already kept it);
    otherwise it gets `model.PlaceholderIcon`. A run never leaves duplicates among what it
    touched.
  - **Post-write sweep** (not in dry run): the icon lock is per process, so `serve` can assign
    concurrently and a failed write can leave a twin. After the writes the categories are
    re-read once; an icon (other than the placeholder) shown by several categories: the sweep
    repaints only categories the run decided. One that appeared or was edited since the first
    read, or whose write missed, is the user's and keeps its icon; every other member of its
    group goes to the placeholder. With no such member the first in display order stays. `Changes`
    ends with one entry per category, from the original icon to the final one.
  - Writes: the existing conditional `Categories.ReplaceIcon(from = icon read at the start,
    to)`; a category whose icon changed since is left alone and counted as kept.
  - A failed AI request, or a category left without an answer (gate read error or an unparseable
    reply inside the request): nothing is written for that user (unlike the review, partial answers
    are not applied: a partial set cannot be made distinct against the unanswered rest).
- **Data allowlist**: the same prompt as the import review (category names and types,
  language, timezone). Guard tests stay unchanged.
- **Logging**: per user, ids and `err_type` only.

## Tests

Recording decider: full reassignment overwrites picked icons; result has no duplicates;
archived categories included; below-threshold keep/placeholder rule; gate off = skipped with
no call; mid-run user edit wins; dry-run writes nothing; AI failure writes nothing. CLI:
argument parsing (`--categories` required, email vs `--all` exclusive), exit code.

## Docs

CLAUDE.md CLI list gains `icons:reassign`. No user-observable app behavior changes beyond the
icons themselves, so no regression-plan item.

## Left to the builder

Exact result type and output formatting; whether `--all` pauses between users (decision
requests are cheap; add a small delay only if the provider rate-limits).
