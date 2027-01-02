import type { Id } from '../types'
import type { AccountDto } from './account'
import type { TransactionBodyDto, TransactionDto, TransactionType } from './transaction'

export type BridgeProvider = `bridge:${string}`
export type PullProvider = 'simplefin' | BridgeProvider
/** a service of a bridge that speaks docs/econumo-bridges.md */
export type EBridgeProvider = `ebridge:${string}:${string}`
export type ImportProvider = 'apple-wallet' | PullProvider | EBridgeProvider
export type ImportCardState = 'mapped' | 'ignored' | 'unmapped'
export type ImportQueueReason = 'unmapped' | 'account_deleted' | 'no_access' | 'no_rate'
export type IngestStatus = 'created' | 'queued' | 'skipped' | 'duplicate' | 'failed'
export type ImportRunStatus = 'running' | 'completed' | 'partial' | 'failed'

export interface ImportBridgeDto {
  provider: BridgeProvider
  name: string
}

export interface ImportCardDto {
  externalAccountId: string
  externalName: string
  externalCurrency: string
  state: ImportCardState
  /** '' unless state === 'mapped' */
  accountId: Id | ''
  queuedCount: number
  tapCount: number
  /** "YYYY-MM-DD HH:mm:ss" of the newest event from this card, '' when none */
  lastSeenAt: string
}

export interface ImportSourceDto {
  id: Id
  provider: ImportProvider
  name: string
  status: string
  createdAt: string
  /** "YYYY-MM-DD HH:mm:ss" of the last non-failed sync, '' before the first */
  lastSyncedAt: string
  /** status of the newest run (sync, or a mapping change reprocessing queued taps); '' before the first run */
  lastRunStatus: '' | ImportRunStatus
  /** "YYYY-MM-DD HH:mm:ss": finish time of the newest run, its start while running; '' when none */
  lastRunAt: string
  /** first error message of the newest run; '' when none */
  lastRunError: string
  /** external account id of the first error; '' for a run-level error or no error */
  lastRunErrorAccountId: string
  /** error catalogue code of the first error ('' when it has none): render it, lastRunError is its English fallback */
  lastRunErrorCode: string
  /** opaque to the server; '' for push providers */
  credentialCiphertext: string
  cards: ImportCardDto[]
  /** a bridge's "Show pending transactions" switch; true for every other provider, absent from an older server */
  pendingEnabled?: boolean
  /** the sidebar button leaves the source alone this long after a sync; absent for Apple Wallet and from an older server */
  syncIntervalHours?: number
  /** ebridge sources only: what call-bridge must name; it changes when every device is signed out */
  connectionId?: string
  /** ebridge sources only: accounts came through the current connection, on any device */
  connected?: boolean
  /** ebridge sources only: a sync can run without the user */
  background?: boolean
  /** the service's name when the source has the name of its bank */
  via?: string
  /** ebridge sources only: the operator's name of the bridge */
  bridge?: string
}

export interface ImportRunErrorDto {
  /** '' for a run-level (bridge) error */
  externalAccountId: string
  message: string
  /** error catalogue code ('' when none): render it, message is its English fallback */
  code: string
}

export interface ImportRunDto {
  id: Id
  sourceId: Id
  provider: ImportProvider
  status: ImportRunStatus
  trigger: string
  importedCount: number
  matchedCount: number
  amountsUpdatedCount: number
  queuedCount: number
  skippedCount: number
  failedCount: number
  errors: ImportRunErrorDto[]
  startedAt: string
  /** '' while running */
  finishedAt: string
}

export interface ImportRunLinkDto {
  id: Id
  externalAccountId: string
  externalTransactionId: string
  /** '' for queued/skipped rows and for tombstones (transaction deleted since) */
  transactionId: Id | ''
  status: string
  externalPayee: string
  externalAmount: string
  externalCurrency: string
  externalPostedAt: string
}

export interface ImportRunDetailDto {
  item: ImportRunDto
  links: ImportRunLinkDto[]
}

export interface ImportSourceHistoryDto {
  /** newest first */
  items: ImportRunLinkDto[]
  hasMore: boolean
}

export interface ExternalAccountDto {
  externalAccountId: string
  externalName: string
  externalCurrency: string
  balance: string
  orgName: string
  state: ImportCardState
  accountId: Id | ''
}

export interface ImportCredentialKeyDto {
  wrappedDataKey: string
  kdf: string
  updatedAt: string
  /** names the key in the next change of it */
  revision: number
  /** '' for a key made before there were bank connections to lock with it */
  publicKey: string
  privateKeyCiphertext: string
}

export interface SetImportCredentialKeyDto {
  wrappedDataKey: string
  kdf: string
  publicKey?: string
  privateKeyCiphertext?: string
  /** the revision this one replaces, 0 for none */
  replaces: number
}

export interface SyncImportSourceResultDto {
  run: ImportRunDto
  accounts: ExternalAccountDto[]
  /** absent from an older server */
  pendingCount?: number
}

/** A row the bank has not booked yet: never a transaction, never in a balance. */
export interface ImportPendingTransactionDto {
  id: Id
  accountId: Id
  sourceId: Id
  sourceName: string
  payee: string
  description: string
  /** the bank's string, verbatim */
  amount: string
  currency: string
  /** UTC "YYYY-MM-DD HH:mm:ss", '' when the bank gave no time */
  date: string
  /** UTC "YYYY-MM-DD HH:mm:ss" of the last complete view, '' before one */
  checkedAt: string
}

/** link-account / ignore-account / unlink-account: the refreshed source, plus
    the conversion run when link-account drained a queue (null otherwise). */
export interface UpdateImportAccountDto {
  item: ImportSourceDto
  run: ImportRunDto | null
}

export interface IngestEventDto {
  status: IngestStatus
  /** '' for a duplicate (nothing new was stored) */
  eventId: Id | ''
}

export interface ImportQueuedEventDto {
  linkId: Id
  sourceId: Id
  externalAccountId: string
  /** '' while the card is unmapped */
  accountId: Id | ''
  payee: string
  amount: string
  currency: string
  type: TransactionType
  /** "YYYY-MM-DD HH:mm:ss" */
  postedAt: string
  reason: ImportQueueReason
}

export interface ImportFailedEventDto {
  eventId: Id
  sourceId: Id
  receivedAt: string
  error: string
  /** the raw body as received, for the "needs attention" panel */
  payload: string
}

export interface ImportQueueDto {
  queued: ImportQueuedEventDto[]
  skipped: ImportQueuedEventDto[]
  failed: ImportFailedEventDto[]
}

export interface ImportQueuedEventPayload {
  linkId: Id
  transaction: TransactionBodyDto
}

export interface ImportQueuedEventResultDto {
  item: TransactionDto
  accounts: AccountDto[]
}

export interface TransactionImportLinkDto {
  id: Id
  sourceId: Id
  provider: ImportProvider
  sourceName: string
  runId: Id | ''
  externalAccountId: string
  externalTransactionId: string
  externalPayee: string
  externalDescription: string
  externalAmount: string
  externalCurrency: string
  externalPostedAt: string
  status: string
  importedAt: string
  /** classification snapshot written at import time; '' / [] when nothing was applied */
  appliedCategoryId: Id | ''
  appliedPayeeId: Id | ''
  appliedTagId: Id | ''
  appliedLabelIds: Id[]
  appliedRuleId: Id | ''
}

export type ImportRuleAction = 'classify' | 'skip'
export type ImportRuleMatchField = 'description' | 'external_payee'
export type ImportRuleMatchType = 'exact' | 'contains' | 'prefix'
export type ImportRuleScope = 'run' | 'source' | 'all'

export interface ImportRuleSpecDto {
  /** '' = every source */
  sourceId: Id | ''
  action: ImportRuleAction
  matchField: ImportRuleMatchField
  matchType: ImportRuleMatchType
  matchValue: string
  isCaseSensitive: boolean
  categoryId: Id | ''
  payeeId: Id | ''
  tagId: Id | ''
  labelIds: Id[]
  priority: number
}

export interface ImportRuleDto extends ImportRuleSpecDto {
  id: Id
  createdAt: string
  updatedAt: string
}

export interface ImportRuleScopeDto {
  scope: ImportRuleScope
  runId: Id | ''
  scopeSourceId: Id | ''
}

export interface PreviewImportRuleDto {
  // every row the rule matches (the live counts)
  matched: number
  // the matched rows applying the rule would change (alreadyEdited counts among them); absent on older servers
  changes?: number
  alreadyEdited: number
}

export interface ImportSuggestionTransactionDto {
  transactionId: Id
  accountId: Id
  amount: string
  currency: string
  date: string
  externalPayee: string
}

export interface ImportSuggestionDto {
  id: Id
  matchField: ImportRuleMatchField
  matchText: string
  /** the type of every listed transaction; the category picker offers only categories of this type */
  type: 'income' | 'expense'
  categoryId: Id | ''
  payeeId: Id | ''
  /** a payee to create on save, for a well-known merchant the owner has no payee for; '' when none (payeeId is then '') */
  payeeName: string
  /** newest first */
  transactions: ImportSuggestionTransactionDto[]
}

export interface AcceptImportSuggestionDto {
  updated: number
}

export interface ApplyImportRuleDto {
  updated: number
  skipped: number
}

export interface ClassifyRowsOptionsDto {
  aiCategories: boolean
  newCategories: boolean
  aiPayees: boolean
  newPayees: boolean
}

export interface ClassifyRowInputDto {
  key: string
  type: 'expense' | 'income'
  text: string
  payee: string | null
}

export interface ClassifyRowsRequestDto {
  accountId: Id | null
  runId: Id
  options: ClassifyRowsOptionsDto
  rows: ClassifyRowInputDto[]
}

export type ClassifyBy = 'rule' | 'ai'

/** id null: a name the import creates (isNew) */
export interface ClassifyEntityDto {
  id: Id | null
  name: string
  by: ClassifyBy
  isNew: boolean
}

export interface ClassifyRefDto {
  id: Id
  name: string
}

export interface ClassifyRowResultDto {
  key: string
  skip: boolean
  skipRuleId: Id | null
  category: ClassifyEntityDto | null
  payee: ClassifyEntityDto | null
  tag: ClassifyRefDto | null
  labels: ClassifyRefDto[]
}

/** why the AI answered nothing: '' it ran, 'off' not asked or not allowed, 'limited' over the rate limit, 'failed' the provider failed */
export type ClassifyAiSkipped = '' | 'off' | 'limited' | 'failed'

export interface ClassifyRowsResultDto {
  rows: ClassifyRowResultDto[]
  aiSkipped: ClassifyAiSkipped
  aiCapped: number
  canCreate: boolean
}

export interface StartBridgeConnectionDto {
  sourceId: Id
  connectionId: string
  /** '' when the bridge takes readable answers */
  answerKey: string
}

export interface BridgeConnectionDto {
  connectionId: string
  revision: number
  /** '' while nothing is stored */
  ciphertext: string
  /** "YYYY-MM-DD HH:mm:ss" of the last sync from any device, '' before the first */
  lastRunAt: string
}

export interface CallBridgeRequestDto {
  sourceId: Id
  connectionId: string
  /** of the stored connection this starts from, then the newest an answer returned; 0 for none */
  revision: number
  session: string
  connection: string | null
  balancesOnly: boolean
  startDate?: string
  endDate?: string
  interactive: boolean
  ask?: string
  answers?: Record<string, string>
  answersSealed?: string
}

export type BridgeErrorCode = 'sign_in_again' | 'needs_user' | 'try_later' | 'unsupported'

export interface BridgeFieldDto {
  id: string
  type: 'text' | 'password' | 'code' | 'choice' | 'date'
  label: string
  hint: string
  options: { value: string; label: string }[]
}

/** Written by a bridge: every text is shown as plain text. */
export interface BridgeQuestionDto {
  id: string
  title: string
  text: string
  error: '' | 'wrong_answer' | 'code_expired'
  fields: BridgeFieldDto[]
  ok: boolean
  /** a PNG or JPEG data URL, '' when none */
  image: string
  resend: boolean
  link: { url: string; returns: boolean } | null
}

export interface CallBridgeResultDto {
  kind: 'ask' | 'accounts' | 'error'
  ask: BridgeQuestionDto | null
  /** 'busy' and 'outdated' come from Econumo itself: the bridge was not asked */
  error: '' | BridgeErrorCode | 'busy' | 'outdated'
  /** seconds, 0 when the bridge gave none */
  retryAfter: number
  /** the bridge did not answer: its session may still be open */
  noAnswer: boolean
  /** '' when the old one stays */
  connection: string
  /** of the connection above, which the server has already stored */
  revision: number
  answerKey: string
  accounts: ExternalAccountDto[]
  run: ImportRunDto | null
  pendingCount: number
}

export interface BankSearchItemDto {
  provider: EBridgeProvider
  name: string
  /** the intermediary the user needs an account with, '' for a direct connection */
  via: string
  /** the operator's name of the bridge; absent from an older server */
  bridge?: string
  logo: string
  needsNewerVersion: boolean
  signupUrl: string
  /** a page where the user can look whether the service knows their bank; absent from an older server */
  banksUrl?: string
  /** two-letter codes, where the service works; absent from an older server */
  countries?: string[]
  /** reaches many banks, more than it may list; absent from an older server */
  hub?: boolean
}

export interface BankSearchDto {
  items: BankSearchItemDto[]
  /** without a query: some banks are only found by one */
  moreBanks: boolean
}
