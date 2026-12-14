import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Archive, ArchiveRestore, Plus, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { v7 as uuidv7 } from 'uuid'
import { Button } from '@/components/ui/button'
import { EntityIcon } from '@/components/EntityIcon'
import { IconPicker } from '@/components/IconPicker'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { useCurrencies } from '@/features/currencies/queries'
import { IconSuggestion } from '@/features/iconSuggestion/useIconSuggestion'
import { defaultAccountIcon } from '@/lib/icons'
import { usableCurrencies } from '@/features/currencies/selectable'
import { useUserData, userCurrencyId } from '@/features/user/queries'
import { useIsCompact } from '@/hooks/useIsCompact'
import { apiErrorMessage } from '@/lib/apiError'
import { cmp } from '@/lib/decimal'
import { guessCurrencyCode } from '@/lib/regionCurrency'
import { cn } from '@/lib/utils'
import type { Id } from '@/api/types'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { withEditFlags, type AccountRow, type AccountsForm } from './draft'
import { decimalInput, parseBalance, relocalize } from './balance'
import { labelled, nameLengthValid, NAME_MAX, NAME_MIN } from './names'
import { CurrenciesBlock, CurrencyListSheet } from './CurrenciesBlock'
import { rowInput, rowTile } from './CategoriesStep'
import { ImportFileLink, ImportSetupStatus } from './ImportFileLink'
import { useImportFinalizeStore } from './importFinalize'
import { mergeImportedAccounts, type MergeConflict } from './mergeImported'
import type { StepBodyProps } from './OnboardingPage'
import { StepLoadError } from './StepLoadError'
import { useDay0, type AccountReview } from './useDay0'
import { useSettled } from './useSettled'
import { StepFooter } from './StepFooter'

export interface ExistingAccount {
  id: Id
  name: string
  icon: string
  balance: string
  currencyId: Id
  // in a hidden folder on the server; the review may flip it
  hidden?: boolean
}

interface AccountsStepProps {
  // the user's own accounts: listed first with their name locked, an icon to change, an editable
  // balance, a currency chip (a CSV import creates them in the instance base currency) and an
  // Archive / Restore toggle
  existing: ExistingAccount[]
  initialRows?: AccountRow[]
  // icons picked for existing accounts in the last submit
  initialIcons?: Record<Id, string>
  initialExtraCurrencyIds?: Id[]
  // the form as the user left it, unsaved changes included; wins over the last submit
  initialForm?: AccountsForm
  // called with the form on every change, so a reload brings it back
  onFormChange?: (form: AccountsForm) => void
  onContinue: (rows: AccountRow[], extraCurrencyIds: Id[], mainCurrencyId: Id, review?: AccountReview) => void
  onSkip: () => void
  pending: boolean
  error?: ReactNode
  // the Import a file link, placed by the step
  importLink?: ReactNode
  // accounts this session's imports created: one takes over the unsaved row of its name
  importedIds?: Id[]
}

// "1234.5" in a two-digit currency reads "1234.50"; a longer fraction is never cut
function padFraction(value: string, digits: number): string {
  const [int, frac = ''] = value.split('.')
  const padded = frac.padEnd(digits, '0')
  return padded === '' ? int : `${int}.${padded}`
}

// currencyId '' = the row shows the default currency until the user picks one
const emptyRow = (): AccountRow => ({ key: uuidv7(), name: '', balance: '', currencyId: '', icon: defaultAccountIcon, edited: {} })
const hasEdit = (r: AccountRow) => Object.keys(r.edited ?? {}).length > 0
const NO_IDS: Id[] = []

export function AccountsStep({
  existing,
  initialRows,
  initialIcons,
  initialExtraCurrencyIds,
  initialForm,
  onFormChange,
  onContinue,
  onSkip,
  pending,
  error,
  importLink,
  importedIds = NO_IDS,
}: AccountsStepProps) {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const isCompact = useIsCompact()
  const { data: currencies } = useCurrencies()
  const { data: user } = useUserData()

  // rows of a submit that failed come back editable; the user's accounts are listed apart
  const leftover = useMemo(
    () =>
      initialForm
        ? initialForm.rows.map((r) => ({ ...r, balance: relocalize(r.balance, initialForm.locale, i18n.language) }))
        : (initialRows ?? []).filter((r) => !r.accountId).map(withEditFlags),
    // read once, at mount, like the rows seeded from it
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  )
  const [allRows, setRows] = useState<AccountRow[]>(() => {
    // a stored form keeps the rows exactly, none at all included
    if (initialForm || leftover.length > 0 || existing.length > 0) return leftover
    const labelKey = 'onboarding.accounts.default_cash'
    return [{ ...emptyRow(), name: t(labelKey), labelKey, icon: 'payments' }]
  })
  // the Cash row is only for a user with no accounts: accounts arriving after it was seeded (an
  // import landing late) withdraw it unless the user has made it their own
  const rows = allRows
    .filter((r) => !(existing.length > 0 && r.labelKey === 'onboarding.accounts.default_cash' && r.balance.trim() === '' && !r.iconPicked && !hasEdit(r)))
    .map((r) => labelled(r, t))
  const [extraIds, setExtraIds] = useState<Id[]>(() => initialForm?.extraCurrencyIds ?? initialExtraCurrencyIds ?? [])
  const [mainOverride, setMainOverride] = useState<Id | null>(() => initialForm?.mainCurrencyId ?? null)
  // existing accounts whose currency the user picked; a failed submit's draft stores each with the
  // currency it was sent with
  const [picked, setPicked] = useState<Readonly<Record<Id, Id>>>(() => {
    if (initialForm) return initialForm.currencies
    const out: Record<Id, Id> = {}
    for (const a of existing) {
      const c = (initialRows ?? []).find((r) => r.accountId === a.id)?.currencyId
      if (c && c !== a.currencyId) out[a.id] = c
    }
    return out
  })
  // icons picked for existing accounts, kept apart so a refetch of the list never drops them
  const [iconEdits, setIconEdits] = useState<Readonly<Record<Id, string>>>(() => initialForm?.icons ?? initialIcons ?? {})
  const [iconAccount, setIconAccount] = useState<Id | null>(null)
  const [pickingRow, setPickingRow] = useState<string | null>(null)
  const [pickingAccount, setPickingAccount] = useState<Id | null>(null)
  // balances typed into existing accounts; a failed submit's edits come back
  const [balanceEdits, setBalanceEdits] = useState<Readonly<Record<Id, string>>>(() => {
    if (initialForm) return Object.fromEntries(Object.entries(initialForm.balances).map(([id, v]) => [id, relocalize(v, initialForm.locale, i18n.language)]))
    const out: Record<Id, string> = {}
    for (const r of initialRows ?? []) {
      const a = r.accountId ? existing.find((e) => e.id === r.accountId) : undefined
      if (a && r.balance !== '' && cmp(r.balance, a.balance) !== 0) out[a.id] = decimalInput(r.balance, i18n.language)
    }
    return out
  })
  // imported accounts already offered a row to take over, each once
  const [considered, setConsidered] = useState<ReadonlySet<Id>>(() => new Set(initialForm?.considered ?? []))
  // the accounts the stored form knew; one missing from it arrived while the form was away
  const [known] = useState<ReadonlySet<Id> | null>(() => (initialForm?.knownAccounts ? new Set(initialForm.knownAccounts) : null))
  // the imported balance of an account that took over a row with another typed balance
  const [notes, setNotes] = useState<Readonly<Record<Id, string>>>(() => initialForm?.notes ?? {})
  const [conflicts, setConflicts] = useState<readonly MergeConflict[]>(() => initialForm?.conflicts ?? [])
  const [iconRowKey, setIconRowKey] = useState<string | null>(null)
  const [focusKey, setFocusKey] = useState<string | null>(null)
  // a name still being typed is short on its way to valid, so its error waits for blur
  const [nameTouched, setNameTouched] = useState<ReadonlySet<string>>(new Set())
  // the archived state the user chose for existing accounts; only those differing from the server's are sent
  const [wanted, setWanted] = useState<Readonly<Record<Id, boolean>>>(() => initialForm?.hidden ?? {})
  const isArchived = (a: ExistingAccount) => wanted[a.id] ?? Boolean(a.hidden)
  const toggleArchived = (id: Id) => {
    const a = existing.find((x) => x.id === id)
    if (!a) return
    // back to the server's state is no choice at all
    setWanted(({ [id]: was, ...rest }) => ((was ?? Boolean(a.hidden)) === !a.hidden ? rest : { ...rest, [id]: !a.hidden }))
    setIconEdits(({ [id]: _dropped, ...rest }) => rest)
  }

  const defaultId = useMemo(() => {
    const list = currencies ?? []
    const guessed = guessCurrencyCode(navigator.languages ?? [])
    const byGuess = guessed ? list.find((c) => c.code === guessed && usableCurrencies([c]).length > 0) : undefined
    return byGuess?.id ?? userCurrencyId(user) ?? list[0]?.id ?? ''
  }, [currencies, user])

  // every account's currency is its own: a pick on one row never moves another row or Main
  const currencyOf = (row: AccountRow) => row.currencyId || defaultId
  // a hidden account keeps its currency
  const currencyOfExisting = (a: ExistingAccount) => (isArchived(a) ? a.currencyId : picked[a.id] || a.currencyId)
  // and its icon
  const iconOfExisting = (a: ExistingAccount) => (isArchived(a) ? a.icon : iconEdits[a.id] || a.icon)
  // Main changes only through the Currencies chips; until then it is the user's first account's
  // currency as it stands on the server, else the first draft row's, else the default
  // (a restored form's rows are not a submit: their currencies never decide Main)
  const initialMain =
    existing.find((a) => !a.hidden)?.currencyId || existing[0]?.currencyId || (initialForm ? '' : leftover[0]?.currencyId) || defaultId
  const mainId: Id | null = mainOverride || initialMain || null
  const update = (key: string, patch: Partial<AccountRow>) => setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)))
  const markEdited = (key: string, field: keyof NonNullable<AccountRow['edited']>, patch: Partial<AccountRow>) =>
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch, edited: { ...r.edited, [field]: true } } : r)))

  // a field emptied again is no typed balance: a later import's balance stands
  const typeBalance = (key: string, balance: string) => {
    if (balance.trim() !== '') return markEdited(key, 'balance', { balance })
    setRows((prev) =>
      prev.map((r) => {
        if (r.key !== key) return r
        const { balance: _dropped, ...edited } = r.edited ?? {}
        return { ...r, balance, edited }
      }),
    )
  }

  const rename = (row: AccountRow, name: string) => {
    update(row.key, { name, labelKey: undefined })
  }

  const addRow = () => {
    const row = { ...emptyRow(), currencyId: mainId ?? '' }
    setRows((prev) => [...prev, row])
    setFocusKey(row.key)
  }
  const remove = (key: string) => {
    setRows((prev) => prev.filter((r) => r.key !== key))
  }

  const active = rows.filter((r) => r.name.trim() !== '')
  const counted = [
    ...existing.map(currencyOfExisting),
    ...(active.length > 0 || existing.length > 0 ? active : rows).map(currencyOf),
  ].filter(Boolean)
  const usedIds = [...new Set(counted)]
  // Main stays selected even when no account uses it
  const extras = [...new Set([...extraIds, ...(mainId ? [mainId] : [])])].filter((id) => !usedIds.includes(id))

  const parse = (raw: string) => parseBalance(raw, i18n.language)

  // Merged while rendering, so the duplicate row is never shown; an account is offered once, so a
  // row typed later under its name stays a new account. A hidden one is not offered while hidden:
  // its row would vanish with the edits on an account the form does not show.
  const arrived = existing.filter(
    (a) => (importedIds.includes(a.id) || (known !== null && !known.has(a.id))) && !considered.has(a.id) && !isArchived(a),
  )
  if (arrived.length > 0) {
    setConsidered((prev) => new Set([...prev, ...arrived.map((a) => a.id)]))
    const merge = mergeImportedAccounts(rows, arrived, parse)
    if (merge.merged.length > 0) {
      const kept = new Set(merge.rows.map((r) => r.key))
      const gone = new Set(rows.filter((r) => !kept.has(r.key)).map((r) => r.key))
      setRows((prev) => prev.filter((r) => !gone.has(r.key)))
      // an edit made on the account's own row before the merge stands
      setBalanceEdits((prev) => ({ ...merge.balanceEdits, ...prev }))
      setIconEdits((prev) => ({ ...merge.iconEdits, ...prev }))
      setNotes((prev) => ({ ...prev, ...merge.notes }))
      setConflicts((prev) => [...prev, ...merge.conflicts])
    }
  }
  const formChanged = useRef(onFormChange)
  useLayoutEffect(() => {
    formChanged.current = onFormChange
  })
  const existingIds = existing.map((a) => a.id).join(',')
  useEffect(() => {
    formChanged.current?.({
      rows: allRows,
      extraCurrencyIds: extraIds,
      mainCurrencyId: mainOverride,
      currencies: picked,
      icons: iconEdits,
      balances: balanceEdits,
      hidden: wanted,
      considered: [...considered],
      notes,
      conflicts: [...conflicts],
      knownAccounts: existingIds === '' ? [] : existingIds.split(','),
      locale: i18n.language,
    })
  }, [allRows, extraIds, mainOverride, picked, iconEdits, balanceEdits, wanted, considered, notes, conflicts, existingIds, i18n.language])
  const settle = (accountId: Id, field: MergeConflict['field']) =>
    setConflicts((prev) => prev.filter((c) => !(c.accountId === accountId && c.field === field)))
  const answer = (c: MergeConflict, value: string) => {
    if (c.field === 'currency') {
      setPicked(({ [c.accountId]: _dropped, ...rest }) => (value === c.imported ? rest : { ...rest, [c.accountId]: value }))
    } else {
      setBalanceEdits(({ [c.accountId]: _dropped, ...rest }) => (value === c.imported ? rest : { ...rest, [c.accountId]: decimalInput(value, i18n.language) }))
    }
    settle(c.accountId, c.field)
  }
  const openConflicts = conflicts.filter((c) => existing.some((a) => a.id === c.accountId && !isArchived(a)))
  const invalid = new Set(active.filter((r) => parse(r.balance) === null).map((r) => r.key))
  const balanceInput = (a: ExistingAccount) => {
    if (balanceEdits[a.id] !== undefined) return balanceEdits[a.id]
    const digits = currencies?.find((c) => c.id === a.currencyId)?.fractionDigits ?? 2
    return decimalInput(padFraction(a.balance, digits), i18n.language)
  }
  // what saving keeps: an emptied field keeps the stored (imported) balance
  const keptAmount = (a: ExistingAccount) => {
    const typed = balanceInput(a)
    if (typed.trim() !== '') return typed
    const digits = currencies?.find((c) => c.id === a.currencyId)?.fractionDigits ?? 2
    return decimalInput(padFraction(a.balance, digits), i18n.language)
  }
  // a shown account's balance as typed, '' while untouched or unchanged, null when unreadable
  const balanceOf = (a: ExistingAccount): string | null => {
    // a cleared balance on an existing account means unchanged, never zero
    if (isArchived(a) || balanceEdits[a.id] === undefined || balanceEdits[a.id].trim() === '') return ''
    const value = parse(balanceEdits[a.id])
    return value === null ? null : cmp(value, a.balance) === 0 ? '' : value
  }
  const invalidExisting = new Set(existing.filter((a) => balanceOf(a) === null).map((a) => a.id))
  const invalidName = new Set(active.filter((r) => !nameLengthValid(r.name)).map((r) => r.key))
  const shownExisting = existing.filter((a) => !isArchived(a)).length
  const canContinue =
    active.length + shownExisting > 0 &&
    invalid.size === 0 &&
    invalidExisting.size === 0 &&
    invalidName.size === 0 &&
    openConflicts.length === 0 &&
    mainId !== null &&
    !pending

  const submit = () => {
    if (!canContinue || !mainId) return
    onContinue(
      [
        ...existing.map((a) => ({
          key: `account:${a.id}`,
          name: a.name,
          balance: balanceOf(a) || '',
          currencyId: currencyOfExisting(a),
          icon: iconOfExisting(a),
          accountId: a.id,
        })),
        ...active.map((r) => ({ ...r, name: r.name.trim(), balance: r.balance.trim() === '' ? '' : (parse(r.balance) ?? ''), currencyId: currencyOf(r) })),
      ],
      extras,
      mainId,
      {
        hide: existing.filter((a) => isArchived(a) && !a.hidden).map((a) => a.id),
        unhide: existing.filter((a) => !isArchived(a) && a.hidden).map((a) => a.id),
        currencies: existing
          .filter((a) => currencyOfExisting(a) !== a.currencyId)
          .map((a) => ({ accountId: a.id, currencyId: currencyOfExisting(a) })),
        balances: existing.flatMap((a) => {
          const balance = balanceOf(a)
          return balance ? [{ accountId: a.id, balance }] : []
        }),
        icons: existing.filter((a) => iconOfExisting(a) !== a.icon).map((a) => ({ id: a.id, icon: iconOfExisting(a) })),
      },
    )
  }

  const editing = rows.find((r) => r.key === pickingRow)
  const editingAccount = existing.find((a) => a.id === pickingAccount)
  const editingCurrency = editingAccount ? currencyOfExisting(editingAccount) : editing ? currencyOf(editing) : undefined
  const editingIcon = rows.find((r) => r.key === iconRowKey)
  const editingAccountIcon = existing.find((a) => a.id === iconAccount && !isArchived(a))
  const codeOf = (id: Id) => currencies?.find((c) => c.id === id)?.code ?? ''
  // wide enough for a two-line "Choose currency", so the column never moves when a question opens or closes
  const chip = 'w-16 shrink-0 rounded-md border px-1.5 py-0.5 text-center text-xs text-muted-foreground'
  // balance, currency and action cells keep one width on every row, so the columns line up
  const balanceCell =
    'w-24 shrink-0 rounded-lg border bg-transparent px-2 py-1.5 text-right text-sm tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-ring/50 aria-invalid:border-destructive sm:w-28'
  const actionCell = 'flex w-8 shrink-0 justify-end sm:w-24'


  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-start justify-between gap-4">
        <h2 className="text-2xl font-normal">{t('onboarding.accounts.heading')}</h2>
        {isCompact ? null : importLink}
      </div>
      <p className="text-sm text-muted-foreground">{t('onboarding.accounts.subtext')}</p>
      {isCompact ? importLink : null}
      {importLink ? <ImportSetupStatus className="mt-1" /> : null}

      <ul className="mt-4 divide-y divide-border/60 overflow-hidden rounded-xl border bg-card">
        {existing.map((a) => {
          const cur = currencies?.find((c) => c.id === currencyOfExisting(a))
          const importedCurrency = currencies?.find((c) => c.id === a.currencyId)
          const off = isArchived(a)
          const typedBalance = balanceOf(a)
          // an open currency question shows no code on the row, so neither side looks chosen
          const currencyOpen = !off && openConflicts.some((c) => c.accountId === a.id && c.field === 'currency')
          return (
            <li key={a.id} className="px-3 py-2" data-testid="account-row" data-hidden={off || undefined}>
              <div className="flex items-center gap-2 sm:gap-3">
                {off ? (
                  <span className={cn(rowTile, 'bg-muted text-muted-foreground')}>
                    <EntityIcon name={a.icon} className="text-lg" />
                  </span>
                ) : (
                  <button
                    type="button"
                    className={cn(rowTile, 'hover:bg-primary/15')}
                    aria-label={t('onboarding.categories_step.icon_label')}
                    onClick={() => setIconAccount(a.id)}
                  >
                    <EntityIcon name={iconOfExisting(a)} className="text-lg" />
                  </button>
                )}
                <div className={cn('min-w-0 flex-1 truncate px-1', off && 'text-muted-foreground')}>{a.name}</div>
                {off ? (
                  <span className="w-[10.5rem] shrink-0 text-right text-xs text-muted-foreground sm:w-[10.75rem]">
                    {t('onboarding.archived')}
                  </span>
                ) : (
                  <>
                    <input
                      className={balanceCell}
                      aria-label={t('onboarding.accounts.balance_of', { name: a.name })}
                      inputMode="decimal"
                      placeholder="0"
                      value={balanceInput(a)}
                      aria-invalid={invalidExisting.has(a.id)}
                      onChange={(e) => {
                        const value = e.target.value
                        setBalanceEdits((prev) => ({ ...prev, [a.id]: value }))
                        settle(a.id, 'balance')
                      }}
                    />
                    <button
                      type="button"
                      className={cn(chip, 'hover:bg-accent', currencyOpen && 'border-dashed px-0.5 leading-tight break-words')}
                      aria-label={
                        currencyOpen
                          ? t('onboarding.accounts.choose_currency_for', { name: a.name })
                          : t('onboarding.accounts.currency_for', { code: cur?.code ?? '', name: a.name })
                      }
                      onClick={() => setPickingAccount(a.id)}
                    >
                      {currencyOpen ? t('onboarding.accounts.choose_currency') : (cur?.code ?? '')}
                    </button>
                  </>
                )}
                <span className={actionCell}>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="-mr-1 text-muted-foreground"
                    aria-label={t(off ? 'onboarding.restore_label' : 'onboarding.archive_label', { name: a.name })}
                    onClick={() => toggleArchived(a.id)}
                  >
                    {off ? <ArchiveRestore className="size-4" /> : <Archive className="size-4" />}
                    <span className="hidden sm:inline">{t(off ? 'onboarding.restore' : 'onboarding.archive')}</span>
                  </Button>
                </span>
              </div>
              {invalidExisting.has(a.id) && <p className="mt-1 pl-11 text-sm text-destructive">{t('onboarding.accounts.balance_invalid')}</p>}
              {!off && notes[a.id] !== undefined && typedBalance && (
                <p className="mt-1 pl-11 text-sm text-muted-foreground">
                  {t('onboarding.accounts.imported_balance', { amount: money.exact(notes[a.id], importedCurrency) })}
                </p>
              )}
              {!off &&
                openConflicts
                  .filter((c) => c.accountId === a.id)
                  .map((c) => {
                    const prompt = t(c.field === 'currency' ? 'onboarding.accounts.which_currency' : 'onboarding.accounts.which_balance')
                    return (
                      <div key={c.field} role="group" aria-label={prompt} className="mt-2 flex flex-col gap-1 pl-11">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm">{prompt}</span>
                          {[c.typed, c.imported].map((value) => (
                            <Button
                              key={value}
                              type="button"
                              variant="outline"
                              size="sm"
                              className="max-sm:h-11"
                              onClick={() => answer(c, value)}
                            >
                              {c.field === 'balance'
                                ? money.exact(value, importedCurrency)
                                : t(value === c.typed ? 'onboarding.accounts.currency_typed' : 'onboarding.accounts.currency_imported', { code: codeOf(value) })}
                            </Button>
                          ))}
                        </div>
                        {/* picking a currency converts nothing */}
                        {c.field === 'currency' && !invalidExisting.has(a.id) ? (
                          <p className="text-sm text-muted-foreground">{t('onboarding.accounts.amount_stays', { amount: keptAmount(a) })}</p>
                        ) : null}
                      </div>
                    )
                  })}
            </li>
          )
        })}
        {rows.map((row) => {
          const showName = invalidName.has(row.key) && nameTouched.has(row.key)
          return (
            <li key={row.key} className="px-3 py-2" data-testid="account-row">
              {/* a name the user typed or edited (the untouched Cash row keeps its cash icon) */}
              <IconSuggestion
                kind="account"
                name={row.name}
                currency={codeOf(currencyOf(row)) || undefined}
                enabled={!row.labelKey && !row.iconPicked}
                current={row.icon}
                onApply={(icon) => update(row.key, { icon })}
              />
              <div className="flex items-center gap-2 sm:gap-3">
                <button
                  type="button"
                  className={cn(rowTile, 'hover:bg-primary/15')}
                  aria-label={t('onboarding.categories_step.icon_label')}
                  onClick={() => setIconRowKey(row.key)}
                >
                  <EntityIcon name={row.icon} className="text-lg" />
                </button>
                <input
                  className={rowInput}
                  aria-label={t('onboarding.accounts.name_label')}
                  placeholder={t('onboarding.accounts.name_label')}
                  autoFocus={row.key === focusKey}
                  value={row.name}
                  aria-invalid={showName}
                  onChange={(e) => rename(row, e.target.value)}
                  onBlur={() => setNameTouched((prev) => new Set(prev).add(row.key))}
                />
                <input
                  className={balanceCell}
                  aria-label={t('onboarding.accounts.balance_label')}
                  inputMode="decimal"
                  placeholder="0"
                  value={row.balance}
                  aria-invalid={invalid.has(row.key)}
                  onChange={(e) => typeBalance(row.key, e.target.value)}
                />
                <button
                  type="button"
                  className={cn(chip, 'hover:bg-accent')}
                  aria-label={t('onboarding.accounts.currency_title')}
                  onClick={() => setPickingRow(row.key)}
                >
                  {codeOf(currencyOf(row))}
                </button>
                <span className={actionCell}>
                  <button
                    type="button"
                    aria-label={t('onboarding.remove_label', { name: row.name.trim() })}
                    className="-mr-1 grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
                    onClick={() => remove(row.key)}
                  >
                    <X className="size-4" />
                  </button>
                </span>
              </div>
              {showName && <p className="mt-1 pl-11 text-sm text-destructive">{t('errors.account.name_length', { min: NAME_MIN, max: NAME_MAX })}</p>}
              {invalid.has(row.key) && <p className="mt-1 pl-11 text-sm text-destructive">{t('onboarding.accounts.balance_invalid')}</p>}
            </li>
          )
        })}
        <li>
          <button type="button" className="flex w-full items-center gap-3 px-3 py-2 text-left text-muted-foreground hover:bg-accent/50" onClick={addRow}>
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted">
              <Plus className="size-4" />
            </span>
            {t('onboarding.accounts.add')}
          </button>
        </li>
      </ul>

      <CurrenciesBlock
        currencies={currencies ?? []}
        selectableOptions={usableCurrencies(currencies)}
        usedIds={usedIds}
        extraIds={extras}
        mainId={mainId}
        onAddExtra={(id) => setExtraIds((prev) => (prev.includes(id) ? prev : [...prev, id]))}
        onRemoveExtra={(id) => setExtraIds((prev) => prev.filter((x) => x !== id))}
        onMainChange={setMainOverride}
      />

      {error}
      <StepFooter>
        <Button type="button" variant="ghost" disabled={pending} onClick={onSkip}>
          {t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={!canContinue} onClick={submit}>
          {t('onboarding.save_continue')}
        </Button>
      </StepFooter>

      <ResponsiveDialog
        open={editingIcon !== undefined || editingAccountIcon !== undefined}
        onOpenChange={(o) => {
          if (!o) {
            setIconRowKey(null)
            setIconAccount(null)
          }
        }}
        title={t('onboarding.categories_step.icon_label')}
      >
        {editingIcon && (
          <IconPicker
            value={editingIcon.icon}
            onChange={(icon) => {
              markEdited(editingIcon.key, 'icon', { icon, iconPicked: true })
              setIconRowKey(null)
            }}
            aria-label={t('onboarding.categories_step.icon_label')}
          />
        )}
        {editingAccountIcon && (
          <IconPicker
            value={iconOfExisting(editingAccountIcon)}
            onChange={(icon) => {
              setIconEdits((prev) => ({ ...prev, [editingAccountIcon.id]: icon }))
              setIconAccount(null)
            }}
            aria-label={t('onboarding.categories_step.icon_label')}
          />
        )}
      </ResponsiveDialog>

      <CurrencyListSheet
        open={editing !== undefined || editingAccount !== undefined}
        title={t('onboarding.accounts.currency_title')}
        options={usableCurrencies(currencies, editingCurrency)}
        value={editingAccount && openConflicts.some((c) => c.accountId === editingAccount.id && c.field === 'currency') ? null : (editingCurrency ?? null)}
        onClose={() => {
          setPickingRow(null)
          setPickingAccount(null)
        }}
        onPick={(id) => {
          if (editingAccount) {
            setPicked((prev) => ({ ...prev, [editingAccount.id]: id }))
            settle(editingAccount.id, 'currency')
          } else if (pickingRow) markEdited(pickingRow, 'currency', { currencyId: id })
        }}
      />
    </section>
  )
}

export function AccountsStepBody({ onDone, onSkip, onImportResult }: StepBodyProps) {
  const { data: user } = useUserData()
  const accounts = useAccounts()
  const folders = useFolders()
  const day0 = useDay0()
  const [skipping, setSkipping] = useState(false)
  const entries = useImportFinalizeStore((s) => s.entries)
  const userId = user?.id
  const importedIds = useMemo(
    () => (userId ? Object.entries(entries).flatMap(([k, e]) => (k.startsWith(`${userId}:`) ? e.ids : [])) : NO_IDS),
    [entries, userId],
  )
  // the lists cached before an import are stale: wait for their refetch before seeding the form
  const settled = useSettled(day0.ready && !folders.isPending && !accounts.isFetching && !folders.isFetching)
  if (accounts.isError) return <StepLoadError error={accounts.error} onRetry={() => void accounts.refetch()} />
  if (folders.isError) return <StepLoadError error={folders.error} onRetry={() => void folders.refetch()} />
  if (!settled) return null
  const hiddenFolders = new Set((folders.data ?? []).filter((f) => f.isVisible === 0).map((f) => f.id))
  const existing = (accounts.data ?? [])
    .filter((a) => a.owner.id === user?.id)
    .map((a) => ({
      id: a.id,
      name: a.name,
      icon: a.icon,
      balance: a.balance,
      currencyId: a.currency.id,
      hidden: a.folderId !== null && hiddenFolders.has(a.folderId),
    }))
  return (
    <AccountsStep
      existing={existing}
      initialRows={day0.draft?.rows}
      initialIcons={day0.draft?.accountIcons}
      initialExtraCurrencyIds={day0.draft?.extraCurrencyIds}
      initialForm={day0.draft?.forms?.accounts}
      onFormChange={(form) => day0.saveForm('accounts', form)}
      importLink={<ImportFileLink step="accounts" onImportResult={onImportResult} />}
      importedIds={importedIds}
      pending={day0.pending || skipping}
      error={
        day0.error != null ? (
          <p role="alert" className="text-sm text-destructive">
            {apiErrorMessage(day0.error)}
          </p>
        ) : undefined
      }
      onContinue={(rows, extras, main, review) => {
        void day0
          .saveAccounts(rows, extras, main, review)
          .then(() => onDone())
          .catch(() => undefined)
      }}
      onSkip={() => {
        setSkipping(true)
        void onSkip().finally(() => setSkipping(false))
      }}
    />
  )
}
