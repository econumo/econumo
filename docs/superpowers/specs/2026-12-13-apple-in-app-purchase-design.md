# Apple in-app purchase (desktop step 3)

Status: PARKED (2026-12-13). The owner chose to submit the `mas` app without selling (step 2, guideline 3.1.3(f)); this design is the fallback if App Review refuses that reading or the owner later wants in-app sales. Revised after design reviews 1-6; not approved for implementation.

Spans the Mac shell (`cmd/desktop`), Econumo (server + SPA) and billing (`econumo/billing`).
Builds on step 2 (`2026-12-12-desktop-cloud-mode-design.md`): the `mas` build shows Econumo Cloud
and today hides all billing (`getBillingUrl()` is empty in `mas`).

## Why

The owner wants the Mac App Store app to sell Econumo Cloud. There, digital subscriptions are
sold through Apple's in-app purchase (App Review 3.1.1); web purchasers may keep using what they
paid for (3.1.3(b)), shown neutrally.

## Owner decisions (fixed)

- Apple sells **monthly and annual** auto-renewing subscriptions, no lifetime. **Same prices as
  the web**, set in App Store Connect; the app shows StoreKit's localized price, never a constant.
- Only the `mas` channel uses Apple. `direct` and `msstore` keep the Paddle billing portal.
- In `mas`, on every storefront: no Paddle checkout, no web prices, no portal or billing-site
  links, no sale prompts. (US-storefront link-out exceptions are not used.)
- Web and lifetime subscribers keep their access in the app and see neutral status only.

## Goals

- A signed-in Cloud user in the `mas` app can subscribe, see status, restore, and reach Apple's
  subscription management (which may open outside the window), with the same Econumo access as a
  Paddle subscriber, through billing's grants and `/admin/set-access`.
- Renewals, retry, grace, expiry, refunds and reversals reach billing with the app closed; missed
  notifications are recovered. A transaction is finished only once its access is delivered (or it
  is terminally settled), so no payment is lost.

## Non-goals and anti-goals

- No Apple purchases on the web, Windows or the direct Mac build; no partner purchases, Family
  Sharing, introductory offers (Econumo's trial applies), offer codes or sale discounts on Apple;
  no consumption data sent to Apple in v1.
- Anti-goals: anything in `mas` that shows web prices, links to billing or sells through Paddle;
  double billing; sandbox purchases unlocking real accounts.

## Design

### Products and account binding

- One subscription group, two products **at the same level** (identical service):
  `com.econumo.cloud.monthly`, `com.econumo.cloud.annual` (final ids set by the owner, read from
  one place per repo). A switch either way is a crossgrade at the next renewal: billing keeps the
  current and next product (`autoRenewProductId`), grants the new period only when its transaction
  arrives, handles a cancelled switch, and ignores `isUpgraded` transactions.
- **appAccountToken**: one random UUID per Econumo user (not derived from the user id: privacy,
  stable mapping), minted by an atomic get-or-create on `apple_accounts(user_id PK,
  app_account_token UNIQUE, created_at, deleted_at)` and committed before it is returned. It is
  an identifier echoed by Apple, not a credential. No token → purchase disabled.
- **Chain ownership**: an `originalTransactionId` chain is bound to its token's owner on its
  first verified transaction.
  - **The stored binding is authoritative on every ingestion path** (confirmation, live and
    historical notifications, restore, reconciliation): a transaction belongs to its chain's bound
    owner whatever token it carries. A confirmation returns the caller's access only when that
    binding names the caller; the beneficiary never comes from the client, and another account's
    identity is never shown.
  - A different token on a bound chain is a conflict: recorded, alerted, the chain does not move
    on its own. The one exception is the support rebind below.
  - A tokenless transaction (bought outside the app) joins a bound chain. An unfamiliar tokenless
    chain is held `unbound` in the Apple tables only (no `purchases`/`subscriptions`/`grants`,
    which need a beneficiary), giving nobody access; support binds it with a billing CLI action
    (our call). A bind first reads the chain fresh from Apple (statuses + Get Transaction Info),
    then creates the financial mirrors and the grant in one transaction.
  - **Support rebind** (billing CLI, audited: operator, reason, old and new owner, time): moves a
    bound chain to an Econumo account the user chooses, after the same fresh read. The only
    exception to immutable bindings; later renewals and refunds follow the new owner, the old
    owner's access is recomputed in the same transaction. Billing then calls Set App Account
    Token so future renewals carry the new owner's token (a failure is retried; the binding wins
    meanwhile).
- **Undelivered real payments, one rule**: a real (production) payment that reaches nobody, from
  a deleted or conflicting binding, the wrong environment, or a resubscription made outside the
  app that bypassed Buy, has `canFinish` false, alerts the operator, and is never finished on
  expiry. It settles only on: proof that access was effective during the paid period (an applied
  grant carrying that period's entitlement while the period ran; a later `readonly` grant with a
  higher revision never counts), a **compensating grant** (support extends the beneficiary's
  access by the missed time, e.g. after a rebind of an already expired period), or a confirmed
  **full** refund (`revocationPercentage` 100). A partial refund leaves the unrefunded,
  undelivered portion outstanding until a compensating grant covers it. The shell implements no
  in-app refund request, so `REFUND_DECLINED` is not relied on.
  - Chain ids persist within a group, so a resubscription lands on the old chain: **before Buy**
    billing checks the binding of every chain this Apple ID has in the group (running, expired,
    revoked; step 3). Any chain bound to another or a deleted Econumo account blocks Buy with a
    neutral "contact support" message; Econumo never charges into a conflicting chain. Several
    Apple IDs for one account are refused by eligibility.

### Environments and App Review (our call)

App Review buys in the **sandbox**, through the submitted binary, against production Cloud.

- Every Apple row carries `environment` (`Production` | `Sandbox`); references and
  `webhook_events` ids are namespaced by it (`apple:<env>:<id>`). Two notification endpoints:
  `/apple/notifications/production` and `/apple/notifications/sandbox`; the endpoint's
  environment must equal the signed payload's, else it is rejected.
- Production billing accepts sandbox evidence **only** for Econumo users listed in
  `APPLE_SANDBOX_USERS` (review and test accounts). For them, access is computed from sandbox
  rows only; production Apple and Paddle purchases are refused for these accounts so the two
  never mix. Sandbox evidence never changes any other account.
- A verified sandbox transaction for a non-listed account answers the terminal outcome
  `sandbox_refused` (recorded, finished, not retried, shown as "Purchases from test accounts are
  not available"). This covers TestFlight users and a reviewer who signs up fresh.
- Sandbox for every account exists only in a billing binary compiled with the `appletest` build
  tag (then `APPLE_SANDBOX_ALL=true` enables it); the production binary has no such code path.
- **Environment preflight**: `store.info` reports the verified `AppTransaction` environment of
  the running app; `get-apple-subscription` reports `acceptedEnvironment` for the caller
  (`Sandbox` for listed accounts, `Production` otherwise; `Any` in an `appletest` billing). Buy
  is enabled only when they match. A production payment that still reaches a listed account
  (e.g. a tester on a store-installed build) is recorded without a grant and answers
  `wrong_environment`; it falls under the undelivered-payment rule above.

### Shell (`cmd/desktop`)

- StoreKit 2 in a small Swift file (static library, cgo, `@_cdecl` calls from the Objective-C
  shell), built only under a new `mas` build tag (`make desktop-mac DESKTOP_CHANNEL=mas` adds
  `-tags mas`; today the channel is only an `-X` stamp); other builds link a no-store stub.
  **First builder step:** a spike proving it links into both universal-binary slices with the 13.0
  floor and passes `DESKTOP_CHECK_SLICES` and MAS signing.
- **Process-lifetime listener**: in `mas`, at launch, before any page loads, the shell starts
  listening to `Transaction.updates` and enumerates `Transaction.unfinished`. Every transaction
  seen (updates, unfinished, purchase results, restore) goes into an in-memory map keyed by
  transaction id (a decimal string; StoreKit ids are `UInt64`), holding its JWS. The map is
  re-enumerated on each Cloud document load, on `store.unfinished`, and on app foreground.
- The shell never talks to billing or Econumo. It finishes only a transaction present in its map.
- Ops (the SPA bridge gets a per-op timeout instead of the single 5 s `TIMEOUT_MS`; long work is
  asynchronous):

| Op / event | Behaviour |
|---|---|
| `store.info` | `{available, canMakePayments, appEnvironment, groupStatus, chains}`; `appEnvironment` from the verified `AppTransaction`; `groupStatus` lists this Apple ID's verified statuses for the group (`Product.SubscriptionInfo.status`) with their transactions `{id, jws}`; `chains` lists every `originalTransactionId` the Apple ID has in the group from `Transaction.all` (expired and revoked included), each with its latest transaction JWS. An older shell refuses the unknown op → store unsupported. |
| `store.products {ids}` | Per product: `{id, displayName, displayPrice, period, available}`; a missing product is unavailable, the rest still work. Request timeout 30 s (our call). |
| `store.purchase {productId, appAccountToken}` | Answers `{opId}` at once; later event `store.purchaseResult {opId, outcome: purchased\|pending\|cancelled\|failed, transaction?: {id, jws}}`. |
| `store.unfinished` | `{transactions: [{id, jws}]}` from the map (the drain). |
| `store.finish {transactionId}` | Finishes it and drops it from the map; refused for an unknown id. |
| `store.restore` | Answers `{opId}`; runs `AppStore.sync()`, then `Transaction.currentEntitlements` + unfinished; event `store.restoreResult {opId, transactions, error?}`. |
| `store.manage` | Opens `https://apps.apple.com/account/subscriptions` in the browser (baseline); the native sheet only where the SDK offers an AppKit variant. |
| event `store.changed` | A new transaction entered the map; the page drains. |

- Gates for all `store.*`: `mas` build, Cloud location pinned, main frame, exact Cloud origin,
  current doc and generation (as the sign-in ops). Events for a document that is gone are
  dropped, but the transaction stays in the map, so the next document drains it. Local mode never
  receives them; they wait for Cloud.
- **Account changes without a new document** are checked server-side: billing credits the chain's bound
  owner whoever drains the transaction (`wrong_account` for anyone else). The SPA drops in-flight
  purchase state on sign-in/sign-out, like the transaction store's epoch.

### Purchase protocol (SPA, `mas` Cloud only)

1. **Load**: `GET /api/v1/user/get-apple-subscription` → `{appAccountToken, products:
   [{id, period}], eligibility, acceptedEnvironment, apple, manageUrl}` where
   `acceptedEnvironment` is `Production` | `Sandbox` | `Any` (see Environments), and `eligibility` is `eligible` |
   `apple_active` | `managed_elsewhere` (Paddle or a partner pays) | `lifetime` | `unavailable`,
   and `apple` is `{state, productId, nextProductId, expiresAt, autoRenew, inGrace, inRetry}` or
   null. Never contains web prices or links.
2. **Readiness drain**: once the user is authenticated and the screen or app shell mounts, the
   SPA calls `store.unfinished` and confirms each transaction (step 5). Repeated after sign-in,
   reconnection (`useOnline` back), `store.changed`, and window focus.
3. **Pre-purchase check**: `store.info`, then `POST /api/v1/user/check-apple-chains {chains}`
   (signed JWS only; billing verifies them and answers per chain `mine` | `free` (unknown or
   unbound) | `conflict` (bound to another or a deleted account), never naming the owner). Any
   `conflict` → no Buy, neutral support message. If `groupStatus` shows a subscription that is
   subscribed, in retry or in grace, the SPA confirms its transaction (step 5) and offers no Buy.
   Prices come from `store.products`. Buy is enabled only with `eligible`, `canMakePayments`,
   `appEnvironment` = `acceptedEnvironment`, no `conflict`, the product available, no running
   group status, and online.
4. **Buy**: the SPA refetches `get-apple-subscription` (no cache) and proceeds only if still
   `eligible`, then `store.purchase`. `cancelled` → nothing. `pending` (Ask to Buy, SCA) → a
   non-blocking note "Waiting for approval; access starts once it is approved". Nothing is
   disabled (a declined request sends no event); the listener keeps running and an approval
   arrives through `Transaction.updates` → `store.changed` → drain. `purchased` → step 5.
5. **Confirm**: `POST /api/v1/user/confirm-apple-purchase {signedTransaction}` → billing
   `POST /api/v1/econumo/apple/confirm-transaction` → `{outcome, canFinish}`. The call is
   idempotent and is also the delivery poll. **`canFinish` is computed by billing for this
   transaction and is the only finish signal**: the SPA calls `store.finish` iff it is true.
   It is true when the transaction's effect is delivered (Econumo applied a grant with a sequence
   ≥ the transaction's delivery revision, see Delivery), or when it is settled with nothing owed
   (no real payment, refunded, or entitlement wholly past after having been delivered). An
   undelivered real payment is never finished on its own (see the rule above).

| Outcome | Meaning | `canFinish` | SPA |
|---|---|---|---|
| `applied` / `already_delivered` | delivered to the caller | true | refetch user + billing access |
| `pending_activation` | recorded, not yet authoritative or not yet delivered | false | "Activating…"; re-confirm with backoff and on every drain |
| `wrong_account` | the binding names another (live or deleted) Econumo account | true once delivered to that owner, else false | neutral "belongs to another account"; support |
| `unbound` | tokenless, unknown chain (held) | false | "Contact support"; not re-sent in this process |
| `revoked` / `expired` | refunded or revoked; or entitlement wholly past (per Apple) | true if refunded/revoked or delivered before expiry, else false (undelivered rule) | show state |
| `sandbox_refused` | sandbox payment for a non-listed account (no real money) | true once recorded | test-account message |
| `wrong_environment` | real payment for a listed account | false until refunded or rebound and delivered | support message; alert |
| `invalid` | fails verification | false (redelivered next launch) | error; not re-sent in this process; alerted |
| `retryable_error` | billing or Econumo unavailable | false | backoff (our call: 5 s → 5 min) |

6. **Restore**: `store.restore`, then confirm every returned transaction. An empty result does not
   prove there is no subscription (refunded/revoked items vanish from `currentEntitlements`); the
   screen says so and points to Manage.
7. **Manage**: `store.manage`; state is refetched when the window regains focus.

### Billing (`econumo/billing`)

#### Verification profile

Every JWS (client transaction, notification, and each embedded transaction and renewal-info JWS,
each verified independently) must pass the shared checks below. The Apple-specific details (which
payloads carry `bundleId`/`appAppleId`, validity time, revocation policy, chain length) are
confirmed against Apple's reference verifier at build; the Go implementation is tested against it
on recorded fixtures.

| Check | Rule |
|---|---|
| Signature | `alg` = ES256 only; signature by the leaf's key. |
| Chain | `x5c` leaf → intermediate → root; root must equal an embedded Apple root (G3; list rotatable by release, never by env). Validity checked at the payload's `signedDate`. Revocation: no OCSP in v1 (our call). |
| Extensions | leaf has OID `1.2.840.113635.100.6.11.1`; intermediate has `1.2.840.113635.100.6.2.1`. |
| Test roots | accepted only by a test build tag; impossible to enable by configuration. |
| Size | body ≤ 64 KiB; at most 3 certificates; bounded work. |

Then one validator per payload kind:

| Payload | Content rules |
|---|---|
| Transaction | `bundleId` = `com.econumo.desktop.mas`; environment allowed (see Environments); `productId` in the allowlist; `subscriptionGroupIdentifier` = configured group; `type` = `Auto-Renewable Subscription`; `inAppOwnershipType` = `PURCHASED`; ids present; `purchaseDate` ≤ `expiresDate`. |
| Renewal info | environment allowed; `originalTransactionId` present; `autoRenewProductId` in the allowlist. No bundle id (it has none). |
| Notification | `data.bundleId` and, for Production, `data.appAppleId` = configured; `data.environment` = the endpoint's. Embedded transaction and renewal info pass their own validators and must share the notification's environment and one `originalTransactionId`. `summary` notifications (`RENEWAL_EXTENSION`/`SUMMARY`) carry no chain: validated on bundle, app id and environment only. |

#### Data

New billing tables besides `apple_accounts` (names left to the builder):

- `apple_subscriptions(PK (environment, original_transaction_id), beneficiary_user_id NULL =
  unbound, product_id, next_product_id, auto_renew, grace_expires_at, in_retry,
  expiration_reason, renewal_signed_at, last_reconciled_at)`; `expires_at` is derived from its
  periods, never stored separately.
- `apple_periods(id uuid PK, environment, original_transaction_id, web_order_line_item_id NULL
  UNIQUE per chain, product_id, purchase_date, expires_at, price_milli, currency, is_upgraded,
  revocation_date, revocation_reason, revocation_type, revocation_percentage, state_signed_at,
  purchase_id NULL, delivered_at NULL, compensated_by NULL)`. `delivered_at` records proof that
  the period's entitlement was effective in Econumo while the period ran.
- `apple_transactions(PK (environment, transaction_id), original_transaction_id, period_id NULL,
  resolved, delivery_rev NULL)`: every transaction id seen (original, renewal, restore aliases).
  Refunds, revocations and reversals under any alias apply to its period.
- **Alias matching**: a transaction with `webOrderLineItemId` maps to that period. One without it
  stays `resolved = false` (no period, out of entitlement) until Get Transaction History for the
  chain places it: same `webOrderLineItemId` in history, else the period with identical product,
  `purchaseDate` and `expiresDate`. When a `webOrderLineItemId` later arrives for a period created
  without one, it is filled in; if another period already carries it, the two merge in one
  transaction: aliases repointed, revocation and freshness take the newer evidence, the
  duplicate's `grants.purchase_id` and `subscriptions.purchase_id` references repointed to the
  kept purchase, then the duplicate purchase removed.

Money: Apple's price stays in milliunits with its ISO 4217 currency. `purchases.amount_cents`
(minor units) = `price_milli × 10^exponent / 1000`, rounded, using the currency's exponent (¥300
→ 300; $9.99 → 999). Apple warns these prices are not for revenue reconciliation; they serve
display and analytics only, and revenue comes from App Store Connect reports.

Each bound period gets one `purchases` row (`provider=apple`, `kind=subscription`,
`provider_checkout_id` = `provider_payment_id` = `apple:<period id>` (stable across merges),
`subscription_id` = `apple:<env>:<originalTransactionId>`, `period_end` = `expires_at`), and each
bound chain one `subscriptions` row, so revenue, grants and the portal keep one shape. A restore
alias adds an `apple_transactions` row only (no second purchase).

#### Ingestion

One Apple-specific function used by client confirmation, notifications, restore, binding and
reconciliation. In one DB transaction, under the existing beneficiary lock (when bound) and a
per-chain advisory lock: upsert chain, period and alias; for a bound chain create the period's
purchase and the chain's subscription rows if new, recompute the beneficiary's access, queue a
grant. Idempotent by `(environment, transactionId)`. Never goes through the Paddle
completed-event path (no checkout lookup, no unknown-reference outcome, no `fallbackPeriod`).

**Freshness**: renewal state (auto-renew, next product, retry, grace, expiration reason) is
**replaced as a whole**, cleared fields included, by every accepted renewal-info JWS signed after
`renewal_signed_at`; a notification without renewal info leaves it alone, and a gap (an event
implying a change its payload does not carry) marks the chain for reconciliation. A period's
state (dates, upgrade, revocation) moves only with transaction evidence signed after its
`state_signed_at`. So a late refund still applies, an older purchase never clears a newer
revocation, a refund arriving first creates the period revoked, and reinstatement needs newer
evidence.

**Authority**: nothing grants or extends access on a signed snapshot alone. Every piece of
evidence that would (client transaction, any notification of a granting kind, history item,
support bind or rebind, restore) is stored as unresolved and triggers a fresh Apple read for its chain (Get
All Subscription Statuses, plus Get Transaction Info for the transaction); only that read's
result enters entitlement. Apple redelivers notifications with their original `signedDate`, so a
retried `SUBSCRIBED` is never trusted. Evidence that only removes or narrows access (`REFUND`,
`REVOKE`, `EXPIRED`, `GRACE_PERIOD_EXPIRED`, auto-renew off) applies at once and is also
followed by a read. With Apple's API down, granting evidence stays unresolved
(`pending_activation`) until the reconciler reads it. Volume is low, so the extra calls are
cheap.

**Delivery**: each recompute stamps its grant with the beneficiary's delivery revision, which
increases on every recompute. A transaction's `delivery_rev` is set by the recompute in which its
resolved state first enters entitlement computation, and moved forward again whenever
authoritative evidence reinstates or extends its entitlement (refund reversal, renewal
extension, rebind); duplicate polls and ingestion alone never change it. It is delivered once
Econumo applied a grant with a revision ≥ that value **that includes the transaction's
entitlement** (the grant's `until` covers the period, or it is a lifetime), while the period was
current; a superseded grant, or a later grant that no longer includes it (e.g. `readonly` after
expiry), never counts. Budgets (our call): 3 s per Apple API call,
then up to 3 s for the inline grant, else `pending_activation` and the worker; Econumo's confirm
client timeout is 10 s (get-access keeps 3 s). Econumo's confirm handler opens no DB transaction
and takes no user-row lock while waiting (the idempotency key is recorded after the response,
`idempotency.go`), so billing's nested `set-access` cannot deadlock. The worker recomputes access
before each retry for a beneficiary with Apple evidence, so an obsolete grant cannot undo a later
refund; grants exhausting its 10 attempts alert and are re-queued.

#### Access (provider-aware)

`accessFor` keeps Paddle's rules unchanged; its purchase-row loop **skips `provider=apple`**
(those rows are a revenue/grant mirror, never entitlement evidence). Apple adds one candidate per
chain, computed only from `apple_*`. Lifetime still wins; otherwise the latest `until` across
Paddle and Apple candidates; `RenewsAt` from whichever chain still renews. When a beneficiary
with Apple evidence has no candidate left (expired, refunded, revoked), billing queues an explicit
`readonly` grant instead of nothing (today `queueAccess` queues nothing when `Access` returns no
grant). Apple never gets `SubscriptionGrace` (7 days) or any padding: Apple renews before
expiry and the hourly reconciler reads every chain near its expiry.

**Lifetime provenance (persisted in Econumo)**: Econumo stores `access_source` (`billing` |
`local`) with the access columns, written under the user row lock in the same update.
`/admin/set-access` takes `source: "billing"` (billing always sends it, both providers); CLI
`user:set-access` and other local grants write `local`; the deletion re-grant writes the source
stored in the deletion record. Econumo downgrades a lifetime (`full` without `until`) only when
its stored source is `billing`; a billing grant that would downgrade a `local` lifetime is
answered `kept: "lifetime"` and counts as delivered. A refunded Paddle lifetime (source
`billing`) is downgraded as today.

- **Backfill** (one-time migration command step fed by billing's settled lifetime purchases:
  status paid or refunded, never abandoned checkouts): a lifetime is `billing` when such a
  purchase exists, and billing's normal recompute then downgrades the refunded ones; it is
  `local` when no settled purchase exists, or when an Econumo local grant (users audit /
  CLI log) is newer than the last refund.
- **Re-grant refund routing**: the lifetime re-grant already records old → new user
  (`deletion_regrant.go`, `fromUserId`). Econumo exposes these on the admin listener
  (`/admin/lifetime-regrants?since=…`, same cursor rules as `/admin/deleted-users`); billing
  stores the redirect and resolves a purchase's beneficiary through it, so a later refund of the
  old id's lifetime downgrades the current beneficiary.

| Apple chain state | `until` pushed | renewing |
|---|---|---|
| active, auto-renew on, not in retry | `expiresDate` | yes, `RenewsAt` = `expiresDate` |
| active, auto-renew off | `expiresDate` | no (`EndsAt` = `expiresDate`) |
| billing retry, no grace | `expiresDate` (already past → readonly) | no, payment failed |
| billing retry, in Billing Grace Period | signed `gracePeriodExpiresDate` | no, payment failed |
| expired | excluded (explicit `readonly` if nothing else remains) | no |
| period refunded / revoked | that period excluded; chain recomputed | — |
| `isUpgraded` period | excluded | — |

Billing Grace Period: **16 days** for both products (our call; long enough for card fixes, short
of 28). The "access ending" warning for renewing Apple users is suppressed by `renewing` in
billing access (as for Paddle), not by padding `until`. Billing access is not persisted, so while
it is unavailable or offline `renewing` is false; in `mas` (our call) the trial-ending banner
waits for `billingSettled` with an answer and is never shown on an unavailable one.

#### Notifications (V2)

Acknowledged with 200 only after durable processing; a storage error answers 5xx so Apple
retries. Dedup by `apple:<env>:<notificationUUID>` in `webhook_events`. Variants billing does not
act on (unknown types or subtypes, `summary`, `appData`-only ones such as `RESCIND_CONSENT`)
are validated (signature, bundle, app id, environment), recorded, counted and acknowledged
without any state change.

| Type (subtype) | Behaviour |
|---|---|
| `SUBSCRIBED` (`INITIAL_BUY`, `RESUBSCRIBE`) | fresh read, then ingest; bind chain if token known (else `unbound`) |
| `DID_RENEW` (incl. `BILLING_RECOVERY`) | fresh read, then new period; clear retry and grace |
| `DID_CHANGE_RENEWAL_STATUS` | auto-renew on/off; paid access unchanged |
| `DID_CHANGE_RENEWAL_PREF` | set/clear `next_product_id` (crossgrade at renewal) |
| `DID_FAIL_TO_RENEW` (with/without `GRACE_PERIOD`) | `in_retry`; `grace_expires_at` from renewal info |
| `GRACE_PERIOD_EXPIRED` | clear grace; retry may continue |
| `EXPIRED` (all subtypes) | chain expired; store reason |
| `REFUND` | revoke that transaction; recompute |
| `REFUND_REVERSED` | reinstate that transaction; recompute |
| `REVOKE` | revoke (unexpected without Family Sharing; alert) |
| `RENEWAL_EXTENDED` | ingest the extended period |
| `RENEWAL_EXTENSION` (`SUMMARY`) | aggregate, no chain: record; mark every live chain for reconciliation (unexpected: billing requests no extensions) |
| `REFUND_DECLINED`, `PRICE_INCREASE`, `OFFER_REDEEMED`, `TEST` | record only |
| `CONSUMPTION_REQUEST` | record only; no consumption data sent in v1 |

#### Recovery and reconciliation (App Store Server API, v1)

Uses an In-App Purchase key (issuer id, key id, private key file; env `APPLE_IAP_*`).

- **Notification history**: hourly (our call) and at boot, Get Notification History from the last
  watermark minus 1 h overlap, per environment in use, following every `paginationToken`; items
  follow the Authority rule like live ones. The watermark advances only after every page
  succeeded.
- **Reconciliation**: hourly, Get All Subscription Statuses for chains whose expiry is within
  ±48 h of now, in retry or grace, marked after an API failure, holding unresolved evidence (Get
  Transaction Info), or with an undelivered grant; daily for every live chain not read in 7 days.
  Get Transaction History when a status read shows transactions billing does not know.
- **Throttling**: one client per environment with a token bucket below Apple's published
  limits (our call), honouring 429 `Retry-After`; reconciliation yields to confirmations.
- Runbook entry: after an outage, run history recovery for the outage window; alerts for API
  auth failures, verification failures, unknown types, conflicts, unbound chains, and dead grants.

#### Eligibility and double billing

- One shared `Eligibility(beneficiary)` in billing for both flows, using provider-aware
  subscription reads (the in-memory subscription keeps its provider). Not eligible for an Apple
  purchase: lifetime (billing's or Econumo's own `full` without `until`), a Paddle subscription
  that is active, trialing, past due, paused, or cancelling but still paid, a partner-paid
  subscription covering the user, or a running Apple chain (incl. retry/grace). Paddle checkout
  (any beneficiary) and Paddle resume (`ResumeSubscription`) are refused while that beneficiary
  has a running Apple chain.
- Checked before Apple charges (StoreKit group status in step 3, the refetch in step 4) and again
  under the beneficiary lock in checkout/confirm. Only Paddle ids reach the Paddle canceler.
- A race (open Paddle checkout, late Ask to Buy, two Apple IDs) can still overlap. Rule (our
  call): access unaffected; Paddle is set to cancel at period end, Apple kept, operator alerted,
  refunds through support on request (owner decision 1). Two Apple chains: both recorded, alert, user told to cancel one.
- Web portal: an Apple subscriber sees "Managed by Apple" with Apple's management URL and no
  Paddle actions (cancel, resume, discount, switch).

### Econumo

- **Routes** (thin proxies through `internal/infra/billing`, no new storage):
  `GET /api/v1/user/get-apple-subscription`, `POST /api/v1/user/confirm-apple-purchase`.
  - `confirm-apple-purchase` joins `ReadonlyAllowedPaths`; neither route is in the OAuth
    read-scope paths or MCP. Billing calls use a new HMAC purpose `econumo-apple:v1` on the
    existing signer, distinct from the read-only `econumo-access:v1`.
  - Idempotency: a fresh `Idempotency-Key` per attempt (not pinned); the real guard is billing's
    `(environment, transactionId)`. On a 409 replay the SPA re-confirms with a new key.
  - Limits: body 64 KiB; per-user limit (our call: 30 confirms / 10 min, own scope) plus the
    per-endpoint client-IP backstop (`ECONUMO_RATE_LIMIT_IP`); 429 and network errors → backoff.
  - `/admin/set-access` gains `source` and `users` gains `access_source` (see Access);
    `POST /api/v1/user/check-apple-chains` (readonly-allowed) proxies the chain check.
  - The billing-access cache is keyed by the access columns, so `set-access` invalidates it;
    `get-apple-subscription` is never cached, nor persisted in the query cache.
  - Logs and analytics never carry the JWS or the account token. Errors carry catalogue codes.
- **SPA capabilities** (replace the single `getBillingUrl()` gate; `getBillingUrl()` stays `''`
  in `mas` and the portal refusal stays):

| Capability | web / `direct` / `msstore` | `mas` |
|---|---|---|
| `webCheckout` (portal row, `create-billing-link`, portal dialog) | `BILLING_URL` set | never |
| `saleBanner` | with `webCheckout` | never |
| `partnerBilling` prompts | with `webCheckout` | never |
| `billingStatus` (read billing access; `renewing` suppresses warnings; neutral status line) | `BILLING_URL` set | server `BILLING_URL` set and Cloud location; Apple renewal indicators come from the uncached `get-apple-subscription`, refetched on focus after Manage |
| `appleSubscription` (Subscription screen: buy, restore, manage) | never | Cloud location (`desktopChannel()==='mas' && !isDesktop()`), server billing configured, `store.info` available |

  Entry points in `mas`: the Settings subscription row, the readonly banner action and trial
  banner action open the Subscription screen. An older `mas` shell without `store.info` shows
  neutral status and "Update Econumo to subscribe". `masBilling.test.tsx` changes to allow Apple
  controls while still forbidding Paddle requests, prices and links on cold and persisted-cache
  starts, including an older shell.
- **Subscription screen content** (App Store rules): what Cloud provides; per plan the name,
  period and full localized recurring price (the annual total most prominent, any per-month figure
  secondary); auto-renewal until cancelled in Apple ID settings, at least 24 h before period end;
  Econumo's trial is not an Apple offer and Apple charges from purchase; Restore; Manage; Terms of
  Use and Privacy Policy links. Web, partner and lifetime users see only neutral status ("Your
  Econumo Cloud subscription is active", renewal or end date).
- Analytics: `appAppleSubscribeStart`, `appAppleSubscribeSuccess`, `appAppleRestore`,
  `appAppleManage` (no ids or tokens). Strings in all 11 catalogues. Offline: buy and restore
  disabled (`useOnline`), the screen shows `OfflineNotice`. Regression plan items added.
- **Account deletion**: on every Cloud deletion in `mas` the Delete my data page shows the Apple
  warning unconditionally (charging continues until cancelled in Apple ID settings, with Manage);
  elsewhere it shows whenever the server has billing configured, worded "If you subscribe through
  the App Store…", with Apple's URL. No cache or billing answer is consulted; deletion never
  requires cancelling first. The inactivity notice email carries the same sentence for everyone.
  Billing reads Econumo's existing `/admin/deleted-users` feed (cursor with overlap; billing's
  `SetAccess` discards HTTP status, so a 404 is not relied on) to set `apple_accounts.deleted_at`
  and retire the user's outstanding grants (terminal, no more retries); it keeps financial rows
  and records later renewals without a grant, under the undelivered-payment rule. **Recovery is
  support-only**: deletion keeps no email hash for non-lifetime users, so there is no automatic
  re-attachment; the user either cancels in Apple ID settings and asks Apple for a refund, or asks
  support for a rebind to a new account. Sign in with Apple revocation stays the step-2
  PR, due before submission; it does not cancel subscriptions.
- **Marketing**: no Apple-derived segmentation. A user whose paid access comes only from Apple is
  exported with only the fields a never-paid user has: no `plan` (neither `subscriber` nor
  `trial`), no `access_level`/`access_until`, no provider or expiry.

## Approaches considered

1. **Chosen**: purchase in the SPA inside the Cloud window, StoreKit 2 in the shell, verification,
   entitlement and reconciliation in billing with a minimal App Store Server API client.
2. Purchase on the hosted billing page: its origin is not pinned in the window.
3. StoreKit 1 in Objective-C: no JWS, no native `appAccountToken`, deprecated.
4. Signature-only, no Apple API (first draft): misses refunds during outages and lost
   notifications.

## Owner setup checklist (not code)

- App Store Connect: Paid Apps Agreement active, tax and banking complete, Small Business Program.
- Subscription group with both products at the **same level**, web-equal prices, group and
  product localizations, review screenshot and review notes per product; Billing Grace Period
  16 days; no introductory offer.
- Server Notifications V2: production URL `/apple/notifications/production`, sandbox URL
  `/apple/notifications/sandbox`.
- In-App Purchase key (issuer id, key id, `.p8`) into billing's secrets; production `appAppleId`,
  bundle id, group id and product ids into billing config.
- Review account: an Econumo Cloud account listed in `APPLE_SANDBOX_USERS`, its credentials and
  purchase steps in App Review notes; sandbox testers for the team.
- First subscriptions submitted together with the app version that sells them; Terms of Use and
  Privacy Policy URLs in metadata.
- `docs/desktop.md` (submission steps 7 and 8) updated in the implementation PR: the review notes
  no longer say the app shows no purchase (3.1.3(f)); they describe the subscriptions, the review
  account and its sandbox purchase steps, Restore and Manage.
- App privacy details: add Purchases (purchase history), linked to the user, used for app
  functionality and analytics (purchase events), not for marketing; next to the existing items.

## Acceptance cases

- Purchase (monthly, annual), renewal, auto-renew off/on, crossgrades and a cancelled one.
- Ask to Buy approved after logout, account switch, reload, Local→Cloud, relaunch; declined → Buy
  still usable.
- Crash after payment; billing, Econumo or Apple API down at confirm (`pending_activation`,
  unfinished, then delivered and finished); dead-grant alert.
- Refund before confirmation, after renewal, reversal, replay after refund, out-of-order and
  delayed notifications, history recovery; retry with/without grace, grace expiry, expiry
  pushing `readonly`.
- Restore on a new Mac (aliases → one period), on another Econumo account, with another Apple ID;
  tokenless chain bound by support; Apple ID already paying for another account → no Buy; a JPY
  price converted correctly; Econumo-only lifetime kept.
- Sandbox: listed account gets access, others `sandbox_refused` (accepted only by an `appletest`
  billing build), production rows untouched; a listed account on a production install sees no Buy;
  App Review path on the submitted build.
- History recovery that returns a purchase whose refund is on a later page grants nothing; a
  support bind grants only after a fresh read; a restore alias without `webOrderLineItemId`
  grants only once placed, and merges when the id arrives; a renewal JWS that clears grace clears
  it; a `RESCIND_CONSENT` notification is acknowledged without change.
- A Paddle- or Apple-triggered grant keeps a `local` lifetime, also after a lost response; a
  refunded Paddle lifetime is downgraded.
- Resubscribe from an Apple ID whose expired chain belongs to another or a deleted account: no
  Buy. A retried `SUBSCRIBED` whose refund happened during an outage grants nothing. A forced
  production payment by a tester, a resubscription from App Store settings onto a deleted
  owner's chain, and such a payment after it expires all stay unfinished until `REFUND` or a
  support rebind; the rebind is audited and later renewals follow the new owner. An unresolved
  alias resolved after an unrelated grant, and a refund reversal, are not reported delivered by an
  older grant. Backfill marks a refunded Paddle lifetime `billing` and it is downgraded. Marketing
  exports an Apple-only subscriber like a never-paid user.
- A grant delayed past expiry then superseded by `readonly` does not count as delivery; a rebind
  of an expired period needs a compensating grant; a 50 % refund of an undelivered period stays
  outstanding. A historical transaction with the old token after a rebind credits the new owner.
  A Paddle refund of a lifetime re-granted after deletion downgrades the new account. Backfill
  ignores abandoned checkouts and keeps a local grant made after a refund `local`.
- Lifetime, Paddle, partner-paid users: neutral status, no purchase; Paddle checkout and resume
  refused for an Apple subscriber; simultaneous attempts; older `mas` shell; no Paddle
  request/price/link in `mas` cold or cached; deletion warning; renewal after deletion alerts.

## Left to the builder

Exact route, table and config names, Swift/cgo wiring after the spike, screen layout, the test
root CA behind a build tag, and the Apple fixtures for verifier compatibility tests.

## Rejected review points

None rejected in any round. Narrowed in round 1: #17 the AppKit sheet's macOS version is not
taken as fact (URL is the baseline); #15 Sign in with Apple revocation stays the step-2 PR;
#5 `CONSUMPTION_REQUEST` is record-only; #14 US link-out exceptions unused per the owner.

## Owner decisions

1. **Overlap make-whole policy** (decided 2026-12-13): if a user ends up paying both Apple and
   Paddle (a race), billing cancels the Paddle subscription at the end of its current period and
   alerts support; a refund of the overlap goes through support on request. No automatic refund.
