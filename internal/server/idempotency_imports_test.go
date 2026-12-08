package server_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	importCard   = "Apple Card"
	importTapFmt = `{"account":%q,"payee":"Blue Bottle","amount":"4.75","currency":"USD","occurredAt":"2026-08-20T10:42:03Z","eventId":%q}`
)

func importTap() string { return fmt.Sprintf(importTapFmt, importCard, uuid.NewString()) }

// failImportsAccountList fails only the account list the imports feature reads
// after its write committed; the nested transaction create keeps its own.
func failImportsAccountList(s *server.Seams) {
	s.AccountLists = func(feature string, read server.AccountListRead) server.AccountListRead {
		if feature != "imports" {
			return read
		}
		return func(context.Context, vo.Id) ([]model.AccountResult, error) {
			return nil, errors.New("account list unavailable")
		}
	}
}

// importSource is the user's Apple Wallet source and one stored tap on it.
func (h idempotencyHarness) importSource(userID string) (sourceID, eventID, payload string) {
	h.t.Helper()
	sourceID = h.f.ImportSource(fixture.ImportSource{UserID: userID, Name: "iPhone"})
	payload = importTap()
	eventID = h.f.ImportEvent(fixture.ImportEvent{SourceID: sourceID, Payload: payload})
	return sourceID, eventID, payload
}

func (h idempotencyHarness) importLink(sourceID, eventID string, transactionID string, status string) string {
	h.t.Helper()
	return h.f.ImportTransactionLink(fixture.ImportTransactionLink{
		SourceID: sourceID, EventID: eventID, ExternalAccountID: importCard, ExternalTransactionID: uuid.NewString(),
		TransactionID: transactionID, Status: status, ExternalPayee: "Blue Bottle", ExternalAmount: "4.75000000",
		ExternalCurrency: "USD", ExternalPostedAt: time.Date(2026, 8, 20, 10, 42, 3, 0, time.UTC),
	})
}

func (h idempotencyHarness) mapImportCard(sourceID, accountID string) {
	h.t.Helper()
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: sourceID, ExternalAccountID: importCard, AccountID: accountID})
}

func (h idempotencyHarness) wantNoResourceKey(userID string) {
	h.t.Helper()
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ? AND resource_id IS NULL", userID); n != 1 {
		h.t.Fatalf("keys without a resource = %d, want 1", n)
	}
}

func wantReplayWithoutResource(t *testing.T, status int, body map[string]any) {
	t.Helper()
	wantReplay(t, status, body)
	if _, ok := body["resourceId"]; ok {
		t.Fatalf("resourceId = %v, want none", body["resourceId"])
	}
}

// import-queued-event commits, then its account list fails: the resend is told
// which transaction the first attempt made instead of making a second one.
func TestImportQueuedEventThatCommittedReplaysItsTransaction(t *testing.T) {
	h := newIdempotencyHarness(t, failImportsAccountList)
	token, userID, accountID := h.seedUser()
	sourceID, eventID, _ := h.importSource(userID)
	linkID := h.importLink(sourceID, eventID, "", model.ImportLinkStatusQueued)
	key := newKey(t)
	body := fmt.Sprintf(`{"linkId":%q,"transaction":{"id":%q,"type":"expense","amount":"4.75","accountId":%q,"date":"2026-08-20 10:42:03"}}`, linkID, uuid.NewString(), accountID)

	status, resp := h.do(http.MethodPost, "/api/v1/import/import-queued-event", token, key, body)
	wantStatus(t, status, resp, http.StatusInternalServerError)
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want the committed one", n)
	}
	var linked, txID string
	if err := h.db.Raw.QueryRow(h.db.Rebind("SELECT status, transaction_id FROM import_transaction_links WHERE id = ?"), linkID).Scan(&linked, &txID); err != nil {
		t.Fatal(err)
	}
	if linked != model.ImportLinkStatusLinked {
		t.Fatalf("link status = %s, want linked", linked)
	}

	status, resp = h.do(http.MethodPost, "/api/v1/import/import-queued-event", token, key, body)
	wantReplay(t, status, resp)
	if resp["resourceId"] != txID {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], txID)
	}
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

// Each of these answers with a source, run or event, not one transaction, so
// the key keeps no resource even though a nested create recorded one.
func TestImportCompositesRecordNoResource(t *testing.T) {
	cases := []struct {
		name string
		path string
		seed func(h idempotencyHarness, userID, accountID string) string
	}{
		{"link-account", "/api/v1/import/link-account", func(h idempotencyHarness, userID, accountID string) string {
			sourceID, eventID, _ := h.importSource(userID)
			h.importLink(sourceID, eventID, "", model.ImportLinkStatusQueued)
			return fmt.Sprintf(`{"sourceId":%q,"externalAccountId":%q,"accountId":%q}`, sourceID, importCard, accountID)
		}},
		{"retry-event", "/api/v1/import/retry-event", func(h idempotencyHarness, userID, accountID string) string {
			sourceID := h.f.ImportSource(fixture.ImportSource{UserID: userID, Name: "iPhone"})
			h.mapImportCard(sourceID, accountID)
			eventID := h.f.ImportEvent(fixture.ImportEvent{SourceID: sourceID, Payload: importTap(), Status: model.ImportEventStatusFailed, ParseError: "older parser"})
			return fmt.Sprintf(`{"eventId":%q}`, eventID)
		}},
		{"reimport-link", "/api/v1/import/reimport-link", func(h idempotencyHarness, userID, accountID string) string {
			sourceID, eventID, _ := h.importSource(userID)
			h.mapImportCard(sourceID, accountID)
			linkID := h.importLink(sourceID, eventID, "", model.ImportLinkStatusLinked)
			return fmt.Sprintf(`{"linkId":%q}`, linkID)
		}},
		{"ingest-apple-wallet-event", "/api/v1/import/ingest-apple-wallet-event", func(h idempotencyHarness, userID, accountID string) string {
			sourceID := h.f.ImportSource(fixture.ImportSource{UserID: userID, Name: "iPhone"})
			h.mapImportCard(sourceID, accountID)
			return importTap()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newIdempotencyHarness(t)
			token, userID, accountID := h.seedUser()
			body := tc.seed(h, userID, accountID)
			key := newKey(t)

			status, resp := h.do(http.MethodPost, tc.path, token, key, body)
			wantStatus(t, status, resp, http.StatusOK)
			if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
				t.Fatalf("transactions = %d, want the nested create's", n)
			}
			h.wantNoResourceKey(userID)

			status, resp = h.do(http.MethodPost, tc.path, token, key, body)
			wantReplayWithoutResource(t, status, resp)
		})
	}
}
