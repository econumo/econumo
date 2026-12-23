// Package sfdoc reads the accounts document SimpleFIN bridges and Econumo
// bridges share.
package sfdoc

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
)

var SignedDecimalRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

type document struct {
	Errors   []json.RawMessage `json:"errors"`
	Accounts []struct {
		Org struct {
			Name string `json:"name"`
		} `json:"org"`
		ID           string            `json:"id"`
		Name         string            `json:"name"`
		Currency     string            `json:"currency"`
		Balance      string            `json:"balance"`
		Transactions []json.RawMessage `json:"transactions"`
	} `json:"accounts"`
}

type Transaction struct {
	ID          string `json:"id"`
	Posted      int64  `json:"posted"`
	Amount      string `json:"amount"`
	Description string `json:"description"`
	Payee       string `json:"payee"`
	Pending     bool   `json:"pending"`
}

// Read keeps the holds apart from the booked rows when the answer may carry
// them, and drops them otherwise.
func Read(r io.Reader, pending bool) (*imports.FetchResult, error) {
	var doc document
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	out := &imports.FetchResult{
		Accounts: []model.ExternalAccount{}, Transactions: []model.ExternalTransaction{}, Warnings: warnings(doc.Errors),
		PendingAsked: pending, ErrorsReported: len(doc.Errors) > 0,
	}
	for _, a := range doc.Accounts {
		out.Accounts = append(out.Accounts, model.ExternalAccount{ID: a.ID, Name: a.Name, Currency: a.Currency, Balance: a.Balance, OrgName: a.Org.Name})
		for _, raw := range a.Transactions {
			if out.PendingAsked {
				// Read before the typed decode: a malformed hold must not
				// become a failed event, it is dropped instead.
				var flag struct {
					Pending bool `json:"pending"`
				}
				if json.Unmarshal(raw, &flag) == nil && flag.Pending {
					if p, ok := readPending(a.ID, raw); ok {
						out.Pending = append(out.Pending, p)
					}
					continue
				}
			}
			var t Transaction
			if err := json.Unmarshal(raw, &t); err != nil {
				// A row the client cannot read is still forwarded so the
				// parser records it as a failed event: dropping it here would
				// lose it from the run with nothing to show the user.
				out.Transactions = append(out.Transactions, model.ExternalTransaction{ExternalAccountID: a.ID, Raw: raw})
				continue
			}
			if t.Pending {
				continue // pending rows change id and amount when they settle
			}
			out.Transactions = append(out.Transactions, model.ExternalTransaction{
				ExternalAccountID: a.ID, ID: t.ID, Amount: t.Amount, Posted: t.Posted, Payee: t.Payee, Description: t.Description, Raw: raw,
			})
		}
	}
	return out, nil
}

// maxPendingTime is 9999-12-31 23:59:59 UTC, the last second both engines'
// timestamp columns hold.
const maxPendingTime = 253402300799

const maxPendingText = 255

// maxPendingScale is the app's money scale: a longer amount could not be
// shown as the bank sent it.
const maxPendingScale = 8

func fractionDigits(amount string) int {
	if i := strings.IndexByte(amount, '.'); i >= 0 {
		return len(amount) - i - 1
	}
	return 0
}

func readPending(accountID string, raw json.RawMessage) (model.ExternalPendingTransaction, bool) {
	var r struct {
		ID           json.RawMessage `json:"id"`
		Amount       json.RawMessage `json:"amount"`
		Posted       json.RawMessage `json:"posted"`
		TransactedAt json.RawMessage `json:"transacted_at"`
		Payee        json.RawMessage `json:"payee"`
		Description  json.RawMessage `json:"description"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return model.ExternalPendingTransaction{}, false
	}
	id := strings.TrimSpace(jsonString(r.ID))
	// PostgreSQL text cannot hold a NUL byte, and its unique index refuses a
	// very long key: either would fail the account's booked rows too.
	if id == "" || len(id) > maxPendingText || strings.Contains(id, "\x00") {
		return model.ExternalPendingTransaction{}, false
	}
	amount := strings.TrimSpace(jsonString(r.Amount))
	if !SignedDecimalRe.MatchString(amount) || fractionDigits(amount) > maxPendingScale {
		return model.ExternalPendingTransaction{}, false
	}
	p := model.ExternalPendingTransaction{
		ExternalAccountID: accountID,
		ID:                id,
		Amount:            amount,
		Payee:             pendingText(jsonString(r.Payee)),
		Description:       pendingText(jsonString(r.Description)),
	}
	if n, ok := pendingTime(r.TransactedAt); ok {
		p.At = &n
	} else if n, ok := pendingTime(r.Posted); ok {
		p.At = &n
	}
	return p, true
}

func jsonString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func pendingText(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if utf8.RuneCountInString(s) <= maxPendingText {
		return s
	}
	return string([]rune(s)[:maxPendingText])
}

// pendingTime accepts only a JSON number: json.Number alone would also take a
// numeric string.
func pendingTime(raw json.RawMessage) (time.Time, bool) {
	if len(raw) == 0 {
		return time.Time{}, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return time.Time{}, false
	}
	num, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(num.String(), 10, 64)
	if err != nil || n < 1 || n > maxPendingTime {
		return time.Time{}, false
	}
	return time.Unix(n, 0).UTC(), true
}

// warnings accepts the v1 list of strings and, defensively, objects with a
// "message" key.
func warnings(raw []json.RawMessage) []string {
	out := []string{}
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) == nil {
			out = append(out, s)
			continue
		}
		var o struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(r, &o) == nil && o.Message != "" {
			out = append(out, o.Message)
		}
	}
	return out
}
