// Package activity holds the codes of the audit log and the
// accumulators that carry one request's or one tool call's activity from the
// edge, through the use cases, to the recorder. Rows hold these fixed codes and
// ids only, never text from the user's data.
package activity

import (
	"slices"

	"github.com/econumo/econumo/internal/shared/vo"
)

type Subject string

type Verb string

type Kind string

type Outcome string

// Source says what a row is attributed to: an OAuth client (an app or an MCP
// client) or a personal access token, whose id stands in for both the client
// and the grant.
type Source string

const (
	SourceApp   Source = "app"
	SourceToken Source = "token"
)

const (
	KindRead  Kind = "read"
	KindWrite Kind = "write"
)

const (
	OutcomeOK      Outcome = "ok"
	OutcomeRefused Outcome = "refused"
	OutcomeFailed  Outcome = "failed"
)

const (
	SubjectAccount          Subject = "account"
	SubjectAI               Subject = "ai"
	SubjectBudget           Subject = "budget"
	SubjectBudgetAccount    Subject = "budget_account"
	SubjectBudgetElement    Subject = "budget_element"
	SubjectBudgetFolder     Subject = "budget_folder"
	SubjectCategory         Subject = "category"
	SubjectComment          Subject = "comment"
	SubjectConnection       Subject = "connection"
	SubjectCurrency         Subject = "currency"
	SubjectCurrencyRate     Subject = "currency_rate"
	SubjectDebt             Subject = "debt"
	SubjectDebtRateChange   Subject = "debt_rate_change"
	SubjectDebtStatement    Subject = "debt_statement"
	SubjectEnvelope         Subject = "envelope"
	SubjectFolder           Subject = "folder"
	SubjectImportEvent      Subject = "import_event"
	SubjectImportRule       Subject = "import_rule"
	SubjectImportRun        Subject = "import_run"
	SubjectImportSuggestion Subject = "import_suggestion"
	SubjectLabel            Subject = "label"
	SubjectNotification     Subject = "notification"
	SubjectPayee            Subject = "payee"
	SubjectPlan             Subject = "plan"
	SubjectProfile          Subject = "profile"
	SubjectRecurring        Subject = "recurring"
	SubjectReport           Subject = "report"
	SubjectRequest          Subject = "request"
	SubjectSettings         Subject = "settings"
	SubjectTag              Subject = "tag"
	SubjectTransaction      Subject = "transaction"
)

const (
	VerbRead       Verb = "read"
	VerbAdded      Verb = "added"
	VerbChanged    Verb = "changed"
	VerbDeleted    Verb = "deleted"
	VerbMoved      Verb = "moved"
	VerbMerged     Verb = "merged"
	VerbArchived   Verb = "archived"
	VerbUnarchived Verb = "unarchived"
	VerbHidden     Verb = "hidden"
	VerbShown      Verb = "shown"
	VerbReordered  Verb = "reordered"
	VerbImported   Verb = "imported"
	VerbExported   Verb = "exported"
	VerbPreviewed  Verb = "previewed"
	VerbSkipped    Verb = "skipped"
	VerbRestored   Verb = "restored"
	VerbRetried    Verb = "retried"
	VerbDiscarded  Verb = "discarded"
	VerbApplied    Verb = "applied"
	VerbAccepted   Verb = "accepted"
	VerbDismissed  Verb = "dismissed"
	VerbPosted     Verb = "posted"
	VerbCompleted  Verb = "completed"
	VerbReopened   Verb = "reopened"
	VerbReset      Verb = "reset"
	VerbPaidOff    Verb = "paid_off"
	VerbCopied     Verb = "copied"
	VerbRemoved    Verb = "removed"
	VerbDenied     Verb = "denied"
	VerbSent       Verb = "sent"
	VerbReceived   Verb = "received"
	VerbAsked      Verb = "asked"
	VerbDecided    Verb = "decided"
)

var subjects = sortedSet([]Subject{
	SubjectAccount, SubjectAI, SubjectBudget, SubjectBudgetAccount, SubjectBudgetElement, SubjectBudgetFolder,
	SubjectCategory, SubjectComment, SubjectConnection, SubjectCurrency, SubjectCurrencyRate, SubjectDebt,
	SubjectDebtRateChange, SubjectDebtStatement, SubjectEnvelope, SubjectFolder, SubjectImportEvent,
	SubjectImportRule, SubjectImportRun, SubjectImportSuggestion, SubjectLabel, SubjectNotification,
	SubjectPayee, SubjectPlan, SubjectProfile, SubjectRecurring, SubjectReport, SubjectRequest,
	SubjectSettings, SubjectTag, SubjectTransaction,
})

var verbs = sortedSet([]Verb{
	VerbRead, VerbAdded, VerbChanged, VerbDeleted, VerbMoved, VerbMerged, VerbArchived, VerbUnarchived,
	VerbHidden, VerbShown, VerbReordered, VerbImported, VerbExported, VerbPreviewed, VerbSkipped,
	VerbRestored, VerbRetried, VerbDiscarded, VerbApplied, VerbAccepted, VerbDismissed, VerbPosted,
	VerbCompleted, VerbReopened, VerbReset, VerbPaidOff, VerbCopied, VerbRemoved, VerbDenied, VerbSent,
	VerbReceived, VerbAsked, VerbDecided,
})

func sortedSet[T ~string](s []T) []T {
	slices.Sort(s)
	return slices.Compact(s)
}

// Subjects returns the closed set of subjects, sorted.
func Subjects() []Subject { return slices.Clone(subjects) }

// Verbs returns the closed set of verbs, sorted.
func Verbs() []Verb { return slices.Clone(verbs) }

func (s Subject) Valid() bool {
	_, ok := slices.BinarySearch(subjects, s)
	return ok
}

func (v Verb) Valid() bool {
	_, ok := slices.BinarySearch(verbs, v)
	return ok
}

type Action struct {
	Subject Subject
	Verb    Verb
	Kind    Kind
}

// Generic is the action of a request that was not admitted, and of an app's
// admitted request to a route with no action of its own.
func Generic(kind Kind) Action {
	return Action{Subject: SubjectRequest, Verb: VerbDenied, Kind: kind}
}

// Unclassified is the action of a personal token's admitted request to a route
// no app may call: the token was allowed there, so it is not "denied", but the
// route has no subject of its own.
func Unclassified(kind Kind) Action {
	if kind == KindRead {
		return Action{Subject: SubjectRequest, Verb: VerbRead, Kind: KindRead}
	}
	return Action{Subject: SubjectRequest, Verb: VerbSent, Kind: KindWrite}
}

// IsGeneric covers every request action, Generic and Unclassified alike: none
// names a route, a resource or a run-time verb.
func (a Action) IsGeneric() bool {
	return a.Subject == SubjectRequest
}

// OutcomeForStatus maps a response status: 2xx is ok, a handled refusal (4xx)
// is refused, anything else (5xx, a redirect, no status at all) failed.
func OutcomeForStatus(status int) Outcome {
	switch {
	case status >= 200 && status < 300:
		return OutcomeOK
	case status >= 400 && status < 500:
		return OutcomeRefused
	default:
		return OutcomeFailed
	}
}

type Attribution struct {
	UserID, ClientID, GrantID vo.Id
	AppName                   string
	Source                    Source
}

type Event struct {
	Attribution
	Action
	Outcome Outcome
	// Folded marks a refusal by the per-grant ceiling, which the recorder folds
	// into one row per grant and minute.
	Folded       bool
	ResourceType Subject
	ResourceID   string
}

// Sink receives finished events; Record never blocks.
type Sink interface{ Record(Event) }
