# AI icon assignment: its own switch, assigned by the server on create

Date: 2026-11-30. Status: approved (Dmitry, 2026-11-30). Stacked on PR #501
(`feature/ai-import-suggestion-settings`). Builds on
`2026-11-29-distinct-ai-icons-design.md` (#524) and `2026-11-28-ai-decisions-design.md`.

## Intent

Icons for categories, accounts and envelopes are suggested by the AI today, but only where the
SPA asks (the three dialogs while typing, onboarding, the CSV import wizard) and the server's
post-import review. Items created any other way, notably through MCP (`create_category`,
`create_account`, `create_envelope`), keep the empty-ring placeholder forever. Dmitry wants:

1. a separate AI option for icons, so a user can keep the other AI features and turn icons off;
2. the server, not each client, to decide that a new item gets an AI icon, so every client gets
   the same behaviour; with the option off, new items keep the placeholder.

## Decisions (Dmitry, 2026-11-30)

1. New switch **"Suggest icons"** under "Use AI features" (AI settings dialog), with its own
   info button like the other switches. On by default (absent = on), user option
   `ai_suggest_icons` (`"1"`/`"0"`).
2. **Server assigns on create**: when a category, account or envelope is created with the
   placeholder icon (`radio_button_unchecked`, or no icon where the API allows that), from any
   client (REST/SPA, MCP, CSV import), the server picks an icon in the background after the
   create commits, and writes it only while the item still has the placeholder (conditional
   update), so an icon the user picked meanwhile is never overwritten.
3. **Dialogs keep the live preview (option a)**: the three dialogs still ask `suggest-icon`
   while the user types and send the shown icon with Save. The server only fills in when Save
   still carries the placeholder (e.g. the preview had not arrived).
4. **Off = placeholder**: with "Suggest icons" off (or "Use AI features" off, or readonly, or no
   decision model), nothing is asked anywhere: the dialogs show no preview, the server assigns
   nothing on create, and the onboarding / CSV-import icon reviews are skipped (*my call*: the
   switch governs all icon AI, which is what its info text will promise).
5. A separate PR stacked on #501.

## How

- **Settings**: `ai_suggest_icons` option (model getter/setter like `ai_suggest_rules`),
  included in `update-ai-suggestions` (body gains optional-in-practice-required
  `suggestIcons`; keep the request strict like the other two fields — all three required) or a
  sibling route if cleaner (*builder's call*, keep the read-only allowlist entry). SPA:
  `userAiSuggestIcons(user)`; the switch in AiDialog as a third row under its own small heading
  or the same group renamed (*builder's call* on layout, keep it short); info text listing
  exactly what icon requests send (item names, a category's type / an account's currency,
  language, time zone; never amounts etc.), sourced from the prompt builders.
- **Gating**: one server predicate (owner AI active AND `ai_suggest_icons` on AND a decider is
  configured) used by `suggest-icon`, the onboarding review and the CSV-import review, and the
  new on-create assignment. The SPA's `useIconSuggestion` also reads the option so it asks
  nothing when off.
- **On-create assignment**: category (`internal/category`), account (`internal/account`) and
  envelope (`internal/budget`) create paths call a small port after commit (features never
  import features: each declares e.g. `NewItemIcons interface { Created(ctx, ownerID, kind, id) }`
  and `internal/server` wires it to onboarding's icon service). The job runs in the background
  (onboarding job pattern: goroutine, fresh context, timeout, panic recovery, injectable runner
  for tests), re-checks the gate, asks one decision with the same exclusions as
  `suggest-icon` (#524: icons in use by the owner's categories, or by the budget's envelopes;
  accounts may share), applies the threshold, and writes with a conditional update "set icon =
  X where id = ? and icon = placeholder". Categories and accounts reuse the review's
  conditional update; envelopes get one if missing. A write bumps whatever revision/cache the
  normal icon update bumps. Per-user rate limit: reuse `RateScopeSuggestIcon`'s scope or a
  sibling scope; over the limit = no icon. Failures log a WARN with ids and `err_type` only.
- **Clients**: after creating an item the SPA refetches the list a little later (15 s, like the
  import suggestion refresh) only when the created item still has the placeholder and AI icons
  are on, so a server-filled icon appears without a reload. MCP needs nothing.
- **Data allowlist**: unchanged (same prompt as `suggest-icon`). Guard tests stay.

## Non-goals

No change to the icon catalogue, thresholds or the distinctness rules of #524. No icons for
payees, tags or labels. No repainting of existing items outside the existing reviews.

## Tests / docs

Server tests with a recording decider: on-create from REST and MCP assigns; a user-picked icon
is not overwritten (conditional update); switch off / AI off / readonly / no decider assign
nothing; exclusions respected; envelopes per budget. SPA: switch + info, preview off when the
option is off, delayed refetch. apiparity/mcpparity goldens if response shapes change (they
should not, except the user options). Regression plan items; CLAUDE.md AI-integration bullet;
i18n in all 11 catalogues.

## Addendum: "Analyze import files" switch (Dmitry, 2026-11-30)

"Add a feature flag for import analysis (we analyze the 1st line of csv) and in the future we will
read pdfs."

- A fifth switch, "Analyze import files", LAST in the AI settings dialog (after Suggest icons), no
  heading, on by default, disabled offline, its own info button opening the same modal. User
  option `ai_import_files` (`"1"`/`"0"`, absent = on), saved through `update-ai-suggestions` with
  a fourth required field `importFiles`; the read-only allowlist entry stays.
- Gate: the CSV wizard's column detection (`suggest-import-columns`) asks the AI only while AI is
  active (opted in, full access), `ai_import_files` is on and a chat model is configured; off, it
  answers its existing empty roles with `outcome=opted_out` and the wizard maps by hand, as with
  AI off. The server is the source of truth; the SPA also skips the request. The predicate is
  named for import files, not CSV (`AIFactsInfo.ImportFilesAIInactive`), so PDF reading can use
  it.
- Info text follows the prompt payload (`askColumns`): the file's first row (its column names,
  or the text cells of the first transaction when the file has none), each column's kind of
  values (date, number, text, empty) and whether its numbers include negatives, and the
  language. Never the other rows, amounts, balances, the user's name or email.
- Metrics: `USER_AI_SUGGESTIONS_UPDATE` gains `importFiles`, `USER_AI_INFO_OPEN` the feature
  `import_files`.
