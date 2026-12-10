import { useId, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'
import { applyDecimalText } from '@/lib/numberFormat/apply'
import { currencyLabel, type NumberRecipe } from '@/lib/numberFormat/recipe'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { pluralPick } from '@/lib/plural'
import { cn } from '@/lib/utils'
import { formatSigned, useAccountView, type AccountView } from '../accountView'
import { ColumnChoices } from '../ColumnChoices'
import { columnTags, fromName } from '../columnLabels'
import { candidates } from '../candidates'
import { AnswerLines, AnswerRow, ChoicesDone, Field, Segmented, SkippedNote } from '../controls'
import { detectDecimalSeparator, parseAmountCell, type DecimalSeparator } from '../amounts'
import { columnValues } from '../guess'
import type { ParsedFile } from '../parse'
import { fileRowOf, type PreparedRow, type WizardAnswers } from '../prepare'
import { hasGuess, missingAnswer, type StepBodyProps } from '../wizard'

type Amount = WizardAnswers['amount']

type Sample = { value: string; row: PreparedRow | null }
// anyNegative looks at every readable amount, skipped rows included: the all-positive hint is about the file, not the rows that survive
type SignSamples = { negative: Sample | null; positive: Sample | null; anyNegative: boolean }

// the first negative and positive value of the chosen column, as absolute decimals with the row each came from (its account sets the currency).
// Rows that will be imported come first: a skipped row's amount would illustrate nothing; they only stand in when no row is importable.
function signSamples(file: ParsedFile, amount: Amount, rows: PreparedRow[]): SignSamples {
  const samples: SignSamples = { negative: null, positive: null, anyNegative: false }
  if (amount.mode !== 'single' || amount.column === null) return samples
  samples.anyNegative = columnValues(file, amount.column).some((cell) => parseAmountCell(cell, amount.sep)?.startsWith('-') && /[1-9]/.test(parseAmountCell(cell, amount.sep) ?? ''))
  const byFileRow = new Map(rows.map((row) => [row.fileRow, row]))
  const scan = (accept: (row: PreparedRow | null) => boolean) => {
    for (const [i, cells] of file.rows.entries()) {
      const cell = (cells[amount.column!] ?? '').trim()
      const parsed = cell === '' ? null : parseAmountCell(cell, amount.sep)
      if (parsed === null || !/[1-9]/.test(parsed)) continue
      const row = byFileRow.get(fileRowOf(file, i)) ?? null
      if (!accept(row)) continue
      if (parsed.startsWith('-')) samples.negative ??= { value: parsed.slice(1), row }
      else samples.positive ??= { value: parsed, row }
      if (samples.negative !== null && samples.positive !== null) return
    }
  }
  scan((row) => row !== null && row.reason === null)
  if (samples.negative === null && samples.positive === null) scan(() => true)
  return samples
}

function readAs(value: string, sep: DecimalSeparator, recipe: NumberRecipe): string {
  const parsed = parseAmountCell(value, sep)
  if (parsed === null) return value
  return applyDecimalText(parsed, { ...recipe, group: '' }, '', 0, 20)
}

function amountValues(file: ParsedFile, amount: Amount): string[] {
  const columns = amount.mode === 'single' ? [amount.column] : [amount.inColumn, amount.outColumn]
  return columns.flatMap((column) => columnValues(file, column))
}

const EXAMPLE_ROWS = 3

export function AmountStep({ state, setAnswers, choosing, change, closeChoices, keepChoices }: StepBodyProps) {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const signId = useId()
  const { amount } = state.answers
  const set = (patch: Partial<Amount>) => setAnswers('amount', { amount: { ...amount, ...patch } })
  const accountView = useAccountView(state.answers)
  // money in and money out are two picks: the list folds once both sides were picked, not after the first
  const picked = useRef(new Set<'in' | 'out'>())
  const pickSide = (side: 'in' | 'out', patch: Partial<Amount>) => {
    set(patch)
    picked.current.add(side)
    if (picked.current.size === 2) {
      picked.current = new Set()
      closeChoices()
    } else {
      keepChoices()
    }
  }

  const values = useMemo(() => amountValues(state.file, amount), [state.file, amount])
  const separator = useMemo(() => detectDecimalSeparator(values), [values])
  const samples = useMemo(() => signSamples(state.file, amount, state.rows), [state.file, amount, state.rows])
  const asksSign = amount.mode === 'single' && amount.column !== null
  const separatorExample = separator.ambiguous ? separator.example : null
  // every row whose amount reads, also one left out for its date: hasGuess counts the same rows
  const readable = state.rows.filter((row) => row.amount !== null)
  const examples = readable.slice(0, EXAMPLE_ROWS)
  const guessed = hasGuess('amount', state)
  const open = choosing || !guessed
  if (!open) picked.current.clear()
  const nameOf = (column: number | null) => (column === null ? null : fromName(state.profiles[column], state.profiles, t))
  const from =
    amount.mode === 'single'
      ? nameOf(amount.column)
      : [nameOf(amount.inColumn), nameOf(amount.outColumn)].filter((name) => name !== null).join(' · ') || null

  const moneyIn = t('transactions.import_wizard.amount.choose_in')
  const moneyOut = t('transactions.import_wizard.amount.choose_out')
  const separatorQuestion = separatorExample ? t('transactions.import_wizard.amount.separator_question', { example: separatorExample }) : ''
  const missing = missingAnswer('amount', state.answers)
  const unreadable = state.rows.filter((row) => row.reason === 'no_amount').length

  return (
    <div className="flex flex-col gap-6">
      {open ? (
        <div className="flex flex-col gap-4">
          <Segmented<Amount['mode']>
            label={t('transactions.import_wizard.amount.mode')}
            value={amount.mode}
            options={[
              { value: 'single', label: t('transactions.import_wizard.amount.single') },
              { value: 'dual', label: t('transactions.import_wizard.amount.dual') },
            ]}
            onChange={(mode) => set({ mode })}
          />
          {amount.mode === 'single' ? (
            <ColumnChoices
              profiles={state.profiles}
              label={t('transactions.import_wizard.amount.choose')}
              selected={amount.column}
              onSelect={(column) => {
                set({ column })
                closeChoices()
              }}
              candidates={candidates('amount', state.profiles, state.answers)}
              nothingFitsNote={t('transactions.import_wizard.nothing_fits.amount')}
              onlyOneNote={t('transactions.import_wizard.only_one.amount')}
              tags={columnTags(state.answers, t, i18n.language, ['amount'])}
            />
          ) : (
            <>
              <ColumnChoices
                profiles={state.profiles}
                label={moneyIn}
                selected={amount.inColumn}
                onSelect={(inColumn) => pickSide('in', { inColumn })}
                candidates={candidates('amountIn', state.profiles, state.answers)}
                nothingFitsNote={t('transactions.import_wizard.nothing_fits.amount')}
                onlyOneNote={t('transactions.import_wizard.only_one.amount')}
                tags={columnTags(state.answers, t, i18n.language, ['amountIn'])}
                noneLabel={t('transactions.import_wizard.amount.none_in')}
                unanswered={!state.touched.has('amount') && amount.inColumn === null}
              />
              <ColumnChoices
                profiles={state.profiles}
                label={moneyOut}
                selected={amount.outColumn}
                onSelect={(outColumn) => pickSide('out', { outColumn })}
                candidates={candidates('amountOut', state.profiles, state.answers)}
                nothingFitsNote={t('transactions.import_wizard.nothing_fits.amount')}
                onlyOneNote={t('transactions.import_wizard.only_one.amount')}
                tags={columnTags(state.answers, t, i18n.language, ['amountOut'])}
                noneLabel={t('transactions.import_wizard.amount.none_out')}
                unanswered={!state.touched.has('amount') && amount.outColumn === null}
              />
              {guessed ? <ChoicesDone onDone={closeChoices} /> : null}
            </>
          )}
        </div>
      ) : (
        <AnswerRow from={from} onChange={change}>
          <AnswerLines
            label={t('transactions.import_wizard.amount.example_label')}
            lines={examples.map((row) => {
              const signed = formatSigned(money, row.amount ?? '0', accountView(row).currency)
              return <span className={cn('tabular-nums', signed.income ? 'text-income' : 'text-expense')}>{signed.text}</span>
            })}
            more={readable.length - examples.length}
          />
        </AnswerRow>
      )}
      {unreadable > 0 && !missing ? (
        <SkippedNote>{pluralPick(t('transactions.import_wizard.amount.skipped'), unreadable, i18n.language)}</SkippedNote>
      ) : null}
      {separatorExample || asksSign ? (
        <div className="grid gap-5 sm:grid-cols-2">
          {separatorExample ? (
            <Field label={separatorQuestion}>
              <Segmented<DecimalSeparator>
                label={separatorQuestion}
                value={amount.sep}
                options={[
                  { value: '.', label: readAs(separatorExample, '.', money.recipe) },
                  { value: ',', label: readAs(separatorExample, ',', money.recipe) },
                ]}
                onChange={(sep) => set({ sep })}
              />
            </Field>
          ) : null}
          {asksSign ? (
            <div className="sm:col-span-2">
              <SignQuestion id={signId} samples={samples} flip={amount.flip} accountView={accountView} onChange={(flip) => set({ flip })} />
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  )
}

function SignQuestion({ id, samples, flip, accountView, onChange }: { id: string; samples: SignSamples; flip: boolean; accountView: (row: PreparedRow | null) => AccountView; onChange: (flip: boolean) => void }) {
  const { t } = useTranslation()
  const recipe = useNumberRecipe()
  if (samples.negative === null && samples.positive === null) return null
  const key = (name: string) => `transactions.import_wizard.amount.${name}`
  // the number format, like the column choices; each sample carries its own row's currency
  const render = (sample: Sample | null, negative: boolean): string | null => {
    if (sample === null) return null
    const currency = accountView(sample.row).currency
    const label = currency ? currencyLabel(currency.symbol, currency.code) : ''
    return applyDecimalText(`${negative ? '-' : ''}${sample.value}`, recipe, label, currency?.fractionDigits ?? 2, 20)
  }
  const { negative, positive } = samples
  const plain = (sample: Sample | null) => render(sample, false)
  const signed = (sample: Sample | null) => render(sample, true)
  const example = (spending: string | null, income: string | null) =>
    spending !== null && income !== null
      ? t(key('sign_example_both'), { spending, income })
      : spending !== null
        ? t(key('sign_example_spending'), { spending })
        : t(key('sign_example_income'), { income })
  const withMinus = example(signed(negative), plain(positive))
  const without = example(plain(positive), signed(negative))
  // a negative cell is spending unless flipped; a positive one the other way round
  const imported = [
    negative !== null ? { spending: !flip, text: flip ? `+${plain(negative)}` : signed(negative) } : null,
    positive !== null ? { spending: flip, text: flip ? signed(positive) : `+${plain(positive)}` } : null,
  ].filter((item) => item !== null)
  const options = [
    { value: false, label: t(key('sign_minus')), example: withMinus },
    { value: true, label: t(key('sign_plain')), example: without, hint: t(key('sign_plain_hint')) },
  ]
  return (
    <div className="flex flex-col gap-3">
      <div id={`${id}-label`} className="text-sm">
        {t(key('sign_question'))}
      </div>
      <RadioGroup aria-labelledby={`${id}-label`} value={flip ? 'plain' : 'minus'} onValueChange={(value) => onChange(value === 'plain')}>
        {options.map((option) => {
          const optionId = `${id}-${option.value ? 'plain' : 'minus'}`
          return (
            <div key={optionId} className="flex items-start gap-2">
              <RadioGroupItem id={optionId} value={option.value ? 'plain' : 'minus'} className="mt-0.5" />
              <label htmlFor={optionId} className="flex cursor-pointer flex-col text-sm">
                <span>
                  {option.label} <span className="text-muted-foreground">{option.example}</span>
                </span>
                {option.hint ? <span className="text-xs text-muted-foreground">{option.hint}</span> : null}
              </label>
            </div>
          )
        })}
      </RadioGroup>
      {!samples.anyNegative && !flip ? <div className="text-xs text-muted-foreground">{t(key('sign_all_positive'))}</div> : null}
      <div className="text-sm" aria-live="polite">
        {t(key('sign_result'))}{' '}
        {imported.map((item, index) => (
          <span key={index}>
            {index > 0 ? ' · ' : null}
            <span className={cn('tabular-nums', item.spending ? 'text-expense' : 'text-income')}>{item.text}</span>{' '}
            {t(key(item.spending ? 'sign_spending' : 'sign_income'))}
          </span>
        ))}
      </div>
    </div>
  )
}
