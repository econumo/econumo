package fixture

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/txorder"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/vo"
)

// NewID returns a fresh UUID string (UUIDv7, matching production id generation).
// Exposed so tests can mint ids they reference before seeding.
func NewID() string { return vo.NewId().Value() }

// USD is the US-dollar currency id seeded by the baseline migration; the most
// common currency tests attach accounts/budgets to.
const USD = "dffc2a06-6f29-4704-8575-31709adee926"

// User describes a user row. Zero fields take defaults: a fresh id, a derived
// email/name, active=true. When the Builder has WithCrypto, email is stored
// encrypted and the password is hashed (so login works); otherwise literal
// placeholder values are stored (fine for tests that never authenticate).
type User struct {
	ID       string
	Email    string // default "user-<id8>@example.test"
	Name     string // default "User <id4>"
	Avatar   string // default "diamond:sky"
	Password string // default "secret-pw" (only meaningful WithCrypto)
	Salt     string // default 40-char sha1-shaped salt
	Inactive bool   // default active

	AccessLevel string     // default "full"
	AccessUntil *time.Time // default nil (no expiry)

	Algorithm string // default "sha512"; "none" for a passwordless (OAuth-only) user
}

// defaultSalt is a fixed 40-char sha1-shaped salt for seeded users.
const defaultSalt = "0000000000000000000000000000000000000001"

func (b *Builder) User(u User) string {
	b.t.Helper()
	id := b.orNewID(u.ID)
	if u.Email == "" {
		u.Email = "user-" + id[:8] + "@example.test"
	}
	if u.Name == "" {
		u.Name = "User " + id[:4]
	}
	if u.Salt == "" {
		u.Salt = defaultSalt
	}
	if u.Password == "" {
		u.Password = "secret-pw"
	}
	if u.Avatar == "" {
		u.Avatar = "diamond:sky"
	}

	email, password := u.Email, u.Password
	if b.encode != nil {
		enc, err := b.encode.Encode(u.Email)
		if err != nil {
			b.t.Fatalf("fixture: encode email: %v", err)
		}
		email = enc
		password = b.hasher.HashSHA512(u.Password, u.Salt)
	}
	// The identifier column is retired but still NOT NULL UNIQUE; mirror the
	// production repo and write the row's own id into it.
	identifier := id

	now := b.now()
	active := "TRUE"
	if u.Inactive {
		active = "FALSE"
	}
	level := u.AccessLevel
	if level == "" {
		level = "full"
	}
	b.insert(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active, access_level, access_until)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, `+active+`, ?, ?)`,
		id, identifier, email, u.Name, u.Avatar, password, u.Salt, orDefault(u.Algorithm, "sha512"), now, now, level, u.AccessUntil)
	return id
}

// orDefault returns v if non-empty, else d.
func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// Option seeds a single users_options row. value is nil for a NULL value.
func (b *Builder) Option(userID, name string, value *string) {
	b.t.Helper()
	now := b.now()
	if value == nil {
		b.insert(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at) VALUES (?, ?, ?, NULL, ?, ?)`,
			NewID(), userID, name, now, now)
		return
	}
	b.insert(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		NewID(), userID, name, *value, now, now)
}

// DefaultOptions seeds the four standard options a registered user has (currency,
// report_period, onboarding, budget=NULL) — the production registration set.
//
// All four are seeded with an IDENTICAL created_at, exactly as production does
// (one clock.Now() per registration stamps every option). This faithfully
// reproduces the case where the options query's created_at sort has no natural
// tiebreak — so the query's secondary "ORDER BY ..., id" is what makes the order
// deterministic and identical across engines. Seeding them at distinct times
// would mask that. Their ids are fixed + strictly increasing so the resulting
// order is stable.
func (b *Builder) DefaultOptions(userID string) {
	b.t.Helper()
	ts := b.now() // a single timestamp shared by all four rows
	s := func(v string) *string { return &v }
	// Per-user, strictly increasing option ids (derived from the user id so two
	// users' option rows never collide on the primary key).
	prefix := userID
	if len(prefix) >= 8 {
		prefix = prefix[:8]
	}
	for i, o := range []struct {
		name  string
		value *string
	}{
		// The currency option stores a currency ID (the seeded global USD).
		{"currency", s(USD)},
		{"report_period", s("monthly")},
		{"onboarding", s("started")},
		{"budget", nil},
	} {
		id := prefix + "-0ec0-0000-0000-00000000000" + strconv.Itoa(i+1)
		if o.value == nil {
			b.insert(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at) VALUES (?, ?, ?, NULL, ?, ?)`,
				id, userID, o.name, ts, ts)
		} else {
			b.insert(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
				id, userID, o.name, *o.value, ts, ts)
		}
	}
}

// Connect seeds a bidirectional users_connections link between two users.
func (b *Builder) Connect(userA, userB string) {
	b.t.Helper()
	b.insert(`INSERT INTO users_connections (user_id, connected_user_id) VALUES (?, ?)`, userA, userB)
	b.insert(`INSERT INTO users_connections (user_id, connected_user_id) VALUES (?, ?)`, userB, userA)
}

// Identity seeds one users_identities row.
type Identity struct {
	ID       string
	UserID   string
	Provider string // "google" | "apple" | "oidc"
	Issuer   string // the provider's issuer URL; part of the identity key
	Subject  string
	Email    string
}

func (b *Builder) Identity(i Identity) string {
	b.t.Helper()
	id := b.orNewID(i.ID)
	now := b.now()
	b.insert(`INSERT INTO users_identities (id, user_id, provider, issuer, subject, email, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, i.UserID, i.Provider, i.Issuer, i.Subject, i.Email, now, now)
	return id
}

// Currency describes a currencies row. Code/Symbol default to a USD-like entry;
// most tests reuse the baseline-seeded USD (the USD const) instead.
type Currency struct {
	ID             string
	Code           string // default "USD"
	Symbol         string // default "$"
	Name           string // nullable; empty -> NULL
	FractionDigits *int   // default 2; pointer so an explicit 0 (e.g. JPY/unknown) is honored
	UserID         string // empty = global (NULL)
	Rate           string // fixed rate for customs (e.g. "10.00000000"); empty -> NULL
	Deleted        bool   // seeds a soft-deleted currency row
}

const seedStamp = "2026-12-20 00:00:00"

func (b *Builder) Currency(c Currency) string {
	b.t.Helper()
	id := b.orNewID(c.ID)
	if c.Code == "" {
		c.Code = "USD"
	}
	if c.Symbol == "" {
		c.Symbol = "$"
	}
	digits := 2
	if c.FractionDigits != nil {
		digits = *c.FractionDigits
	}
	deleted := "FALSE"
	if c.Deleted {
		deleted = "TRUE"
	}
	now := b.now()
	if c.UserID == "" {
		// Migration 20261228000000 seeds most global codes; a test that seeds its
		// own global with such a code replaces that seeded row, so it keeps the
		// id, symbol and digits it asked for.
		b.dropSeeded(`code = ? AND `, c.Code)
	}
	if c.Name == "" {
		b.insert(`INSERT INTO currencies (id, code, symbol, name, fraction_digits, user_id, rate, created_at, is_deleted) VALUES (?, ?, ?, NULL, ?, ?, ?, ?, `+deleted+`)`,
			id, c.Code, c.Symbol, digits, nullable(c.UserID), nullable(c.Rate), now)
	} else {
		b.insert(`INSERT INTO currencies (id, code, symbol, name, fraction_digits, user_id, rate, created_at, is_deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, `+deleted+`)`,
			id, c.Code, c.Symbol, c.Name, digits, nullable(c.UserID), nullable(c.Rate), now)
	}
	return id
}

// DropSeededCurrencies deletes the globals migration 20261228000000 added
// (all of them, or only the given codes), for a test that needs an instance
// without them.
func (b *Builder) DropSeededCurrencies(codes ...string) {
	b.t.Helper()
	if len(codes) == 0 {
		b.dropSeeded(``)
		return
	}
	for _, code := range codes {
		b.dropSeeded(`code = ? AND `, code)
	}
}

// dropSeeded deletes the seeded globals matching filter. The delete would
// cascade into whatever references a row, so a referenced row fails the test.
func (b *Builder) dropSeeded(filter string, args ...any) {
	b.t.Helper()
	ctx := context.Background()
	q := func(query string, args ...any) []string {
		b.t.Helper()
		rows, err := b.db.Raw.QueryContext(ctx, rebind(b.db.Engine, query), args...)
		if err != nil {
			b.t.Fatalf("fixture query %q: %v", query, err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			cols, _ := rows.Columns()
			vals := make([]string, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				b.t.Fatal(err)
			}
			out = append(out, strings.Join(vals, " "))
		}
		if err := rows.Err(); err != nil {
			b.t.Fatal(err)
		}
		return out
	}
	ids := q(`SELECT CAST(id AS TEXT) FROM currencies WHERE `+filter+`user_id IS NULL AND created_at = ?`, append(args, seedStamp)...)
	if len(ids) == 0 {
		return
	}
	refQuery := `SELECT m.name, p."from" FROM sqlite_master m, pragma_foreign_key_list(m.name) p
		WHERE m.type = 'table' AND p."table" = 'currencies'`
	if b.db.Engine == "postgresql" {
		refQuery = `SELECT cl.relname, a.attname FROM pg_constraint c
			JOIN pg_class cl ON cl.oid = c.conrelid
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
			WHERE c.contype = 'f' AND c.confrelid = 'currencies'::regclass`
	}
	refs := q(refQuery)
	for _, id := range ids {
		var used []string
		for _, ref := range refs {
			tc := strings.Fields(ref)
			if n := q(`SELECT CAST(COUNT(*) AS TEXT) FROM `+tc[0]+` WHERE CAST(`+tc[1]+` AS TEXT) = ?`, id); n[0] != "0" {
				used = append(used, tc[0]+"."+tc[1])
			}
		}
		if n := q(`SELECT CAST(COUNT(*) AS TEXT) FROM users_options WHERE name = 'currency' AND value = ?`, id); n[0] != "0" {
			used = append(used, "users_options.currency")
		}
		if len(used) > 0 {
			b.t.Fatalf("fixture: seeded global currency %s is referenced by %s; seed your own currency before using it, or use the seeded row", id, strings.Join(used, ", "))
		}
	}
	b.insert(`DELETE FROM currencies WHERE `+filter+`user_id IS NULL AND created_at = ?`, append(args, seedStamp)...)
}

// HiddenCurrency marks a currency hidden for the user.
func (b *Builder) HiddenCurrency(userID, currencyID string) {
	b.t.Helper()
	b.insert(`INSERT INTO users_hidden_currencies (user_id, currency_id, created_at) VALUES (?, ?, ?)`,
		userID, currencyID, b.now())
}

// Rate describes a currencies_rates row.
type Rate struct {
	ID             string
	CurrencyID     string
	BaseCurrencyID string // default USD
	Rate           string // decimal string, e.g. "0.85000000"
	PublishedAt    string // "Y-m-d"; default the builder's current date
}

func (b *Builder) Rate(r Rate) string {
	b.t.Helper()
	id := b.orNewID(r.ID)
	if r.BaseCurrencyID == "" {
		r.BaseCurrencyID = USD
	}
	if r.Rate == "" {
		r.Rate = "1.00000000"
	}
	pub := r.PublishedAt
	if pub == "" {
		pub = b.now().Format("2006-01-02")
	}
	b.insert(`INSERT INTO currencies_rates (id, currency_id, base_currency_id, published_at, rate) VALUES (?, ?, ?, ?, ?)`,
		id, r.CurrencyID, r.BaseCurrencyID, pub, r.Rate)
	return id
}

// Folder describes a folders row.
type Folder struct {
	ID     string
	UserID string
	Name   string // default "Main"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey string
	Hidden  bool // default visible
}

func (b *Builder) Folder(f Folder) string {
	b.t.Helper()
	id := b.orNewID(f.ID)
	if f.Name == "" {
		f.Name = "Main"
	}
	visible := "TRUE"
	if f.Hidden {
		visible = "FALSE"
	}
	if f.SortKey == "" {
		f.SortKey = sortKeyAt(f.Position)
	}

	now := b.now()
	b.insert(`INSERT INTO folders (id, user_id, name, sort_key, is_visible, created_at, updated_at) VALUES (?, ?, ?, ?, `+visible+`, ?, ?)`,
		id, f.UserID, f.Name, f.SortKey, now, now)
	return id
}

// Account describes an accounts row.
type Account struct {
	ID            string
	UserID        string
	CurrencyID    string // default USD
	Name          string // default "Account"
	Kind          string // default "none"
	NegativeLimit *string
	Icon          string // default "wallet"
	Deleted       bool
}

func (b *Builder) Account(a Account) string {
	b.t.Helper()
	id := b.orNewID(a.ID)
	if a.CurrencyID == "" {
		a.CurrencyID = USD
	}
	if a.Name == "" {
		a.Name = "Account"
	}
	if a.Kind == "" {
		a.Kind = "none"
	}
	if a.Icon == "" {
		a.Icon = "wallet"
	}
	deleted := "FALSE"
	if a.Deleted {
		deleted = "TRUE"
	}
	now := b.now()
	b.insert(`INSERT INTO accounts (id, currency_id, user_id, name, type, kind, negative_limit, icon, is_deleted, created_at, updated_at) VALUES (?, ?, ?, ?, 0, ?, ?, ?, `+deleted+`, ?, ?)`,
		id, a.CurrencyID, a.UserID, a.Name, a.Kind, a.NegativeLimit, a.Icon, now, now)
	return id
}

// AccountInFolder links an account into a folder (accounts_folders).
func (b *Builder) AccountInFolder(folderID, accountID string) {
	b.t.Helper()
	b.insert(`INSERT INTO accounts_folders (folder_id, account_id) VALUES (?, ?)`, folderID, accountID)
}

// AccountOption seeds an accounts_options row (per-user account position).
func (b *Builder) AccountOption(accountID, userID string, position int) {
	b.t.Helper()
	now := b.now()
	b.insert(`INSERT INTO accounts_options (account_id, user_id, sort_key, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		accountID, userID, sortKeyAt(position), now, now)
}

// AccountAccess grants a user ACCEPTED access to an account (accounts_access).
// role is stored verbatim (admin=0, user=1, guest=2) — 0 is a real role, not
// "unset", so it is NOT coerced.
func (b *Builder) AccountAccess(accountID, userID string, role int) {
	b.t.Helper()
	now := b.now()
	b.insert(`INSERT INTO accounts_access (account_id, user_id, role, is_accepted, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		accountID, userID, role, true, now, now)
}

// AccountAccessPending grants a user a PENDING (not yet accepted) grant.
func (b *Builder) AccountAccessPending(accountID, userID string, role int) {
	b.t.Helper()
	now := b.now()
	b.insert(`INSERT INTO accounts_access (account_id, user_id, role, is_accepted, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		accountID, userID, role, false, now, now)
}

// Category describes a categories row.
type Category struct {
	ID     string
	UserID string
	Name   string // default "Category"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey  string
	Type     int    // 0 expense, 1 income
	Icon     string // default "i"
	Archived bool
}

func (b *Builder) Category(c Category) string {
	b.t.Helper()
	id := b.orNewID(c.ID)
	if c.Name == "" {
		c.Name = "Category"
	}
	if c.Icon == "" {
		c.Icon = "i"
	}
	arch := "FALSE"
	if c.Archived {
		arch = "TRUE"
	}
	if c.SortKey == "" {
		c.SortKey = sortKeyAt(c.Position)
	}

	now := b.now()
	b.insert(`INSERT INTO categories (id, user_id, name, sort_key, type, icon, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, `+arch+`, ?, ?)`,
		id, c.UserID, c.Name, c.SortKey, c.Type, c.Icon, now, now)
	return id
}

// Tag describes a tags row.
type Tag struct {
	ID     string
	UserID string
	Name   string // default "Tag"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey  string
	Archived bool
	Icon     string // default "tag", the column's default
}

func (b *Builder) Tag(tg Tag) string {
	b.t.Helper()
	id := b.orNewID(tg.ID)
	if tg.Name == "" {
		tg.Name = "Tag"
	}
	arch := "FALSE"
	if tg.Archived {
		arch = "TRUE"
	}
	if tg.SortKey == "" {
		tg.SortKey = sortKeyAt(tg.Position)
	}
	if tg.Icon == "" {
		tg.Icon = "tag"
	}

	now := b.now()
	b.insert(`INSERT INTO tags (id, user_id, name, sort_key, is_archived, icon, created_at, updated_at) VALUES (?, ?, ?, ?, `+arch+`, ?, ?, ?)`,
		id, tg.UserID, tg.Name, tg.SortKey, tg.Icon, now, now)
	return id
}

// Label describes a labels row.
type Label struct {
	ID     string
	UserID string
	Name   string // default "Label"
	Icon   string // default "label"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself does not exist.
	Position int

	SortKey  string
	Archived bool
}

func (b *Builder) Label(l Label) string {
	b.t.Helper()
	id := b.orNewID(l.ID)
	if l.Name == "" {
		l.Name = "Label"
	}
	if l.Icon == "" {
		l.Icon = "label"
	}
	arch := "FALSE"
	if l.Archived {
		arch = "TRUE"
	}
	if l.SortKey == "" {
		l.SortKey = sortKeyAt(l.Position)
	}
	now := b.now()
	b.insert(`INSERT INTO labels (id, user_id, name, icon, sort_key, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, ?, `+arch+`, ?, ?)`,
		id, l.UserID, l.Name, l.Icon, l.SortKey, now, now)
	return id
}

// Payee describes a payees row.
type Payee struct {
	ID     string
	UserID string
	Name   string // default "Payee"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey  string
	Archived bool
}

func (b *Builder) Payee(p Payee) string {
	b.t.Helper()
	id := b.orNewID(p.ID)
	if p.Name == "" {
		p.Name = "Payee"
	}
	arch := "FALSE"
	if p.Archived {
		arch = "TRUE"
	}
	if p.SortKey == "" {
		p.SortKey = sortKeyAt(p.Position)
	}

	now := b.now()
	b.insert(`INSERT INTO payees (id, user_id, name, sort_key, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, `+arch+`, ?, ?)`,
		id, p.UserID, p.Name, p.SortKey, now, now)
	return id
}

// Transaction describes a transactions row. CategoryID/PayeeID/TagID are
// optional (empty -> NULL). SpentAt defaults to the builder's current time.
type Transaction struct {
	ID          string
	UserID      string
	AccountID   string
	CategoryID  string // optional
	PayeeID     string // optional
	TagID       string // optional
	Type        int    // 0 expense, 1 income, 2 transfer (domain transaction.TypeExpense/TypeIncome/TypeTransfer)
	Amount      string // decimal string; default "0"
	Description string
	SpentAt     interface{} // time.Time or "Y-m-d H:i:s"; default builder time

	// Transfer-only (Type == 2): the recipient account and the amount credited
	// to it, which may differ from Amount for a cross-currency transfer.
	AccountRecipientID string
	AmountRecipient    string

	// SortKey / RecipientSortKey place the row within its day on each side
	// (fractional keys, higher listed first); empty puts it at the top of the
	// day, as the repository does.
	SortKey          string
	RecipientSortKey string
}

func (b *Builder) Transaction(tx Transaction) string {
	b.t.Helper()
	id := b.orNewID(tx.ID)
	if tx.Amount == "" {
		tx.Amount = "0.00000000"
	}
	now := b.now()
	var spent any = now
	if tx.SpentAt != nil {
		spent = tx.SpentAt
	}
	cat := nullable(tx.CategoryID)
	payee := nullable(tx.PayeeID)
	tag := nullable(tx.TagID)
	acctRecipient := nullable(tx.AccountRecipientID)
	amountRecipient := nullable(tx.AmountRecipient)
	sortKey := b.placeKey(tx.SortKey, tx.AccountID, spent)
	var recipientSortKey any
	if tx.AccountRecipientID != "" {
		recipientSortKey = b.placeKey(tx.RecipientSortKey, tx.AccountRecipientID, spent)
	}
	b.insert(`INSERT INTO transactions (id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id, type, amount, amount_recipient, description, spent_at, created_at, updated_at, sort_key, recipient_sort_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, tx.UserID, tx.AccountID, acctRecipient, cat, payee, tag, tx.Type, tx.Amount, amountRecipient, tx.Description, spent, now, now, sortKey, recipientSortKey)
	return id
}

func (b *Builder) placeKey(key, accountID string, spent any) string {
	b.t.Helper()
	if key != "" {
		return key
	}
	at, ok := spent.(time.Time)
	if !ok {
		parsed, err := time.Parse(datetime.Layout, spent.(string))
		if err != nil {
			b.t.Fatalf("fixture transaction spent_at %v: %v", spent, err)
		}
		at = parsed
	}
	tm := b.db.TX
	if tm == nil {
		tm = backend.NewTxManager(b.db.Raw)
	}
	top, err := txorder.New(b.db.Engine, tm).Top(context.Background(), accountID, at)
	if err != nil {
		b.t.Fatalf("fixture transaction sort key: %v", err)
	}
	return top
}

// Budget describes a budgets row. StartedAt defaults to the builder's time.
type Budget struct {
	ID         string
	UserID     string
	CurrencyID string // default USD
	Name       string // default "Budget"
	StartedAt  interface{}
}

func (b *Builder) Budget(bg Budget) string {
	b.t.Helper()
	id := b.orNewID(bg.ID)
	if bg.CurrencyID == "" {
		bg.CurrencyID = USD
	}
	if bg.Name == "" {
		bg.Name = "Budget"
	}
	now := b.now()
	var started any = now
	if bg.StartedAt != nil {
		started = bg.StartedAt
	}
	b.insert(`INSERT INTO budgets (id, currency_id, user_id, name, started_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, bg.CurrencyID, bg.UserID, bg.Name, started, now, now)
	return id
}

// BudgetElement describes a budgets_elements row. ExternalID is the
// category/tag the element points at. Type matches the domain ElementType enum:
// envelope=0, category=1, tag=2.
type BudgetElement struct {
	ID         string
	BudgetID   string
	CurrencyID string // nullable; empty -> NULL (only envelope elements carry one)
	ExternalID string
	Type       int
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey string
}

func (b *Builder) BudgetElement(e BudgetElement) string {
	b.t.Helper()
	id := b.orNewID(e.ID)
	if e.SortKey == "" {
		e.SortKey = sortKeyAt(e.Position)
	}

	now := b.now()
	b.insert(`INSERT INTO budgets_elements (id, budget_id, currency_id, external_id, type, sort_key, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, e.BudgetID, nullable(e.CurrencyID), e.ExternalID, e.Type, e.SortKey, now, now)
	return id
}

// BudgetLimit describes a budgets_elements_limits row. Period is a "Y-m-d"
// string (month start). Amount is a decimal string.
type BudgetLimit struct {
	ID        string
	ElementID string
	Period    string
	Amount    string
}

func (b *Builder) BudgetLimit(l BudgetLimit) string {
	b.t.Helper()
	id := b.orNewID(l.ID)
	if l.Amount == "" {
		l.Amount = "0.00000000"
	}
	now := b.now()
	b.insert(`INSERT INTO budgets_elements_limits (id, element_id, period, amount, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, l.ElementID, l.Period, l.Amount, now, now)
	return id
}

// BudgetFolder describes a budgets_folders row.
type BudgetFolder struct {
	ID       string
	BudgetID string
	Name     string // default "Folder"
	// Position is test sugar: it derives SortKey so a test can express intended
	// order as a small integer. The column itself is gone.
	Position int

	SortKey string
	Side    string // default "expense"
}

func (b *Builder) BudgetFolder(f BudgetFolder) string {
	b.t.Helper()
	id := b.orNewID(f.ID)
	if f.Name == "" {
		f.Name = "Folder"
	}
	if f.SortKey == "" {
		f.SortKey = sortKeyAt(f.Position)
	}
	if f.Side == "" {
		f.Side = "expense"
	}

	now := b.now()
	b.insert(`INSERT INTO budgets_folders (id, budget_id, name, sort_key, side, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, f.BudgetID, f.Name, f.SortKey, f.Side, now, now)
	return id
}

// BudgetEnvelope describes a budgets_envelopes row. Name/Icon are nullable;
// empty -> NULL.
type BudgetEnvelope struct {
	ID       string
	BudgetID string
	Name     string
	Icon     string
	Archived bool
}

func (b *Builder) BudgetEnvelope(e BudgetEnvelope) string {
	b.t.Helper()
	id := b.orNewID(e.ID)
	now := b.now()
	b.insert(`INSERT INTO budgets_envelopes (id, budget_id, name, icon, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, e.BudgetID, nullable(e.Name), nullable(e.Icon), e.Archived, now, now)
	return id
}

// EnvelopeCategory links a category into a budget envelope
// (budgets_envelopes_categories).
func (b *Builder) EnvelopeCategory(envelopeID, categoryID string) {
	b.t.Helper()
	b.insert(`INSERT INTO budgets_envelopes_categories (budget_envelope_id, category_id) VALUES (?, ?)`,
		envelopeID, categoryID)
}

// BudgetAccess grants userID access to budgetID. role is the stored SMALLINT
// (see internal/budget/valueobject.go: admin=0, user=1, guest=2);
// accepted=false models a pending invite.
func (b *Builder) BudgetAccess(budgetID, userID string, role int, accepted bool) {
	b.t.Helper()
	now := b.now()
	b.insert(`INSERT INTO budgets_access (budget_id, user_id, role, is_accepted, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		budgetID, userID, role, accepted, now, now)
}

// BudgetAccount adds an account to a budget's member set.
func (b *Builder) BudgetAccount(budgetID, accountID string) {
	b.t.Helper()
	b.insert(`INSERT INTO budgets_accounts (budget_id, account_id, created_at) VALUES (?, ?, ?)`, budgetID, accountID, b.now())
}

// AccessToken seeds one access_tokens row (a live session or PAT). tokenHash
// is the sha256 hex of the raw bearer token; expiresAt nil = never expires.
type AccessToken struct {
	ID        string
	UserID    string
	Kind      string // "session" | "personal" | "oauth"
	TokenHash string
	Scope     string // "full" | "ingest" | "mcp" | "read" ("" -> "full")
	Name      string // PAT label ("" -> NULL)
	UserAgent string // session UA ("" -> NULL)
	ExpiresAt *time.Time
	GrantID   string // oauth tokens ("" -> NULL)
}

func (b *Builder) AccessToken(tk AccessToken) string {
	b.t.Helper()
	id := b.orNewID(tk.ID)
	now := b.now()
	var exp any
	if tk.ExpiresAt != nil {
		exp = *tk.ExpiresAt
	}
	scope := tk.Scope
	if scope == "" {
		scope = "full"
	}
	b.insert(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, name, user_agent, created_at, last_used_at, expires_at, revoked_at, grant_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, ?)`,
		id, tk.UserID, tk.Kind, tk.TokenHash, scope, nullable(tk.Name), nullable(tk.UserAgent), now, now, exp, nullable(tk.GrantID))
	return id
}

// OAuthClient seeds one registered MCP client (public, no secret). A set
// AppOrigin makes it an embeddable app; its manifest is stored as given.
type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	OwnerUserID  string
	IsGlobal     bool
	AppOrigin    string
	AppManifest  string
	AppLogo      []byte
	AppLogoType  string
}

func (b *Builder) OAuthClient(c OAuthClient) string {
	b.t.Helper()
	id := b.orNewID(c.ID)
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		b.t.Fatalf("fixture oauth client: %v", err)
	}
	now := b.now()
	b.insert(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
		VALUES (?, ?, ?, NULL, ?, NULL, ?, ?, ?)`,
		id, c.Name, string(uris), now, nullable(c.OwnerUserID), c.IsGlobal, nullable(c.AppOrigin))
	if c.AppOrigin != "" {
		manifest := c.AppManifest
		if manifest == "" {
			manifest = "{}"
		}
		var doc struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal([]byte(manifest), &doc)
		var logo any
		if c.AppLogo != nil {
			logo = c.AppLogo
		}
		b.insert(`INSERT INTO oauth_apps (client_id, name, manifest, logo_type, fetched_at, checked_at, logo) VALUES (?, ?, ?, ?, ?, NULL, ?)`,
			id, doc.Name, manifest, nullable(c.AppLogoType), now, logo)
	}
	return id
}

// OAuthAppInstall seeds one oauth_app_installs row. State "" -> "approved",
// which needs Origin and ApprovalID; Requested "" -> "read" and Granted "" ->
// Requested on an approved row. Both are canonical sets ("import read write").
type OAuthAppInstall struct {
	UserID       string
	ClientID     string
	State        string
	Origin       string
	Requested    string
	Granted      string
	ApprovalID   string
	LauncherText string
	// "" -> NULL: the app never signed the user in.
	ConnectedOrigin string
	// Inverted so the zero value is the column default (every switch on).
	NotifySendOff   bool
	NotifyDotOff    bool
	NotifyStatusOff bool
	// Zero: NULL, or on a notifying approval (where the schema requires a
	// bound) 2000-01-01, which bounds nothing a test sends.
	NotifySendSince time.Time
}

func (b *Builder) OAuthAppInstall(in OAuthAppInstall) {
	b.t.Helper()
	now := b.now()
	state := in.State
	if state == "" {
		state = "approved"
	}
	var approvedAt, requested, granted any
	if state == "approved" {
		approvedAt = now
		if in.Requested == "" {
			in.Requested = "read"
		}
		if in.Granted == "" {
			in.Granted = in.Requested
		}
		requested, granted = in.Requested, in.Granted
	}
	var since any
	switch {
	case !in.NotifySendSince.IsZero():
		since = in.NotifySendSince
	case state == "approved" && strings.Contains(in.Granted, "notifications"):
		since = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	b.insert(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions,
		approval_id, approved_at, launcher_text, created_at, updated_at, notify_send, notify_dot, notify_status, notify_send_since, connected_origin)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.UserID, in.ClientID, state, nullable(in.Origin), requested, granted,
		nullable(in.ApprovalID), approvedAt, in.LauncherText, now, now, !in.NotifySendOff, !in.NotifyDotOff, !in.NotifyStatusOff, since, nullable(in.ConnectedOrigin))
}

// OAuthGrant seeds one live grant (expires in 2099, clear of any test clock).
// refreshHash must be unique across grants.
type OAuthGrant struct {
	ID          string
	UserID      string
	ClientID    string
	RefreshHash string
	Scope       string // "" -> "mcp"
	ApprovalID  string // "" -> NULL; set exactly when Scope is "app"
}

func (b *Builder) OAuthGrant(g OAuthGrant) string {
	b.t.Helper()
	id := b.orNewID(g.ID)
	now := b.now()
	scope := g.Scope
	if scope == "" {
		scope = "mcp"
	}
	b.insert(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope, approval_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, g.UserID, g.ClientID, g.RefreshHash, now, now, time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), scope, nullable(g.ApprovalID))
	return id
}

// AppNotification seeds one notifications row of kind 'app'; the user's
// install of the client must exist.
type AppNotification struct {
	ID, UserID, ClientID, ApprovalID string    // ID "" = a new id
	State                            string    // "" = "active"
	Key, Text                        string    // "" = "k1", "Hello"
	Path                             string    // "" = NULL
	FirstSeenAt, ExpiresAt           time.Time // zero = the builder's now, now + 7 days
	ActivatedAt                      time.Time // zero = FirstSeenAt
}

func (b *Builder) AppNotification(n AppNotification) string {
	b.t.Helper()
	id := b.orNewID(n.ID)
	now := b.now()
	state, key, text := n.State, n.Key, n.Text
	if state == "" {
		state = "active"
	}
	if key == "" {
		key = "k1"
	}
	if text == "" {
		text = "Hello"
	}
	seen, expires := n.FirstSeenAt, n.ExpiresAt
	if seen.IsZero() {
		seen = now
	}
	if expires.IsZero() {
		expires = now.AddDate(0, 0, 7)
	}
	activated := n.ActivatedAt
	if activated.IsZero() {
		activated = seen
	}
	b.insert(`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, app_path, expires_at,
		first_seen_at, activated_at, updated_at) VALUES (?, ?, 'app', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, n.UserID, state, n.ClientID, n.ApprovalID, key, text, nullable(n.Path), expires, seen, activated, seen)
	return id
}

// nullable returns nil for an empty string (-> SQL NULL), else the string.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// sortKeyAt encodes a fixture's Position as a sort key using the same scheme as
// the 20260803000000 backfill: the 'c' magnitude head plus three base-62 digits.
// Deriving the key from Position keeps every seeded row's intended order intact
// once the read paths sort by sort_key instead.
func sortKeyAt(position int) string {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	if position < 0 {
		position = 0
	}
	return "c" +
		string(alphabet[(position/3844)%62]) +
		string(alphabet[(position/62)%62]) +
		string(alphabet[position%62])
}
