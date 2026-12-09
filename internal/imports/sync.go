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
	fetched, ferr := p.FetchTransactions(ctx, Credential{AccessURL: req.AccessUrl}, FetchRequest{StartDate: start, EndDate: end.AddDate(0, 0, 1)})
	if ferr != nil {
		run.Status = model.ImportRunStatusFailed
		if e, ok := fetchRunError(ferr); ok {
			run.Errors = append(run.Errors, e)
		}
		if err := s.finishRun(fin, run); err != nil {
			reqctx.AddLogAttr(ctx, "finish_run_error", true)
		}
		if err := s.repo.TouchSource(fin, src.ID, s.clk.Now().UTC()); err != nil {
			reqctx.AddLogAttr(ctx, "touch_source_error", true)
		}
		return nil, s.mapProviderErr(ferr, src.Provider)
	}
	for _, w := range fetched.Warnings {
		run.Errors = append(run.Errors, model.ImportRunError{Message: w})
	}
	byAccount := map[string][]model.ExternalTransaction{}
	for _, t := range fetched.Transactions {
		byAccount[t.ExternalAccountID] = append(byAccount[t.ExternalAccountID], t)
	}
	var created []model.ImportTransactionLink
	for _, a := range fetched.Accounts {
		if err := s.syncAccount(fin, src, run, a, byAccount[a.ID], rules, &created); err != nil {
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
	return &model.SyncImportSourceResult{Run: runResult(run), Accounts: accounts}, nil
}

// syncAccount stores and applies one account's rows in a single transaction.
// A duplicate payload (same event already stored) is skipped silently, so a
// re-run of an overlapping range is a no-op for rows already seen. The
// ledger rows of created transactions are appended to created once the
// account's transaction commits.
func (s *Service) syncAccount(ctx context.Context, src *model.ImportSource, run *model.ImportRun, account model.ExternalAccount, rows []model.ExternalTransaction, rules *ruleBook, created *[]model.ImportTransactionLink) error {
	snapshot := *run
	var placed []model.ImportTransactionLink
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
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
		return nil
	})
	if err != nil {
		*run = snapshot // the transaction rolled back; so do its counters
		return err
	}
	*created = append(*created, placed...)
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
