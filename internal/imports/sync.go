package imports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const maxSyncRangeDays = 400

const accountFailedMessage = "Import failed for this account"

const bridgeErrorsMessage = "The bridge reported a problem with this sync"

// Sync is the pull-side import: fetch the range from the provider, then run
// every account through the same pipeline a push event uses. The fetch runs
// outside any DB transaction (it may take seconds); each account is its own
// transaction so one bad account cannot roll back the others.
func (s *Service) Sync(ctx context.Context, userID vo.Id, req model.SyncImportSourceRequest) (*model.SyncImportSourceResult, error) {
	if err := s.countAttempt(ctx, RateScopeSync, userID); err != nil {
		return nil, err
	}
	src, p, err := s.pullSource(ctx, userID, req.SourceId)
	if err != nil {
		return nil, err
	}
	start, end, err := s.syncRange(ctx, req)
	if err != nil {
		return nil, err
	}
	reqctx.AddLogAttr(ctx, "source_id", src.ID.String())
	// Loaded before the run row exists: a failure here must simply fail the
	// request, not leave a "running" run with nothing left to finalize it.
	rules, err := s.loadRules(ctx, src)
	if err != nil {
		return nil, err
	}
	params, _ := json.Marshal(map[string]string{"startDate": req.StartDate, "endDate": end.Format(model.ImportDateLayout)})
	run := &model.ImportRun{
		ID: vo.NewId(), UserID: userID, SourceID: src.ID, Provider: src.Provider, Params: string(params),
		Status: model.ImportRunStatusRunning, Trigger: model.ImportRunTriggerManual, StartedAt: s.clk.Now().UTC(), Errors: []model.ImportRunError{},
	}
	if err := s.repo.InsertRun(ctx, run); err != nil {
		return nil, err
	}
	reqctx.AddLogAttr(ctx, "run_id", run.ID.String())
	// Once the run row exists every write that finalizes it must outlive the
	// request: a browser navigating away mid-fetch cancels ctx, and a run left
	// at "running" is shown forever with nothing able to clear it. The fetch
	// itself keeps the request ctx, so a disconnect still stops the bridge call.
	fin := context.WithoutCancel(ctx)
	bridge := isBridgeSource(src)
	var seq int64
	if bridge {
		// Numbered before the fetch is sent, in its own statement: a mapping
		// takes an answer's holds only when its number is above the one it
		// last applied, so a fetch sent earlier never overwrites a later one,
		// even within one second.
		if seq, err = s.repo.NextPendingFetchSeq(fin, src.ID); err != nil {
			s.failRun(ctx, fin, run, src.ID)
			return nil, err
		}
	}
	sentAt := s.clk.Now().UTC().Truncate(time.Second)
	fetchReq := FetchRequest{StartDate: start, EndDate: end.AddDate(0, 0, 1)}
	fetched, ferr := p.FetchTransactions(ctx, Credential{AccessURL: req.AccessUrl}, fetchReq)
	if ferr != nil {
		if e, ok := fetchRunError(ferr); ok {
			run.Errors = append(run.Errors, e)
		}
		s.failRun(ctx, fin, run, src.ID)
		return nil, s.mapProviderErr(ferr, src.Provider)
	}
	var ps *pendingSync
	if bridge && fetched.PendingAsked {
		ps = newPendingSync(fetched, seq, sentAt, !fetchReq.EndDate.Before(sentAt))
		ps.credential = src.CredentialCiphertext
	}
	return s.importFetched(ctx, src, run, rules, fetched, ps)
}

// importFetched is everything after the fetch, the same for every pull
// provider: each account's rows, the run's outcome and the source's times.
func (s *Service) importFetched(ctx context.Context, src *model.ImportSource, run *model.ImportRun, rules *ruleBook, fetched *FetchResult, ps *pendingSync) (*model.SyncImportSourceResult, error) {
	fin := context.WithoutCancel(ctx)
	for _, w := range fetched.Warnings {
		run.Errors = append(run.Errors, model.ImportRunError{Message: w})
	}
	if isBridgeSource(src) && fetched.PendingAsked && fetched.ErrorsReported && len(fetched.Warnings) == 0 {
		run.Errors = append(run.Errors, model.ImportRunError{Message: bridgeErrorsMessage})
	}
	if err := s.rememberAccounts(fin, src, fetched.Accounts); err != nil {
		if errors.Is(err, errConnectionEnded) {
			run.Errors = append(run.Errors, model.ImportRunError{Message: errConnectionEnded.Error(), Code: errs.CodeImportBridgeConnectionEnded})
		}
		s.failRun(ctx, fin, run, src.ID)
		return nil, err
	}
	byAccount := map[string][]model.ExternalTransaction{}
	for _, t := range fetched.Transactions {
		byAccount[t.ExternalAccountID] = append(byAccount[t.ExternalAccountID], t)
	}
	var created []model.ImportTransactionLink
	for _, a := range fetched.Accounts {
		if err := s.syncAccount(fin, src, run, a, byAccount[a.ID], rules, &created, ps); err != nil {
			if errors.Is(err, errConnectionEnded) {
				run.Errors = append(run.Errors, model.ImportRunError{Message: errConnectionEnded.Error(), Code: errs.CodeImportBridgeConnectionEnded})
				s.failRun(ctx, fin, run, src.ID)
				s.startSuggestJob(created)
				return nil, err
			}
			run.Errors = append(run.Errors, model.ImportRunError{ExternalAccountId: a.ID, Message: accountFailedMessage})
			reqctx.AddLogAttr(ctx, "account_error", a.ID)
			// Type only, never the error text: it may originate from the
			// transaction feature and could carry a payee/account name.
			reqctx.AddLogAttr(ctx, "account_error_type", fmt.Sprintf("%T", err))
		}
	}
	switch {
	case len(fetched.Accounts) == 0 && len(run.Errors) > 0:
		run.Status = model.ImportRunStatusFailed
	case len(run.Errors) > 0 || run.FailedCount > 0:
		// Rows that failed to parse are a real problem the UI must not report
		// as a clean run, even when no account failed outright.
		run.Status = model.ImportRunStatusPartial
	default:
		run.Status = model.ImportRunStatusCompleted
	}
	if err := s.finishRun(fin, run); err != nil {
		return nil, err
	}
	s.startSuggestJob(created)
	// One narrow statement, never the row read before the fetch: a reconnect
	// during the fetch owns the name and the credential.
	closed := s.clk.Now().UTC()
	var err error
	if run.Status == model.ImportRunStatusFailed {
		err = s.repo.TouchSource(fin, src.ID, closed)
	} else {
		err = s.repo.MarkSourceSynced(fin, src.ID, closed)
	}
	if err != nil {
		return nil, err
	}
	accounts, err := s.externalAccountResults(ctx, src, fetched.Accounts)
	if err != nil {
		return nil, err
	}
	reqctx.AddLogAttr(ctx, "run_status", run.Status)
	out := &model.SyncImportSourceResult{Run: runResult(run), Accounts: accounts}
	// The owner's switch only hides: the holds were stored all the same. It is
	// read again because it may have been turned off during the fetch.
	if ps != nil && ps.count > 0 {
		// The run is already saved: a source disconnected meanwhile only hides
		// the count, it does not fail the answer.
		if now, err := s.repo.GetSource(fin, src.ID); err == nil && now != nil && now.PendingEnabled {
			out.PendingCount = ps.count
		}
	}
	return out, nil
}

// failRun closes a run that ended before any account ran. Its writes are best
// effort: the caller's error is what the request reports.
func (s *Service) failRun(ctx, fin context.Context, run *model.ImportRun, sourceID vo.Id) {
	run.Status = model.ImportRunStatusFailed
	if err := s.finishRun(fin, run); err != nil {
		reqctx.AddLogAttr(ctx, "finish_run_error", true)
	}
	if err := s.repo.TouchSource(fin, sourceID, s.clk.Now().UTC()); err != nil {
		reqctx.AddLogAttr(ctx, "touch_source_error", true)
	}
}

// syncAccount stores and applies one account's rows in a single transaction.
// A duplicate payload (same event already stored) is skipped silently, so a
// re-run of an overlapping range is a no-op for rows already seen. The
// ledger rows of created transactions are appended to created once the
// account's transaction commits. With ps (a bridge fetch that asked for
// holds) the mapping's pending rows are written in the same transaction.
func (s *Service) syncAccount(ctx context.Context, src *model.ImportSource, run *model.ImportRun, account model.ExternalAccount, rows []model.ExternalTransaction, rules *ruleBook, created *[]model.ImportTransactionLink, ps *pendingSync) error {
	snapshot := *run
	var placed []model.ImportTransactionLink
	kept := 0
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if isEBridgeSource(src) {
			if _, err := s.lockEBridgeConnection(ctx, src); err != nil {
				return err
			}
		} else if _, err := s.lockSourceForPending(ctx, src); err != nil {
			// an unmap in the middle would save the remaining rows as seen
			return err
		}
		var gate pendingGate
		if ps != nil {
			// Before every other lock of the account: the pending lock order
			// (user, source, account, link) must precede the transaction rows.
			g, err := s.pendingGate(ctx, src, account.ID, ps)
			if err != nil {
				return err
			}
			gate = g
		}
		mapped, err := s.accountMapped(ctx, src, account.ID)
		if err != nil {
			return err
		}
		if !mapped {
			// Not even the events: they are the dedupe memory, and a later
			// mapping must still find these rows new.
			rows = nil
		}
		if err := s.lockTipTargets(ctx, src, account.ID, rows); err != nil {
			return err
		}
		for _, row := range rows {
			payload := EncodePullEvent(row)
			ev := &model.ImportEvent{
				ID: vo.NewId(), SourceID: src.ID, RunID: &run.ID, Payload: string(payload), PayloadHash: HashPayload(payload),
				Status: model.ImportEventStatusProcessed, ReceivedAt: s.clk.Now().UTC(),
			}
			inserted, err := s.repo.InsertEvent(ctx, ev)
			if err != nil {
				return err
			}
			if !inserted {
				continue
			}
			parsed, perr := s.parse(ctx, src, ev)
			if perr != nil {
				msg := perr.Error()
				if err := s.repo.UpdateEventStatus(ctx, ev.ID, model.ImportEventStatusFailed, &msg); err != nil {
					return err
				}
				run.FailedCount++
				continue
			}
			if parsed.Currency == "" {
				parsed.Currency = account.Currency
			}
			status, amountUpdated, link, err := s.applyEvent(ctx, src, ev.ID, parsed, &run.ID, true, rules, nil)
			if err != nil {
				return err
			}
			if link != nil {
				placed = append(placed, *link)
			}
			switch status {
			case model.ImportIngestStatusCreated:
				run.ImportedCount++
			case model.ImportIngestStatusMatched:
				run.MatchedCount++
				if amountUpdated {
					run.AmountsUpdatedCount++
				}
			case model.ImportIngestStatusQueued:
				run.QueuedCount++
			case model.ImportIngestStatusSkipped:
				run.SkippedCount++
			}
		}
		if ps != nil {
			n, err := s.storePending(ctx, gate, account, ps)
			if err != nil {
				return err
			}
			kept = n
		}
		return nil
	})
	if err != nil {
		*run = snapshot // the transaction rolled back; so do its counters
		return err
	}
	*created = append(*created, placed...)
	if ps != nil {
		ps.count += kept
	}
	return nil
}

// lockTipTargets takes, in id order, the row lock of every transaction a
// tip-adopt of these rows could correct: on the mapped account, within the
// matcher's window of a row, not a transfer, and still carrying the amount of
// one of its push links. The account's rows stay one transaction (all or
// nothing, counters included), so each correction holds its lock to commit;
// taken in bank-row order they could deadlock on PostgreSQL with the AI job,
// accept-suggestion and bulk edits, which lock in id order. Rows this sync
// creates have no push link, so nothing outside this set is ever corrected.
func (s *Service) lockTipTargets(ctx context.Context, src *model.ImportSource, externalAccountID string, rows []model.ExternalTransaction) error {
	if len(rows) == 0 {
		return nil
	}
	links, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return err
	}
	al := findAccountLink(links, externalAccountID)
	if al == nil || al.Mode == model.ImportAccountLinkModeIgnore || al.AccountID == nil {
		return nil
	}
	first, last := time.Unix(rows[0].Posted, 0).UTC(), time.Unix(rows[0].Posted, 0).UTC()
	for _, r := range rows[1:] {
		at := time.Unix(r.Posted, 0).UTC()
		if at.Before(first) {
			first = at
		}
		if at.After(last) {
			last = at
		}
	}
	// a day either side more than place reads: a row's wall clock is in its
	// own zone
	window := max(s.cfg.MatchDays, s.cfg.TipDays) + 1
	txs, err := s.lister.ListByAccount(ctx, *al.AccountID, first.AddDate(0, 0, -window), last.AddDate(0, 0, window+1))
	if err != nil {
		return err
	}
	providers := map[vo.Id]string{}
	var ids []vo.Id
	for _, t := range txs {
		c := candidateLeg(t, *al.AccountID)
		if c.Transfer {
			continue
		}
		tl, err := s.repo.ListLinksByTransaction(ctx, t.ID)
		if err != nil {
			return err
		}
		for _, l := range tl {
			provider, seen := providers[l.SourceID]
			if !seen {
				ls, err := s.repo.GetSource(ctx, l.SourceID)
				if err != nil {
					return err
				}
				provider = ls.Provider
				providers[l.SourceID] = provider
			}
			if model.ImportProviderIsPush(provider) && vo.NewDecimal(c.Amount).Equals(vo.NewDecimal(l.ExternalAmount)) {
				ids = append(ids, t.ID)
				break
			}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		if err := s.repo.LockTransactionRow(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// fetchRunError keeps a failed fetch's reason on the run as its catalogue
// code. An error that is not one of the provider sentinels is left out: its
// text may carry the access URL, credentials included.
func fetchRunError(err error) (model.ImportRunError, bool) {
	var code, msg string
	switch {
	case errors.Is(err, ErrCredentialInvalid):
		code, msg = errs.CodeImportAccessUrlInvalid, "The saved connection is not valid"
	case errors.Is(err, ErrProviderUnavailable):
		code, msg = errs.CodeImportProviderUnavailable, "The provider could not be reached"
	default:
		return model.ImportRunError{}, false
	}
	return model.ImportRunError{Message: msg, Code: code}, true
}

func (s *Service) finishRun(ctx context.Context, run *model.ImportRun) error {
	finished := s.clk.Now().UTC()
	run.FinishedAt = &finished
	return s.repo.UpdateRun(ctx, run)
}

// syncRange applies the range rules: end defaults to the caller's today,
// start must not follow end, and the span is capped so one click cannot
// pull a decade of history.
func (s *Service) syncRange(ctx context.Context, req model.SyncImportSourceRequest) (start, end time.Time, err error) {
	loc := reqctx.Location(ctx)
	start, _ = time.ParseInLocation(model.ImportDateLayout, req.StartDate, loc) // validated by the DTO
	if req.EndDate == "" {
		now := s.clk.Now().In(loc)
		end = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	} else {
		end, _ = time.ParseInLocation(model.ImportDateLayout, req.EndDate, loc)
	}
	if start.After(end) || end.Sub(start) > maxSyncRangeDays*24*time.Hour {
		return time.Time{}, time.Time{}, &errs.ValidationError{Msg: "Invalid date range", MsgCode: errs.CodeImportSyncRangeInvalid}
	}
	return start, end, nil
}
