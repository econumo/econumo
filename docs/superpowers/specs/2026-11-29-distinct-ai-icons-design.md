# Distinct AI icons and a neutral placeholder

Status: implemented 2026-11-29; amended 2026-11-29: accounts may share icons (see below).

## Why

The AI icon suggestions hand out the same icon again and again: two savings
accounts created in onboarding both get the piggy bank, and categories double
up the same way. Each decision question is asked on its own, so nothing tells
the model that "Groceries" already took the cart. The placeholder a new item
shows (`star`) also reads as "favorite", not "no icon yet".

## Goals

- The AI never gives two of the user's categories the same icon
  (accounts may share icons, see "Accounts" below) ("same" = the exact icon name;
  look-alikes such as `coffee`/`local_cafe` are fine).
- Icons the user already uses count as taken, in the onboarding/import review
  and in the suggestion while typing a new name.
- Envelopes follow the same rule (Dmitry, 2026-11-29): they get AI icon
  suggestions while typing, like categories, and never an icon already used.
- One neutral placeholder, the empty ring (`radio_button_unchecked`), for every
  new category, envelope and account until a real icon is picked. It is the
  256th catalogue icon and never one of the AI's choices.
- The 255 AI-choosable icons lean toward accounts and common categories.

## Non-goals

- Look-alike detection or icon similarity groups.
- Rewriting icons users already have (existing `star`, `credit_card`, `wallet`
  stay; stored icons are never rewritten).
- Constraining what users pick by hand: two items may share an icon if the user
  chooses so.
- Tags, labels and payees.

## Anti-goals

- A far-fetched icon just to stay unique: when an item's best free icon is
  below the existing confidence threshold (0.1), it keeps the placeholder.
- Extra AI calls or added latency: uniqueness comes from the probabilities the
  model already returns.
- Repainting an icon the user picked (the conditional `ReplaceIcon` rule stays).

## Approaches

1. **Assign from the returned probabilities (chosen).** Each decision answer
   carries `probabilities` over every option. Drop taken icons, then hand out
   icons greedily: repeatedly take the highest remaining (item, icon)
   probability, assign it, and remove that item and icon. No extra calls,
   deterministic, testable without the model.
2. Tell the model which icons are taken and ask item by item. Needs one request
   per item in sequence (a 30-category import goes from ~1 s to 10+ s).
   Rejected: slow for no better result.
3. Keep today's picks and drop duplicates after. Losers get no icon. Rejected:
   many items end up with the placeholder.

Catalogue size: Dmitry chose to rebalance the existing 255 (option B) rather
than grow the catalogue.

## Accounts (amended)

Accounts keep today's behaviour: each gets the model's own top pick, and two
accounts may share an icon (Dmitry, after the spike: three cards scored
`credit_card` at 0.82-0.98 and every other icon at 0.03 or less, so a
distinct rule left two of three cards with the placeholder). Accounts get no
taken set, no assignment and no `exclude`; everything below about the
"accounts" pool is void.

## Design

### Decision answers keep their probabilities

`ai.Answer` gains `Probabilities map[string]float64` (the `probabilities`
object of a `choice` answer, keyed by option key). Existing fields and
behaviour stay. Verified live 2026-11-28: OpenRouter's choice answers carry a
probability for every option; billing's `econumo://` gateway relays the reply
body unchanged. If an answer has no `probabilities`, its `choice` with its
`confidence` is that item's only candidate (my call).

### Assignment (onboarding/import icon review)

`reviewIcons` (`internal/onboarding/review.go`) already asks one `choice` per
item, in parts of at most 25, at most 100 items per review. After all parts
return:

- **Taken set**, per kind:
  - categories: icons of the user's own non-archived categories, income and
    expense together, the items in this review included (they show the
    placeholder, never an AI choice, so nothing is lost). Reviews
    of one user run this read, the assignment and the writes one at a time;
  - accounts: icons of the user's own non-deleted accounts, excluding the items
    in this review.
  Every icon counts, old defaults (`star`, `credit_card`, `wallet`, …)
  included: they are regular icons (Dmitry: as few exceptions as possible).
  The placeholder is never an AI choice, so it never needs excluding.
- **Candidates**: for each answered item (not refused, type `choice`), every
  (item, icon) pair with icon in the AI list, icon not taken, probability ≥
  `iconThreshold` (0.1).
  The threshold applies to `probabilities[icon]` for the top pick and the
  runners-up alike (my call; `confidence` is no longer read for icons).
- **Greedy**: sort candidates by probability descending (ties: item order in
  the review, then icon name); walk the list, assign when both the item and the
  icon are still free. Items left without an icon keep the placeholder.
- Writes go through the existing conditional `ReplaceIcon` unchanged.

Categories and accounts are separate pools (a category and an account may share
an icon).

The CSV wizard creates its new accounts itself (`create-account`) before the
import, so the import's review never sees them. Instead the wizard asks
`suggest-icon` (kind `account`, the name and currency code, no `exclude`) for
every account it is about to create, all at once, and creates each with the
answer, or the placeholder when there is none. It asks under the same gate as
every other suggestion (`AI_DECISIONS_ENABLED`, online, the user's AI option
active); a failed or late answer (bounded client-side at 10 s, beyond the
server's 8 s) is the placeholder and never fails the import (amended after
review).

### Typing suggestion

`SuggestIcon` (`internal/onboarding/suggest_icon.go`) sends the whole AI list
as the question's criteria, taken icons included (left out, the model would
renormalize over the rest and a poor fit could pass the threshold); the answer
gives the best free icon whose `probabilities[icon]` reaches `iconThreshold`,
else nothing.

- **Taken = client-sent plus server-known** (Dmitry chose A). The
  `suggest-icon` request gains an optional `exclude` field: icon names the
  client already shows for that kind, including unsaved rows in the onboarding
  Accounts/Categories steps and the user's saved categories/accounts the SPA
  has cached. The server adds the user's own saved icons for that kind (same
  taken rule as the review). `Validate()`: at most 256 entries, each a
  catalogue name; unknown names are ignored, not an error. Icon names are not user data,
  so this stays within the AI data allowlist. The apiparity golden for
  `suggest-icon` gains a scenario with `exclude`.
- **Caches** (amended after review): the server caches the model's raw answer
  (with its probabilities) keyed by user, language, kind, type, currency and
  name, NOT by the taken set, and applies the current taken set to it on every
  read: keyed by the taken set, every icon the Categories step applied made
  every row ask the AI again. The SPA's module-level `answers` cache keeps ""
  answers too, keyed by the same base key without the exclude list, and asks
  again only when the remembered icon is in the current exclude list; a ""
  answer never needs a new question because of an exclude change.
- **Applying** (`apply-suggested-icon`): holds the user's category icon
  assignment lock (the review's) and writes nothing (`applied: false`) while
  another of the user's live categories shows the icon. Out of scope: two tabs
  creating categories with the same suggested icon at once through
  `create-category` (that write has no taken check).
- **SPA callers** pass `exclude`: onboarding `AccountsStep` / `CategoriesStep`
  (icons of the other rows of the same kind), `AccountDialog` (cached
  accounts' icons), `CategoryDialog` (cached categories' icons). Envelopes are
  out of scope.

The server side needs read access to the user's categories and accounts with
their icons and archived/deleted flags: add a small port in
`internal/onboarding` wired in `internal/server` (dependency rule: features
never import features).

### Envelopes

Envelopes get no AI icon today. They now get the typing suggestion:

- `suggest-icon` accepts `kind: "envelope"` (name only; an envelope has no
  type or currency). The decision instruction describes an envelope as a group
  of budget categories (a new per-item prompt next to the category one).
- **Their own pool** (Dmitry): an envelope aggregates categories, so it may
  share an icon with a category. Envelopes only avoid each other, within one
  budget: the client's `exclude` carries the icons of the budget's other
  envelopes (`EnvelopeDialog` knows the budget; the budget's icon of an
  envelope wins over the plan's, the plan adds the income envelopes, and no
  suggestion is made until this budget's plan is loaded). The request has no budget, so
  the server adds nothing for `kind: "envelope"`; the review assignment does
  not involve envelopes.
- `EnvelopeDialog` uses the same icon-suggestion hook as `CategoryDialog`,
  with the same offline and opt-out gating, and fires the same analytics event
  (no new metric key unless the existing one is kind-specific).
- Eval: an `envelope-icons` area per language (about 12 cases: "Food",
  "Housing", "Transport", "Fun", "Kids", "Health", "Bills", "Travel", "Pets",
  "Savings goals", …) at the usual ≥ 90%.

### Placeholder: the empty ring

- Name: `radio_button_unchecked`. One constant on each side:
  `model.PlaceholderIcon` (Go) and `placeholderIcon` (`web/src/lib/icons.ts`).
- Used for every new item without a chosen icon:
  - `model.DefaultIcon` (category create without icon; API/MCP) →
    placeholder; `internal/debt/read.go` follows it;
  - `model.ImportCategoryIcon` and `model.ImportAccountIcon` (CSV import) →
    placeholder;
  - SPA defaults `defaultCategoryIcon`, `defaultEnvelopeIcon`,
    `defaultAccountIcon` and the onboarding steps → placeholder.
- The review's repaintable sets are the placeholder alone, for categories and
  accounts (Dmitry). An imported item still on an old default (`star`,
  `local_offer`, `category`, `wallet`) is not repainted; the `Legacy*` icon
  constants are gone.
- Catalogue: `icons/icons.json` gets `radio_button_unchecked` as entry 256, so
  the picker shows it. The AI list is the catalogue minus the placeholder
  (exactly 255); `icons.Descriptions` keeps 255 entries (no description for the
  placeholder). Tests: AI list ≤ 255 and excludes the placeholder; every AI
  icon has a description.
- Goldens (apiparity/mcpparity) that show a default icon change: regenerate and
  inspect.

### Catalogue rebalance (37 out, 37 in)

The 16 avatar icons stay (the avatar pool in `internal/user/avatar.go` must be
a subset of the catalogue). Eval fixtures that list a removed icon as an
accepted alternative drop it from their lists.

**Out (37):** `sports_volleyball`, `sports_baseball`, `sports_cricket`,
`sports_rugby`, `sports_hockey`, `sports_football`, `kitesurfing`,
`paragliding`, `snowshoeing`, `sledding`, `roller_skating`, `rowing`,
`kayaking`, `scuba_diving`, `skateboarding`, `snowboarding`, `ice_skating`,
`surfing`, `sports_motorsports`, `snowmobile`, `sentiment_neutral`,
`sentiment_dissatisfied`, `mood`, `android`, `battery_6_bar`, `mouse`, `print`,
`layers`, `tag`, `alarm`, `signpost`, `castle`, `factory`, `festival`, `mic`,
`pest_control`, `soup_kitchen`.

**In (37)**, with descriptions (all names verified in the Material Symbols
metadata, 2026-11-29):

| Icon | Description |
|---|---|
| atm | ATM: cash withdrawal, ATM fees |
| local_atm | banknote with card: cash, ATM |
| contactless | contactless symbol: tap-to-pay card |
| add_card | card with plus: new card, prepaid card |
| card_membership | membership card: store card, membership |
| request_quote | document with dollar: invoices, bills to pay |
| monetization_on | dollar coin: earnings, income, side income |
| attach_money | dollar sign: money, USD account |
| universal_currency | currency symbol: multi-currency account |
| show_chart | line chart: stocks, investments |
| pie_chart | pie chart: portfolio, budget split |
| send_money | money in flight: transfers, remittances |
| local_convenience_store | convenience store: corner shop, kiosk |
| storefront | shop front: local shops, marketplace |
| medication | pill bottle: medicine, prescriptions |
| dentistry | tooth: dentist, dental care |
| bakery_dining | croissant: bakery, pastries |
| dinner_dining | plate of pasta: dinners, eating out |
| liquor | bottle and glass: liquor store, spirits |
| work | briefcase: job, salary, work expenses |
| local_movies | film reel: cinema, movies |
| car_rental | car with key: car rental, car sharing |
| car_crash | crashed car: car insurance, accidents |
| tire_repair | tire: tires, car service |
| electrical_services | plug and wrench: electrician, electrical work |
| plumbing | pipe wrench: plumber, plumbing |
| cleaning_services | spray bottle: cleaning, housekeeping |
| kitchen | fridge: kitchen, appliances |
| family_restroom | family: family expenses, kids and parents |
| content_cut | scissors: haircut, barber, hairdresser |
| stroller | stroller: baby, toddler gear |
| tv | television: TV, cable, streaming box |
| photo_camera | camera: photography, photo prints |
| gavel | gavel: legal fees, fines, court |
| card_giftcard | gift box: gifts, presents |
| pool | swimming pool: pool, swimming |
| camping | tent: camping, outdoors |

That leaves roughly 150 of the 255 for money/accounts and everyday categories
(food, home, transport, health, kids, shopping, bills); the rest are hobbies,
sports and the avatar icons.

### Evals

- New eval area per language in `internal/onboarding/aieval_test.go`: one review
  of a realistic set (e.g. 3 savings-like accounts, 4 card accounts, categories
  "Groceries", "Supermarket", "Restaurants", "Cafe", "Coffee", "Takeout") that
  scores distinctness (no duplicate icons within each kind) and that every
  assigned icon is in the case's accepted list.
- The existing `category-icons` / `account-icons` areas keep scoring each
  item's own top pick (no assignment), so they keep measuring the model; they
  stay ≥ 90% per language (my call; the fixture set has 19 accounts that accept
  the same few icons, which uniqueness would make unscorable).
- Unit tests (no model): greedy assignment (ties, threshold, taken icons,
  placeholder never taken, separate pools), typing suggestion excludes taken
  icons, placeholder defaults on every create path, catalogue tests above.

### Docs

`docs/regression-test-plan.md`: new categories/accounts show the empty ring;
onboarding/import gives distinct icons per kind; a typed name never gets an
icon another category already uses. CLAUDE.md "AI integration": one line on the
distinct-icon rule and the placeholder.

## Left to the builder

- Exact Go shapes of the taken-icons port and the assignment function.
- Cache invalidation for the typing suggestion.
- Wording of the eval case lists.
