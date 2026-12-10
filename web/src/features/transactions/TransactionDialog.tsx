import { useEffect, useRef, useState } from 'react'
import { isAxiosError } from 'axios'
import { toast } from 'sonner'
import { onlineManager } from '@tanstack/react-query'
import { apiErrorMessage, apiFieldErrors, toastRefusal } from '@/lib/apiError'
import { openKey, saveUnderKeptKey, settleSave, useKeptKey } from '@/lib/keptKeyRecovery'
import { ArrowUpDown, ChevronLeft, Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useMatch, useParams } from 'react-router'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { CalculatorInput } from '@/components/CalculatorInput'
import { amountCardInputClass, CardField, cardFieldControlClass } from '@/components/CardField'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { formatDate, parseDateTime, formatDateTime, dayKey } from '@/lib/datetime'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { codeCurrency } from '@/lib/money'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isValidCategoryName, isValidPayeeName } from '@/lib/validation'
import { useUiStore } from '@/app/uiStore'
import { useOnline } from '@/hooks/useOnline'
import type { OpenTransactionParams } from '@/app/uiStore'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import {
  useCategories,
  useLabels,
  usePayees,
  useTags,
  useCreateCategory,
  useCreatePayee,
} from '@/features/classifications/queries'
import { canWriteToAccount } from '@/features/connections/shared'
import { useExchange } from '@/features/currencies/useExchange'
import { usePendingOpForTransaction } from '@/features/pendingWrites/hooks'
import { usePostRecurring } from '@/features/recurring/queries'
import { dialogPostPayload } from '@/features/recurring/postPayload'
import { transactionBody } from '@/api/transaction'
import { useImportQueuedEvent, useTransactionImportLinks } from '@/features/imports/queries'
import { latestImportLink, ruleDiff } from '@/lib/importMatch'
import { useUserData } from '@/features/user/queries'
import { useCreateTransaction, useUpdateTransaction } from './queries'
import {
  useTransactionForm,
  buildPayload,
  scrubForeignClassifications,
  hiddenFolderAccountIds,
  visibleAccountsFirst,
  categoryOptions,
  canChangeAccountData,
  classificationChips,
  amountError,
  evaluatedAmount,
  toggleClassification,
} from './useTransactionForm'
import { findSavedTransaction, transactionMatches, transactionOverlay } from './transactionRecovery'
import { ClassificationChips } from './ClassificationChips'
import { EntitySelect } from './EntitySelect'
import { SelectCard } from './SelectCard'
import { TagDialog } from '@/features/classifications/TagDialog'
import type { TransactionType } from '@/api/dto/transaction'
import { useFormErrors } from '@/hooks/useFormErrors'
import { TransactionDatePicker } from './TransactionDatePicker'
import { clearTransactionDraftOf, useTransactionDraft } from './transactionDraft'
import { clipNote, noteCounter } from './note'
import { DEFAULT_ICON, type ClassificationKind } from '@/lib/classificationKind'
import type { Id } from '@/api/types'
import {
  KEEP_ACCOUNT,
  draftFormState,
  draftValuesOf,
  pendingNameOf,
  pendingNames,
  pendingValue,
  type DraftOptions,
} from './rowDraft'
import { currencyLabels } from '@/lib/numberFormat/parseAmountInput'
import { pasteAmount } from '@/lib/numberFormat/pasteAmount'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'

export type { DraftOptions, DraftValues, DraftPick, DraftKeepAccount } from './rowDraft'

const TYPE_ORDER: TransactionType[] = ['income', 'transfer', 'expense']
const DRAFT_TYPE_ORDER = TYPE_ORDER.filter((type) => type !== 'transfer')

type DraftPicks = { categoryId: Id | null; payeeId: Id | null; tagId: Id | null; labelIds: Id[] }
const PICK_FIELDS = ['categoryId', 'payeeId', 'tagId', 'labelIds'] as const
type DraftTrip = { owner: Id | undefined; type: string; before: DraftPicks; after: DraftPicks; touched: Set<(typeof PICK_FIELDS)[number]> }
const samePicks = (a: Id | null | Id[], b: Id | null | Id[]) => JSON.stringify(a) === JSON.stringify(b)

/**
 * The transaction form. With `draft` it edits a row that is not a transaction
 * yet (the import wizard's Check step): Save hands the values to `draft.onSave`
 * and nothing reaches the server, the recovery draft, the pending writes or the
 * metrics.
 */
export function TransactionForm({ params, onDone, draft }: { params: OpenTransactionParams; onDone: () => void; draft?: DraftOptions }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const { id: routeAccountId } = useParams()
  const accountPageId = useMatch('/account/:id')?.params.id ?? null
  // a draft brings its own accounts and lists
  const { data: accounts = [] } = useAccounts(!draft)
  // a draft reads the folders too (a cached read): its hidden-folder accounts follow the same search rule
  const { data: folders = [] } = useFolders()
  const { data: queriedCategories = [] } = useCategories(!draft)
  const { data: queriedPayees = [] } = usePayees(!draft)
  const { data: queriedTags = [] } = useTags(!draft)
  const { data: queriedLabels = [] } = useLabels(!draft)
  const categories = draft ? draft.lists.categories : queriedCategories
  const payees = draft ? draft.lists.payees : queriedPayees
  const tags = draft ? draft.lists.tags : queriedTags
  const labels = draft ? draft.lists.labels : queriedLabels
  const { data: user } = useUserData()
  const exchangeFn = useExchange(!draft)
  const setSwitchAccountPrompt = useUiStore((s) => s.setSwitchAccountPrompt)
  const setRulePrompt = useUiStore((s) => s.setRulePrompt)
  const online = useOnline()
  const isImported = params.transaction?.isImported === 1
  const { data: importLinks = [] } = useTransactionImportLinks(params.transaction?.id ?? '', isImported)

  const createTransaction = useCreateTransaction()
  const updateTransaction = useUpdateTransaction()
  const postRecurring = usePostRecurring({ toastRefusals: false })
  const queuedOp = usePendingOpForTransaction(params.transaction?.id ?? '')
  const importQueued = useImportQueuedEvent()
  const createCategory = useCreateCategory()
  const createPayee = useCreatePayee()

  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const kk = useKeptKey()
  const [draftInitial] = useState(() => (draft ? draftFormState(draft.initial) : undefined))
  // a draft's trip to another owner's account: what to give back if the row returns
  const draftTrip = useRef<DraftTrip | null>(null)
  const recipe = useNumberRecipe()
  const { form, patch, edit, current, setType, account, accountRecipient, recomputeRecipientAmount, swapAccounts } = useTransactionForm(
    params,
    visibleAccountsFirst(draft ? draft.accounts : accounts, folders),
    routeAccountId ?? null,
    draftInitial,
    (field) => kk.markEdited(field),
  )
  const { errors, setErrors, clear: clearError } = useFormErrors<Record<string, string | undefined>>()
  const [saving, setSaving] = useState(false)
  const [addTagOpen, setAddTagOpen] = useState(false)
  // prefilled forms can simply be opened again from where they came from
  const recovery = useTransactionDraft(form, !draft && !params.transaction && !params.postRecurring && !params.importQueued)

  const isTransfer = form.type === 'transfer'
  const isExpense = form.type === 'expense'
  const keepsAccount = draft !== undefined && form.accountId === KEEP_ACCOUNT
  const ownerId = keepsAccount ? draft.keepAccount?.ownerUserId : account?.owner.id
  const canEditData = keepsAccount ? Boolean(draft.keepAccount?.canCreate) : canChangeAccountData(account, user?.id)
  // a draft creates nothing now, only names to create at import
  const canCreate = canEditData && (Boolean(draft) || online)
  const crossCurrency = isTransfer && account && accountRecipient && account.currency.id !== accountRecipient.currency.id

  // posting a recurring template starts with an empty recipient amount
  // (Task 15's initialFormState); prefill it once from the current rates,
  // same as a fresh cross-currency transfer would compute on entry
  useEffect(() => {
    if (params.postRecurring && crossCurrency && form.amountRecipient === '') {
      patch({ amountRecipient: recomputeRecipientAmount(form.amount, account, accountRecipient, exchangeFn) })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // A transaction stored under an older, laxer server rule can reference the
  // CALLER's classifications instead of the account owner's; the server now
  // rejects those, so every save would fail. Clear them once the lists load so
  // the form shows — and submits — only what the owner actually owns.
  useEffect(() => {
    if (!ownerId) {
      return
    }
    const scrubbed = scrubForeignClassifications(form, { categories, payees, tags, labels }, ownerId)
    if (
      scrubbed.categoryId !== form.categoryId ||
      scrubbed.payeeId !== form.payeeId ||
      scrubbed.tagId !== form.tagId ||
      scrubbed.labelIds.length !== form.labelIds.length
    ) {
      patch(scrubbed)
    }
  }, [ownerId, categories, payees, tags, labels, form, patch])

  const hiddenAccountIds = hiddenFolderAccountIds(draft ? draft.accounts : accounts, folders)
  // a transfer needs two accounts the user can write to, outside hidden folders;
  // an existing transfer keeps its type, even after trying another one, so it stays editable
  const wasTransfer = (params.transaction ?? params.postRecurring)?.type === 'transfer'
  const transferUnavailable = !isTransfer && !wasTransfer && accounts.filter((a) => !hiddenAccountIds.has(a.id) && canWriteToAccount(a, user?.id)).length < 2
  const currentCategories = categoryOptions(categories, form.type, ownerId)
  const currentPayees = payees.filter((p) => p.isArchived === 0 && (!ownerId || p.ownerUserId === ownerId))
  const chips = classificationChips(tags, labels, form, ownerId)

  const newMark = t('transactions.modal.row_edit.new_mark')
  const ownedBy = <T extends { ownerUserId: Id }>(rows: T[]) => rows.filter((row) => !ownerId || row.ownerUserId === ownerId)
  const offeredNames = (proposed: string[], chosen: (Id | null)[], existing: { name: string }[]) =>
    draft ? pendingNames(canEditData ? proposed : [], chosen, existing) : []
  const pendingOption = (name: string) => ({ value: pendingValue(name), label: name, icon: 'pending', note: newMark })
  // a draft row may name an archived entry the import finds by name: it stays shown while chosen, as an attached chip does
  const ownedCategories = ownedBy(categories).filter((c) => c.type === form.type)
  const chosenArchived = <T extends { id: Id }>(owned: T[], shown: T[], id: Id | null) =>
    draft && id ? owned.filter((row) => row.id === id && !shown.some((s) => s.id === id)) : []
  const categoryChoices = [
    ...[...currentCategories, ...chosenArchived(ownedCategories, currentCategories, form.categoryId)].map((c) => ({ value: c.id, label: c.name, icon: c.icon || 'pending' })),
    ...offeredNames(
      (draft?.proposed.categories ?? []).filter((c) => c.income === (form.type === 'income')).map((c) => c.name),
      [form.categoryId],
      ownedCategories,
    ).map(pendingOption),
  ]
  const payeeChoices = [
    ...[...currentPayees, ...chosenArchived(ownedBy(payees), currentPayees, form.payeeId)].map((p) => ({ value: p.id, label: p.name })),
    ...offeredNames(draft?.proposed.payees ?? [], [form.payeeId], ownedBy(payees)).map((name) => ({ ...pendingOption(name), icon: undefined })),
  ]
  // tags and labels share one namespace: a name either kind holds is not proposed again
  const ownedTagsAndLabels = [...ownedBy(tags), ...ownedBy(labels)]
  const pendingChip = (kind: ClassificationKind, selected: Id[]) => (name: string) => ({
    kind,
    id: pendingValue(name),
    name,
    icon: DEFAULT_ICON[kind],
    checked: selected.includes(pendingValue(name)),
    note: newMark,
  })
  const allChips = draft
    ? [
        ...chips,
        ...offeredNames(draft.proposed.tags, [form.tagId], ownedTagsAndLabels).map(pendingChip('tag', form.tagId ? [form.tagId] : [])),
        ...offeredNames(draft.proposed.labels, form.labelIds, ownedTagsAndLabels).map(pendingChip('label', form.labelIds)),
      ]
    : chips

  // A draft row on another owner's account takes none of the old owner's entries; a name created at
  // import belongs to no one yet and goes along where the user may create it (moving back home too).
  const setDraftAccount = (id: string | null) => {
    if (!draft || id === null) {
      return
    }
    const next = draft.accounts.find((a) => a.id === id)
    const nextOwner = id === KEEP_ACCOUNT ? draft.keepAccount?.ownerUserId : next?.owner.id
    const nextCanCreate = id === KEEP_ACCOUNT ? Boolean(draft.keepAccount?.canCreate) : canChangeAccountData(next, user?.id)
    const sameOwner = nextOwner === ownerId
    if (sameOwner && nextCanCreate) {
      patch({ accountId: id })
      return
    }
    const keep = (value: Id | null) => {
      if (value === null) return null
      const pending = pendingNameOf(value) !== null
      return (pending ? nextCanCreate : sameOwner) ? value : null
    }
    const picks: DraftPicks = {
      categoryId: keep(form.categoryId),
      payeeId: keep(form.payeeId),
      tagId: keep(form.tagId),
      labelIds: form.labelIds.filter((value) => keep(value) !== null),
    }
    const current: DraftPicks = { categoryId: form.categoryId, payeeId: form.payeeId, tagId: form.tagId, labelIds: form.labelIds }
    const trip = draftTrip.current
    if (!sameOwner) {
      if (trip === null) {
        // leaving the owner: remember the picks as they are, and what the switch leaves of them
        draftTrip.current = { owner: ownerId, type: form.type, before: current, after: picks, touched: new Set() }
      } else if (nextOwner === trip.owner) {
        // Back on that owner: a field only the switches emptied, never touched by the user since,
        // gets its value from before the trip, so only what the user changed reads as an edit.
        for (const field of PICK_FIELDS) {
          if (trip.touched.has(field) || !samePicks(current[field], trip.after[field])) continue
          if (field === 'categoryId' && form.type !== trip.type) continue
          Object.assign(picks, { [field]: trip.before[field] })
        }
        draftTrip.current = null
      } else {
        for (const field of PICK_FIELDS) {
          if (!samePicks(current[field], trip.after[field])) trip.touched.add(field)
        }
        trip.after = picks
      }
    }
    patch({ accountId: id, ...picks })
  }

  // a typed name some row already carries picks that row (either kind, case aside)
  const addPendingName = (kind: ClassificationKind, name: string) => {
    const same = (other: string) => other.toLowerCase() === name.toLowerCase()
    const existingTag = ownedBy(tags).find((row) => same(row.name))
    const existingLabel = ownedBy(labels).find((row) => same(row.name))
    const pool: { kind: ClassificationKind; name: string }[] = [
      ...(draft?.proposed.tags ?? []).map((n) => ({ kind: 'tag' as const, name: n })),
      ...(draft?.proposed.labels ?? []).map((n) => ({ kind: 'label' as const, name: n })),
      ...[form.tagId].map(pendingNameOf).filter((n): n is string => n !== null).map((n) => ({ kind: 'tag' as const, name: n })),
      ...form.labelIds.map(pendingNameOf).filter((n): n is string => n !== null).map((n) => ({ kind: 'label' as const, name: n })),
    ]
    const pending = pool.find((p) => same(p.name))
    const [pickKind, id] = existingTag
      ? (['tag', existingTag.id] as const)
      : existingLabel
        ? (['label', existingLabel.id] as const)
        : pending
          ? ([pending.kind, pendingValue(pending.name)] as const)
          : ([kind, pendingValue(name)] as const)
    patch(pickKind === 'tag' ? { tagId: id } : { labelIds: form.labelIds.includes(id) ? form.labelIds : [...form.labelIds, id] })
  }

  const setAmount = (amount: string) => {
    clearError('amount')
    if (isTransfer) {
      // also when editing: a stale recipient amount would silently keep the
      // recipient account's balance unchanged (Vue recomputed unconditionally)
      edit({ amount, amountRecipient: recomputeRecipientAmount(amount, account, accountRecipient, exchangeFn) }, ['amount'])
    } else {
      edit({ amount }, ['amount'])
    }
  }

  const setRecipientAccount = (id: string | null) => {
    clearError('accountRecipientId')
    const recipient = accounts.find((a) => a.id === id)
    edit(
      {
        accountRecipientId: id,
        // also when editing: the saved recipient amount is for the OLD
        // destination (and possibly its currency), so re-derive it
        amountRecipient: recomputeRecipientAmount(form.amount, account, recipient, exchangeFn),
      },
      ['accountRecipientId'],
    )
  }

  const setSenderAccount = (id: string | null) => {
    const sender = accounts.find((a) => a.id === id)
    edit(
      {
        accountId: id,
        // the recipient amount is derived from the SENDER's currency too — a
        // stale value would silently mis-fund the recipient on a currency change
        amountRecipient: recomputeRecipientAmount(form.amount, sender, accountRecipient, exchangeFn),
      },
      ['accountId'],
    )
  }

  const amountErrors = (raw: string, withFormula: boolean): string | null => {
    const code = amountError(raw, withFormula)
    return code ? t(`common.validation.${code}`) : null
  }

  const validate = (): boolean => {
    const next: Record<string, string> = {}
    const f = current()
    const amountError = amountErrors(f.amount, true)
    if (amountError) {
      next.amount = amountError
    } else if (draft && (form.amount !== draft.initial.amount || form.type !== draft.initial.type) && Number(evaluatedAmount(form.amount)) <= 0) {
      // the type carries the sign, so a typed draft amount is a magnitude, and a type needs one above 0;
      // a row of 0 left as it is saves
      next.amount = t('common.validation.invalid_number')
    }
    if (f.type === 'transfer' && !f.accountRecipientId) {
      next.accountRecipientId = t('common.validation.required_field')
    }
    if (crossCurrency) {
      const recipientError = amountErrors(f.amountRecipient, false)
      if (recipientError) {
        next.amountRecipient = recipientError
      }
    }
    setErrors(next)
    return Object.keys(next).length === 0
  }

  const showRefusal = (err: unknown) => {
    // a stale occurrence: the payment was posted or skipped already, which the post hook has refreshed
    const occurrence = apiFieldErrors(err, 'expectedNextPaymentAt')?.[0]
    if (occurrence) {
      setErrors((prev) => ({ ...prev, occurrence }))
    } else {
      toastRefusal(err)
    }
  }

  // Posting a template and importing a queued row keep one key for the form's life.
  const saveKept = async (send: (key: string) => Promise<unknown>, onReplayConfirmed?: () => void) => {
    // A late result must not close or replace a form opened since.
    const stillOpen = () => useUiStore.getState().transactionModal === params
    setSaving(true)
    const outcome = await saveUnderKeptKey(kk, send, {
      find: findSavedTransaction,
      matches: (saved) => transactionMatches(current(), saved, kk.edited()),
      onReplayConfirmed,
    })
    setSaving(false)
    if (!stillOpen()) {
      return
    }
    settleSave(outcome, t, {
      saved: onDone,
      reopen: (saved) => openTransactionModal({ transaction: saved, overlay: transactionOverlay(current(), saved, kk.edited(), accounts) }),
      refused: showRefusal,
    })
  }

  const submit = async () => {
    if (draft) {
      if (validate()) {
        draft.onSave(draftValuesOf(current(), draft.initial))
        onDone()
      }
      return
    }
    if (!validate() || !current().accountId) {
      return
    }
    const payload = buildPayload(current())
    const { importQueued: queuedRow, postRecurring: template } = params
    if (queuedRow) {
      await saveKept(
        (key) => importQueued.mutateAsync({ payload: { linkId: queuedRow.linkId, transaction: transactionBody(payload) }, idempotencyKey: key }),
        // the hook counts an import it saw succeed; one shown by a replay is counted here
        () => trackEvent(METRICS.IMPORT_QUEUE_IMPORT),
      )
      return
    }
    if (template) {
      setErrors((prev) => ({ ...prev, occurrence: undefined }))
      await saveKept((key) => postRecurring.mutateAsync({ payload: dialogPostPayload(payload, template), idempotencyKey: key }))
      return
    }
    try {
      if (form.isNew) {
        await createTransaction.mutateAsync(payload)
        clearTransactionDraftOf(form.id)
        if (isTransfer && payload.accountRecipientId && payload.accountRecipientId !== accountPageId) {
          setSwitchAccountPrompt(payload.accountRecipientId)
        } else if (accountPageId && payload.accountId !== accountPageId && payload.accountRecipientId !== accountPageId) {
          // added to an account other than the one on screen: the row is not
          // in this list, so offer the account it went to
          setSwitchAccountPrompt(payload.accountId)
        }
      } else {
        const { queued } = await updateTransaction.mutateAsync(payload)
        // An account shared with the user takes its owner's rules, which the
        // user cannot write: no prompt there.
        const link = account?.owner.id === user?.id ? latestImportLink(importLinks) : undefined
        // params.transaction is the row as it was BEFORE this edit: only a
        // classification THIS save changed may prompt for a rule
        const diff = link ? ruleDiff(payload, link, params.transaction ?? null) : null
        // the rule editor needs the server, and the server may yet refuse an edit that only queued
        if (!queued && link && diff && onlineManager.isOnline()) {
          setRulePrompt({ kind: 'edit', link, diff })
        }
      }
      onDone()
    } catch (err) {
      // dialog stays open on failure; a refusal from the server says why
      if (isAxiosError(err) && err.response && err.response.status !== 402) {
        toast.error(apiErrorMessage(err))
      }
    }
  }

  const cancel = () => {
    recovery.leave()
    onDone()
  }

  // The draft keeps its id, which keys the add: if its first submit reached the
  // server and only the response was lost, the server refuses the repeat instead
  // of duplicating.
  const restoreDraft = () => {
    if (recovery.offer) {
      patch(recovery.offer)
      setErrors({})
      trackEvent(METRICS.TRANSACTION_DRAFT_RESTORE)
    }
  }

  const draftSummary = recovery.offer
    ? [
        recovery.offer.amount,
        accounts.find((a) => a.id === recovery.offer?.accountId)?.name,
        categories.find((c) => c.id === recovery.offer?.categoryId)?.name,
        payees.find((p) => p.id === recovery.offer?.payeeId)?.name,
        recovery.offer.description,
      ]
        .filter(Boolean)
        .join(' · ')
    : ''

  const dateOnly = dayKey(form.date)
  // these two post to the server directly: only add/edit of a transaction queues
  const needsNetwork = Boolean(params.postRecurring || params.importQueued)
  const pending = saving || createTransaction.isPending || updateTransaction.isPending || postRecurring.isPending || importQueued.isPending
  // posting a template creates an ordinary transaction (prefilled from it), so
  // it reads as the regular add dialog rather than a mode of its own
  const addsARow = form.isNew || queuedOp?.kind === 'tx-create'
  const title = draft
    ? t('transactions.modal.row_edit.header')
    : addsARow
      ? t('transactions.modal.create_form.header')
      : t('transactions.modal.update_form.header')

  const accountToOption = (a: (typeof accounts)[number]) => ({
    value: a.id,
    label: `${a.name} (${money.exact(a.balance, a.currency)})`,
    searchText: a.name,
    icon: a.icon,
    disabled: !canWriteToAccount(a, user?.id),
    hiddenLabel: hiddenAccountIds.has(a.id) ? t('search.hidden_folder') : undefined,
  })

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      hideHeader
      dismissible={false}
      onOpenChange={(o) => !o && cancel()}
      title={title}
      footer={
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={cancel}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit" form="transaction-dialog-form" disabled={!draft && (pending || (needsNetwork && !online))}>
            {draft ? t('common.button.save.label') : addsARow ? t('common.button.add.label') : t('common.button.update.label')}
          </Button>
        </div>
      }
    >
    <form
      id="transaction-dialog-form"
      className="flex flex-col gap-4"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      {/* the dialog header is visually hidden — the title shares one row with
          the back-a-day arrow + date chip (Vue header row) */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-lg font-normal uppercase tracking-wide">{title}</span>
        <span className="flex items-center gap-1">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-7 max-sm:size-11"
            aria-label="previous day"
            onClick={() => {
              const d = parseDateTime(form.date)
              d.setHours(d.getHours() - 24)
              edit({ date: formatDateTime(d) }, ['date'])
            }}
          >
            <ChevronLeft className="size-4" />
          </Button>
          <TransactionDatePicker value={dateOnly} onChange={(day) => {
            edit({ date: `${formatDate(day)} 00:00:00` }, ['date'])
            if (!draft) {
              trackEvent(METRICS.TRANSACTION_DATE_SELECT)
            }
          }} />
        </span>
      </div>

      {errors.occurrence ? (
        <p role="alert" className="text-sm text-destructive">
          {errors.occurrence}
        </p>
      ) : null}

      {recovery.offer ? (
        <div role="status" className="flex items-center gap-2 rounded-lg bg-econumo-card pl-3 text-sm">
          <p className="min-w-0 flex-1 truncate">
            {t('transactions.modal.draft.message')} <span className="text-muted-foreground">{draftSummary}</span>
          </p>
          <Button type="button" variant="ghost" size="sm" className="shrink-0 max-sm:h-11" onClick={restoreDraft}>
            {t('transactions.modal.draft.restore')}
          </Button>
        </div>
      ) : null}

      <div className="flex rounded-lg bg-econumo-card p-1" role="radiogroup" aria-label="type">
        {(draft ? DRAFT_TYPE_ORDER : TYPE_ORDER).map((type) => (
          <button
            key={type}
            type="button"
            role="radio"
            aria-checked={form.type === type}
            disabled={type === 'transfer' && transferUnavailable}
            className={`flex-1 rounded-md px-2 py-2 text-[13px] uppercase tracking-wide transition-colors disabled:pointer-events-none disabled:opacity-40 ${
              form.type === type ? 'bg-econumo-magenta text-white' : 'text-muted-foreground hover:text-foreground'
            }`}
            onClick={() => setType(type)}
          >
            {t(`transactions.modal.transaction_type.${type}`)}
          </button>
        ))}
      </div>

      {/* Vue fuses the account and the oversized amount into one gray card */}
      <div className="flex flex-col rounded-lg bg-econumo-card px-3 py-2">
        {!isTransfer ? (
          <div className="[&_[data-slot=entity-select]]:h-auto [&_[data-slot=entity-select]]:border-0 [&_[data-slot=entity-select]]:px-0 [&_[data-slot=entity-select]]:py-1 [&_[data-slot=entity-select]]:ring-0 [&_[data-slot=entity-select]]:bg-transparent dark:[&_[data-slot=entity-select]]:bg-transparent">
            <EntitySelect
              aria-label="account"
              title={t('transactions.modal.form.account.label')}
              value={form.accountId}
              onChange={(id) => (draft ? setDraftAccount(id) : edit({ accountId: id }, ['accountId']))}
              options={
                draft
                  ? [
                      ...(draft.keepAccount ? [{ value: KEEP_ACCOUNT, label: draft.keepAccount.label }] : []),
                      ...visibleAccountsFirst(draft.accounts, folders).map(accountToOption),
                    ]
                  : accounts.map(accountToOption)
              }
            />
          </div>
        ) : null}
        <div className={amountCardInputClass}>
          <Label htmlFor="tx-amount" className="sr-only">
            {t('transactions.modal.form.amount.label')}
          </Label>
          <CalculatorInput id="tx-amount" autoFocus placeholder={t('transactions.modal.form.amount.label')} value={form.amount} onChange={setAmount} labels={currencyLabels(account?.currency)} />
        </div>
        {errors.amount ? <p className="pb-1 text-sm text-destructive">{errors.amount}</p> : null}
        {params.importQueued ? (
          <p className="break-words pb-1 text-sm text-muted-foreground">
            {params.importQueued.origin ? `${params.importQueued.origin} · ` : ''}
            {t(params.importQueued.pull ? 'imports.queue.account_amount' : 'imports.queue.card_amount', {
              amount: money.exact(params.importQueued.amount, codeCurrency(params.importQueued.currency), { extraDigits: true }),
            })}
          </p>
        ) : null}
      </div>

      {isTransfer ? (
        <>
          {/* Vue order: the exchanged amount lives right under the main amount, ABOVE the accounts */}
          {crossCurrency ? (
            <CardField
              label={t('transactions.modal.form.amount_recipient.label', { currency: accountRecipient?.currency.code ?? '' })}
              htmlFor="tx-amount-recipient"
              error={errors.amountRecipient}
            >
              <Input
                id="tx-amount-recipient"
                className={cardFieldControlClass}
                inputMode="decimal"
                value={form.amountRecipient}
                onChange={(e) => {
                  clearError('amountRecipient')
                  edit({ amountRecipient: e.target.value }, ['amountRecipient'])
                }}
                onPaste={(e) =>
                  pasteAmount(e, recipe, { labels: currencyLabels(accountRecipient?.currency) }, (amountRecipient) => {
                    clearError('amountRecipient')
                    edit({ amountRecipient }, ['amountRecipient'])
                  })
                }
              />
            </CardField>
          ) : null}
          <div className="flex flex-col gap-2">
            <div className="flex items-center gap-1">
              <div className="min-w-0 flex-1">
                <SelectCard label={t('transactions.modal.form.from.label')}>
                  <EntitySelect
                    aria-label="from account"
                    title={t('transactions.modal.form.from.label')}
                    value={form.accountId}
                    onChange={setSenderAccount}
                    options={accounts.filter((a) => a.id !== form.accountRecipientId).map(accountToOption)}
                  />
                </SelectCard>
              </div>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="text-muted-foreground"
                aria-label="swap accounts"
                onClick={() => swapAccounts(exchangeFn)}
              >
                <ArrowUpDown className="size-4" />
              </Button>
            </div>
            <SelectCard label={t('transactions.modal.form.to.label')} error={errors.accountRecipientId}>
              <EntitySelect
                aria-label="to account"
                title={t('transactions.modal.form.to.label')}
                value={form.accountRecipientId}
                onChange={setRecipientAccount}
                options={accounts.filter((a) => a.id !== form.accountId).map(accountToOption)}
              />
            </SelectCard>
          </div>
        </>
      ) : (
        <>
          <SelectCard label={t('transactions.modal.form.category.label')}>
              <EntitySelect
                aria-label={t('transactions.modal.form.category.label')}
                value={form.categoryId}
                onChange={(id) => edit({ categoryId: id }, ['categoryId'])}
                options={categoryChoices}
                clearable
                onCreate={
                  canCreate && draft
                    ? (name) => patch({ categoryId: pendingValue(name) })
                    : canCreate
                    ? (name) => {
                        createCategory.mutate(
                          { name, type: form.type as 'expense' | 'income', accountId: form.accountId ?? undefined, ownerUserId: ownerId },
                          { onSuccess: (item) => edit({ categoryId: item.id }, ['categoryId']) },
                        )
                      }
                    : undefined
                }
                createValidator={isValidCategoryName}
              />
          </SelectCard>

          <SelectCard label={t(`transactions.modal.form.payee.${form.type}`)}>
              <EntitySelect
                aria-label={t(`transactions.modal.form.payee.${form.type}`)}
                value={form.payeeId}
                onChange={(id) => edit({ payeeId: id }, ['payeeId'])}
                options={payeeChoices}
                clearable
                onCreate={
                  canCreate && draft
                    ? (name) => patch({ payeeId: pendingValue(name) })
                    : canCreate
                    ? (name) => {
                        createPayee.mutate(
                          { name, accountId: form.accountId ?? undefined, ownerUserId: ownerId },
                          { onSuccess: (item) => edit({ payeeId: item.id }, ['payeeId']) },
                        )
                      }
                    : undefined
                }
                createValidator={isValidPayeeName}
              />
          </SelectCard>

          {isExpense || draft ? (
            <CardField label={t('accounts.page.preview_transaction_modal.tags.label')}>
              <div className="flex items-center gap-2">
                <ClassificationChips chips={allChips} onToggle={(chip) => edit((prev) => toggleClassification(prev, chip.kind, chip.id), [chip.kind === 'tag' ? 'tagId' : 'labelIds'])} />
                {canCreate ? (
                  <button
                    type="button"
                    aria-label={t('classifications.tags.forms.tag.add_button')}
                    title={t('common.button.add.label')}
                    className="shrink-0 text-muted-foreground hover:text-foreground"
                    onClick={() => setAddTagOpen(true)}
                  >
                    <Plus className="size-4" />
                  </button>
                ) : null}
              </div>
            </CardField>
          ) : null}
        </>
      )}

      <CardField label={t('transactions.modal.form.description.label')} htmlFor="tx-description">
        <Textarea
          id="tx-description"
          className={`${cardFieldControlClass} min-h-16 max-h-48 resize-none overflow-y-auto`}
          placeholder={t('transactions.modal.form.description.placeholder')}
          value={form.description}
          onChange={(e) => edit({ description: clipNote(e.target.value) }, ['description'])}
        />
        {noteCounter(form.description) ? (
          <span className="self-end text-xs tabular-nums text-muted-foreground">{noteCounter(form.description)}</span>
        ) : null}
      </CardField>
    </form>

      <TagDialog
        open={addTagOpen}
        onClose={() => setAddTagOpen(false)}
        accountId={draft ? undefined : (form.accountId ?? undefined)}
        ownerUserId={ownerId}
        onPendingName={draft ? addPendingName : undefined}
        onCreated={(kind, item) => {
          // the create hooks resolve an existing name to that row instead of
          // creating a duplicate, so the id may already be attached
          if (kind === 'tag') {
            edit({ tagId: item.id }, ['tagId'])
          } else {
            edit((prev) => ({ labelIds: prev.labelIds.includes(item.id) ? prev.labelIds : [...prev.labelIds, item.id] }), ['labelIds'])
          }
        }}
      />
    </ResponsiveDialog>
  )
}

export function TransactionDialog() {
  const params = useUiStore((s) => s.transactionModal)
  const close = useUiStore((s) => s.closeTransactionModal)

  if (!params) {
    return null
  }

  return <TransactionForm key={openKey(params)} params={params} onDone={close} />
}
