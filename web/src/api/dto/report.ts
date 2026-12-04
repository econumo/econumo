import type { Id } from '../types'

export type GroupBy = 'category' | 'tag' | 'payee'

export interface ReportScope {
  budgetId: Id | null
}

export interface ReportChildRowDto {
  id: Id
  kind: string
  name: string
  icon: string
  isArchived: number
  amounts: string[]
}

export interface ReportRowDto {
  id: Id
  kind: string
  name: string
  icon: string
  isArchived: number
  ownerUserId: Id | null
  amounts: string[]
  /** budget scope only, "" = no plan; empty array in the my-accounts scope */
  planned: string[]
  children: ReportChildRowDto[]
}

export interface FlowReportDto {
  labelIds?: Id[]
  spending?: SpendingDto
  currencyId: Id
  months: string[]
  expense: ReportRowDto[]
  income: ReportRowDto[]
  transfersIn: string[]
  transfersOut: string[]
  savings: ReportRowDto[]
}

export interface NetWorthAccountDto {
  id: Id
  name: string
  icon: string
  currencyId: Id
  ownerUserId: Id
  /** budget scope only: a savings member of the budget */
  isSavings?: number
  balances: string[]
}

export interface NetWorthReportDto {
  currencyId: Id
  months: string[]
  accounts: NetWorthAccountDto[]
}

export interface SpendingBucketDto {
  yearChange?: string
  yearPct?: number
  first: string
  last: string
  total: string
  previous: string
  projected: string | null
  planned: string | null
}

export interface SpendingRowDto {
  comparisonTotal?: string
  ownerUserId?: Id
  id: string
  kind: string
  name: string
  icon: string
  folderId?: string
  folderName?: string
  total: string
  previous: string
  change: string
  pct: number | null
  share: number
  monthlyAvg: string
  buckets: SpendingBucketDto[]
  children: SpendingRowDto[]
}

export interface SpendingSideDto {
  summary: SpendingRowDto
  rows: SpendingRowDto[]
  other: SpendingRowDto
}

export interface SpendingDto {
  comparisonKind?: 'inRangeYears'
  laterFrom?: string
  laterTo?: string
  estimateMonths?: number
  step?: 'month' | 'quarter' | 'year'
  through?: string
  previousThrough?: string
  from: string
  to: string
  previousFrom: string
  previousTo: string
  comparable: boolean
  expense: SpendingSideDto
  income: SpendingSideDto
}
