import { Sparkles } from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox } from '@/components/ui/checkbox'
import { useAccounts } from '@/features/accounts/queries'
import { useCategories } from '@/features/classifications/queries'
import { useUserData } from '@/features/user/queries'
import { isNegative } from '@/lib/decimal'
import { aiAvailable, categoryAiAvailable, effectiveAi, type ClassifyOffered } from '../classify'
import { ColumnChoices } from '../ColumnChoices'
import { columnTags, fromName } from '../columnLabels'
import { candidates } from '../candidates'
import { AnswerLines, AnswerRow } from '../controls'
import { NAMES_SHOWN, NamesList } from '../NamesList'
import { useNameResolution } from '../ownerLists'
import type { AiChoices, PreparedRow, WizardAnswers } from '../prepare'
import { useClassifyOffered } from '../useClassify'
import { firstDistinct, hasGuess, type StepBodyProps } from '../wizard'

type Detail = 'category' | 'payee'

function DetailStep({
  role,
  state,
  setAnswers,
  choosing,
  change,
  closeChoices,
  list,
  offered,
  ownerLacksCategories = false,
}: StepBodyProps & { role: Detail; list: ReactNode; offered: ClassifyOffered; ownerLacksCategories?: boolean }) {
  const { t, i18n } = useTranslation()
  const k = (key: string) => t(`transactions.import_wizard.${role}.${key}`)
  const { answers } = state
  const column = answers.extras[role]
  const likely = candidates(role, state.profiles, answers)
  const available = aiAvailable(answers, offered)
  // with the AI on offer, "no category" is a choice to make (leave empty or match), so the list shows until it is made
  const categoryAi = role === 'category' && categoryAiAvailable(answers, offered)
  const open = choosing || !hasGuess(role, state) || (categoryAi && column === null && !state.touched.has(role))
  const examples = firstDistinct(state.rows, (row) => row[role])
  const ai = effectiveAi(answers, offered)
  const matched = role === 'category' ? ai.categories : ai.payees
  const setAi = (patch: Partial<AiChoices>) => setAnswers(role, { ai: { ...answers.ai, ...patch } })
  const unanswered = !state.touched.has(role) && column === null && likely.length > 0
  const noCategory = (categories: boolean) => () => {
    // matching against no categories of a kind the file has finds nothing: new ones start ticked
    const newCategories = answers.ai.newCategories || (categories && !answers.ai.categories && offered.create && ownerLacksCategories)
    setAnswers(role, { extras: { ...answers.extras, category: null }, ai: { ...answers.ai, categories, newCategories } })
    closeChoices()
  }
  const noneChoices = categoryAi
    ? [
        { key: 'empty', label: k('ai_leave_empty'), on: column === null && !unanswered && !answers.ai.categories, onSelect: noCategory(false) },
        { key: 'ai', label: k('ai_match'), icon: <Sparkles aria-hidden className="size-4 text-primary" />, on: column === null && !unanswered && answers.ai.categories, onSelect: noCategory(true) },
      ]
    : undefined
  return (
    <div className="flex flex-col gap-5">
      {open ? (
        <ColumnChoices
          profiles={state.profiles}
          label={k('choose')}
          selected={column}
          onSelect={(picked) => {
            setAnswers(role, { extras: { ...answers.extras, [role]: picked } })
            closeChoices()
          }}
          candidates={likely}
          nothingFitsNote={t(`transactions.import_wizard.nothing_fits.${role}`)}
          onlyOneNote={t(`transactions.import_wizard.only_one.${role}`)}
          tags={columnTags(answers, t, i18n.language, [role])}
          noneLabel={k('none')}
          noneChoices={noneChoices}
          // with nothing in the file that fits, "none" is the answer the step already gave
          unanswered={unanswered}
        />
      ) : column === null ? (
        <AnswerRow onChange={change}>{matched ? t('transactions.import_wizard.summary.by_ai') : k(likely.length === 0 ? 'none_found' : 'left_out')}</AnswerRow>
      ) : (
        <AnswerRow from={fromName(state.profiles[column], state.profiles, t)} onChange={change}>
          <AnswerLines lines={examples.values} more={examples.rest} />
        </AnswerRow>
      )}
      {categoryAi && offered.create && column === null && answers.ai.categories ? (
        <OptionLabel>
          <Checkbox className="mt-0.5" checked={answers.ai.newCategories} onCheckedChange={(checked) => setAi({ newCategories: checked === true })} />
          {k('ai_create')}
        </OptionLabel>
      ) : null}
      {available && offered.payees && role === 'payee' ? <PayeeAiOptions answers={answers.ai} create={offered.create} column={column !== null} onChange={setAi} /> : null}
      {list}
    </div>
  )
}

function OptionLabel({ children }: { children: ReactNode }) {
  return <label className="flex cursor-pointer items-start gap-3 text-sm">{children}</label>
}

type AiOptionsProps = { answers: AiChoices; create: boolean; onChange: (patch: Partial<AiChoices>) => void }

function PayeeAiOptions({ answers, create, column, onChange }: AiOptionsProps & { column: boolean }) {
  const { t } = useTranslation()
  const k = (key: string) => t(`transactions.import_wizard.payee.${key}`)
  return (
    <div className="flex flex-col gap-3 rounded-xl border border-border px-4 py-3">
      <div className="flex flex-col gap-0.5">
        <OptionLabel>
          <Checkbox className="mt-0.5" checked={answers.payees} onCheckedChange={(checked) => onChange({ payees: checked === true })} />
          <span className="flex items-center gap-1.5">
            <Sparkles aria-hidden className="size-4 text-primary" />
            {k('ai_match')}
          </span>
        </OptionLabel>
        {column && answers.payees ? <p className="pl-7 text-xs text-muted-foreground">{k('ai_column_hint')}</p> : null}
      </div>
      {create ? (
        <OptionLabel>
          <Checkbox className="mt-0.5" checked={answers.payees && answers.newPayees} disabled={!answers.payees} onCheckedChange={(checked) => onChange({ newPayees: checked === true })} />
          {k('ai_create')}
        </OptionLabel>
      ) : null}
    </div>
  )
}

function DetailNames({ role, state }: { role: Detail; state: StepBodyProps['state'] }) {
  const { t } = useTranslation()
  const { names } = useNameResolution(state.rows, state.answers)
  const k = (key: string) => t(`transactions.import_wizard.${role}.${key}`)
  return (
    <NamesList
      heading={k('found')}
      limit={NAMES_SHOWN}
      items={names[role].map((entry) => {
        const base = entry.outcome === 'existing' ? k('status_existing') : entry.outcome === 'new' ? k('status_new') : t('transactions.import_wizard.status_left_out')
        return {
          key: entry.key,
          name: entry.name,
          count: entry.count,
          status: entry.newFor ? `${base} · ${t(`transactions.import_wizard.category.kind_${entry.newFor}`)}` : base,
        }
      })}
    />
  )
}

/** what the step offers: the server answering that it uses no AI for the account takes the AI options away, as on Check */
function useStepOffered(state: StepBodyProps['state']): ClassifyOffered {
  const offered = useClassifyOffered(state.answers)
  const off = state.classify?.data?.aiSkipped === 'off'
  return useMemo(() => (off ? { ...offered, ai: false, payees: false } : offered), [off, offered])
}

export function CategoryStep(props: StepBodyProps) {
  const offered = useStepOffered(props.state)
  const lacks = useOwnerLacksCategories(props.state.rows, props.state.answers)
  const list = props.state.answers.extras.category !== null ? <DetailNames role="category" state={props.state} /> : null
  return <DetailStep role="category" list={list} offered={offered} ownerLacksCategories={lacks} {...props} />
}

/** the account owner has no active category of a kind the file's rows have */
function useOwnerLacksCategories(rows: PreparedRow[], answers: WizardAnswers): boolean {
  const { data: user } = useUserData()
  const { data: accounts = [] } = useAccounts()
  const categoriesQuery = useCategories()
  return useMemo(() => {
    // not read yet is not known to be empty
    const categories = categoriesQuery.data
    if (categories === undefined) return false
    const account = answers.account
    const ownerId = account?.kind === 'existing' ? accounts.find((a) => a.id === account.accountId)?.owner.id : user?.id
    if (ownerId === undefined) return false
    const kinds = new Set(rows.flatMap((row) => (row.status === 'ok' && row.amount !== null ? [isNegative(row.amount) ? 'expense' : 'income'] : [])))
    return [...kinds].some((kind) => !categories.some((c) => c.ownerUserId === ownerId && c.type === kind && c.isArchived === 0))
  }, [rows, answers.account, accounts, categoriesQuery.data, user?.id])
}

export function PayeeStep(props: StepBodyProps) {
  const offered = useStepOffered(props.state)
  // a column matched to the user's payees holds the bank's text, not payee names to find or create
  const names = props.state.answers.extras.payee !== null && !effectiveAi(props.state.answers, offered).payees
  const list = names ? <DetailNames role="payee" state={props.state} /> : null
  return <DetailStep role="payee" list={list} offered={offered} {...props} />
}
