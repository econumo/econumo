package model

import (
	"encoding/json"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	ImportProviderSimpleFIN   = "simplefin"
	ImportProviderCSV         = "csv"
	ImportProviderAppleWallet = "apple-wallet"

	ImportSourceStatusActive = "active"

	ImportEventStatusProcessed = "processed"
	ImportEventStatusFailed    = "failed"
	ImportEventStatusDiscarded = "discarded"

	ImportLinkStatusLinked  = "linked"
	ImportLinkStatusQueued  = "queued"
	ImportLinkStatusSkipped = "skipped"

	ImportRunStatusRunning   = "running"
	ImportRunStatusCompleted = "completed"
	ImportRunStatusFailed    = "failed"
	ImportRunStatusPartial   = "partial"

	ImportRunTriggerManual = "manual"

	ImportSyncIntervalDefaultHours = 24
	ImportSyncIntervalMaxHours     = 30 * 24

	ImportAccountLinkModeImport = "import"
	ImportAccountLinkModeIgnore = "ignore"
)

// ImportRunError is one entry of a run's error list: a bridge-level message
// (ExternalAccountId "") or a per-account failure that left the rest of the
// run intact. Code is an error catalogue code ("" for text the bridge sent
// or a per-account failure): Message is then only an English fallback, and
// the client renders the code, with the source's name, in the user's language.
type ImportRunError struct {
	ExternalAccountId string `json:"externalAccountId"`
	Message           string `json:"message"`
	Code              string `json:"code"`
}

// Push providers deliver one event per tap and see the transaction before
// the bank posts it; pull providers see the posted record. The matcher
// treats the two differently (a push link is the "tip" a later bank record
// adopts).
func ImportProviderIsPush(provider string) bool {
	return provider == ImportProviderAppleWallet
}

type ImportSource struct {
	ID                   vo.Id
	UserID               vo.Id
	Provider             string
	Name                 string
	CredentialCiphertext *string
	Status               string
	LastSyncedAt         *time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
	// PendingEnabled is the owner's "Show pending transactions" switch: it
	// hides a bridge's holds, never stops a sync from storing them.
	PendingEnabled bool
	// SyncIntervalHours is how long the app's sync button leaves the source
	// alone after a sync; a sync from the source's own page ignores it.
	SyncIntervalHours int
	// ConnectionNumber and LoginID belong to "ebridge:" sources. The number is
	// raised to end every copy of the connection; the login id names the bank
	// sign-in the accounts came from, "" after "Sign out all devices".
	// Connected is false until the first sign-in succeeded.
	ConnectionNumber int64
	LoginID          string
	Connected        bool
}

// ImportAccountLink is the user's decision for one external account (a
// card name for Apple Wallet): import into AccountID, or ignore. AccountID
// is nil only in ignore mode (schema CHECK). ExternalCurrency is the
// currency the provider reported for the card, recorded when the link is
// created so a currency drift can be refused later.
type ImportAccountLink struct {
	ID                vo.Id
	SourceID          vo.Id
	ExternalAccountID string
	ExternalName      string
	ExternalCurrency  *string
	AccountID         *vo.Id
	Mode              string
	CreatedAt         time.Time
	UpdatedAt         time.Time
	PendingCheckedAt  *time.Time // set only by a complete view
	PendingAppliedSeq int64      // the fetch number of the last pending write
	PendingFetchedAt  *time.Time // when the bridge read the bank for that write
}

type ImportEvent struct {
	ID          vo.Id
	SourceID    vo.Id
	RunID       *vo.Id
	Payload     string
	PayloadHash string
	Status      string
	ParseError  *string
	ReceivedAt  time.Time
}

type ImportRun struct {
	ID                  vo.Id
	UserID              vo.Id
	SourceID            vo.Id
	Provider            string
	Params              string
	Status              string
	ImportedCount       int
	MatchedCount        int
	SkippedCount        int
	FailedCount         int
	QueuedCount         int
	AmountsUpdatedCount int
	Trigger             string
	Errors              []ImportRunError
	StartedAt           time.Time
	FinishedAt          *time.Time
}

// ImportCredentialKey is the wrapped data-encryption key backing a user's
// stored provider credentials (SimpleFIN, etc). KDF is opaque JSON the
// client controls (algorithm, salt, iterations); the server never inspects it.
type ImportCredentialKey struct {
	UserID         vo.Id
	WrappedDataKey string
	KDF            string
	// Revision rises with every write, so a browser replaces only the key it
	// has read.
	Revision int64
	// PublicKey is what the server encrypts bridge connections to; the private
	// half is encrypted with the data key. Both are "" for an older key.
	PublicKey            string
	PrivateKeyCiphertext string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// EBridgeConnection is the stored connection of an "ebridge:" source, readable
// only with the user's passphrase.
type EBridgeConnection struct {
	ConnectionID string
	Ciphertext   string
	Revision     int64
}

// EBridgeTicket is what a bridge needs to end one connection at the bank. The
// bridge sealed it; Econumo only passes it back.
type EBridgeTicket struct {
	ConnectionID string
	Provider     string
	Ticket       string
	Attempts     int64
}

type ImportSourceRef struct {
	ID     vo.Id
	UserID vo.Id
}

// ImportTransactionLink is one ledger row: what an external transaction id
// became. A linked row whose TransactionID is nil is a tombstone — the user
// deleted the transaction, and the external id must never be re-imported.
type ImportTransactionLink struct {
	ID                    vo.Id
	SourceID              vo.Id
	RunID                 *vo.Id
	EventID               *vo.Id
	ExternalAccountID     string
	ExternalTransactionID string
	TransactionID         *vo.Id
	Status                string
	ExternalPayee         string
	ExternalDescription   string
	ExternalAmount        string
	ExternalCurrency      *string
	ExternalPostedAt      time.Time
	AppliedCategoryID     *vo.Id
	AppliedPayeeID        *vo.Id
	AppliedTagID          *vo.Id
	AppliedRuleID         *vo.Id
	ImportedAt            time.Time
	AssignedBy            ImportAssignedBy
}

// ImportAssignedBy says who wrote the transaction's current classification
// through the import system. None covers the import's own data, an adopted
// transaction, a queued row the user filled in and a skip: a skip rule's id
// sits on AppliedRuleID without classifying anything.
type ImportAssignedBy string

const (
	ImportAssignedByNone ImportAssignedBy = ""
	ImportAssignedByRule ImportAssignedBy = "rule"
	ImportAssignedByAI   ImportAssignedBy = "ai"
)

// A queued row is not "seen": the user has not decided yet, so the same
// external id may be re-offered by a later sync.
func (l ImportTransactionLink) IsSeen() bool { return l.Status != ImportLinkStatusQueued }

func (l ImportTransactionLink) IsTombstone() bool {
	return l.Status == ImportLinkStatusLinked && l.TransactionID == nil
}

// IngestEvent is one normalized external transaction, the matcher's input.
// Amount is the absolute value as a decimal string; Type carries the sign.
type IngestEvent struct {
	ExternalAccountID     string
	ExternalTransactionID string
	Type                  TransactionType
	Amount                string
	Currency              string
	PostedAt              time.Time
	Payee                 string
	Description           string
}

// ImportCandidate is an existing transaction the matcher may adopt, with the
// ledger rows already pointing at it.
//
// A transfer is presented as the leg the matched account sees: expense with
// the source amount on its source account, income with the recipient amount
// on its recipient account. Transfer marks it so a link from the other leg
// does not hide it.
type ImportCandidate struct {
	TransactionID vo.Id
	Type          TransactionType
	Transfer      bool
	Amount        string
	SpentAt       time.Time
	Links         []ImportCandidateLink
}

type ImportCandidateLink struct {
	SourceID          vo.Id
	Provider          string
	ExternalAccountID string
	ExternalAmount    string
	ExternalPayee     string
}

// ExternalAccount is a pull provider's account row before it is linked to an
// owned account.
type ExternalAccount struct {
	ID       string
	Name     string
	Currency string // ISO code as reported; may be a non-ISO string for crypto/custom, passed through
	Balance  string // decimal text as reported
	OrgName  string
}

// ExternalTransaction is one provider row before parsing; Raw is stored
// verbatim as the event payload so a retry re-parses exactly what arrived.
type ExternalTransaction struct {
	ExternalAccountID string
	ID                string
	Amount            string // signed decimal text as reported ("-12.50")
	Posted            int64  // unix seconds
	Payee             string
	Description       string
	Raw               json.RawMessage
}

// ExternalPendingTransaction is a hold the bank has not booked yet. It is never
// a transaction: it settles under another id and often another amount.
type ExternalPendingTransaction struct {
	ExternalAccountID string
	ID                string
	Amount            string // signed decimal text as reported, trimmed
	Payee             string
	Description       string
	At                *time.Time // UTC; nil when the bank gave no time
}

// ImportPendingTransaction is a stored hold of one account mapping.
type ImportPendingTransaction struct {
	ID            vo.Id
	AccountLinkID vo.Id
	ExternalID    string
	Amount        string // verbatim
	Currency      string
	Payee         string
	Description   string
	TransactedAt  *time.Time
	FirstSeenAt   time.Time
	LastSeenAt    time.Time
}

// ImportPendingView is one stored row with what the read needs about its
// mapping and source.
type ImportPendingView struct {
	ImportPendingTransaction
	AccountID        vo.Id
	Mode             string
	PendingCheckedAt *time.Time
	SourceID         vo.Id
	SourceUserID     vo.Id
	Provider         string
	SourcePending    bool
	SourceName       string
}

const (
	ImportRuleActionClassify = "classify"
	ImportRuleActionSkip     = "skip"

	ImportRuleMatchFieldDescription   = "description"
	ImportRuleMatchFieldExternalPayee = "external_payee"

	ImportRuleMatchTypeExact    = "exact"
	ImportRuleMatchTypeContains = "contains"
	ImportRuleMatchTypePrefix   = "prefix"

	// MaxImportRuleLabels mirrors the transaction feature's per-row label cap.
	MaxImportRuleLabels = 10

	ImportRuleScopeRun    = "run"
	ImportRuleScopeSource = "source"
	ImportRuleScopeAll    = "all"
)

type ImportRule struct {
	ID               vo.Id
	UserID           vo.Id
	SourceID         *vo.Id // nil = every source
	Action           string
	MatchField       string
	MatchType        string
	MatchValue       string
	IsCaseSensitive  bool
	TargetCategoryID *vo.Id
	TargetPayeeID    *vo.Id
	TargetTagID      *vo.Id
	LabelIDs         []vo.Id
	Priority         int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ImportClassification is what the pipeline decided for one row: the ids
// written to the transaction and snapshotted on the ledger as applied_*.
type ImportClassification struct {
	CategoryID *vo.Id
	PayeeID    *vo.Id
	TagID      *vo.Id
	LabelIDs   []vo.Id
	RuleID     *vo.Id // the first classify rule that contributed, nil when none fired
}

const (
	ImportSuggestionStatusOpen     = "open"
	ImportSuggestionStatusAccepted = "accepted"
)

type ImportSuggestion struct {
	ID         vo.Id
	UserID     vo.Id // the account owner
	MatchField string
	MatchText  string // normalized
	CategoryID *vo.Id
	PayeeID    *vo.Id
	// PayeeName is a payee the owner does not have yet, for a well-known
	// merchant; set only when PayeeID is nil.
	PayeeName *string
	Type      TransactionType // expense or income: every row it offers is of this type
	Status    string
	LinkIDs   []vo.Id // filled by the read methods
	CreatedAt time.Time
	UpdatedAt time.Time
}
