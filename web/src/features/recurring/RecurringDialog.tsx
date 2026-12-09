import { ChevronLeft, Plus, X } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { OfflineNotice } from '@/components/OfflineNotice'
import { Label } from '@/components/ui/label'
import { OptionSelect } from '@/components/OptionSelect'
import { Textarea } from '@/components/ui/textarea'
import { CalculatorInput } from '@/components/CalculatorInput'
import { amountCardInputClass, CardField, cardFieldControlClass } from '@/components/CardField'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { dayKey, formatDate, formatDateTime, parseDateTime } from '@/lib/datetime'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { openKey, saveUnderKeptKey, settleSave, useKeptKey } from '@/lib/keptKeyRecovery'
import { apiFieldErrors } from '@/lib/apiError'
import { useUiStore } from '@/app/uiStore'
import type { OpenRecurringParams } from '@/app/uiStore'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useCategories, useLabels, usePayees, useTags } from '@/features/classifications/queries'
import { canWriteToAccount } from '@/features/connections/shared'
import { useUserData } from '@/features/user/queries'
import {
  hiddenFolderAccountIds,
  visibleAccountsFirst,
  canChangeAccountData,
  categoryOptions,
  classificationChips,
  amountError,
  toggleClassification,
} from '@/features/transactions/useTransactionForm'
import { TagDialog } from '@/features/classifications/TagDialog'
import { ClassificationChips } from '@/features/transactions/ClassificationChips'
import { EntitySelect } from '@/features/transactions/EntitySelect'
import { SelectCard } from '@/features/transactions/SelectCard'
import { TransactionDatePicker } from '@/features/transactions/TransactionDatePicker'
import type { TransactionType } from '@/api/dto/transaction'
import type { RecurringSchedule } from '@/api/dto/recurring'
import { useCreateRecurring, useRecurring, useUpdateRecurring } from './queries'
import { RecurringStatusAction } from './RecurringStatusAction'
import { useRecurringForm, buildRecurringPayload } from './useRecurringForm'
import { findSavedRecurring, recurringMatches, recurringOverlay } from './recurringRecovery'
import { useFormErrors } from '@/hooks/useFormErrors'
import { clipNote, noteCounter } from '@/features/transactions/note'
import { currencyLabels } from '@/lib/numberFormat/parseAmountInput'

const TYPE_ORDER: TransactionType[] = ['income', 'transfer', 'expense']
const SCHEDULE_ORDER: RecurringSchedule[] = ['weekly', 'biweekly', 'monthly', 'bimonthly', 'quarterly', 'yearly']

function RecurringForm({ params, onDone }: { params: OpenRecurringParams; onDone: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const online = useOnline()
  const { data: accounts = [] } = useAccounts()
  const { data: folders = [] } = useFolders()
  const { data: categories = [] } = useCategories()
  const { data: payees = [] } = usePayees()
  const { data: tags = [] } = useTags()
  const { data: labels = [] } = useLabels()

  const { data: user } = useUserData()
  const createRecurring = useCreateRecurring()
  const updateRecurring = useUpdateRecurring()
  const { data: recurringList } = useRecurring()
  const openRecurringModal = useUiStore((s) => s.openRecurringModal)

  const kk = useKeptKey()
  const { form, edit, current, setType, setSchedule, account } = useRecurringForm(params, visibleAccountsFirst(accounts, folders), (field) =>
    kk.markEdited(field),
  )
  const [saving, setSaving] = useState(false)
  const { errors, setErrors, clear: clearError } = useFormErrors<Record<string, string | undefined>>()
  const [addTagOpen, setAddTagOpen] = useState(false)

  const isTransfer = form.type === 'transfer'
  const isExpense = form.type === 'expense'
  const ownerId = account?.owner.id
  const canEditData = canChangeAccountData(account, user?.id)
  const storedRecurring = form.isNew ? undefined : recurringList?.find((r) => r.id === form.id)

  const hiddenAccountIds = hiddenFolderAccountIds(accounts, folders)
  const currentCategories = categoryOptions(categories, form.type, ownerId)
  const currentPayees = payees.filter((p) => p.isArchived === 0 && (!ownerId || p.ownerUserId === ownerId))
  const chips = classificationChips(tags, labels, form, ownerId)

  const accountToOption = (a: (typeof accounts)[number]) => ({
    value: a.id,
    label: `${a.name} (${money.exact(a.balance, a.currency)})`,
    searchText: a.name,
    icon: a.icon,
    disabled: !canWriteToAccount(a, user?.id),
    hiddenLabel: hiddenAccountIds.has(a.id) ? t('search.hidden_folder') : undefined,
  })

  const validate = (): boolean => {
    const next: Record<string, string> = {}
    const f = current()
    const amountCode = amountError(f.amount, true)
    if (amountCode) {
      next.amount = t(`common.validation.${amountCode}`)
    }
    if (f.type === 'transfer' && !f.accountRecipientId) {
      next.accountRecipientId = t('common.validation.required_field')
    }
    setErrors(next)
    return Object.keys(next).length === 0
  }

  const showRefusal = (err: unknown) => {
    // an end date before the first payment is refused on create and belongs under the field
    const endsAtError = apiFieldErrors(err, 'endsAt')?.[0]
    if (endsAtError) {
      setErrors((prev) => ({ ...prev, endsAt: endsAtError }))
    }
  }

  const submit = async () => {
    if (!validate() || !current().accountId) {
      return
    }
    const payload = buildRecurringPayload(current())
    if (!form.isNew) {
      try {
        await updateRecurring.mutateAsync({ payload: { ...payload, id: form.id } })
        onDone()
      } catch (err) {
        showRefusal(err)
      }
      return
    }
    // A late result must not close or replace a form opened since.
    const stillOpen = () => useUiStore.getState().recurringModal === params
    setSaving(true)
    const outcome = await saveUnderKeptKey(kk, (key) => createRecurring.mutateAsync({ payload, idempotencyKey: key }), {
      find: findSavedRecurring,
      matches: (saved) => recurringMatches(current(), saved, kk.edited()),
    })
    setSaving(false)
    if (!stillOpen()) {
      return
    }
    settleSave(outcome, t, {
      saved: onDone,
      reopen: (saved) => openRecurringModal({ recurring: saved, overlay: recurringOverlay(current(), saved, kk.edited()) }),
      refused: showRefusal,
    })
  }

  const dateOnly = dayKey(form.nextPaymentAt)
  const pending = saving || createRecurring.isPending || updateRecurring.isPending
  // one title for both modes: this names what the form edits — the footer
  // button already distinguishes Add from Update
  const title = t('recurring.preview.header')

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      hideHeader
      dismissible={false}
      onOpenChange={(o) => !o && onDone()}
      title={title}
      footer={
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onDone}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit" form="recurring-dialog-form" disabled={pending || !online}>
            {form.isNew ? t('common.button.add.label') : t('common.button.update.label')}
          </Button>
        </div>
      }
    >
      <form
        id="recurring-dialog-form"
        className="flex flex-col gap-4"
        noValidate
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <OfflineNotice />
        {/* the dialog header is visually hidden — the title shares one row with
            the back-a-day arrow + date chip, exactly as in TransactionDialog.
            That chip IS the next payment, so there is no separate date row. */}
        <div className="flex items-center justify-between gap-2">
          <span className="text-lg font-normal uppercase tracking-wide">{title}</span>
          <span className="flex items-center gap-1">
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-7"
              aria-label="previous day"
              onClick={() => {
                const d = parseDateTime(form.nextPaymentAt)
                d.setHours(d.getHours() - 24)
                // a manual date is the user's own — stop re-deriving it from
                // the source transaction on schedule changes
                edit({ nextPaymentAt: formatDateTime(d), anchorDate: null }, ['nextPaymentAt'])
              }}
            >
              <ChevronLeft className="size-4" />
            </Button>
            <TransactionDatePicker value={dateOnly} onChange={(day) => {
              edit({ nextPaymentAt: `${formatDate(day)} 00:00:00`, anchorDate: null }, ['nextPaymentAt'])
            }} />
          </span>
        </div>

        <div className="flex rounded-lg bg-econumo-card p-1" role="radiogroup" aria-label="type">
          {TYPE_ORDER.map((type) => (
            <button
              key={type}
              type="button"
              role="radio"
              aria-checked={form.type === type}
              className={`flex-1 rounded-md px-2 py-2 text-[13px] uppercase tracking-wide transition-colors ${
                form.type === type ? 'bg-econumo-magenta text-white' : 'text-muted-foreground hover:text-foreground'
              }`}
              onClick={() => setType(type)}
            >
              {t(`transactions.modal.transaction_type.${type}`)}
            </button>
          ))}
        </div>

        <div className="flex flex-col rounded-lg bg-econumo-card px-3 py-2">
          {!isTransfer ? (
            <div className="[&_[data-slot=entity-select]]:h-auto [&_[data-slot=entity-select]]:border-0 [&_[data-slot=entity-select]]:px-0 [&_[data-slot=entity-select]]:py-1 [&_[data-slot=entity-select]]:ring-0 [&_[data-slot=entity-select]]:bg-transparent dark:[&_[data-slot=entity-select]]:bg-transparent">
              <EntitySelect
                aria-label="account"
                title={t('transactions.modal.form.account.label')}
                value={form.accountId}
                onChange={(id) => edit({ accountId: id }, ['accountId'])}
                options={accounts.map(accountToOption)}
              />
            </div>
          ) : null}
          <div className={amountCardInputClass}>
            <Label htmlFor="rt-amount" className="sr-only">
              {t('transactions.modal.form.amount.label')}
            </Label>
            <CalculatorInput
              id="rt-amount"
              autoFocus
              placeholder={t('transactions.modal.form.amount.label')}
              value={form.amount}
              labels={currencyLabels(account?.currency)}
              onChange={(amount) => {
                clearError('amount')
                edit({ amount }, ['amount'])
              }}
            />
          </div>
          {errors.amount ? <p className="pb-1 text-sm text-destructive">{errors.amount}</p> : null}
        </div>

        {isTransfer ? (
          <div className="flex flex-col gap-2">
            <SelectCard label={t('transactions.modal.form.from.label')}>
              <EntitySelect
                aria-label="from account"
                title={t('transactions.modal.form.from.label')}
                value={form.accountId}
                onChange={(id) => edit({ accountId: id }, ['accountId'])}
                options={accounts.filter((a) => a.id !== form.accountRecipientId).map(accountToOption)}
              />
            </SelectCard>
            <SelectCard label={t('transactions.modal.form.to.label')} error={errors.accountRecipientId}>
              <EntitySelect
                aria-label="to account"
                title={t('transactions.modal.form.to.label')}
                value={form.accountRecipientId}
                onChange={(id) => {
                  clearError('accountRecipientId')
                  edit({ accountRecipientId: id }, ['accountRecipientId'])
                }}
                options={accounts.filter((a) => a.id !== form.accountId).map(accountToOption)}
              />
            </SelectCard>
          </div>
        ) : (
          <>
            <SelectCard label={t('transactions.modal.form.category.label')}>
              <EntitySelect
                aria-label={t('transactions.modal.form.category.label')}
                value={form.categoryId}
                onChange={(id) => edit({ categoryId: id }, ['categoryId'])}
                options={currentCategories.map((c) => ({ value: c.id, label: c.name, icon: c.icon || 'pending' }))}
              />
            </SelectCard>

            <SelectCard label={t(`transactions.modal.form.payee.${form.type}`)}>
              <EntitySelect
                aria-label={t(`transactions.modal.form.payee.${form.type}`)}
                value={form.payeeId}
                onChange={(id) => edit({ payeeId: id }, ['payeeId'])}
                options={currentPayees.map((p) => ({ value: p.id, label: p.name }))}
                clearable
              />
            </SelectCard>

            {isExpense ? (
              /* the same chip row as TransactionDialog, not a select */
              <CardField label={t('accounts.page.preview_transaction_modal.tags.label')}>
                <div className="flex items-center gap-2">
                  <ClassificationChips chips={chips} onToggle={(chip) => edit((prev) => toggleClassification(prev, chip.kind, chip.id), [chip.kind === 'tag' ? 'tagId' : 'labelIds'])} />
                  {canEditData && online ? (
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

        <CardField label={t('recurring.modal.form.schedule.label')} htmlFor="rt-schedule" error={errors.endsAt}>
          <div className="[&_button]:h-auto [&_button]:w-full [&_button]:border-0 [&_button]:bg-transparent [&_button]:p-0 [&_button]:text-sm [&_button]:shadow-none [&_button]:focus-visible:ring-0">
            <OptionSelect
              id="rt-schedule"
              aria-label={t('recurring.modal.form.schedule.label')}
              title={t('recurring.modal.form.schedule.label')}
              className="w-full"
              value={form.schedule}
              onValueChange={(v) => setSchedule(v as RecurringSchedule)}
              options={SCHEDULE_ORDER.map((schedule) => ({ value: schedule, label: t(`recurring.schedule.${schedule}`) }))}
            />
          </div>
          <div className="mt-1.5 flex min-w-0 items-center gap-2 border-t border-border/60 pt-1.5">
            <span className="shrink-0 text-xs text-muted-foreground">{t('recurring.modal.form.ends_on.label')}</span>
            <TransactionDatePicker
              variant="field"
              className="flex-1 text-xs md:text-xs"
              label={t('recurring.modal.form.ends_on.label')}
              placeholder={t('recurring.modal.form.ends_on.placeholder')}
              value={form.endsAt ? dayKey(form.endsAt) : ''}
              onChange={(day) => {
                clearError('endsAt')
                edit({ endsAt: `${formatDate(day)} 00:00:00` }, ['endsAt'])
              }}
            />
            {form.endsAt ? (
              <button
                type="button"
                aria-label={t('recurring.modal.form.ends_on.clear')}
                title={t('recurring.modal.form.ends_on.clear')}
                className="shrink-0 text-muted-foreground hover:text-foreground"
                onClick={() => {
                  clearError('endsAt')
                  edit({ endsAt: null }, ['endsAt'])
                }}
              >
                <X className="size-3.5" />
              </button>
            ) : null}
            {storedRecurring ? (
              <RecurringStatusAction
                recurring={storedRecurring}
                canChange={canEditData}
                onDone={onDone}
              />
            ) : null}
          </div>
        </CardField>

        <CardField label={t('transactions.modal.form.description.label')} htmlFor="rt-description">
          <Textarea
            id="rt-description"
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
        accountId={form.accountId ?? undefined}
        ownerUserId={ownerId}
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

export function RecurringDialog() {
  const params = useUiStore((s) => s.recurringModal)
  const close = useUiStore((s) => s.closeRecurringModal)

  if (!params) {
    return null
  }

  return <RecurringForm key={openKey(params)} params={params} onDone={close} />
}
