package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// ImportSource seeds one import_sources row; Provider defaults to
// "apple-wallet", Status to "active". CredentialCiphertext "" -> NULL.
type ImportSource struct {
	ID                   string
	UserID               string
	Provider             string
	Name                 string
	CredentialCiphertext string
	Status               string
	LoginID              string // "" -> NULL
	ConnectionNumber     int
}

func (b *Builder) ImportSource(s ImportSource) string {
	b.t.Helper()
	id := b.orNewID(s.ID)
	provider := s.Provider
	if provider == "" {
		provider = "apple-wallet"
	}
	status := s.Status
	if status == "" {
		status = "active"
	}
	now := b.now()
	b.insert(`INSERT INTO import_sources (id, user_id, provider, name, credential_ciphertext, status, last_synced_at, created_at, updated_at, login_id, connection_number)
		VALUES (?, ?, ?, ?, ?, ?, NULL, ?, ?, ?, ?)`,
		id, s.UserID, provider, s.Name, nullable(s.CredentialCiphertext), status, now, now, nullable(s.LoginID), s.ConnectionNumber)
	return id
}

// ImportTransactionLink seeds one ledger row. TransactionID "" -> NULL (a
// tombstone when Status is "linked"); Status defaults to "linked".
type ImportTransactionLink struct {
	ID                    string
	SourceID              string
	RunID                 string // "" -> NULL
	EventID               string // "" -> NULL
	ExternalAccountID     string
	ExternalTransactionID string
	TransactionID         string
	Status                string
	ExternalPayee         string
	ExternalDescription   string
	ExternalAmount        string // decimal text, e.g. "12.50000000"
	ExternalCurrency      string // "" -> NULL
	ExternalPostedAt      time.Time
	AssignedBy            string // "" -> NULL
}

func (b *Builder) ImportTransactionLink(l ImportTransactionLink) string {
	b.t.Helper()
	id := b.orNewID(l.ID)
	status := l.Status
	if status == "" {
		status = "linked"
	}
	if l.ExternalAmount == "" {
		l.ExternalAmount = "0.00000000"
	}
	posted := l.ExternalPostedAt
	if posted.IsZero() {
		posted = b.now()
	}
	b.insert(`INSERT INTO import_transaction_links (id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, NULL, NULL, NULL, ?, ?)`,
		id, l.SourceID, nullable(l.RunID), nullable(l.EventID), l.ExternalAccountID, l.ExternalTransactionID, nullable(l.TransactionID), status,
		l.ExternalPayee, l.ExternalDescription, l.ExternalAmount, nullable(l.ExternalCurrency), posted, b.now(), nullable(l.AssignedBy))
	return id
}

// ImportAccountLink seeds one import_account_links row. Mode defaults to
// "import"; ExternalCurrency/AccountID "" -> NULL (AccountID must be set
// unless Mode is "ignore" — schema CHECK).
type ImportAccountLink struct {
	ID                string
	SourceID          string
	ExternalAccountID string
	ExternalName      string
	ExternalCurrency  string
	AccountID         string
	Mode              string
}

func (b *Builder) ImportAccountLink(l ImportAccountLink) string {
	b.t.Helper()
	id := b.orNewID(l.ID)
	mode := l.Mode
	if mode == "" {
		mode = "import"
	}
	name := l.ExternalName
	if name == "" {
		name = l.ExternalAccountID
	}
	now := b.now()
	b.insert(`INSERT INTO import_account_links (id, source_id, external_account_id, external_name, external_currency, account_id, mode, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, l.SourceID, l.ExternalAccountID, name, nullable(l.ExternalCurrency), nullable(l.AccountID), mode, now, now)
	return id
}

// ImportPendingTransaction seeds one stored hold. Amount "" -> "-1.00",
// Currency "" -> "USD"; FirstSeenAt/LastSeenAt zero -> the builder's now.
type ImportPendingTransaction struct {
	ID, AccountLinkID, ExternalID, Amount, Currency, Payee, Description string
	TransactedAt                                                        *time.Time
	FirstSeenAt, LastSeenAt                                             time.Time
}

func (b *Builder) ImportPendingTransaction(p ImportPendingTransaction) string {
	b.t.Helper()
	id := b.orNewID(p.ID)
	if p.Amount == "" {
		p.Amount = "-1.00"
	}
	if p.Currency == "" {
		p.Currency = "USD"
	}
	now := b.now()
	if p.FirstSeenAt.IsZero() {
		p.FirstSeenAt = now
	}
	if p.LastSeenAt.IsZero() {
		p.LastSeenAt = now
	}
	b.insert(`INSERT INTO import_pending_transactions (id, account_link_id, external_id, amount, currency, payee, description, transacted_at, first_seen_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, p.AccountLinkID, p.ExternalID, p.Amount, p.Currency, p.Payee, p.Description, p.TransactedAt, p.FirstSeenAt, p.LastSeenAt)
	return id
}

// ImportAccountLinkPendingState sets a link's pending_applied_seq and
// pending_checked_at (nil -> NULL).
func (b *Builder) ImportAccountLinkPendingState(linkID string, appliedSeq int64, checkedAt *time.Time) {
	b.t.Helper()
	b.insert(`UPDATE import_account_links SET pending_applied_seq = ?, pending_checked_at = ? WHERE id = ?`, appliedSeq, checkedAt, linkID)
}

func (b *Builder) ImportSourcePendingFetchSeq(sourceID string, seq int64) {
	b.t.Helper()
	b.insert(`UPDATE import_sources SET pending_fetch_seq = ? WHERE id = ?`, seq, sourceID)
}

// ImportEvent seeds one inbox row. Status defaults to "processed";
// PayloadHash "" -> sha256(Payload); ParseError "" -> NULL; ReceivedAt zero -> now.
type ImportEvent struct {
	ID          string
	SourceID    string
	Payload     string
	PayloadHash string
	Status      string
	ParseError  string
	ReceivedAt  time.Time
}

func (b *Builder) ImportEvent(e ImportEvent) string {
	b.t.Helper()
	id := b.orNewID(e.ID)
	status := e.Status
	if status == "" {
		status = "processed"
	}
	hash := e.PayloadHash
	if hash == "" {
		sum := sha256.Sum256([]byte(e.Payload))
		hash = hex.EncodeToString(sum[:])
	}
	received := e.ReceivedAt
	if received.IsZero() {
		received = b.now()
	}
	b.insert(`INSERT INTO import_events (id, source_id, run_id, payload, payload_hash, status, parse_error, received_at)
		VALUES (?, ?, NULL, ?, ?, ?, ?, ?)`,
		id, e.SourceID, e.Payload, hash, status, nullable(e.ParseError), received)
	return id
}

// ImportRun seeds one import_runs row. Params defaults to "{}", Status to
// "completed", Errors to "[]"; Trigger is always seeded as "manual" (the
// only value stage 1/2 ever wrote).
type ImportRun struct {
	ID, UserID, SourceID, Provider, Params, Status         string
	ImportedCount, MatchedCount, SkippedCount, FailedCount int
	QueuedCount, AmountsUpdatedCount                       int
	Errors                                                 string // JSON, default "[]"
	StartedAt                                              time.Time
	FinishedAt                                             *time.Time
}

func (b *Builder) ImportRun(r ImportRun) string {
	b.t.Helper()
	id := b.orNewID(r.ID)
	if r.Params == "" {
		r.Params = "{}"
	}
	if r.Status == "" {
		r.Status = model.ImportRunStatusCompleted
	}
	if r.Errors == "" {
		r.Errors = "[]"
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = b.now()
	}
	var finishedAt any
	if r.FinishedAt != nil {
		finishedAt = *r.FinishedAt
	}
	b.insert(`INSERT INTO import_runs (id, user_id, source_id, provider, params, status, imported_count, matched_count, skipped_count, failed_count, queued_count, amounts_updated_count, trigger, errors, started_at, finished_at)
	          VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.UserID, r.SourceID, r.Provider, r.Params, r.Status, r.ImportedCount, r.MatchedCount, r.SkippedCount, r.FailedCount,
		r.QueuedCount, r.AmountsUpdatedCount, model.ImportRunTriggerManual, r.Errors, r.StartedAt, finishedAt)
	return id
}

// ImportRule seeds one import_rules row plus its label join rows. Action
// defaults to "classify", MatchField to "external_payee", MatchType to
// "contains", MatchValue to "Rule"; SourceID/CategoryID/PayeeID/TagID
// "" -> NULL.
type ImportRule struct {
	ID              string
	UserID          string
	SourceID        string // "" -> NULL (every source)
	Action          string // default classify
	MatchField      string // default external_payee
	MatchType       string // default contains
	MatchValue      string // default "Rule"
	IsCaseSensitive bool
	CategoryID      string // "" -> NULL
	PayeeID         string
	TagID           string
	LabelIDs        []string
	Priority        int
}

func (b *Builder) ImportRule(r ImportRule) string {
	b.t.Helper()
	id := b.orNewID(r.ID)
	if r.Action == "" {
		r.Action = "classify"
	}
	if r.MatchField == "" {
		r.MatchField = "external_payee"
	}
	if r.MatchType == "" {
		r.MatchType = "contains"
	}
	if r.MatchValue == "" {
		r.MatchValue = "Rule"
	}
	now := b.now()
	b.insert(`INSERT INTO import_rules (id, user_id, source_id, action, match_field, match_type, match_value, is_case_sensitive, target_category_id, target_payee_id, target_tag_id, priority, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, r.UserID, nullable(r.SourceID), r.Action, r.MatchField, r.MatchType, r.MatchValue, r.IsCaseSensitive,
		nullable(r.CategoryID), nullable(r.PayeeID), nullable(r.TagID), r.Priority, now, now)
	for _, l := range r.LabelIDs {
		b.insert(`INSERT INTO import_rule_labels (rule_id, label_id) VALUES (?, ?)`, id, l)
	}
	return id
}

// ImportCredentialKey seeds one import_credential_keys row (unique per user).
// KDF defaults to a representative PBKDF2 config JSON.
type ImportCredentialKey struct {
	UserID, WrappedDataKey, KDF string
}

func (b *Builder) ImportCredentialKey(k ImportCredentialKey) {
	b.t.Helper()
	if k.KDF == "" {
		k.KDF = `{"alg":"PBKDF2-SHA256","salt":"c2FsdA==","iterations":600000}`
	}
	now := b.now()
	b.insert(`INSERT INTO import_credential_keys (user_id, wrapped_data_key, kdf, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		k.UserID, k.WrappedDataKey, k.KDF, now, now)
}

// ImportSuggestion seeds one open AI rule suggestion with its link rows.
type ImportSuggestion struct {
	ID         string
	UserID     string
	MatchField string // default external_payee
	MatchText  string // default "Rule"
	CategoryID string // "" -> NULL
	PayeeID    string
	Type       string // default expense
	Status     string // default open
	LinkIDs    []string
}

func (b *Builder) ImportSuggestion(s ImportSuggestion) string {
	b.t.Helper()
	id := b.orNewID(s.ID)
	if s.MatchField == "" {
		s.MatchField = "external_payee"
	}
	if s.MatchText == "" {
		s.MatchText = "Rule"
	}
	if s.Status == "" {
		s.Status = "open"
	}
	if s.Type == "" {
		s.Type = "expense"
	}
	now := b.now()
	b.insert(`INSERT INTO import_suggestions (id, user_id, match_field, match_text, category_id, payee_id, transaction_type, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, s.UserID, s.MatchField, s.MatchText, nullable(s.CategoryID), nullable(s.PayeeID), s.Type, s.Status, now, now)
	for _, l := range s.LinkIDs {
		b.insert(`INSERT INTO import_suggestion_links (suggestion_id, link_id) VALUES (?, ?)`, id, l)
	}
	return id
}
