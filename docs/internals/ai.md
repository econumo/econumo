# AI integration

The two kinds of AI call, the data allowlist, icons and the switches: `internal/infra/ai`.
Fuller sources: specs `2026-11-28-ai-decisions-design.md` and the ones named below. Setting:
`ECONUMO_AI_DSN` (`configuration.md`). Evals: `make ai-eval` (`testing.md`).

Two kinds of call, each with its own model (`model=` chat, `decision_model=` decisions, via
OpenRouter). **Chat** (completions): step 1 of the import job (rule suggestions and automatic
category/payee assignment), `suggest-match-text`, the CSV import wizard's
`suggest-import-columns`, `read-statement` and `import/classify-rows` (rules plus AI
category/payee for the rows of a file import; Auto-categorize also covers file imports, and the
`ai` and `ai_suggest_fill` options gate it as they gate the import job). **Decisions** (`/api/alpha/decisions`, one yes/no or pick-one answer
per question with a confidence): onboarding savings detection (one 0-1 yes/no probability per
account, threshold 0.5), icon suggestions while typing plus the onboarding/import icon review
(one choice per item over the 255-icon catalogue, described in `icons/descriptions.json`,
threshold 0.1) and the import payee pick (step 2 of the import job, one choice per row over
candidates + none, threshold 0.5; runs only with both models). System prompts are Markdown
files in the top-level `prompts/`; reply schemas live in `internal/{imports,onboarding}/prompts.go`
and `internal/transaction/suggest_columns.go`.

- **Data allowlist, every prompt**: category names and types; payee, tag, label, envelope and
  account names; currency codes; language; timezone; a transaction's type and the bank's payee text (for file imports, the row's merchant text from
  `classify-rows`, sanitized by `merchantText`: amounts, emails, dates and long digit runs removed);
  opaque per-request keys (`a1`, `c1`, `p1`); CSV column header names and browser-computed
  column types (accepted exception, decided 2026-11-27: with no header row, first-row cells may
  reach the AI when they read as neither dates nor numbers; the content check in
  `web/src/features/csvImport` catches the rest). NEVER amounts, balances, plans, dates, descriptions/memos, entity ids, user
  names or emails. **One explicit exception, statement reading** (`transaction/read-statement`,
  `internal/transaction/read_statement.go`): the WHOLE statement file (dates, amounts,
  descriptions, holder names) goes to the AI, only after the user confirms the per-file consent
  dialog, only while Import files is on, and only on `openrouter://`/`econumo://` (flag
  `AI_STATEMENTS_ENABLED`). Nothing of it is stored or logged; failures are shown, not swallowed.
- **Icons**: every new category, envelope and account starts on the placeholder
  `radio_button_unchecked` (catalogue entry 256, never an AI choice) in the API, MCP, CSV import
  and SPA. A category never gets an AI icon another non-archived category of the user shows
  (the import review assigns across items from the decision probabilities; typing suggestions
  drop taken icons via the client `exclude` plus saved categories). Envelopes (typing kind
  `envelope`) avoid only the same budget's other envelopes (client `exclude`) and may share with
  categories; accounts may share icons (top pick). Spec `2026-11-29-distinct-ai-icons-design.md`.
- **Import files switch**: the AI reading of imported files (the CSV wizard's
  `suggest-import-columns` and `read-statement`) runs only while
  `AIFactsInfo.ImportFilesAIInactive()` is false: AI active and user option `ai_import_files`
  (`update-ai-suggestions`, absent = on); off answers empty roles (`outcome=opted_out`; `read-statement` answers `statement_unavailable`).
- **Icon switch and on-create icons** (spec `2026-11-30-ai-suggest-icons-design.md`): every
  icon request (typing suggestion, import review, new items) passes ONE gate,
  `onboarding.mayAskIcons`: decision model, AI active, user option `ai_suggest_icons`
  (`update-ai-suggestions`, absent = on). A category, account or envelope created on the
  placeholder from any client calls its feature's `CreatedIcons` port inside the create's
  transaction; `server.CreatedIcons` defers through `TxManager.AfterCommit` to
  `AssignCreatedIcons` (one background request per transaction, owner and kind; the category
  or account owner, the budget owner for envelopes), which writes only over the placeholder.
  What a CSV import creates for the importer is skipped there (`transaction.ImportingUser`): the
  import's own review covers it.
- **No fallback between kinds**: a decision call needs `decision_model`; without it savings,
  icon suggestions and the import payee pick among candidates are off (a chat-only DSN, or a
  deprecated scheme, loses them, while exact payee matches and new payees for rows with no
  candidates still work; a decisions-only DSN keeps them and loses the chat features). OpenRouter limits 200 questions
  and 255 options per request, so an icon request carries at most 25 questions, a review at
  most 100 items, each request only its own items. The SPA flag `AI_DECISIONS_ENABLED`
  gates icon suggestion and the review refresh.
- **Embedded apps** (`apps/ask-ai`, `apps/make-ai-decision`; `embedded-apps.md` App AI):
  an official app with the `ai` permission sends its own prompt, schema, state and questions.
  These calls are OUTSIDE the data allowlist, by decision: the app already reads the user's
  data with its token and has its own backend, so the allowlist protects nothing against it;
  the consent row says amounts and descriptions may go to the provider. The allowlist keeps
  binding every prompt Econumo builds. App calls run on a separate `ai.Client` with
  `Config.NoRedirect` (no redirect followed, so a request never reaches another host) and
  use `AskStrict`: exactly one request, a schema sent as given or the call refused
  (`ErrSchemaUnsupported` with the DSN's `json` flag off, `ErrSchemaRejected` on any 400 to a
  schema-carrying request), never the shared client's sticky `noSchema` switch, a reply cut
  by the token cap or empty refused (`ErrIncompleteResponse`, `ErrEmptyResponse`). Unlike
  Econumo's own AI, a failure is answered to the app (`authserver.app_ai_failed`), not
  swallowed. The cap (4096) goes out as `max_tokens` on the OpenAI dialect: OpenRouter and
  the econumo gateway accept it, but reasoning models on api.openai.com reject it, so on an
  `openai://` DSN with such a model every app ask fails cleanly with `app_ai_failed`
  (Econumo's own features are unaffected).
- A user with the `ai` option off sends nothing; the option is re-read right before each
  provider call.
- AI never fails a request: a failure, timeout or unusable reply changes nothing and logs a
  WARN with ids and `err_type` only. Each job has its own per-user rate-limit scope.
- Icons are kept only from the shared catalogue `icons/icons.json` and applied with a
  conditional update, so an icon the user picked is never repainted.
