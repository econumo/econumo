package model

import (
	"encoding/base64"
	"regexp"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/shared/errs"
)

const (
	maxEBridgeConnectionBytes = 1 << 20
	maxEBridgeAnswers         = 8
	// minEBridgeSession is 128 random bits in base64url.
	minEBridgeSession = 22

	CallBridgeKindAsk      = "ask"
	CallBridgeKindAccounts = "accounts"
	CallBridgeKindError    = "error"

	// Econumo's own errors: another device works with the connection, or has
	// replaced the one this request starts from.
	CallBridgeErrorBusy     = "busy"
	CallBridgeErrorOutdated = "outdated"
)

var ebridgeWireIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ValidEBridgeWireID is the format of every id a request or a question
// carries. None can hold a line feed, which separates them in the info text of
// an encrypted answer.
func ValidEBridgeWireID(id string) bool { return ebridgeWireIDRe.MatchString(id) }

func invalidField(key string) errs.FieldError {
	return errs.FieldError{Key: key, Message: "This value is not valid.", Code: errs.CodeInvalidFormat}
}

type StartBridgeConnectionRequest struct {
	Provider string `json:"provider"`
	// SourceId goes on with this source; without it a new one is made, since a
	// user may have several logins at one service.
	SourceId string `json:"sourceId"`
}

func (r StartBridgeConnectionRequest) Validate() error {
	return requireNonBlank("provider", r.Provider)
}

type StartBridgeConnectionResult struct {
	SourceId     string `json:"sourceId"`
	ConnectionId string `json:"connectionId"`
	// AnswerKey is the bridge's public key for encrypted answers, "" when it
	// has none.
	AnswerKey string `json:"answerKey"`
}

// CallBridgeRequest is one step of a sign-in or a sync at a bridge. Session,
// Connection, Answers and AnswersSealed are secrets: they are passed on and
// never stored, logged or repeated in an error. A returned connection is
// stored encrypted to the user's key.
type CallBridgeRequest struct {
	SourceId     string `json:"sourceId"`
	ConnectionId string `json:"connectionId"`
	// Revision is that of the stored connection the session starts from, 0 for
	// none, and then the newest a result has returned.
	Revision     int64   `json:"revision"`
	Session      string  `json:"session"`
	Connection   *string `json:"connection"`
	BalancesOnly bool    `json:"balancesOnly"`
	StartDate    string  `json:"startDate"`
	EndDate      string  `json:"endDate"`
	Interactive  bool    `json:"interactive"`
	Ask          string  `json:"ask"`
	// Answers is null when nothing is answered; {} answers a question with OK.
	Answers       map[string]string `json:"answers"`
	AnswersSealed string            `json:"answersSealed"`
}

func (r CallBridgeRequest) Validate() error {
	if err := requireNonBlank("sourceId", r.SourceId); err != nil {
		return err
	}
	var fields []errs.FieldError
	check := func(ok bool, key string) {
		if !ok {
			fields = append(fields, invalidField(key))
		}
	}
	check(ValidEBridgeWireID(r.ConnectionId), "connectionId")
	check(r.Revision >= 0, "revision")
	check(ValidEBridgeWireID(r.Session) && len(r.Session) >= minEBridgeSession, "session")
	check(r.Connection == nil || len(*r.Connection) <= maxEBridgeConnectionBytes, "connection")
	check(r.Ask == "" || ValidEBridgeWireID(r.Ask), "ask")
	if !r.BalancesOnly {
		for _, f := range []struct{ key, val string }{{"startDate", r.StartDate}, {"endDate", r.EndDate}} {
			_, err := time.Parse(ImportDateLayout, f.val)
			check(err == nil, f.key)
		}
	}
	answersOK := r.Answers == nil || (r.Ask != "" && r.AnswersSealed == "" && len(r.Answers) <= maxEBridgeAnswers)
	for id := range r.Answers {
		answersOK = answersOK && ValidEBridgeWireID(id)
	}
	check(answersOK, "answers")
	if r.AnswersSealed != "" {
		_, err := base64.RawURLEncoding.Strict().DecodeString(r.AnswersSealed)
		check(err == nil && r.Ask != "" && !strings.ContainsAny(r.AnswersSealed, "\r\n"), "answersSealed")
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

// CallBridgeResult holds what Kind names: Ask, Error (with RetryAfter), or
// Accounts, with Run when dates were asked for. Connection, when not empty,
// replaces the browser's copy whatever the kind; it is already stored, as
// Revision.
type CallBridgeResult struct {
	Kind         string                  `json:"kind"`
	Ask          *EBridgeQuestion        `json:"ask"`
	Error        string                  `json:"error"`
	RetryAfter   int                     `json:"retryAfter"`
	NoAnswer     bool                    `json:"noAnswer"`
	Connection   string                  `json:"connection"`
	Revision     int64                   `json:"revision"`
	AnswerKey    string                  `json:"answerKey"`
	Accounts     []ExternalAccountResult `json:"accounts"`
	Run          *ImportRunResult        `json:"run"`
	PendingCount int                     `json:"pendingCount"`
}

// GetBridgeConnectionResult: Ciphertext is "" while nothing is stored. It opens
// with the user's passphrase only.
type GetBridgeConnectionResult struct {
	ConnectionId string `json:"connectionId"`
	Revision     int64  `json:"revision"`
	Ciphertext   string `json:"ciphertext"`
	// LastRunAt is when any device last synced the source.
	LastRunAt string `json:"lastRunAt"`
}

type CancelBridgeSessionRequest struct {
	SourceId     string `json:"sourceId"`
	ConnectionId string `json:"connectionId"`
	Session      string `json:"session"`
}

func (r CancelBridgeSessionRequest) Validate() error {
	if err := requireNonBlank("sourceId", r.SourceId); err != nil {
		return err
	}
	var fields []errs.FieldError
	for _, f := range []struct{ key, val string }{{"connectionId", r.ConnectionId}, {"session", r.Session}} {
		if !ValidEBridgeWireID(f.val) {
			fields = append(fields, invalidField(f.key))
		}
	}
	if len(fields) > 0 {
		return errs.NewValidation("Validation failed", fields...)
	}
	return nil
}

type CancelBridgeSessionResult struct{}

type SignOutBridgeRequest struct {
	SourceId string `json:"sourceId"`
}

func (r SignOutBridgeRequest) Validate() error { return requireNonBlank("sourceId", r.SourceId) }

type SignOutBridgeResult struct {
	Item ImportSourceResult `json:"item"`
}

// SearchBankListRequest: Query is what the user typed; it is never logged.
type SearchBankListRequest struct {
	Query string
	// Remote asks the bridges that search elsewhere, and answers with what they
	// add to the search without it.
	Remote bool
	// Countries are two-letter codes; their services come first among equal
	// matches.
	Countries []string
}

// BankSearchResult is one way to connect a bank. Via names the intermediary
// the user needs an account with, "" for a direct connection. Bridge is the
// operator's name of the bridge.
type BankSearchResult struct {
	Provider          string `json:"provider"`
	Name              string `json:"name"`
	Via               string `json:"via"`
	Bridge            string `json:"bridge"`
	Logo              string `json:"logo"`
	NeedsNewerVersion bool   `json:"needsNewerVersion"`
	SignupUrl         string `json:"signupUrl"`
	// BanksUrl is a page where the user can look whether the service knows their bank.
	BanksUrl string `json:"banksUrl"`
	// Countries are two-letter codes, those the whole service works in.
	Countries []string `json:"countries"`
	// Hub: a service that reaches many banks, more than it may list.
	Hub bool `json:"hub"`
}

type SearchBankListResult struct {
	Items []BankSearchResult `json:"items"`
	// MoreBanks: without a query, some banks are only found by one.
	MoreBanks bool `json:"moreBanks"`
}
