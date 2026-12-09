import type { TFunction } from 'i18next'
import { pluralPick } from '@/lib/plural'
import { applyDecimalText } from '@/lib/numberFormat/apply'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import { formatDay } from './accountView'
import { inPhrase, roleLabel } from './columnLabels'
import type { AiChoices, PreparedRow, StepId, WizardAnswers } from './prepare'
import { firstDistinct, missingAnswer, nameKey } from './wizard'

const SUMMARY_AMOUNTS = 2
const SUMMARY_NAMES = 2

export interface SummaryContext {
  answers: WizardAnswers
  rows: PreparedRow[]
  /** an existing account's name and currency */
  account: (id: string) => { name: string; code: string; fractionDigits: number } | null
  currency: (id: string) => { code: string; fractionDigits: number } | null
  t: TFunction
  language: string
  recipe: NumberRecipe
  /** what the AI is asked for, as the import offers it */
  ai?: AiChoices
}

// Rows spread over accounts named in a column have no one currency: two decimals then.
function amountDecimals({ answers: { account }, ...ctx }: SummaryContext): number {
  if (account?.kind === 'existing') return ctx.account(account.accountId)?.fractionDigits ?? 2
  if (account?.kind === 'new') return ctx.currency(account.currencyId)?.fractionDigits ?? 2
  return 2
}

/** a step's answer in plain words, shown under its name in the step list */
export function stepSummary(step: Exclude<StepId, 'file'>, ctx: SummaryContext): string {
  const { answers, rows, t, language } = ctx
  const k = (key: string, vars?: Record<string, unknown>) => t(`transactions.import_wizard.summary.${key}`, vars)
  switch (step) {
    case 'account': {
      const { account } = answers
      if (account?.kind === 'new') return account.name.trim() === '' ? k('name_new_account') : k('new_account', { name: account.name, currency: ctx.currency(account.currencyId)?.code ?? '' })
      if (account?.kind === 'existing') {
        const found = ctx.account(account.accountId)
        return found ? `${found.name} · ${found.code}` : k('not_chosen')
      }
      if (account?.kind === 'column') {
        const names = new Map<string, string>()
        for (const row of rows) if (row.account !== null && !names.has(nameKey(row.account))) names.set(nameKey(row.account), row.account.trim())
        const [first] = names.values()
        if (first === undefined) return k('not_chosen')
        return names.size === 1 ? k('from_account', { name: first }) : pluralPick(k('from_accounts', { name: first }), names.size - 1, language)
      }
      return k('not_chosen')
    }
    case 'date': {
      if (answers.date.column === null) return k('not_chosen')
      const first = rows.find((row) => row.date !== null)
      return first?.date ? formatDay(first.date, language) : k('not_chosen')
    }
    case 'amount': {
      if (missingAnswer('amount', answers)) return k('not_chosen')
      const decimals = amountDecimals(ctx)
      // the text, not a decimal: a file's amount may carry more digits than the money path keeps
      const amounts = rows
        .filter((row) => row.amount !== null)
        .slice(0, SUMMARY_AMOUNTS)
        .map((row) => {
          const amount = row.amount as string
          const plus = !amount.startsWith('-') && /[1-9]/.test(amount) ? '+' : ''
          return plus + applyDecimalText(amount, ctx.recipe, '', decimals, 20)
        })
      return amounts.length > 0 ? amounts.join(' · ') : k('not_chosen')
    }
    case 'description': {
      if (answers.description === null) return k('none')
      return firstDistinct(rows, (row) => row.description, 1).values[0] ?? k('none')
    }
    case 'category':
    case 'payee': {
      if (answers.extras[step] === null) return ctx.ai?.[step === 'category' ? 'categories' : 'payees'] ? k('by_ai') : k('nothing')
      // a payee column matched to the user's payees is the bank's text, not names to show
      if (step === 'payee' && ctx.ai?.payees) return k('by_ai')
      const { values } = firstDistinct(rows, (row) => row[step], SUMMARY_NAMES)
      return values.length > 0 ? values.join(' · ') : k('nothing')
    }
    case 'extras': {
      const roles = (['tag', 'labels'] as const).filter((role) => answers.extras[role] !== null)
      return roles.length > 0 ? k('with', { list: roles.map((role) => inPhrase(roleLabel(role, t), language)).join(', ') }) : k('nothing_extra')
    }
    case 'preview': {
      const skipped = rows.filter((row) => row.status === 'skipped').length
      return pluralPick(k('check', { skipped }), rows.length - skipped, language)
    }
  }
}
