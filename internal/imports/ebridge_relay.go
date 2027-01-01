package imports

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// maxOpenBridgeCalls: one request may wait half a minute for a bank.
const maxOpenBridgeCalls = 3

const (
	// bridgeCallTimeout is above the client's own.
	bridgeCallTimeout = 40 * time.Second
	busyRetryAfter    = 5
)

// errConnectionEnded: the user signed out all devices or disconnected while a
// request was on its way. Nothing of its answer is used.
var errConnectionEnded = errors.New("the connection was ended")

func connectionEnded() error {
	return &errs.ValidationError{Msg: "This connection was ended", MsgCode: errs.CodeImportBridgeConnectionEnded}
}

func unsupportedProvider() error {
	return &errs.ValidationError{Msg: "Provider is not supported", MsgCode: errs.CodeImportProviderUnsupported}
}

type openCalls struct {
	mu    sync.Mutex
	count map[vo.Id]int
}

func (o *openCalls) take(user vo.Id) (release func(), ok bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.count[user] >= maxOpenBridgeCalls {
		return nil, false
	}
	if o.count == nil {
		o.count = map[vo.Id]int{}
	}
	o.count[user]++
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.count[user]--; o.count[user] == 0 {
			delete(o.count, user)
		}
	}, true
}

// StartBridgeConnection gives the browser what it needs before the first
// request to a bridge, and makes a source unless it is given one. The source
// stays out of every list until accounts arrive.
func (s *Service) StartBridgeConnection(ctx context.Context, userID vo.Id, req model.StartBridgeConnectionRequest) (*model.StartBridgeConnectionResult, error) {
	bridgeID, _, ok := model.EBridgeProviderIDs(req.Provider)
	if !ok || s.ebridges == nil {
		return nil, unsupportedProvider()
	}
	if err := s.requireConnectionKey(ctx, userID); err != nil {
		return nil, err
	}
	s.ebridges.Refresh(ctx, bridgeID)
	t, ok := s.ebridges.Get(ctx, req.Provider)
	if !ok || t.Service.NeedsNewer {
		return nil, unsupportedProvider()
	}
	if !t.Ready || t.KeyMissing {
		return nil, &errs.ValidationError{Msg: "Provider unavailable", MsgCode: errs.CodeImportProviderUnavailable, MsgParams: map[string]any{"name": t.Bridge.Name}}
	}
	var src *model.ImportSource
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if s.userLock != nil {
			if err := s.userLock.LockRow(ctx, userID); err != nil {
				return err
			}
		}
		now := s.clk.Now().UTC()
		if req.SourceId != "" {
			var err error
			if src, err = s.ownedSource(ctx, userID, req.SourceId); err != nil {
				return err
			}
			if src.Provider != req.Provider {
				return unsupportedProvider()
			}
			if src.LoginID != "" {
				return nil
			}
			// Keeps the daily cleanup away from a sign-in that begins now.
			return s.repo.TouchSource(ctx, src.ID, now)
		}
		src = &model.ImportSource{
			ID: vo.NewId(), UserID: userID, Provider: req.Provider, Name: t.Service.Name,
			Status: model.ImportSourceStatusActive, CreatedAt: now, UpdatedAt: now, PendingEnabled: true, SyncIntervalHours: model.ImportSyncIntervalDefaultHours,
		}
		return s.repo.InsertSource(ctx, src)
	})
	if err != nil {
		return nil, err
	}
	return &model.StartBridgeConnectionResult{SourceId: src.ID.String(), ConnectionId: src.EBridgeConnectionID(), AnswerKey: t.AnswerKey}, nil
}

// currentConnection resolves the caller's own connection and its service; an
// ended connection never reaches the bridge.
func (s *Service) currentConnection(ctx context.Context, userID vo.Id, sourceID, connectionID string) (*model.ImportSource, EBridgeTarget, error) {
	src, err := s.ownedSource(ctx, userID, sourceID)
	if err != nil {
		return nil, EBridgeTarget{}, err
	}
	if !isEBridgeSource(src) || s.ebridges == nil {
		return nil, EBridgeTarget{}, unsupportedProvider()
	}
	if connectionID != src.EBridgeConnectionID() {
		return nil, EBridgeTarget{}, connectionEnded()
	}
	t, ok := s.ebridges.Get(ctx, src.Provider)
	if !ok {
		return nil, EBridgeTarget{}, unsupportedProvider()
	}
	return src, t, nil
}

// requireConnectionKey refuses to ask a bank for a connection that could not
// be stored.
func (s *Service) requireConnectionKey(ctx context.Context, userID vo.Id) error {
	k, err := s.repo.GetCredentialKey(ctx, userID)
	if err != nil {
		return err
	}
	if k == nil || k.PublicKey == "" {
		return credentialKeyRequired()
	}
	return nil
}

func credentialKeyRequired() error {
	return &errs.ValidationError{Msg: "Choose a passphrase first", MsgCode: errs.CodeImportCredentialKeyRequired}
}

// GetBridgeConnection returns the stored connection to its owner's device,
// which needs the passphrase to open it.
func (s *Service) GetBridgeConnection(ctx context.Context, userID vo.Id, sourceID string) (*model.GetBridgeConnectionResult, error) {
	src, err := s.ownedSource(ctx, userID, sourceID)
	if err != nil {
		return nil, err
	}
	if !isEBridgeSource(src) {
		return nil, unsupportedProvider()
	}
	out := &model.GetBridgeConnectionResult{ConnectionId: src.EBridgeConnectionID()}
	c, err := s.storedConnection(ctx, src)
	if err != nil {
		return nil, err
	}
	if c != nil {
		out.Revision, out.Ciphertext = c.Revision, c.Ciphertext
	}
	runs, err := s.repo.ListRunsByUser(ctx, userID, &src.ID, RunListLimit)
	if err != nil {
		return nil, err
	}
	// Mapping an account writes a run too, which asked the bank for nothing.
	last := slices.IndexFunc(runs, func(r model.ImportRun) bool { return strings.Contains(r.Params, `"startDate"`) })
	if last >= 0 {
		out.LastRunAt = runs[last].StartedAt.UTC().Format(datetime.Layout)
	}
	return out, nil
}

func (s *Service) storedConnection(ctx context.Context, src *model.ImportSource) (*model.EBridgeConnection, error) {
	c, err := s.repo.GetBridgeConnection(ctx, src.ID)
	if err != nil || c == nil || c.ConnectionID != src.EBridgeConnectionID() {
		return nil, err
	}
	return c, nil
}

// connectionOutdated is whether a session starts from something else than what
// is stored: another device was faster, or the browser would sign in from
// nothing beside a connection that still counts at the bank.
func (s *Service) connectionOutdated(ctx context.Context, src *model.ImportSource, req model.CallBridgeRequest) (bool, error) {
	c, err := s.storedConnection(ctx, src)
	if err != nil {
		return false, err
	}
	if c == nil {
		return req.Connection != nil || req.Revision != 0, nil
	}
	return req.Connection == nil || req.Revision != c.Revision, nil
}

// refusedCall answers in place of the bridge: nothing was asked, and no run
// says that something failed.
func refusedCall(code string, retryAfter int) *model.CallBridgeResult {
	return &model.CallBridgeResult{Kind: model.CallBridgeKindError, Error: code, RetryAfter: retryAfter, NoAnswer: true, Accounts: []model.ExternalAccountResult{}}
}

// keepBridgeAnswer ends or stores the connection as the answer says, before
// the browser hears of it: the bank may have made the old one useless.
func (s *Service) keepBridgeAnswer(ctx context.Context, src *model.ImportSource, a EBridgeAnswer) (revision int64, err error) {
	if a.Error != model.EBridgeErrorSignInAgain && a.Connection == "" && a.Ticket == "" {
		return 0, s.connectionCurrent(ctx, src)
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		// The user's lock keeps the key from changing until the row is there.
		if s.userLock != nil {
			if err := s.userLock.LockRow(ctx, src.UserID); err != nil {
				return err
			}
		}
		if _, err := s.lockEBridgeConnection(ctx, src); err != nil {
			return err
		}
		if a.Ticket != "" {
			if err := s.repo.PutBridgeTicket(ctx, src.EBridgeConnectionID(), src.Provider, a.Ticket, s.clk.Now().UTC()); err != nil {
				return err
			}
		}
		if a.Error == model.EBridgeErrorSignInAgain {
			return s.endConnection(ctx, src.UserID, src.ID)
		}
		if a.Connection == "" {
			return nil
		}
		k, err := s.repo.GetCredentialKey(ctx, src.UserID)
		if err != nil {
			return err
		}
		if k == nil || k.PublicKey == "" {
			return credentialKeyRequired()
		}
		sealed, err := sealConnection(k.PublicKey, src.EBridgeConnectionID(), a.Connection)
		if err != nil {
			return err
		}
		revision, err = s.repo.PutBridgeConnection(ctx, src.ID, src.EBridgeConnectionID(), sealed, s.clk.Now().UTC())
		return err
	})
	if err != nil && a.Ticket != "" {
		// Nothing of the answer is used, but the bank has the connection.
		if err := s.repo.PutBridgeTicket(ctx, src.EBridgeConnectionID(), src.Provider, a.Ticket, s.clk.Now().UTC()); err != nil {
			slog.ErrorContext(ctx, "import bridge ticket could not be stored", "source_id", src.ID.String(), "error", err)
		}
	}
	return revision, err
}

// CallBridge passes one step of a sign-in or a sync to the bridge. A question
// or an error goes back to the browser; accounts are imported when dates were
// asked for. Of the step itself only a returned connection is kept.
func (s *Service) CallBridge(ctx context.Context, userID vo.Id, req model.CallBridgeRequest) (*model.CallBridgeResult, error) {
	src, target, err := s.currentConnection(ctx, userID, req.SourceId, req.ConnectionId)
	if err != nil {
		return nil, err
	}
	reqctx.AddLogAttr(ctx, "source_id", src.ID.String())
	reqctx.AddLogAttr(ctx, "bridge", target.Bridge.ID)
	call := EBridgeRequest{
		ConnectionID: req.ConnectionId, Connection: req.Connection, Session: req.Session, BalancesOnly: req.BalancesOnly,
		Interactive: req.Interactive, Language: reqctx.Language(ctx), Timezone: reqctx.Location(ctx).String(),
		CallbackURL: s.bridgeReturn, Ask: req.Ask, Answers: req.Answers, AnswersSealed: req.AnswersSealed,
	}
	var rules *ruleBook
	if !req.BalancesOnly {
		if call.Start, call.End, err = s.bridgePeriod(ctx, req, target.Service.MaxDays); err != nil {
			return nil, err
		}
		if rules, err = s.loadRules(ctx, src); err != nil {
			return nil, err
		}
	}
	if err := s.requireConnectionKey(ctx, userID); err != nil {
		return nil, err
	}
	release, ok := s.openCalls.take(userID)
	if !ok {
		return nil, errs.NewTooManyRequests("Too many attempts. Try again later.")
	}
	defer release()
	turn, state, err := s.leases.take(ctx, src.ID, req.Session, req.Ask == "", req.Interactive, s.clk.Now())
	if err != nil {
		return nil, err
	}
	switch state {
	case leaseBusy:
		return refusedCall(model.CallBridgeErrorBusy, busyRetryAfter), nil
	case leaseLost:
		return refusedCall(model.EBridgeErrorTryLater, 0), nil
	}
	yields, free := false, state == leaseNew
	defer func() { turn.done(s.clk.Now(), yields, free) }()
	// The turn may have come after another request ended the connection.
	if err := s.connectionCurrent(ctx, src); err != nil {
		return nil, s.endedOr(err)
	}
	if state == leaseNew {
		outdated, err := s.connectionOutdated(ctx, src, req)
		if err != nil {
			return nil, err
		}
		if outdated {
			return refusedCall(model.CallBridgeErrorOutdated, 0), nil
		}
	}
	answered := req.Answers != nil || req.AnswersSealed != ""
	switch {
	case answered:
		err = s.countAttempt(ctx, RateScopeBridgeAnswer, userID)
	case req.Ask == "":
		err = s.countAttempt(ctx, RateScopeBridgeStart, userID)
	}
	if err != nil {
		return nil, err
	}

	// From here a browser that goes away stops nothing: the bridge may be
	// replacing the bank's token, and its answer has the only copy.
	fin := context.WithoutCancel(ctx)
	var seq int64
	if !req.BalancesOnly {
		if seq, err = s.repo.NextPendingFetchSeq(fin, src.ID); err != nil {
			return nil, err
		}
	}
	sentAt := s.clk.Now().UTC().Truncate(time.Second)
	turn.asked()
	answer := s.askBridge(fin, target, call)
	if answer.Problem != "" {
		reqctx.AddLogAttr(ctx, "bridge_problem", answer.Problem)
	}
	free = answer.Ask == nil && !answer.NoAnswer
	revision, err := s.keepBridgeAnswer(fin, src, answer)
	if err != nil {
		free = true
		return nil, s.endedOr(err)
	}
	if answer.Error == model.EBridgeErrorSignInAgain {
		answer.Connection = ""
	}
	if answered && answer.Ask != nil {
		// Answers that did not open get the same question again because the
		// key changed; the browser needs the new one before the user types.
		s.ebridges.Refresh(fin, target.Bridge.ID)
	}
	if now, ok := s.ebridges.Find(fin, src.Provider); ok {
		target.AnswerKey = now.AnswerKey
	}
	out := &model.CallBridgeResult{Connection: answer.Connection, Revision: revision, AnswerKey: target.AnswerKey, Accounts: []model.ExternalAccountResult{}}
	if q := answer.Ask; q != nil {
		forUser := len(q.Fields) > 0 || q.OK || q.Link != nil
		if req.Interactive || !forUser {
			yields = forUser
			out.Kind, out.Ask = model.CallBridgeKindAsk, q
			return out, nil
		}
		answer, free = EBridgeAnswer{Error: model.EBridgeErrorNeedsUser}, true
	}
	if answer.Accounts == nil {
		out.Kind, out.Error, out.RetryAfter, out.NoAnswer = model.CallBridgeKindError, answer.Error, answer.RetryAfter, answer.NoAnswer
		reqctx.AddLogAttr(ctx, "bridge_error", answer.Error)
		if !req.BalancesOnly {
			run, err := s.startBridgeRun(fin, src, req)
			if err != nil {
				return nil, s.endedOr(err)
			}
			run.Errors = append(run.Errors, bridgeRunError(answer.Error))
			s.failRun(ctx, fin, run, src.ID)
		}
		return out, nil
	}

	out.Kind = model.CallBridgeKindAccounts
	name := connectionName(src, target.Service.Name, answer.Accounts.Accounts)
	if req.BalancesOnly || src.LoginID != req.ConnectionId || src.Name != name {
		if err := s.recordBridgeLogin(fin, src, name); err != nil {
			return nil, s.endedOr(err)
		}
	}
	if req.BalancesOnly {
		if err := s.rememberAccounts(fin, src, answer.Accounts.Accounts); err != nil {
			return nil, s.endedOr(err)
		}
		out.Accounts, err = s.externalAccountResults(fin, src, answer.Accounts.Accounts)
		return out, err
	}
	readAt := sentAt
	if !answer.FetchedAt.IsZero() && answer.FetchedAt.Before(sentAt) {
		readAt = answer.FetchedAt
	}
	run, err := s.startBridgeRun(fin, src, req)
	if err != nil {
		return nil, s.endedOr(err)
	}
	reqctx.AddLogAttr(ctx, "run_id", run.ID.String())
	ps := newPendingSync(answer.Accounts, seq, readAt, !call.End.Before(readAt))
	ps.connectionID = req.ConnectionId
	res, err := s.importFetched(fin, src, run, rules, answer.Accounts, ps)
	if err != nil {
		return nil, s.endedOr(err)
	}
	out.Accounts, out.Run, out.PendingCount = res.Accounts, &res.Run, res.PendingCount
	return out, nil
}

// connectionName is the bank's name when every account names the same one, so
// that several banks reached through one service can be told apart.
func connectionName(src *model.ImportSource, service string, accounts []model.ExternalAccount) string {
	if len(accounts) == 0 {
		if src.Connected {
			return src.Name
		}
		return service
	}
	bank := accounts[0].OrgName
	for _, a := range accounts {
		if a.OrgName == "" || a.OrgName != bank {
			return service
		}
	}
	return bank
}

// askBridge has no error: every trouble is a try_later answer.
func (s *Service) askBridge(ctx context.Context, t EBridgeTarget, r EBridgeRequest) EBridgeAnswer {
	if !t.Ready {
		return EBridgeAnswer{Error: model.EBridgeErrorTryLater, NoAnswer: true, Problem: "the bridge's services could not be read"}
	}
	ctx, cancel := context.WithTimeout(ctx, bridgeCallTimeout)
	defer cancel()
	a, err := s.ebridges.Call(ctx, t, r)
	if err == nil {
		return a
	}
	// The operator's problem: the secret is wrong. The error never holds it.
	slog.ErrorContext(ctx, "import bridge call failed", "bridge", t.Bridge.ID, "error", err)
	return EBridgeAnswer{Error: model.EBridgeErrorTryLater, NoAnswer: true}
}

// bridgePeriod is syncRange with the exclusive end a bridge gets, cut to the
// longest history the service and the protocol allow.
func (s *Service) bridgePeriod(ctx context.Context, req model.CallBridgeRequest, maxDays int) (start, end time.Time, err error) {
	start, end, err = s.syncRange(ctx, model.SyncImportSourceRequest{StartDate: req.StartDate, EndDate: req.EndDate})
	if err != nil {
		return start, end, err
	}
	if maxDays <= 0 || maxDays > maxSyncRangeDays {
		maxDays = maxSyncRangeDays
	}
	end = end.AddDate(0, 0, 1)
	if first := end.AddDate(0, 0, -maxDays); start.Before(first) {
		start = first
	}
	return start, end, nil
}

// connectionCurrent reads the source again and compares the number the request
// began with.
func (s *Service) connectionCurrent(ctx context.Context, src *model.ImportSource) error {
	now, err := s.repo.GetSource(ctx, src.ID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return errConnectionEnded
		}
		return err
	}
	if now.ConnectionNumber != src.ConnectionNumber {
		return errConnectionEnded
	}
	return nil
}

// lockEBridgeConnection is connectionCurrent under the source's lock, so the
// caller's transaction and a sign-out cannot pass each other.
func (s *Service) lockEBridgeConnection(ctx context.Context, src *model.ImportSource) (*model.ImportSource, error) {
	if _, err := s.lockSourceForPending(ctx, src); err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return nil, errConnectionEnded
		}
		return nil, err
	}
	now, err := s.repo.GetSource(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	if now.ConnectionNumber != src.ConnectionNumber {
		return nil, errConnectionEnded
	}
	return now, nil
}

func (s *Service) endedOr(err error) error {
	if errors.Is(err, errConnectionEnded) {
		return connectionEnded()
	}
	return err
}

// recordBridgeLogin notes that accounts came through this connection, which
// makes the source a connected one.
func (s *Service) recordBridgeLogin(ctx context.Context, src *model.ImportSource, name string) error {
	current, err := s.repo.SetSourceLogin(ctx, src.ID, src.ConnectionNumber, src.EBridgeConnectionID(), name, s.clk.Now().UTC())
	if err == nil && !current {
		err = errConnectionEnded
	}
	return err
}

func (s *Service) startBridgeRun(ctx context.Context, src *model.ImportSource, req model.CallBridgeRequest) (*model.ImportRun, error) {
	params, _ := json.Marshal(map[string]string{"startDate": req.StartDate, "endDate": req.EndDate})
	run := &model.ImportRun{
		ID: vo.NewId(), UserID: src.UserID, SourceID: src.ID, Provider: src.Provider, Params: string(params),
		Status: model.ImportRunStatusRunning, Trigger: model.ImportRunTriggerManual, StartedAt: s.clk.Now().UTC(), Errors: []model.ImportRunError{},
	}
	if err := s.repo.InsertRun(ctx, run); err != nil {
		// The source may have been deleted since the last look.
		if ended := s.connectionCurrent(ctx, src); ended != nil {
			return nil, ended
		}
		return nil, err
	}
	return run, nil
}

func bridgeRunError(code string) model.ImportRunError {
	switch code {
	case model.EBridgeErrorNeedsUser:
		return model.ImportRunError{Message: "The bank wants the user to sign in", Code: errs.CodeImportBridgeNeedsUser}
	case model.EBridgeErrorSignInAgain:
		return model.ImportRunError{Message: "The connection no longer works", Code: errs.CodeImportBridgeSignInAgain}
	case model.EBridgeErrorUnsupported:
		return model.ImportRunError{Message: "This account or bank cannot be used", Code: errs.CodeImportBridgeUnsupported}
	}
	return model.ImportRunError{Message: "The provider could not be reached", Code: errs.CodeImportProviderUnavailable}
}

// endConnection ends a source's connection on every device, inside the
// caller's transaction. Mappings and history stay.
func (s *Service) endConnection(ctx context.Context, userID, sourceID vo.Id) error {
	if _, err := s.lockSourceForPending(ctx, &model.ImportSource{ID: sourceID, UserID: userID}); err != nil {
		return err
	}
	if err := s.repo.EndSourceConnection(ctx, sourceID, s.clk.Now().UTC()); err != nil {
		return err
	}
	return s.repo.ClearPendingBySource(ctx, sourceID)
}

// CancelBridgeSession tells the bridge to end an open sign-in. Its answer is
// not read.
func (s *Service) CancelBridgeSession(ctx context.Context, userID vo.Id, req model.CancelBridgeSessionRequest) (*model.CancelBridgeSessionResult, error) {
	src, t, err := s.currentConnection(ctx, userID, req.SourceId, req.ConnectionId)
	if err != nil {
		return nil, err
	}
	s.ebridges.Cancel(ctx, t, req.ConnectionId, req.Session)
	s.leases.release(src.ID, req.Session)
	return &model.CancelBridgeSessionResult{}, nil
}

// SignOutBridge deletes the connection and refuses every copy of it. The
// accounts' mappings and the history stay.
func (s *Service) SignOutBridge(ctx context.Context, userID vo.Id, req model.SignOutBridgeRequest) (*model.SignOutBridgeResult, error) {
	var out *model.SignOutBridgeResult
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		src, err := s.ownedSource(ctx, userID, req.SourceId)
		if err != nil {
			return err
		}
		if !isEBridgeSource(src) {
			return unsupportedProvider()
		}
		if err := s.endConnection(ctx, userID, src.ID); err != nil {
			return err
		}
		if src, err = s.repo.GetSource(ctx, src.ID); err != nil {
			return err
		}
		item, err := s.sourceResult(ctx, src)
		if err != nil {
			return err
		}
		out = &model.SignOutBridgeResult{Item: *item}
		s.leases.forget(src.ID)
		return nil
	})
	return out, err
}
