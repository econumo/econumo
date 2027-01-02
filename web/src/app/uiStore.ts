import { create } from 'zustand'
import { METRICS, trackEvent } from '@/lib/metrics'
import { persist } from 'zustand/middleware'
import type { AccountDto } from '@/api/dto/account'
import type { ImportSuggestionDto, TransactionImportLinkDto } from '@/api/dto/imports'
import type { RecurringDto } from '@/api/dto/recurring'
import type { TransactionPrefill, TransactionType } from '@/api/dto/transaction'
import type { Id } from '@/api/types'
import type { RuleDiff } from '@/lib/importMatch'
import type { RecurringFormState } from '@/features/recurring/useRecurringForm'
import type { TransactionFormState } from '@/features/transactions/useTransactionForm'

// a queued import row being turned into a transaction: the dialog opens
// prefilled with the bank's data and, on save, posts import-queued-event
// (which links the row) instead of create-transaction
export interface ImportQueuedPrefill {
  linkId: Id
  type: TransactionType
  accountId: Id
  amount: string
  currency: string
  payee: string
  date: string
  /** from a pull source: the row is a bank account's, not a card's */
  pull: boolean
  /** a pull row's source and bank account ("Example Two · Savings"); absent for a card's row */
  origin?: string
}

export interface OpenTransactionParams {
  transaction?: TransactionPrefill
  type?: TransactionType
  accountId?: Id
  // present when the caller is posting a due recurring template — switches
  // TransactionDialog into posting mode (prefilled from the template, with a
  // recurringId sent alongside the created transaction)
  postRecurring?: RecurringDto
  importQueued?: ImportQueuedPrefill
  /** a recovered save reopened for edit: the user's edits laid over `transaction` */
  overlay?: Partial<TransactionFormState>
}

export interface OpenAccountParams {
  account?: AccountDto
  folderId?: Id | null
  /** what a new account's form starts with */
  name?: string
  currencyId?: Id
  /** a new account was created (not called on edit) */
  onCreated?: (account: AccountDto) => void
}

export interface OpenRecurringParams {
  recurring?: RecurringDto
  fromTransaction?: TransactionPrefill
  accountId?: Id
  /** a recovered save reopened for edit: the user's edits laid over `recurring` */
  overlay?: Partial<RecurringFormState>
}

/** a new debt; an existing one is opened on its review screen (`openDebtDetails`) */
export interface OpenDebtParams {
  /** the element the debt is attached to: a top-level expense category or an envelope */
  elementId: Id
  /** that element's budget: the debt is created there */
  budgetId: Id
}

export type DebtDetailsTab = 'overview' | 'balance' | 'settings' | 'danger'

export type RulePromptParams =
  | { kind: 'edit'; link: TransactionImportLinkDto; diff: RuleDiff }
  | { kind: 'suggestion'; suggestion: ImportSuggestionDto }

interface UiState {
  transactionModal: OpenTransactionParams | null
  openTransactionModal: (params: OpenTransactionParams) => void
  closeTransactionModal: () => void
  accountModal: OpenAccountParams | null
  openAccountModal: (params: OpenAccountParams) => void
  closeAccountModal: () => void
  recurringModal: OpenRecurringParams | null
  openRecurringModal: (params: OpenRecurringParams) => void
  closeRecurringModal: () => void
  debtModal: OpenDebtParams | null
  openDebtModal: (params: OpenDebtParams) => void
  closeDebtModal: () => void
  debtDetailsId: Id | null
  /** the review screen's tab it opens on: Finish setup opens straight on Settings */
  debtDetailsTab: DebtDetailsTab
  openDebtDetails: (id: Id, tab?: DebtDetailsTab) => void
  closeDebtDetails: () => void
  switchAccountPrompt: Id | null
  setSwitchAccountPrompt: (id: Id | null) => void
  rulePrompt: RulePromptParams | null
  setRulePrompt: (params: RulePromptParams | null) => void
  searchOpen: boolean
  openSearch: () => void
  closeSearch: () => void
  feedbackOpen: boolean
  /** the form's preselected type; Reports opens it on a feature request */
  feedbackType: FeedbackType
  /** where the form was opened from, sent with the message as a hidden field */
  feedbackTopic: FeedbackTopic
  openFeedback: (type?: FeedbackType, topic?: FeedbackTopic) => void
  closeFeedback: () => void
}

export type FeedbackType = 'feedback' | 'feature_request' | 'bug_report'
export type FeedbackTopic = 'general' | 'reports'

export const useUiStore = create<UiState>()((set) => ({
  transactionModal: null,
  openTransactionModal: (params) => set({ transactionModal: params }),
  closeTransactionModal: () => set({ transactionModal: null }),
  accountModal: null,
  openAccountModal: (params) => set({ accountModal: params }),
  closeAccountModal: () => set({ accountModal: null }),
  recurringModal: null,
  openRecurringModal: (params) => set({ recurringModal: params }),
  closeRecurringModal: () => set({ recurringModal: null }),
  debtModal: null,
  openDebtModal: (params) => set({ debtModal: params }),
  closeDebtModal: () => set({ debtModal: null }),
  debtDetailsId: null,
  debtDetailsTab: 'overview',
  openDebtDetails: (id, tab = 'overview') => set({ debtDetailsId: id, debtDetailsTab: tab }),
  closeDebtDetails: () => set({ debtDetailsId: null }),
  switchAccountPrompt: null,
  setSwitchAccountPrompt: (id) => set({ switchAccountPrompt: id }),
  rulePrompt: null,
  setRulePrompt: (params) => set({ rulePrompt: params }),
  searchOpen: false,
  openSearch: () => {
    trackEvent(METRICS.GLOBAL_SEARCH_OPEN)
    set({ searchOpen: true })
  },
  closeSearch: () => set({ searchOpen: false }),
  feedbackOpen: false,
  feedbackType: 'feedback',
  feedbackTopic: 'general',
  openFeedback: (type = 'feedback', topic = 'general') => {
    trackEvent(METRICS.FEEDBACK_OPEN, { type, topic })
    set({ feedbackOpen: true, feedbackType: type, feedbackTopic: topic })
  },
  closeFeedback: () => set({ feedbackOpen: false }),
}))

interface SidebarState {
  folderOpen: Record<Id, boolean>
  toggleFolder: (id: Id) => void
  collapsed: boolean
  toggleCollapsed: () => void
  appsOpen: boolean
  toggleApps: () => void
}

// Persisted separately (replaces the Vue ACCOUNT_FOLDERS_OPENED localStorage map).
export const useSidebarStore = create<SidebarState>()(
  persist(
    (set) => ({
      folderOpen: {},
      toggleFolder: (id) =>
        set((state) => {
          const next = !(state.folderOpen[id] ?? true)
          trackEvent(next ? METRICS.ACCOUNT_FOLDER_EXPAND : METRICS.ACCOUNT_FOLDER_COLLAPSE)
          return { folderOpen: { ...state.folderOpen, [id]: next } }
        }),
      // Desktop-only icon-rail mode, toggled by clicking the sidebar divider.
      collapsed: false,
      toggleCollapsed: () => set((state) => ({ collapsed: !state.collapsed })),
      appsOpen: true,
      toggleApps: () => set((state) => ({ appsOpen: !state.appsOpen })),
    }),
    { name: 'sidebarFolders' },
  ),
)
