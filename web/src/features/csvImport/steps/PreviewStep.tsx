import { useEffect, useId, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { ListChecks, Loader2, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { ClassifyBy } from '@/api/dto/imports'
import { InfoBox } from '@/components/InfoBox'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { useAccounts } from '@/features/accounts/queries'
import { useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { pluralPick } from '@/lib/plural'
import { METRICS, trackEvent } from '@/lib/metrics'
import { cn } from '@/lib/utils'
import { formatDay, formatShortDay, formatSigned, useAccountView, type AccountView } from '../accountView'
import { parseAmountCell, type DecimalSeparator } from '../amounts'
import { filledCounts } from '../classify'
import { summarize, type PreparedRow, type RowFix, type StepId } from '../prepare'
import { existingCodes, nameKey, writableAccounts, type LoadedWizardState, type StepBodyProps } from '../wizard'
import { useNameResolution, type NameInFile, type ResolvedNames } from '../ownerLists'

// rows shown before "show more"; rows that will be left out are always shown, so none needs hunting for
const PAGE = 100

type SetFix = (update: (fix: RowFix | undefined) => RowFix | undefined) => void

/** who filled a value in: the AI's sparkle, as on imported transactions, or a quiet rule mark */
function FilledMark({ by }: { by: ClassifyBy | undefined }) {
  const { t } = useTranslation()
  if (by === undefined) return null
  const label = t(by === 'ai' ? 'transactions.ai_assigned' : 'transactions.import_wizard.preview.rule_mark')
  const Icon = by === 'ai' ? Sparkles : ListChecks
  return (
    // the wrapper carries the tooltip: lucide icons take no title prop
    <span title={label} className="ml-0.5 inline-flex items-center align-[-1px]">
      <Icon className="size-3" role="img" aria-label={label} />
    </span>
  )
}

/** a value still being worked out; still when the user asks for less motion */
function Pending({ className }: { className?: string }) {
  return <Skeleton aria-hidden data-pending className={cn('inline-block h-3 w-14 align-middle motion-reduce:animate-none', className)} />
}

/** a value in the list that opens the step that shapes it */
function StepLink({ step, goTo, className, label, children }: { step: StepId; goTo: (step: StepId) => void; className?: string; label?: string; children: ReactNode }) {
  return (
    <button type="button" aria-label={label} onClick={() => goTo(step)} className={cn('min-w-0 cursor-pointer text-left underline-offset-2 hover:underline', className)}>
      {children}
    </button>
  )
}

function TransactionRow({ row, names, account, perRow, goTo, setFix, pending }: {
  row: PreparedRow
  /** what of the row's names lands: a name the import leaves out is not shown */
  names: ResolvedNames | undefined
  account: AccountView
  perRow: boolean
  goTo: (step: StepId) => void
  setFix: SetFix
  /** the classification is running: an empty payee or category may still be filled in */
  pending: boolean
}) {
  const { t, i18n } = useTranslation()
  // back under the skip rule; a typed date or amount stays
  const skipAgain = () =>
    setFix((fix) => {
      if (fix === undefined || fix === 'skip') return fix
      const rest = { ...fix }
      delete rest.importAnyway
      return rest.date || rest.amount ? rest : undefined
    })
  const signed = row.amount === null ? null : formatSigned(row.amount, account.currency)
  // each value opens the step that shapes it
  const details: { step: StepId; text: string; by?: ClassifyBy; pending?: boolean }[] = [
    ...(perRow && account.name ? [{ step: 'account' as const, text: account.name }] : []),
    ...(names
      ? [
          { step: 'payee' as const, text: names.payee, by: row.filledBy?.payee, pending: pending && names.payee === '' },
          { step: 'category' as const, text: names.category, by: row.filledBy?.category, pending: pending && names.category === '' },
          { step: 'extras' as const, text: names.tag, by: row.filledBy?.tag },
          ...names.labels.map((text) => ({ step: 'extras' as const, text, by: row.filledBy?.labels })),
        ]
      : []),
  ].filter((d) => d.text !== '' || d.pending)
  const fullDate = row.date === null ? '' : [formatDay(row.date, i18n.language), row.time].filter(Boolean).join(' ')
  return (
    <li className="flex items-center gap-3 border-b border-border px-3 py-2.5 last:border-0" title={row.raw}>
      <StepLink step="date" goTo={goTo} label={fullDate} className="w-14 shrink-0 text-xs whitespace-nowrap text-muted-foreground">
        {row.date === null ? null : formatShortDay(row.date, i18n.language)}
      </StepLink>
      <div className="flex min-w-0 flex-1 flex-col items-start">
        <StepLink step="description" goTo={goTo} className="max-w-full truncate text-sm">
          {row.description || <span className="text-muted-foreground">{t('transactions.import_wizard.preview.no_description')}</span>}
        </StepLink>
        {details.length > 0 ? (
          <span className="block max-w-full truncate text-xs text-muted-foreground">
            {details.map((d, i) => (
              <span key={i}>
                {i > 0 ? ' · ' : null}
                {d.pending ? (
                  <Pending />
                ) : (
                  <StepLink step={d.step} goTo={goTo} className="inline">
                    {d.text}
                  </StepLink>
                )}
                <FilledMark by={d.by} />
              </span>
            ))}
          </span>
        ) : null}
      </div>
      {row.importedAnyway ? (
        <Button type="button" variant="ghost" className="h-8 shrink-0 px-2 text-xs" onClick={skipAgain}>
          {t('transactions.import_wizard.preview.skip_again')}
        </Button>
      ) : null}
      {signed ? (
        <StepLink step="amount" goTo={goTo} className={cn('shrink-0 text-sm tabular-nums', signed.income && 'text-income')}>
          {signed.text}
        </StepLink>
      ) : null}
    </li>
  )
}

// read the way the file's amounts are read, so "1.234,50" means the same here as in the file
function AmountFix({ sep, onSave }: { sep: DecimalSeparator; onSave: (amount: string) => void }) {
  const { t } = useTranslation()
  const id = useId()
  const errorId = useId()
  const [value, setValue] = useState('')
  const parsed = parseAmountCell(value, sep)
  const unreadable = value.trim() !== '' && parsed === null
  const save = () => {
    if (parsed !== null) onSave(parsed)
  }
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs text-muted-foreground">
        {t('transactions.import_wizard.preview.fix_amount')}
      </label>
      <Input
        id={id}
        inputMode="decimal"
        className="h-9 w-44 bg-background"
        value={value}
        aria-invalid={unreadable || undefined}
        aria-describedby={unreadable ? errorId : undefined}
        onChange={(e) => setValue(e.target.value)}
        onBlur={save}
        onKeyDown={(e) => {
          if (e.key === 'Enter') save()
        }}
      />
      {unreadable ? (
        <span id={errorId} className="text-xs text-destructive">
          {t('transactions.import_wizard.preview.amount_unreadable')}
        </span>
      ) : null}
    </div>
  )
}

function ProblemRow({ row, sep, setFix }: { row: PreparedRow; sep: DecimalSeparator; setFix: SetFix }) {
  const { t } = useTranslation()
  const dateId = useId()
  const typed = (patch: { date?: string; amount?: string }) =>
    setFix((fix) => {
      const next = { ...(fix === 'skip' ? {} : fix), ...patch }
      return next.date || next.amount ? next : undefined
    })
  const canFix = row.reason === 'no_date' || row.reason === 'no_amount'
  // the row's typed date or amount stays: only the skip rule is overridden
  const importAnyway = () => setFix((fix) => ({ ...(fix === 'skip' || fix === undefined ? {} : fix), importAnyway: true }))
  return (
    <li className="flex flex-col gap-2 border-b border-border bg-econumo-yellow/15 px-3 py-2.5 last:border-0">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 shrink-0 rounded-md bg-econumo-yellow/40 px-1.5 text-xs text-econumo-yellow-text">
          {t('transactions.import_wizard.preview.left_out')}
        </span>
        <div className="min-w-0 flex-1">
          <div className="truncate text-sm">
            {t('transactions.import_wizard.preview.row', { n: row.fileRow })}
            {row.description ? `: ${row.description}` : null}
          </div>
          <div className="text-xs text-muted-foreground">{t(`transactions.import_wizard.skipped.${row.reason ?? 'user_skipped'}`)}</div>
          <code className="mt-1 block font-mono text-xs break-all text-foreground/80">
            <span className="sr-only">{t('transactions.import_wizard.preview.from_file')} </span>
            {row.raw}
          </code>
        </div>
      </div>
      {row.reason === 'rule_skipped' ? (
        <div className="flex flex-wrap items-end gap-2 pl-0 sm:pl-[4.25rem]">
          <Button type="button" variant="ghost" className="h-9" onClick={importAnyway}>
            {t('transactions.import_wizard.preview.import_anyway')}
          </Button>
        </div>
      ) : null}
      {canFix || row.reason === 'user_skipped' ? (
        <div className="flex flex-wrap items-end gap-2 pl-0 sm:pl-[4.25rem]">
          {row.reason === 'no_date' ? (
            <div className="flex flex-col gap-1">
              <label htmlFor={dateId} className="text-xs text-muted-foreground">
                {t('transactions.import_wizard.preview.fix_date')}
              </label>
              <Input id={dateId} type="date" className="h-9 w-44 bg-background" onChange={(e) => typed({ date: e.target.value || undefined })} />
            </div>
          ) : null}
          {row.reason === 'no_amount' ? <AmountFix sep={sep} onSave={(amount) => typed({ amount })} /> : null}
          {canFix ? (
            <Button type="button" variant="ghost" className="h-9" onClick={() => setFix(() => 'skip')}>
              {t('transactions.import_wizard.preview.skip_row')}
            </Button>
          ) : (
            <Button type="button" variant="ghost" className="h-9" onClick={() => setFix(() => undefined)}>
              {t('transactions.import_wizard.preview.unskip_row')}
            </Button>
          )}
        </div>
      ) : null}
    </li>
  )
}

const DONE_SHOWN_MS = 3000

function ClassifyNotices({ classify, rows, payeeColumn }: { classify: NonNullable<LoadedWizardState['classify']>; rows: PreparedRow[]; payeeColumn: boolean }) {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const k = (key: string) => t(`transactions.import_wizard.preview.${key}`)
  // a classification that lands while Check is open says so for a moment, then settles into the summary line
  const [justDone, setJustDone] = useState(false)
  const was = useRef(classify.status)
  useEffect(() => {
    const before = was.current
    was.current = classify.status
    if (before !== 'loading' || classify.status !== 'done') return
    setJustDone(true)
    const timer = setTimeout(() => setJustDone(false), DONE_SHOWN_MS)
    return () => clearTimeout(timer)
  }, [classify.status])
  const retry = (
    <Button type="button" variant="link" className="h-auto p-0 align-baseline" disabled={!online} onClick={classify.retry}>
      {k('retry')}
    </Button>
  )
  const aiAsked = classify.asked !== undefined && (classify.asked.categories || classify.asked.payees)
  if (classify.status === 'loading') {
    const { progress } = classify
    return (
      <div role="status" className="flex flex-col gap-2 rounded-xl border border-primary bg-primary/5 px-4 py-3 text-sm">
        <div className="flex items-center gap-2">
          <Loader2 aria-hidden className="size-4 shrink-0 animate-spin text-primary motion-reduce:animate-none" />
          <span>
            {k(aiAsked ? 'classifying_ai' : 'classifying_rules')}
            {progress ? ` ${t('transactions.import_wizard.preview.classifying_step', { n: Math.min(progress.done + 1, progress.total), total: progress.total })}` : null}
          </span>
        </div>
        {progress ? <Progress value={(progress.done / progress.total) * 100} className="h-1" aria-label={k(aiAsked ? 'classifying_ai' : 'classifying_rules')} /> : null}
      </div>
    )
  }
  if (classify.status === 'failed') {
    return (
      <InfoBox>
        {k('classify_failed')} {retry}
      </InfoBox>
    )
  }
  const { data } = classify
  if (classify.status !== 'done' || !data) return null
  const counts = filledCounts(rows)
  const parts = [
    ...(counts.rules > 0 ? [t('transactions.import_wizard.preview.by_rules', { count: counts.rules })] : []),
    ...(counts.ai > 0 ? [t('transactions.import_wizard.preview.by_ai', { count: counts.ai })] : []),
  ]
  return (
    <>
      {data.aiSkipped === 'failed' ? (
        <InfoBox>
          {k('ai_failed')} {retry}
        </InfoBox>
      ) : data.aiSkipped === 'limited' ? (
        <InfoBox>{k('ai_limited')}</InfoBox>
      ) : data.aiSkipped === 'off' && aiAsked ? (
        <InfoBox>{k(payeeColumn && classify.asked?.payees ? 'ai_off_payee_column' : 'ai_off')}</InfoBox>
      ) : null}
      {data.aiCapped > 0 ? <InfoBox>{pluralPick(k('ai_capped'), data.aiCapped, i18n.language)}</InfoBox> : null}
      {justDone ? (
        <div role="status" className="rounded-xl border border-primary bg-primary/5 px-4 py-3 text-sm">
          {[k('classify_done'), ...parts].join(' · ')}
        </div>
      ) : parts.length > 0 ? (
        <p className="text-sm text-muted-foreground">{t('transactions.import_wizard.preview.filled', { list: parts.join(' · ') })}</p>
      ) : null}
    </>
  )
}

export function PreviewStep({ state, setFixes, goTo }: StepBodyProps) {
  const { t, i18n } = useTranslation()
  const { data: user } = useUserData()
  const { data: accounts = [] } = useAccounts()
  const { rows, answers } = state
  const accountView = useAccountView(answers)
  const resolution = useNameResolution(rows, answers)
  const summary = useMemo(() => summarize(rows), [rows])
  const [limit, setLimit] = useState(PAGE)
  const perRow = answers.account?.kind === 'column'
  // newest first like the app's lists, a day in file order (a statement read by the AI comes in its own section order);
  // rows left out follow in file order. Only what is shown moves: the upload keeps the file's order.
  const ordered = useMemo(() => {
    const ok = rows.filter((row) => row.status === 'ok')
    ok.sort((a, b) => (a.date === b.date ? 0 : (a.date ?? '') < (b.date ?? '') ? 1 : -1))
    return [...ok, ...rows.filter((row) => row.status !== 'ok')]
  }, [rows])
  const visible = useMemo(() => ordered.filter((row, i) => i < limit || row.status === 'skipped'), [ordered, limit])
  const existingNames = useMemo(() => existingCodes(writableAccounts(accounts, user?.id)), [accounts, user?.id])
  const count = summary.total - summary.skipped

  const setFix = (fileRow: number): SetFix => (update) =>
    setFixes((prev) => {
      const next = new Map(prev)
      const fix = update(prev.get(fileRow))
      if (fix === undefined) next.delete(fileRow)
      else next.set(fileRow, fix)
      return next
    })

  const looksWrong = () => {
    trackEvent(METRICS.TRANSACTION_IMPORT_LOOKS_WRONG)
    goTo(state.isExport ? 'account' : 'date')
  }

  const reasons = Object.entries(summary.byReason)
    .map(([reason, n]) => `${t(`transactions.import_wizard.skipped.${reason}`)}: ${n}`)
    .join(', ')
  // the names the Category and Payee lists show: distinct, among the rows that will be imported
  const nameTile = (label: string, names: Pick<NameInFile, 'outcome'>[]) => {
    const created = names.filter((n) => n.outcome === 'new').length
    let note = '—'
    if (names.length > 0) note = created > 0 ? pluralPick(t('transactions.import_wizard.preview.new_count'), created, i18n.language) : t('transactions.import_wizard.preview.all_existing')
    return { label, value: String(names.length), note }
  }
  // the accounts the import lands in; a single answer is one account, a column names one per distinct name
  const accountNames: Pick<NameInFile, 'outcome'>[] = (() => {
    const choice = answers.account
    if (choice?.kind === 'new') return [{ outcome: 'new' }]
    if (choice?.kind === 'existing') return [{ outcome: 'existing' }]
    if (choice?.kind !== 'column') return []
    const keys = new Set(rows.flatMap((row) => (row.status === 'ok' && row.account !== null ? [nameKey(row.account)] : [])))
    return [...keys].map((key) => ({ outcome: existingNames.has(key) ? 'existing' : 'new' }) as const)
  })()
  const classifying = state.classify?.status === 'loading'
  const tiles: { label: string; value: string; note?: string; pending?: boolean }[] = [
    { label: t('transactions.import_wizard.preview.transactions'), value: String(count) },
    nameTile(t('transactions.import_wizard.preview.accounts'), accountNames),
    { ...nameTile(t('transactions.import_wizard.preview.categories'), resolution.names.category), pending: classifying },
    { ...nameTile(t('transactions.import_wizard.preview.payees'), resolution.names.payee), pending: classifying },
  ]
  const hiddenCount = rows.length - visible.length

  return (
    <div className="flex flex-col gap-4">
      {state.statement && !state.statement.complete ? (
        <InfoBox>{pluralPick(t('transactions.import_wizard.statement.incomplete'), state.statement.rows, i18n.language)}</InfoBox>
      ) : null}
      {state.classify ? <ClassifyNotices classify={state.classify} rows={rows} payeeColumn={answers.extras.payee !== null} /> : null}
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {tiles.map((tile) => (
          <div key={tile.label} className="min-w-0 rounded-xl bg-econumo-card px-3 py-2.5">
            <div className="truncate text-xs text-muted-foreground">{tile.label}</div>
            {tile.pending ? (
              <div className="mt-1.5 flex flex-col gap-1.5">
                <Pending className="block h-5 w-8" />
                <Pending className="block h-3 w-12" />
              </div>
            ) : (
              <>
                <div className="mt-0.5 truncate text-base tabular-nums sm:text-lg">{tile.value}</div>
                {tile.note ? <div className="truncate text-xs text-muted-foreground">{tile.note}</div> : null}
              </>
            )}
          </div>
        ))}
      </div>
      <div className="flex flex-col gap-0.5 text-sm text-muted-foreground">
        <p>
          {count > 0 && summary.firstDate && summary.lastDate
            ? t('transactions.import_wizard.preview.range', { first: formatDay(summary.firstDate, i18n.language), last: formatDay(summary.lastDate, i18n.language) })
            : t('transactions.import_wizard.preview.nothing')}
        </p>
        {summary.skipped > 0 ? (
          <p>
            {pluralPick(t('transactions.import_wizard.preview.skipped'), summary.skipped, i18n.language)} ({reasons})
          </p>
        ) : null}
      </div>

      {visible.length > 0 ? (
        <ul aria-label={t('transactions.import_wizard.preview.list')} className="overflow-hidden rounded-xl border border-border">
          {visible.map((row) =>
            row.status === 'ok' ? (
              <TransactionRow
                key={row.fileRow}
                row={row}
                names={resolution.byRow.get(row.fileRow)}
                account={accountView(row)}
                perRow={perRow}
                goTo={goTo}
                setFix={setFix(row.fileRow)}
                pending={classifying}
              />
            ) : (
              <ProblemRow key={row.fileRow} row={row} sep={answers.amount.sep} setFix={setFix(row.fileRow)} />
            ),
          )}
        </ul>
      ) : null}
      {hiddenCount > 0 ? (
        <button type="button" className="self-start text-sm text-primary underline-offset-2 hover:underline" onClick={() => setLimit((n) => n + PAGE * 5)}>
          {pluralPick(t('transactions.import_wizard.preview.show_more'), hiddenCount, i18n.language)}
        </button>
      ) : null}

      <button type="button" className="self-start text-sm text-primary underline-offset-2 hover:underline" onClick={looksWrong}>
        {t('transactions.import_wizard.preview.looks_wrong')}
      </button>
    </div>
  )
}
