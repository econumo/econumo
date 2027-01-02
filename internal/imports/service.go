package imports

import (
	"context"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Service struct {
	repo      Repository
	accounts  AccountReader
	converter CurrencyConverter
	txns      TransactionWriter
	lister    TransactionLister
	entities  ClassificationLister
	limiter   AttemptLimiter
	completer Completer
	decider   Decider
	facts     OwnerFacts
	payees    PayeeCreator
	userLock  UserRowLocker
	readable  ReadableAccounts
	snapshot  ReadSnapshotRunner
	run       func(func())
	tx        port.TxRunner
	clk       port.Clock
	cfg       MatcherConfig
	providers map[string]Provider
	parsers   map[string]EventParser
	// enabled maps each switched-on provider to its display name; a provider
	// absent from it is off, whatever sources the database holds.
	enabled map[string]string
	bridges []model.ImportBridgeResult
	// ebridges finds the services of bridges added while the server runs;
	// the maps above are filled at start and never written again.
	ebridges      EBridges
	ebridgeParser EventParser
	bridgeReturn  string // where a bank sends the user back to
	openCalls     openCalls
	leases        bridgeLeases
	openSearches  openCalls
	// suggestLocks runs one owner's suggestion jobs one at a time, so two
	// imports landing together cannot each open a suggestion for the same
	// merchant.
	suggestLocks ownerLocks
	classifyRuns classifyRuns
}

func NewService(repo Repository, accounts AccountReader, converter CurrencyConverter, txns TransactionWriter, lister TransactionLister, entities ClassificationLister, limiter AttemptLimiter, tx port.TxRunner, clk port.Clock, cfg MatcherConfig) *Service {
	return &Service{repo: repo, accounts: accounts, converter: converter, txns: txns, lister: lister, entities: entities, limiter: limiter, tx: tx, clk: clk, cfg: cfg, providers: map[string]Provider{}, parsers: map[string]EventParser{}}
}

// EnableProvider switches a provider on. displayName is what coded errors
// show as {name}; parser may be nil for a provider whose events are never
// reprocessed.
func (s *Service) EnableProvider(name, displayName string, parser EventParser) {
	if s.enabled == nil {
		s.enabled = map[string]string{}
	}
	s.enabled[name] = displayName
	if parser != nil {
		if s.parsers == nil {
			s.parsers = map[string]EventParser{}
		}
		s.parsers[name] = parser
	}
}

// SetEBridges turns on the bridges of the Econumo protocol. parser reads
// their stored events; callbackURL is this instance's page a bank returns to.
func (s *Service) SetEBridges(e EBridges, parser EventParser, callbackURL string) {
	s.ebridges, s.ebridgeParser, s.bridgeReturn = e, parser, callbackURL
}

func (s *Service) findEBridge(ctx context.Context, provider string) (EBridgeTarget, bool) {
	if s.ebridges == nil || !strings.HasPrefix(provider, model.EBridgeProviderPrefix) {
		return EBridgeTarget{}, false
	}
	return s.ebridges.Find(ctx, provider)
}

func (s *Service) providerEnabled(ctx context.Context, name string) bool {
	if _, ok := s.enabled[name]; ok {
		return true
	}
	_, ok := s.findEBridge(ctx, name)
	return ok
}

func (s *Service) providerName(name string) string { return s.enabled[name] }

func (s *Service) eventParser(ctx context.Context, provider string) (EventParser, bool) {
	if p, ok := s.parsers[provider]; ok {
		return p, true
	}
	if _, ok := s.findEBridge(ctx, provider); ok {
		return s.ebridgeParser, s.ebridgeParser != nil
	}
	return nil, false
}

func (s *Service) SetBridgeList(items []model.ImportBridgeResult) {
	s.bridges = append([]model.ImportBridgeResult{}, items...)
}

func (s *Service) GetBridgeList(context.Context, vo.Id) (*model.GetImportBridgeListResult, error) {
	return &model.GetImportBridgeListResult{Items: append([]model.ImportBridgeResult{}, s.bridges...)}, nil
}

// sourceDisplayName follows the setting for an enabled bridge, so a rename
// there shows at once without rewriting the stored name.
func (s *Service) sourceDisplayName(ctx context.Context, provider, stored string) string {
	if _, ok := model.ImportBridgeProviderID(provider); ok && s.providerEnabled(ctx, provider) {
		return s.providerName(provider)
	}
	return stored
}

// enabledSources lists the caller's sources whose provider is switched on. A
// bridge service that never signed in is an unfinished attempt, not a source.
func (s *Service) enabledSources(ctx context.Context, userID vo.Id) ([]model.ImportSource, error) {
	sources, err := s.repo.ListSourcesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := sources[:0]
	for _, src := range sources {
		if s.providerEnabled(ctx, src.Provider) && (src.Connected || !isEBridgeSource(&src)) {
			out = append(out, src)
		}
	}
	return out, nil
}

// SetSuggester turns on AI rule suggestions for newly imported transactions.
func (s *Service) SetSuggester(c Completer, facts OwnerFacts) { s.completer, s.facts = c, facts }

// SetPayeeCreator lets the AI job create a payee for a well-known merchant;
// without one it assigns existing payees only.
func (s *Service) SetPayeeCreator(p PayeeCreator) { s.payees = p }

// SetDecider lets the suggestions pick an existing payee for a row (step 2),
// which also needs the suggester's chat model; nil turns step 2 off.
func (s *Service) SetDecider(d Decider) { s.decider = d }

// SetUserRowLocker wires the user row lock; nil (tests) takes none.
func (s *Service) SetUserRowLocker(l UserRowLocker) { s.userLock = l }

// SetReadableAccounts wires the pending list's access check; without it the
// list is empty.
func (s *Service) SetReadableAccounts(r ReadableAccounts) { s.readable = r }

// SetReadSnapshot wires the pending list's read snapshot; without it the list
// reads inside an ordinary transaction.
func (s *Service) SetReadSnapshot(r ReadSnapshotRunner) { s.snapshot = r }

// SetJobRunner replaces how background jobs start (tests run them inline).
func (s *Service) SetJobRunner(run func(func())) { s.run = run }

// ownedSource resolves a source the caller owns; a foreign id reads as
// not-found so ids cannot be probed.
func (s *Service) ownedSource(ctx context.Context, userID vo.Id, rawID string) (*model.ImportSource, error) {
	id, err := vo.ParseId(strings.TrimSpace(rawID))
	if err != nil {
		return nil, errs.NewNotFound("Import source not found")
	}
	src, err := s.repo.GetSource(ctx, id)
	if err != nil {
		return nil, err
	}
	if src.UserID != userID {
		return nil, errs.NewNotFound("Import source not found")
	}
	return src, nil
}

// ownedLink resolves a ledger row through its source's ownership.
func (s *Service) ownedLink(ctx context.Context, userID vo.Id, rawID string) (*model.ImportTransactionLink, *model.ImportSource, error) {
	id, err := vo.ParseId(strings.TrimSpace(rawID))
	if err != nil {
		return nil, nil, errs.NewNotFound("Import link not found")
	}
	link, err := s.repo.GetLink(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	src, err := s.ownedSource(ctx, userID, link.SourceID.String())
	if err != nil {
		return nil, nil, errs.NewNotFound("Import link not found")
	}
	return link, src, nil
}

func (s *Service) ownedEvent(ctx context.Context, userID vo.Id, rawID string) (*model.ImportEvent, *model.ImportSource, error) {
	id, err := vo.ParseId(strings.TrimSpace(rawID))
	if err != nil {
		return nil, nil, errs.NewNotFound("Import event not found")
	}
	ev, err := s.repo.GetEvent(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	src, err := s.ownedSource(ctx, userID, ev.SourceID.String())
	if err != nil {
		return nil, nil, errs.NewNotFound("Import event not found")
	}
	return ev, src, nil
}

// findAccountLink matches a card name case-insensitively: the shortcut
// delivers whatever Wallet renders, and "Apple Card" vs "apple card" is the
// same card.
func findAccountLink(links []model.ImportAccountLink, externalAccountID string) *model.ImportAccountLink {
	for i := range links {
		if strings.EqualFold(links[i].ExternalAccountID, externalAccountID) {
			return &links[i]
		}
	}
	return nil
}

// wallClock drops the offset and keeps the digits: transactions store the
// user's local time as a bare datetime, so a 10:42 -07:00 tap must become a
// 10:42 transaction, and the matcher compares it against spent_at the same way.
func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func idString(p *vo.Id) string {
	if p == nil {
		return ""
	}
	return p.String()
}

// idString2 is idString for an UpdateTransactionRequest field the transaction
// feature parses only when non-nil: idString's "" for nil would parse as a
// bogus id instead of leaving the field unset.
func idString2(p *vo.Id) *string {
	if p == nil {
		return nil
	}
	s := p.String()
	return &s
}

func idStrings(ids []vo.Id) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, id.String())
	}
	return out
}

// snapshotOf reads a live transaction's current classification (adopted
// rows, apply-rule's "already edited" check).
func (s *Service) snapshotOf(ctx context.Context, txID vo.Id) (model.ImportClassification, error) {
	t, err := s.lister.GetByID(ctx, txID)
	if err != nil {
		return model.ImportClassification{}, err
	}
	return model.ImportClassification{CategoryID: t.CategoryID, PayeeID: t.PayeeID, TagID: t.TagID, LabelIDs: t.LabelIDs}, nil
}

// setApplied overwrites the row's applied snapshot wholesale, rule id and
// assigned_by included: a nil RuleID means "no rule classified this row", and
// anything already on the columns (e.g. the skip rule of a row the user later
// unskipped, an earlier job's 'ai') must not survive as a false attribution.
func setApplied(link *model.ImportTransactionLink, c model.ImportClassification) {
	link.AppliedCategoryID, link.AppliedPayeeID, link.AppliedTagID, link.AppliedRuleID = c.CategoryID, c.PayeeID, c.TagID, c.RuleID
	link.AssignedBy = model.ImportAssignedByNone
	if c.RuleID != nil {
		link.AssignedBy = model.ImportAssignedByRule
	}
}

// writeApplied stores the classification the row's transaction carries as
// of this import. It is the baseline the rule prompt and apply-rule's
// "already edited" check diff against, so it must reflect what was written,
// not what a rule asked for. The caller persists the link itself; the label
// rows are written here (the link row must already exist — FK on link_id).
func (s *Service) writeApplied(ctx context.Context, link *model.ImportTransactionLink, c model.ImportClassification) error {
	setApplied(link, c)
	return s.repo.ReplaceLinkAppliedLabels(ctx, link.ID, c.LabelIDs)
}

// sourceResult assembles the wire view of a source: cards are the union of
// the user's explicit links and every card the ledger has seen, so an
// unmapped card shows up with its queued count before the user acts on it.
func (s *Service) sourceResult(ctx context.Context, src *model.ImportSource) (*model.ImportSourceResult, error) {
	accountLinks, err := s.repo.ListAccountLinksBySource(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	ledger, err := s.repo.ListLinksBySource(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	cards := make([]model.ImportCardResult, 0, len(accountLinks))
	index := map[string]int{}
	for _, al := range accountLinks {
		state := model.ImportCardStateMapped
		if al.Mode == model.ImportAccountLinkModeIgnore {
			state = model.ImportCardStateIgnored
		}
		index[strings.ToLower(al.ExternalAccountID)] = len(cards)
		cards = append(cards, model.ImportCardResult{
			ExternalAccountId: al.ExternalAccountID, ExternalName: al.ExternalName, ExternalCurrency: derefString(al.ExternalCurrency),
			State: state, AccountId: idString(al.AccountID),
		})
	}
	for _, l := range ledger { // newest first (repo order), so the first hit per card is its last-seen tap
		key := strings.ToLower(l.ExternalAccountID)
		i, ok := index[key]
		if !ok {
			index[key] = len(cards)
			cards = append(cards, model.ImportCardResult{ExternalAccountId: l.ExternalAccountID, ExternalName: l.ExternalAccountID, State: model.ImportCardStateUnmapped})
			i = len(cards) - 1
		}
		cards[i].TapCount++
		if l.Status == model.ImportLinkStatusQueued {
			cards[i].QueuedCount++
		}
		if cards[i].LastSeenAt == "" {
			cards[i].LastSeenAt = l.ExternalPostedAt.Format(datetime.Layout)
		}
	}
	if isPullSource(src) {
		for i := range cards {
			if cards[i].State == model.ImportCardStateUnmapped && cards[i].QueuedCount == 0 {
				cards[i].State = model.ImportCardStateIgnored
			}
		}
	}
	runs, err := s.repo.ListRunsByUser(ctx, src.UserID, &src.ID, 1)
	if err != nil {
		return nil, err
	}
	var lastStatus, lastAt, lastErr, lastErrAccountId, lastErrCode string
	if len(runs) > 0 {
		r := runs[0]
		lastStatus, lastAt = r.Status, r.StartedAt.UTC().Format(datetime.Layout)
		if r.FinishedAt != nil {
			lastAt = r.FinishedAt.UTC().Format(datetime.Layout)
		}
		if len(r.Errors) > 0 {
			lastErr = r.Errors[0].Message
			lastErrAccountId = r.Errors[0].ExternalAccountId
			lastErrCode = r.Errors[0].Code
		}
	}
	item := &model.ImportSourceResult{
		Id: src.ID.String(), Provider: src.Provider, Name: s.sourceDisplayName(ctx, src.Provider, src.Name), Status: src.Status,
		CreatedAt: src.CreatedAt.Format(datetime.Layout), LastSyncedAt: optionalTime(src.LastSyncedAt),
		LastRunStatus: lastStatus, LastRunAt: lastAt, LastRunError: lastErr, LastRunErrorAccountId: lastErrAccountId, LastRunErrorCode: lastErrCode,
		CredentialCiphertext: derefString(src.CredentialCiphertext), Cards: cards,
		PendingEnabled: src.PendingEnabled || !isBridgeSource(src),
	}
	if isPullSource(src) {
		item.SyncIntervalHours = src.SyncIntervalHours
	}
	if t, ok := s.findEBridge(ctx, src.Provider); ok {
		item.ConnectionId, item.Background = src.EBridgeConnectionID(), t.Service.Background
		item.Bridge = t.Bridge.Name
		if src.Name != t.Service.Name {
			item.Via = t.Service.Name
		}
		item.Connected = src.LoginID == item.ConnectionId
	}
	return item, nil
}

func optionalTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(datetime.Layout)
}

func (s *Service) countAttempt(ctx context.Context, scope string, userID vo.Id) error {
	if s.limiter == nil {
		return nil
	}
	if err := s.limiter.Allow(ctx, scope, userID.String()); err != nil {
		return err
	}
	return s.limiter.Reserve(scope, userID.String())
}
