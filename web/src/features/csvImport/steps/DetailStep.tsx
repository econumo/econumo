import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Checkbox } from '@/components/ui/checkbox'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { cn } from '@/lib/utils'
import { effectiveAi, type ClassifyOffered } from '../classify'
import { ColumnChoices } from '../ColumnChoices'
import { columnTags, fromName } from '../columnLabels'
import { candidates } from '../candidates'
import { AnswerLines, AnswerRow } from '../controls'
import { NAMES_SHOWN, NamesList } from '../NamesList'
import { useNameResolution } from '../ownerLists'
import type { AiChoices } from '../prepare'
import { useClassifyOffered } from '../useClassify'
import { firstDistinct, hasGuess, type StepBodyProps } from '../wizard'

type Detail = 'category' | 'payee'

function DetailStep({ role, state, setAnswers, choosing, change, closeChoices, list, offered }: StepBodyProps & { role: Detail; list: ReactNode; offered: ClassifyOffered }) {
  const { t, i18n } = useTranslation()
  const k = (key: string) => t(`transactions.import_wizard.${role}.${key}`)
  const column = state.answers.extras[role]
  const likely = candidates(role, state.profiles, state.answers)
  const open = choosing || !hasGuess(role, state)
  const examples = firstDistinct(state.rows, (row) => row[role])
  const ai = effectiveAi(state.answers, offered)
  const matched = role === 'category' ? ai.categories : ai.payees
  const setAi = (patch: Partial<AiChoices>) => setAnswers(role, { ai: { ...state.answers.ai, ...patch } })
  return (
    <div className="flex flex-col gap-5">
      {open ? (
        <ColumnChoices
          profiles={state.profiles}
          label={k('choose')}
          selected={column}
          onSelect={(picked) => {
            setAnswers(role, { extras: { ...state.answers.extras, [role]: picked } })
            closeChoices()
          }}
          candidates={likely}
          nothingFitsNote={t(`transactions.import_wizard.nothing_fits.${role}`)}
          onlyOneNote={t(`transactions.import_wizard.only_one.${role}`)}
          tags={columnTags(state.answers, t, i18n.language, [role])}
          noneLabel={k('none')}
          // with nothing in the file that fits, "none" is the answer the step already gave
          unanswered={!state.touched.has(role) && column === null && likely.length > 0}
        />
      ) : column === null ? (
        <AnswerRow onChange={change}>{matched ? t('transactions.import_wizard.summary.by_ai') : k(likely.length === 0 ? 'none_found' : 'left_out')}</AnswerRow>
      ) : (
        <AnswerRow from={fromName(state.profiles[column], state.profiles, t)} onChange={change}>
          <AnswerLines lines={examples.values} more={examples.rest} />
        </AnswerRow>
      )}
      {offered.ai && role === 'category' && column === null ? (
        <CategoryAiOptions answers={state.answers.ai} create={offered.create} onChange={setAi} />
      ) : null}
      {offered.ai && role === 'payee' ? <PayeeAiOptions answers={state.answers.ai} create={offered.create} column={column !== null} onChange={setAi} /> : null}
      {list}
    </div>
  )
}

function OptionLabel({ children, indent = false }: { children: ReactNode; indent?: boolean }) {
  return <label className={cn('flex cursor-pointer items-start gap-3 text-sm', indent && 'pl-7')}>{children}</label>
}

type AiOptionsProps = { answers: AiChoices; create: boolean; onChange: (patch: Partial<AiChoices>) => void }

function CategoryAiOptions({ answers, create, onChange }: AiOptionsProps) {
  const { t } = useTranslation()
  const k = (key: string) => t(`transactions.import_wizard.category.${key}`)
  return (
    <div className="flex flex-col gap-3 rounded-xl border border-border px-4 py-3">
      <RadioGroup aria-label={k('ai_label')} value={answers.categories ? 'ai' : 'empty'} onValueChange={(value) => onChange({ categories: value === 'ai' })} className="gap-3">
        <OptionLabel>
          <RadioGroupItem value="empty" className="mt-0.5" />
          {k('ai_leave_empty')}
        </OptionLabel>
        <OptionLabel>
          <RadioGroupItem value="ai" className="mt-0.5" />
          {k('ai_match')}
        </OptionLabel>
      </RadioGroup>
      {create ? (
        <OptionLabel indent>
          <Checkbox className="mt-0.5" checked={answers.categories && answers.newCategories} disabled={!answers.categories} onCheckedChange={(checked) => onChange({ newCategories: checked === true })} />
          {k('ai_create')}
        </OptionLabel>
      ) : null}
    </div>
  )
}

function PayeeAiOptions({ answers, create, column, onChange }: AiOptionsProps & { column: boolean }) {
  const { t } = useTranslation()
  const k = (key: string) => t(`transactions.import_wizard.payee.${key}`)
  return (
    <div className="flex flex-col gap-3 rounded-xl border border-border px-4 py-3">
      <div className="flex flex-col gap-0.5">
        <OptionLabel>
          <Checkbox className="mt-0.5" checked={answers.payees} onCheckedChange={(checked) => onChange({ payees: checked === true })} />
          {k('ai_match')}
        </OptionLabel>
        {column && answers.payees ? <p className="pl-7 text-xs text-muted-foreground">{k('ai_column_hint')}</p> : null}
      </div>
      {create ? (
        <OptionLabel indent>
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

export function CategoryStep(props: StepBodyProps) {
  const offered = useClassifyOffered(props.state.answers)
  const list = props.state.answers.extras.category !== null ? <DetailNames role="category" state={props.state} /> : null
  return <DetailStep role="category" list={list} offered={offered} {...props} />
}

export function PayeeStep(props: StepBodyProps) {
  const offered = useClassifyOffered(props.state.answers)
  // a column matched to the user's payees holds the bank's text, not payee names to find or create
  const names = props.state.answers.extras.payee !== null && !effectiveAi(props.state.answers, offered).payees
  const list = names ? <DetailNames role="payee" state={props.state} /> : null
  return <DetailStep role="payee" list={list} offered={offered} {...props} />
}
