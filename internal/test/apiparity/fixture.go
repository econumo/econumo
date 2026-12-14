package apiparity

// Identity + entity ids used across the catalogue. UUIDs are literal so both
// engines store the same keys; the comparison is over the API RESPONSES.

import (
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	OwnerID    = "11111111-1111-1111-1111-111111111111"
	OwnerEmail = "owner@example.test"
	GuestID    = "22222222-2222-2222-2222-222222222222"
	GuestEmail = "guest@example.test"
	// A third user whose trial has lapsed: access_level "full" but access_until
	// in the past, which EffectiveAccessLevel collapses to read-only. Stored as
	// full-with-expiry rather than a bare "readonly" so the access_until column
	// itself round-trips through the API on both engines (SQLite DATETIME vs
	// PostgreSQL TIMESTAMP) — the parity property the 402 scenario exists to pin.
	//
	// NOT 3333…: enginecompare's connection-invite test seeds its own third user
	// at that id on top of this fixture, and the two would collide on users.id.
	ReadonlyID    = "88888888-8888-8888-8888-888888888888"
	ReadonlyEmail = "readonly@example.test"

	USD = "dffc2a06-6f29-4704-8575-31709adee926" // seeded by the baseline migration

	OwnerFolder   = "f0000000-0000-0000-0000-000000000001"
	GuestFolder   = "f0000000-0000-0000-0000-000000000002"
	OwnerAccount  = "a0000000-0000-0000-0000-000000000001"
	SharedAccount = "a0000000-0000-0000-0000-000000000002" // owned by guest, shared to owner

	CatFood       = "c0000000-0000-0000-0000-000000000001"
	CatSalary     = "c0000000-0000-0000-0000-000000000002"
	TagWork       = "10000000-0000-0000-0000-000000000001"
	PayeeShop     = "20000000-0000-0000-0000-000000000001"
	LabelWork     = "30000000-0000-0000-0000-000000000001"
	LabelPersonal = "30000000-0000-0000-0000-000000000002"

	Txn1 = "d0000000-0000-0000-0000-000000000001"
	Txn2 = "d0000000-0000-0000-0000-000000000002"

	Budget = "b0000000-0000-0000-0000-000000000001"

	OwnerFolder2  = "f0000000-0000-0000-0000-000000000003"
	Budget2       = "b0000000-0000-0000-0000-000000000002"
	BudgetFolder1 = "bf000000-0000-0000-0000-000000000001"
	Envelope1     = "be000000-0000-0000-0000-000000000001"
	ElementFood   = "e0000000-0000-0000-0000-000000000001"

	SeedPassword = "secret-pw"

	// Raw seeded bearer tokens (43-char payloads: "owner-seed-token-" is 17
	// chars + 26 zeros — deliberately NOT random so both engines seed identical
	// rows). Their sha256 goes into access_tokens.
	OwnerToken    = "eco_ses_owner-seed-token-00000000000000000000000000"
	GuestToken    = "eco_ses_guest-seed-token-00000000000000000000000000"
	ReadonlyToken = "eco_ses_readonly-seed-token-00000000000000000000000"

	// Seeded session row ids (fixed, non-v7 so they survive normalization —
	// scenarios reference them, e.g. err:revoke-session-foreign).
	OwnerSessionID = "55555555-5555-5555-5555-555555555555"
	GuestSessionID = "66666666-6666-6666-6666-666666666666"

	ReadonlySessionID = "77777777-7777-7777-7777-777777777777"

	// An ingest-scoped PAT of the owner: valid credential, but only on
	// /api/v1/import/ingest-* — every other route must 401 it.
	IngestToken   = "eco_pat_owner-ingest-token-000000000000000000000000"
	IngestTokenID = "99999999-9999-9999-9999-999999999999"

	// A read-scoped OAuth token of the owner (no grant behind it): valid only on the RedirectRead GETs of middleware.AppAccessRoutes.
	ReadToken   = "eco_oat_owner-read-token-00000000000000000000000000"
	ReadTokenID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"

	// Seeded only by a WithWebPush harness (SeedWebPushTokens): the owner's
	// second session, which sees a device enrolled from the first as not this
	// session's, and a full-scope PAT, which cannot enrol a device.
	OwnerToken2     = "eco_ses_owner-seed-token-2-000000000000000000000000"
	OwnerSession2ID = "55555555-5555-5555-5555-555555555556"
	OwnerPAT        = "eco_pat_owner-full-token-00000000000000000000000000"
	OwnerPATID      = "99999999-9999-9999-9999-999999999998"

	// One import link on Txn2 so get-transaction-list pins isImported=1 on a
	// real row (Txn1 stays 0). SimpleFIN's seeded run below adds a SECOND
	// link on Txn2 (a bank sync "adopting" a push-created row is exactly the
	// stage-3 adopt flow), so Txn1 stays the base seed's only unimported row.
	ImportSourcePhone = "0c000000-0000-0000-0000-000000000001"
	ImportSourceBank  = "0c000000-0000-0000-0000-000000000002" // owner's SimpleFIN source
	ImportRunSeeded   = "0c000000-0000-0000-0000-000000000003" // completed run on ImportSourceBank
	ImportLinkTxn2    = "0d000000-0000-0000-0000-000000000001"
	// An open AI rule suggestion of the owner's: PayeeShop for the Employer
	// tap on Txn2, which has no payee.
	ImportSuggestionEmployer = "0f000000-0000-0000-0000-000000000001"

	// A registered MCP client and one live grant of the owner's on it, for the
	// authserver scenarios (non-v7 ids, so they survive normalization).
	OAuthClientID       = "e1000000-0000-0000-0000-000000000001"
	OAuthGlobalClientID = "e1000000-0000-0000-0000-000000000002"
	OAuthGrantID        = "e2000000-0000-0000-0000-000000000001"

	ImportEventQueued = "0e000000-0000-0000-0000-000000000001" // processed event behind ImportLinkQueued
	ImportLinkQueued  = "0d000000-0000-0000-0000-000000000002" // "wallet" tap-2, queued (card unmapped)
	ImportEventFailed = "0e000000-0000-0000-0000-000000000002" // unparsable payload awaiting retry/discard
	ImportEventGone   = "0e000000-0000-0000-0000-000000000003" // bank row behind ImportLinkGone
	ImportLinkGone    = "0d000000-0000-0000-0000-000000000005" // bank seed-0, its transaction deleted (tombstone)
	ImportLinkEuro    = "0d000000-0000-0000-0000-000000000003" // "eurocard" tap-9, queued, EUR
)

// Seed seeds an identical, cross-module fixture into the given engine via the
// typed fixture builder. It seeds: two connected users (with hashed password +
// encrypted email so login works) plus an isolated lapsed-trial user, their
// default options, folders, an owned
// account and a guest-owned account shared to the owner, categories, a tag, a
// payee, two transactions, and a budget — so every read endpoint returns
// non-empty data on both engines. Fixed ids are used (the scenarios reference
// them in request bodies); the comparison is over the API RESPONSES.
func Seed(t testing.TB, db *dbtest.DB) {
	t.Helper()
	// Plaintext seed (empty salt) to match the salt-free API; cfg.DataSalt is set
	// but ignored, so seeding salted data would make login + lookups mismatch.
	f := fixture.New(t, db).WithCrypto("")

	f.User(fixture.User{ID: OwnerID, Email: OwnerEmail, Name: "User " + OwnerID[:4], Password: SeedPassword})
	f.DefaultOptions(OwnerID)
	f.User(fixture.User{ID: GuestID, Email: GuestEmail, Name: "User " + GuestID[:4], Password: SeedPassword})
	f.DefaultOptions(GuestID)

	// The lapsed-trial user (see ReadonlyID above) is deliberately NOT connected
	// to the owner/guest and given no entities, so it stays invisible to every
	// other scenario's responses. The expiry is a literal past instant (not
	// clock-derived) so the seeded row is identical across runs and engines.
	readonlyUntil := time.Date(2020, 1, 15, 10, 30, 0, 0, time.UTC)
	f.User(fixture.User{ID: ReadonlyID, Email: ReadonlyEmail, Name: "User " + ReadonlyID[:4], Password: SeedPassword,
		AccessLevel: string(model.AccessLevelFull), AccessUntil: &readonlyUntil})
	f.DefaultOptions(ReadonlyID)

	// Live sessions for each seeded user: the harness presents the matching
	// Owner/Guest/Readonly token as a bearer token, resolving to these rows.
	ownerExp := ClockTime.Add(appuser.SessionTTL)
	guestExp := ownerExp
	f.AccessToken(fixture.AccessToken{ID: OwnerSessionID, UserID: OwnerID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(OwnerToken), UserAgent: "apiparity", ExpiresAt: &ownerExp})
	f.AccessToken(fixture.AccessToken{ID: GuestSessionID, UserID: GuestID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(GuestToken), UserAgent: "apiparity", ExpiresAt: &guestExp})
	// The session itself is live; only the USER's access has lapsed, so the
	// scenario exercises the 402 path rather than a 401.
	f.AccessToken(fixture.AccessToken{ID: ReadonlySessionID, UserID: ReadonlyID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(ReadonlyToken), UserAgent: "apiparity", ExpiresAt: &ownerExp})
	f.AccessToken(fixture.AccessToken{ID: IngestTokenID, UserID: OwnerID, Kind: model.TokenKindPersonal,
		TokenHash: appuser.HashAccessToken(IngestToken), Name: "Phone shortcut", Scope: string(model.TokenScopeIngest)})
	f.AccessToken(fixture.AccessToken{ID: ReadTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(ReadToken), Name: "Reports", Scope: string(model.TokenScopeRead), ExpiresAt: &ownerExp})
	f.Connect(OwnerID, GuestID)

	f.OAuthClient(fixture.OAuthClient{ID: OAuthClientID, Name: "Claude", RedirectURIs: []string{"https://claude.ai/api/mcp/auth_callback"}, OwnerUserID: OwnerID})
	f.OAuthClient(fixture.OAuthClient{ID: OAuthGlobalClientID, Name: "Econumo Share", RedirectURIs: []string{"https://share.example.test/auth/callback"}, IsGlobal: true})
	f.OAuthGrant(fixture.OAuthGrant{ID: OAuthGrantID, UserID: OwnerID, ClientID: OAuthClientID, RefreshHash: "seeded-refresh-hash"})

	// Folders.
	f.Folder(fixture.Folder{ID: OwnerFolder, UserID: OwnerID, Name: "Main"})
	f.Folder(fixture.Folder{ID: GuestFolder, UserID: GuestID, Name: "Main"})

	// Owner's own account.
	f.Account(fixture.Account{ID: OwnerAccount, UserID: OwnerID, CurrencyID: USD, Name: "Cash"})
	f.AccountInFolder(OwnerFolder, OwnerAccount)
	f.AccountOption(OwnerAccount, OwnerID, 0)

	// Guest-owned account, SHARED to the owner (accounts_access grant) so the
	// owner's get-account-list / sharedAccess[] / connection list are non-empty.
	f.Account(fixture.Account{ID: SharedAccount, UserID: GuestID, CurrencyID: USD, Name: "Shared"})
	f.AccountInFolder(GuestFolder, SharedAccount)
	f.AccountOption(SharedAccount, GuestID, 0)
	f.AccountAccess(SharedAccount, OwnerID, 1)

	// Categories (owner): one expense, one income.
	f.Category(fixture.Category{ID: CatFood, UserID: OwnerID, Name: "Food", Position: 0, Type: 0})
	f.Category(fixture.Category{ID: CatSalary, UserID: OwnerID, Name: "Salary", Position: 1, Type: 1})

	// Tag + payee + label (owner). LabelWork/LabelPersonal get explicit, DISTINCT
	// positions with the lower position on the id that sorts higher ("...02"
	// before "...01"), so any scenario that reads them back in position order
	// (e.g. get-budget's labels block) cannot pass by accident on id order alone.
	f.Tag(fixture.Tag{ID: TagWork, UserID: OwnerID, Name: "Work"})
	f.Payee(fixture.Payee{ID: PayeeShop, UserID: OwnerID, Name: "Shop"})
	f.Label(fixture.Label{ID: LabelWork, UserID: OwnerID, Name: "Work", Position: 1})
	f.Label(fixture.Label{ID: LabelPersonal, UserID: OwnerID, Name: "Personal", Position: 0})

	// Transactions on the owner's account (one expense, one income). The domain
	// enum is expense=0 / income=1 (internal/transaction/entity.go), so the
	// types match each row's category semantics: Txn1 is a Food EXPENSE, Txn2 a
	// Salary INCOME.
	f.Transaction(fixture.Transaction{ID: Txn1, UserID: OwnerID, AccountID: OwnerAccount, CategoryID: CatFood, PayeeID: PayeeShop, Type: 0, Amount: "12.50000000", Description: "lunch"})
	f.Transaction(fixture.Transaction{ID: Txn2, UserID: OwnerID, AccountID: OwnerAccount, CategoryID: CatSalary, Type: 1, Amount: "1000.00000000", Description: "pay"})

	// A budget owned by the owner. Every production writer starts a budget at
	// midnight UTC on the 1st; the builder's noon clock made the last full
	// month overlap the current one, so on the 1st before noon a payment dated
	// that morning counted twice.
	f.Budget(fixture.Budget{ID: Budget, UserID: OwnerID, CurrencyID: USD, Name: "Budget", StartedAt: time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)})

	// Second account folder (replace-folder / order-folder-list targets).
	f.Folder(fixture.Folder{ID: OwnerFolder2, UserID: OwnerID, Name: "Spare"})

	// Second budget with no invites (grant-access target).
	f.Budget(fixture.Budget{ID: Budget2, UserID: OwnerID, CurrencyID: USD, Name: "Second"})

	// Membership mirrors the old implicit population exactly: every
	// owner-owned account (only OwnerAccount — SharedAccount is guest-owned
	// and merely shared, not a member) belongs to every owner-owned budget.
	f.BudgetAccount(Budget, OwnerAccount)
	f.BudgetAccount(Budget2, OwnerAccount)

	// Budget structure: a folder, an envelope (with a category link), and a
	// category element row so move/change-currency/envelope scenarios have fixed
	// ids to reference.
	f.BudgetFolder(fixture.BudgetFolder{ID: BudgetFolder1, BudgetID: Budget, Name: "Bills"})
	f.BudgetEnvelope(fixture.BudgetEnvelope{ID: Envelope1, BudgetID: Budget, Name: "Envelope", Icon: "cart"})
	f.EnvelopeCategory(Envelope1, CatSalary)
	f.BudgetElement(fixture.BudgetElement{ID: ElementFood, BudgetID: Budget, ExternalID: CatFood, Type: 1, Position: 0}) // category element (envelope=0, category=1, tag=2)

	// Pending (not accepted) budget invite: guest invited to Budget — the
	// accept-access and decline-access scenarios each consume it on a fresh DB.
	// role=1 is budget.RoleUser (internal/budget/valueobject.go: admin=0,
	// user=1, guest=2).
	f.BudgetAccess(Budget, GuestID, 1, false)

	f.ImportSource(fixture.ImportSource{ID: ImportSourcePhone, UserID: OwnerID, Provider: model.ImportProviderAppleWallet, Name: "iPhone"})

	// Owner's SimpleFIN source, with ACT-CHK already mapped to OwnerAccount so
	// sync-source has a mapped account to create transactions against.
	f.ImportSource(fixture.ImportSource{ID: ImportSourceBank, UserID: OwnerID, Provider: model.ImportProviderSimpleFIN, Name: "Example Bank", CredentialCiphertext: "v1:c2VlZA==:c2VlZA=="})
	f.ImportAccountLink(fixture.ImportAccountLink{SourceID: ImportSourceBank, ExternalAccountID: "ACT-CHK", ExternalName: "Checking", ExternalCurrency: "USD", AccountID: OwnerAccount})

	// A completed run on the bank source, seeded so get-run has a fixed id to
	// read (sync-source's own run id is server-minted and unavailable to a
	// later Call.Path): one imported link (adopting Txn2 — a bank sync
	// "adopting" a push-created row, the stage-3 adopt flow, so Txn2 legitimately
	// carries two provenance rows) and one tombstone (the transaction it
	// pointed at was deleted elsewhere).
	// A day before ClockTime so the history list is ordered by a real key: a
	// run seeded at the same instant the scenario's own syncs use would leave
	// the order resting on the id tie-break.
	seededRunAt := ClockTime.AddDate(0, 0, -1)
	f.ImportRun(fixture.ImportRun{ID: ImportRunSeeded, UserID: OwnerID, SourceID: ImportSourceBank, Provider: model.ImportProviderSimpleFIN,
		Status: model.ImportRunStatusCompleted, ImportedCount: 2, StartedAt: seededRunAt, FinishedAt: &seededRunAt})
	f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: ImportSourceBank, RunID: ImportRunSeeded, ExternalAccountID: "ACT-CHK", ExternalTransactionID: "seed-1",
		TransactionID: Txn2, Status: model.ImportLinkStatusLinked, ExternalPayee: "Seeded Shop", ExternalAmount: "12.50000000", ExternalCurrency: "USD", ExternalPostedAt: ClockTime})
	f.ImportEvent(fixture.ImportEvent{ID: ImportEventGone, SourceID: ImportSourceBank,
		Payload:    fmt.Sprintf(`{"externalAccountId":"ACT-CHK","transaction":{"id":"seed-0","posted":%d,"amount":"-3.00","payee":"Deleted Later","description":"Deleted Later"}}`, ClockTime.Unix()),
		ReceivedAt: seededRunAt})
	f.ImportTransactionLink(fixture.ImportTransactionLink{ID: ImportLinkGone, EventID: ImportEventGone, SourceID: ImportSourceBank, RunID: ImportRunSeeded, ExternalAccountID: "ACT-CHK", ExternalTransactionID: "seed-0",
		Status: model.ImportLinkStatusLinked, ExternalPayee: "Deleted Later", ExternalAmount: "3.00000000", ExternalCurrency: "USD", ExternalPostedAt: ClockTime})

	f.ImportTransactionLink(fixture.ImportTransactionLink{ID: ImportLinkTxn2, SourceID: ImportSourcePhone,
		ExternalAccountID: "wallet", ExternalTransactionID: "tap-1", TransactionID: Txn2,
		ExternalPayee: "Employer", ExternalAmount: "1000.00000000", ExternalPostedAt: ClockTime})
	f.ImportSuggestion(fixture.ImportSuggestion{ID: ImportSuggestionEmployer, UserID: OwnerID, MatchText: "EMPLOYER", Type: "income",
		PayeeID: PayeeShop, LinkIDs: []string{ImportLinkTxn2}})

	// A queued tap on the same "wallet" card: 12.50 at "Shop" received at
	// ClockTime. Txn1 has the same amount but is seeded at the fixture
	// builder's fixed base clock (2024-04-01), far outside the matcher's
	// window around ClockTime (effectively "now"), so link-account's
	// conversion run CREATES a transaction (importedCount 1) rather than
	// adopting Txn1 — the adopt path itself is covered at the unit level
	// (internal/imports/accountlink_test.go, matcher_test.go).
	f.ImportEvent(fixture.ImportEvent{ID: ImportEventQueued, SourceID: ImportSourcePhone,
		Payload:    `{"account":"wallet","payee":"Shop","amount":"12.50","currency":"USD","eventId":"tap-2"}`,
		ReceivedAt: ClockTime})
	f.ImportTransactionLink(fixture.ImportTransactionLink{ID: ImportLinkQueued, SourceID: ImportSourcePhone, EventID: ImportEventQueued,
		ExternalAccountID: "wallet", ExternalTransactionID: "tap-2", Status: model.ImportLinkStatusQueued,
		ExternalPayee: "Shop", ExternalAmount: "12.50000000", ExternalCurrency: "USD", ExternalPostedAt: ClockTime})
	// A card that only ever reported EUR: it maps onto the USD OwnerAccount, and
	// with no EUR rate seeded its tap stays queued.
	f.ImportTransactionLink(fixture.ImportTransactionLink{ID: ImportLinkEuro, SourceID: ImportSourcePhone,
		ExternalAccountID: "eurocard", ExternalTransactionID: "tap-9", Status: model.ImportLinkStatusQueued,
		ExternalPayee: "Bakery", ExternalAmount: "3.00000000", ExternalCurrency: "EUR", ExternalPostedAt: ClockTime})
	// A failed event (unparsable amount) for the retry/discard scenarios.
	f.ImportEvent(fixture.ImportEvent{ID: ImportEventFailed, SourceID: ImportSourcePhone,
		Payload: `{"account":"wallet","payee":"Broken","amount":"lots","currency":"USD"}`,
		Status:  model.ImportEventStatusFailed, ParseError: "amount must be a positive number", ReceivedAt: ClockTime})
	// One linked identity for the guest, so get-identity-list/unlink-identity
	// have a real row to read/remove. The guest has a password (SeedPassword
	// above), so unlinking their only identity succeeds.
	f.Identity(fixture.Identity{ID: "1d000000-0000-0000-0000-000000000001", UserID: GuestID,
		Provider: "google", Issuer: "https://accounts.google.com", Subject: "guest-google-sub", Email: GuestEmail})
}

// SeedWebPushTokens adds the owner's second session and full-scope PAT.
func SeedWebPushTokens(t testing.TB, db *dbtest.DB) {
	t.Helper()
	f := fixture.New(t, db).WithCrypto("")
	exp := ClockTime.Add(appuser.SessionTTL)
	f.AccessToken(fixture.AccessToken{ID: OwnerSession2ID, UserID: OwnerID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(OwnerToken2), UserAgent: "apiparity", ExpiresAt: &exp})
	f.AccessToken(fixture.AccessToken{ID: OwnerPATID, UserID: OwnerID, Kind: model.TokenKindPersonal,
		TokenHash: appuser.HashAccessToken(OwnerPAT), Name: "Scripts", Scope: string(model.TokenScopeFull)})
}
