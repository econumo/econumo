package transaction

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

// correctionDeletedTx / correctionEditedTx are the descriptions stamped on the
// §5a corrections that re-pin a deleted account at zero after one of its
// transactions was removed or edited (resolved English strings, like the
// account module's own correction descriptions, and stored as-is).
const (
	correctionDeletedTx = "Balance adjustment (deleted transaction)"
	correctionEditedTx  = "Balance adjustment (edited transaction)"

	// deletedAccountMsg is the frozen en text of the §5a create/introduce
	// rejection; the caller's language is resolved at the edge from its code.
	deletedAccountMsg = "This account has been deleted"
)

// Service is the transaction write-side orchestrator.
type Service struct {
	repo     Repository
	accounts AccountResolver
	grants   AccountGrants
	visible  VisibleAccounts
	users    UserLookup
	export   ExportLookup
	importer Importer
	labels   LabelOwnership
	zeroer   AccountZeroer
	tx       port.TxRunner
	clock    port.Clock
	icons    ImportIconReviewer
	handEdit HandEditListener

	columnAI      Completer
	columnFacts   AIFacts
	columnLimiter AttemptLimiter

	statementAI      StatementCompleter
	statementFacts   AIFacts
	statementLimiter AttemptLimiter
}

// NewService wires the transaction service.
func NewService(
	repo Repository,
	accounts AccountResolver,
	grants AccountGrants,
	visible VisibleAccounts,
	users UserLookup,
	export ExportLookup,
	importer Importer,
	labels LabelOwnership,
	zeroer AccountZeroer,
	tx port.TxRunner,
	clock port.Clock,
) *Service {
	return &Service{repo: repo, accounts: accounts, grants: grants, visible: visible, users: users, export: export, importer: importer, labels: labels, zeroer: zeroer, tx: tx, clock: clock}
}

// SetImportIconReviewer starts the AI icon review after each CSV import; nil
// (the default) starts none.
func (s *Service) SetImportIconReviewer(r ImportIconReviewer) { s.icons = r }

// lockAndReread locks a transaction row the caller has been shown, by a plain
// read, to be allowed to write, and reads it again under the lock, checking
// access once more in case the row moved in between: a caller never holds a
// lock on a stranger's row, and the read a write relies on still comes after
// the lock.
func (s *Service) lockAndReread(ctx context.Context, userID, id vo.Id) (*model.Transaction, error) {
	if err := s.repo.LockRow(ctx, id); err != nil {
		return nil, err
	}
	t, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.checkStoredWriteAccess(ctx, userID, t); err != nil {
		return nil, err
	}
	return t, nil
}

// SetHandEditListener reports hand edits; nil (the default) reports none.
func (s *Service) SetHandEditListener(l HandEditListener) { s.handEdit = l }

// carried is what a transaction's downloaded row shows the user, compared
// before and after a hand edit. Amounts are normalized: the stored text and a
// request's may spell one value differently. The recipient side counts only on
// a transfer: an older non-transfer row may still store one, and the edit drops
// it unseen.
type carried struct {
	typ                          model.TransactionType
	account, recipient           string
	amount, amountRecipient      string
	category, payee, tag         string
	labels, description, spentAt string
}

func carriedOf(t *model.Transaction, labels []string) carried {
	c := carried{
		typ: t.Type, account: t.AccountID.String(),
		amount:   vo.NewDecimal(t.Amount).String(),
		category: optIDString(t.CategoryID), payee: optIDString(t.PayeeID), tag: optIDString(t.TagID),
		description: t.Description, spentAt: t.SpentAt.UTC().Format(time.RFC3339Nano),
	}
	if t.Type.IsTransfer() {
		c.recipient = optIDString(t.AccountRecipID)
		if t.AmountRecipient != nil {
			c.amountRecipient = vo.NewDecimal(*t.AmountRecipient).String()
		}
	}
	sorted := slices.Clone(labels)
	slices.Sort(sorted)
	c.labels = strings.Join(slices.Compact(sorted), ",")
	return c
}

func optIDString(id *vo.Id) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// reportHandEdit tells the listener when a hand edit changed anything the
// transaction carries.
func (s *Service) reportHandEdit(ctx context.Context, t *model.Transaction, before carried, labels []string) error {
	if s.handEdit == nil || carriedOf(t, labels) == before {
		return nil
	}
	return s.handEdit.EditedByHand(ctx, t.ID)
}

// SetColumnAdvisor lets suggest-import-columns ask the AI; without it (the
// default) every suggestion is empty.
func (s *Service) SetColumnAdvisor(c Completer, facts AIFacts, limiter AttemptLimiter) {
	s.columnAI, s.columnFacts, s.columnLimiter = c, facts, limiter
}

// SetStatementReader lets read-statement ask the AI; without it (the default)
// the feature is unavailable.
func (s *Service) SetStatementReader(c StatementCompleter, facts AIFacts, limiter AttemptLimiter) {
	s.statementAI, s.statementFacts, s.statementLimiter = c, facts, limiter
}

// party is one side of a transaction: the account and the request field that
// names it, so a rejection points at the field the caller sent.
type party struct {
	id    vo.Id
	field string
}

// stateParties lists the accounts a pending write touches: the source account
// and, on a transfer, the recipient.
func stateParties(st *model.NewState) []party {
	out := []party{{id: st.AccountID, field: "accountId"}}
	if st.AccountRecipID != nil {
		out = append(out, party{id: *st.AccountRecipID, field: "accountRecipientId"})
	}
	return out
}

// partySet is stateParties over a persisted transaction (ids only).
func partySet(t *model.Transaction) []vo.Id {
	out := []vo.Id{t.AccountID}
	if t.AccountRecipID != nil {
		out = append(out, *t.AccountRecipID)
	}
	return out
}

// unionIDs concatenates two id lists without duplicates, keeping a's order.
func unionIDs(a, b []vo.Id) []vo.Id {
	out := make([]vo.Id, 0, len(a)+len(b))
	for _, ids := range [][]vo.Id{a, b} {
		for _, id := range ids {
			if !containsID(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func containsID(ids []vo.Id, id vo.Id) bool {
	for _, v := range ids {
		if v.Equal(id) {
			return true
		}
	}
	return false
}

// rejectDeletedParties enforces the §5a create rule: no transaction may put a
// new flow on a soft-deleted account, whose balance is pinned at zero. It must
// run only AFTER the write-access checks on the same accounts, so a caller
// without access learns nothing about a foreign account's deleted state.
func (s *Service) rejectDeletedParties(ctx context.Context, st *model.NewState) error {
	for _, p := range stateParties(st) {
		if err := s.rejectDeletedAccount(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) rejectDeletedAccount(ctx context.Context, p party) error {
	deleted, err := s.accounts.AccountDeleted(ctx, p.id)
	if err != nil {
		return err
	}
	if !deleted {
		return nil
	}
	return errs.NewValidation("Validation failed",
		errs.FieldError{Key: p.field, Message: deletedAccountMsg, Code: errs.CodeTransactionAccountDeleted})
}

// checkWriteAccess verifies the user may add/update/delete a transaction on the
// account: they own it, or they hold an admin/user grant on it. A guest grant —
// or no grant at all — is denied. A denied or missing account yields a
// ValidationError carrying notAvailableMsg (create/update use
// "account.account.not_available"; delete uses
// "transaction.transaction.not_available").
func (s *Service) checkWriteAccess(ctx context.Context, userID, accountID vo.Id, notAvailableMsg string) error {
	owner, err := s.accounts.AccountOwner(ctx, accountID)
	if err != nil {
		return &errs.ValidationError{Msg: notAvailableMsg, MsgCode: notAvailableCode(notAvailableMsg)}
	}
	if owner.Equal(userID) {
		return nil
	}
	ok, err := s.grants.HasWriteGrant(ctx, accountID, userID)
	if err != nil {
		return err
	}
	if ok {
		return nil
	}
	return &errs.ValidationError{Msg: notAvailableMsg, MsgCode: notAvailableCode(notAvailableMsg)}
}

// checkStoredWriteAccess verifies the user may change or delete a stored
// transaction: a transfer sits in both of its accounts' books, so write access
// to the source alone must not be enough to take it out of the recipient's.
// Only a transfer's recipient counts: an older non-transfer row may still
// store one.
func (s *Service) checkStoredWriteAccess(ctx context.Context, userID vo.Id, t *model.Transaction) error {
	const msg = "transaction.transaction.not_available"
	if err := s.checkWriteAccess(ctx, userID, t.AccountID, msg); err != nil {
		return err
	}
	if t.Type.IsTransfer() && t.AccountRecipID != nil {
		return s.checkWriteAccess(ctx, userID, *t.AccountRecipID, msg)
	}
	return nil
}

// notAvailableCode maps checkWriteAccess's two frozen notAvailableMsg literals
// to their catalogue codes.
func notAvailableCode(msg string) string {
	if msg == "transaction.transaction.not_available" {
		return errs.CodeTransactionItemNotAvailable
	}
	return errs.CodeTransactionAccountNotAvailable
}

// checkReferences authorizes the non-source references a create/update carries
// (the source account is already checked by the caller). Without this a valid
// foreign UUID would be enough to touch another user's data:
//   - a transfer's recipient account needs the SAME write access as the source,
//     else a caller could inject a leg into a stranger's account (its balance is
//     SUM(amount_recipient) over that account id);
//   - an optional category/payee/tag must belong to the OWNER of the account
//     the transaction is on — every classification describes the owner's
//     books, so on a shared account a co-sharer classifies with the owner's
//     entities, never their own (the SPA's picker filters to the account
//     owner). A caller-only check would be equally wrong in the other
//     direction: it would reject those legitimate owner-entity references.
//   - rawLabelIDs is resolved and written into st.LabelIDs for a non-transfer
//     (a transfer never carries labels, so its rawLabelIDs is ignored and
//     st.LabelIDs stays nil, matching buildState which never sets it either).
//     This is always a FULL REPLACE, same as categoryId/payeeId/tagId above:
//     an empty/nil rawLabelIDs means "no labels", full stop. A caller that
//     must leave existing labels untouched (there is exactly one: MCP's
//     update_transaction when its optional label_ids argument is omitted — see
//     Service.updateTransaction's preserveLabels parameter) is responsible for
//     seeding rawLabelIDs with the transaction's CURRENT persisted labels
//     itself before calling in; checkReferences has no "leave alone" mode of
//     its own; a bulk re-classification simply never has anything to seed
//     with here, since BulkUpdateTransactions never calls ReplaceLabels and
//     never persists st.LabelIDs regardless of what this sets it to. Labels
//     follow the same ACCOUNT-OWNER-only rule as category/payee/tag above: a
//     connected co-sharer classifies with the owner's labels exactly as they
//     do with the owner's categories/tags/payees.
//
// prev is the stored row on an update (nil on a create): an income category
// may only classify income and an expense category only expenses, but a row
// that already carries its category under the same type keeps it, so rows
// written before this check stay editable.
func (s *Service) checkReferences(ctx context.Context, userID vo.Id, st *model.NewState, rawLabelIDs []string, prev *model.Transaction) error {
	if st.AccountRecipID != nil {
		if err := s.checkWriteAccess(ctx, userID, *st.AccountRecipID, "account.account.not_available"); err != nil {
			return err
		}
	}
	// The account owner (== userID for an own account) whose entities are the
	// acceptable references. Write access to st.AccountID is already verified by
	// the caller, so the lookup resolves.
	ownerID, err := s.accounts.AccountOwner(ctx, st.AccountID)
	if err != nil {
		return &errs.ValidationError{Msg: "account.account.not_available", MsgCode: errs.CodeTransactionAccountNotAvailable}
	}
	if st.CategoryID != nil {
		cat, err := findEntity(ctx, ownerID, *st.CategoryID, s.importer.CategoriesByOwner)
		if err != nil {
			return err
		}
		if cat == nil {
			return &errs.ValidationError{Msg: "transaction.transaction.not_available", MsgCode: errs.CodeTransactionItemNotAvailable}
		}
		kept := prev != nil && prev.CategoryID != nil && *prev.CategoryID == *st.CategoryID && prev.Type == st.Type
		if !kept && cat.Income != st.Type.IsIncome() {
			return errs.NewValidation("Validation failed", errs.FieldError{
				Key: "categoryId", Message: "The category type must match the transaction type.", Code: errs.CodeTransactionCategoryTypeMismatch,
			})
		}
	}
	if st.PayeeID != nil {
		if err := s.requireAvailableEntity(ctx, ownerID, *st.PayeeID, s.importer.PayeesByOwner); err != nil {
			return err
		}
	}
	if st.TagID != nil {
		if err := s.requireAvailableEntity(ctx, ownerID, *st.TagID, s.importer.TagsByOwner); err != nil {
			return err
		}
	}
	if !st.Type.IsTransfer() {
		ids, lerr := s.resolveLabels(ctx, ownerID, rawLabelIDs)
		if lerr != nil {
			return lerr
		}
		st.LabelIDs = ids
	}
	return nil
}

// maxTransactionLabels caps the deduped labelIds a single transaction may
// carry: resolveLabels issues one LabelOwners lookup per unique id and the
// follow-up ReplaceLabels one INSERT per id, both inside the open write
// transaction (BulkUpdateTransactions caps its own id list at 100 for the
// identical reason — see maxBulkUpdateIds in bulk.go). 50 is far past any
// real classification (labels tag a transaction along a handful of
// axes, not hundreds) while keeping the per-request statement count small.
const maxTransactionLabels = 50

// resolveLabels parses, dedupes, and authorizes the wire labelIds for a
// non-transfer transaction: each must parse as a valid id, exist, and be
// owned by ownerID (the transaction's account owner) — else the frozen
// item-not-available validation error, same as an unavailable category/
// payee/tag. Deduped ids are sorted by string so an immediate create/update
// response shows the same order a later read does (LabelsByTransactionIDs
// orders by label_id for cross-engine stability; sorting here keeps the two
// views consistent without a redundant DB round trip on the write path).
func (s *Service) resolveLabels(ctx context.Context, ownerID vo.Id, rawLabelIDs []string) ([]vo.Id, error) {
	if len(rawLabelIDs) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(rawLabelIDs))
	ids := make([]vo.Id, 0, len(rawLabelIDs))
	for _, raw := range rawLabelIDs {
		id, err := vo.ParseId(raw)
		if err != nil {
			return nil, err
		}
		key := id.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) > maxTransactionLabels {
		return nil, &errs.ValidationError{Msg: "A transaction can have at most 50 labels.", MsgCode: errs.CodeTransactionTooManyLabels}
	}
	owners, err := s.labels.LabelOwners(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		owner, ok := owners[id.String()]
		if !ok || !owner.Equal(ownerID) {
			return nil, &errs.ValidationError{Msg: "transaction.transaction.not_available", MsgCode: errs.CodeTransactionItemNotAvailable}
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return ids, nil
}

// requireAvailableEntity confirms id belongs to the ACCOUNT OWNER (the list is
// owner-scoped, so membership IS the ownership check) — the caller's own
// entities do NOT qualify on a shared account: every classification describes
// the owner's books (same rule as labels), and the SPA's pickers filter to the
// account owner, so nothing legitimate ever sent a caller-owned id. On an own
// account owner == caller. A foreign or unknown id yields the frozen
// item-not-available validation error.
func (s *Service) requireAvailableEntity(ctx context.Context, accountOwnerID, id vo.Id, list func(context.Context, vo.Id) ([]model.ImportNamed, error)) error {
	if ok, err := ownsEntity(ctx, accountOwnerID, id, list); err != nil {
		return err
	} else if ok {
		return nil
	}
	return &errs.ValidationError{Msg: "transaction.transaction.not_available", MsgCode: errs.CodeTransactionItemNotAvailable}
}

// ownsEntity reports whether id is among ownerID's owner-scoped entities.
func ownsEntity(ctx context.Context, ownerID, id vo.Id, list func(context.Context, vo.Id) ([]model.ImportNamed, error)) (bool, error) {
	it, err := findEntity(ctx, ownerID, id, list)
	return it != nil, err
}

// findEntity returns id's row among ownerID's owner-scoped entities, nil when
// it is not one of them.
func findEntity(ctx context.Context, ownerID, id vo.Id, list func(context.Context, vo.Id) ([]model.ImportNamed, error)) (*model.ImportNamed, error) {
	items, err := list(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id.String() {
			return &items[i], nil
		}
	}
	return nil, nil
}

// checkViewAccess verifies the user may VIEW the account's transactions: owner
// OR any shared access, else AccessDenied (HTTP 403). The visible-account set
// already computes own + shared, so membership in it is exactly the access test.
func (s *Service) checkViewAccess(ctx context.Context, userID, accountID vo.Id) error {
	ids, err := s.visible.AvailableAccountIDs(ctx, userID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id.Equal(accountID) {
			return nil
		}
	}
	return errs.NewAccessDenied("Access is not allowed")
}

// toResult builds the transaction result, resolving the author embed. The
// amountRecipient falls back to amount when nil. labelIDs is the wire-shaped
// label id list already resolved by the caller (create/update pass the
// in-memory entity's own LabelIDs — set moments earlier in the same tx, so it
// is authoritative without a re-read; delete passes ids fetched BEFORE the
// row and its transactions_labels rows are removed, since a post-delete
// LabelsByTransactionIDs would come back empty due to the cascade). The list
// endpoint uses buildResult directly with a per-request author cache to avoid
// an N+1 (see GetTransactionList).
func (s *Service) toResult(ctx context.Context, t *model.Transaction, labelIDs []string) (model.TransactionResult, error) {
	author, err := s.users.GetOwner(ctx, t.UserID.String())
	if err != nil {
		return model.TransactionResult{}, err
	}
	marks, err := s.repo.ImportMarks(ctx, []vo.Id{t.ID})
	if err != nil {
		return model.TransactionResult{}, err
	}
	return s.buildResult(t, model.UserResult{Id: author.ID, Avatar: author.Avatar, Name: author.Name}, labelIDs, marks[t.ID.String()]), nil
}

// labelIDStrings converts a resolved label id slice to its wire string form
// (nil-safe: a transfer or a never-classified transaction has none).
func labelIDStrings(ids []vo.Id) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// buildResult assembles the wire DTO from an already-resolved author (no DB
// access) and an already-resolved label id list, so callers control author
// resolution/caching and label-loading strategy (single lookup vs. batch).
func (s *Service) buildResult(t *model.Transaction, author model.UserResult, labelIDs []string, mark model.TransactionImportMark) model.TransactionResult {
	amountRecipient := t.Amount
	if ar := t.AmountRecipient; ar != nil {
		amountRecipient = *ar
	}
	// Always a list, never null, so clients never need a nil check.
	labelIds := []string{}
	labelIds = append(labelIds, labelIDs...)
	var recipID, catID, payeeID, tagID *string
	if v := t.AccountRecipID; v != nil {
		s := v.String()
		recipID = &s
	}
	if v := t.CategoryID; v != nil {
		s := v.String()
		catID = &s
	}
	if v := t.PayeeID; v != nil {
		s := v.String()
		payeeID = &s
	}
	if v := t.TagID; v != nil {
		s := v.String()
		tagID = &s
	}
	var recurringID *string
	if v := t.RecurringID; v != nil {
		s := v.String()
		recurringID = &s
	}
	return model.TransactionResult{
		Id:                 t.ID.String(),
		Author:             author,
		Type:               t.Type.Alias(),
		AccountId:          t.AccountID.String(),
		AccountRecipientId: recipID,
		Amount:             vo.NewDecimal(t.Amount).String(),
		AmountRecipient:    strPtrDecimal(amountRecipient),
		CategoryId:         catID,
		Description:        t.Description,
		PayeeId:            payeeID,
		TagId:              tagID,
		Date:               t.SpentAt.Format(datetime.Layout),
		RecurringId:        recurringID,
		LabelIds:           labelIds,
		IsImported:         boolToInt(mark.Imported),
		IsAiAssigned:       boolToInt(mark.AIAssigned),
		SortKey:            t.SortKey,
		RecipientSortKey:   t.RecipientSortKey,
	}
}

// strPtrDecimal normalizes a decimal string and returns a pointer to it.
func strPtrDecimal(v string) *string {
	n := vo.NewDecimal(v).String()
	return &n
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// accountListEmbed builds the account-list embed for the create/update/delete
// results (the full reversed list with balances).
func (s *Service) accountListEmbed(ctx context.Context, userID vo.Id) ([]model.AccountResult, error) {
	return s.accounts.AccountListForUser(ctx, userID)
}

// buildState converts the request's primitive fields into a domain
// model.NewState, applying the type-dependent field rules: a transfer keeps
// recipient account+amount and drops category/payee/tag; a non-transfer
// keeps an optional category/payee/tag, dropping recipient. amount is
// normalized.
func buildState(
	id, userID vo.Id, typ model.TransactionType, accountID vo.Id, amount string,
	amountRecipient, accountRecipientID, categoryID, payeeID, tagID *string,
	description string, spentAt, now time.Time,
) (model.NewState, error) {
	st := model.NewState{
		ID: id, UserID: userID, Type: typ, AccountID: accountID,
		Amount: vo.NewDecimal(amount).String(), Description: description,
		SpentAt: spentAt, CreatedAt: now, UpdatedAt: now,
	}
	if typ.IsTransfer() {
		// A recipient-less transfer would debit the source and credit nothing
		// (#261), so it is refused here, before any access or reference check.
		if accountRecipientID == nil || *accountRecipientID == "" {
			return st, errs.NewValidation("Validation failed",
				errs.FieldError{Key: "accountRecipientId", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
		}
		rid, err := vo.ParseId(*accountRecipientID)
		if err != nil {
			return st, err
		}
		st.AccountRecipID = &rid
		if amountRecipient != nil && *amountRecipient != "" {
			ar := vo.NewDecimal(*amountRecipient).String()
			st.AmountRecipient = &ar
		}
	} else {
		// A non-transfer may have no category. Treat an empty string as absent:
		// the removed blank guard used to reject it before it could reach the
		// reference lookup, so passing "" through would turn into a spurious
		// "category not found".
		if categoryID != nil && *categoryID != "" {
			cid, err := vo.ParseId(*categoryID)
			if err != nil {
				return st, err
			}
			st.CategoryID = &cid
		}
		if payeeID != nil && *payeeID != "" {
			pid, err := vo.ParseId(*payeeID)
			if err != nil {
				return st, err
			}
			st.PayeeID = &pid
		}
		if tagID != nil && *tagID != "" {
			tid, err := vo.ParseId(*tagID)
			if err != nil {
				return st, err
			}
			st.TagID = &tid
		}
	}
	return st, nil
}

// normalizeTransferAmounts enforces the transfer amount-recipient invariants
// before persisting. The recipient account's balance is SUM(amount_recipient)
// and the reporting queries classify an exchange leg via
// amount != amount_recipient, so a stale or missing client value silently
// corrupts both. Same-currency transfers therefore always store
// amount_recipient = amount; cross-currency transfers must carry an explicit
// amountRecipient (the received amount is client-authoritative — the user's
// actual rate, not ours — so defaulting would fabricate it). No-op for
// non-transfers and for transfers without a recipient account.
func (s *Service) normalizeTransferAmounts(ctx context.Context, st *model.NewState) error {
	if !st.Type.IsTransfer() || st.AccountRecipID == nil {
		return nil
	}
	srcCur, err := s.accounts.AccountCurrency(ctx, st.AccountID)
	if err != nil {
		return err
	}
	dstCur, err := s.accounts.AccountCurrency(ctx, *st.AccountRecipID)
	if err != nil {
		return &errs.ValidationError{Msg: "account.account.not_available", MsgCode: errs.CodeTransactionAccountNotAvailable}
	}
	if srcCur.Equal(dstCur) {
		amount := st.Amount
		st.AmountRecipient = &amount
		return nil
	}
	if st.AmountRecipient == nil {
		return errs.NewValidation("Validation failed",
			errs.FieldError{Key: "amountRecipient", Message: "This value should not be blank.", Code: errs.CodeIsBlank})
	}
	return nil
}

// parseType maps the wire alias to the domain TransactionType.
func parseType(alias string) (model.TransactionType, error) {
	switch alias {
	case "expense":
		return model.TransactionTypeExpense, nil
	case "income":
		return model.TransactionTypeIncome, nil
	case "transfer":
		return model.TransactionTypeTransfer, nil
	default:
		return 0, errs.NewValidation("Validation failed",
			errs.FieldError{Key: "type", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
}
