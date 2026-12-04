import { api, apiUrl } from './client'
import type { Id } from './types'
import type { FlowReportDto, GroupBy, NetWorthReportDto } from './dto/report'

interface Envelope<T> {
  data: T
}

export interface ReportParams {
  budgetId: Id | null
  from?: string
  to?: string
}

function query(entries: Record<string, string | null | undefined>): string {
  const qs = new URLSearchParams()
  for (const [k, v] of Object.entries(entries)) {
    if (v) qs.set(k, v)
  }
  const s = qs.toString()
  return s ? `?${s}` : ''
}

export interface FlowParams extends ReportParams {
  groupBy?: GroupBy
  step?: 'auto' | 'month' | 'quarter' | 'year'
  labelIds?: string
  compareYear?: string
}

export async function getFlowReport(p: FlowParams): Promise<FlowReportDto> {
  const response = await api.get<Envelope<{ item: FlowReportDto }>>(
    apiUrl(`/api/v1/report/get-flow-report${query({ budgetId: p.budgetId, from: p.from, to: p.to, groupBy: p.groupBy, step: p.step, compareYear: p.compareYear, labelIds: p.labelIds })}`),
  )
  const item = response.data.data.item
  // An older server ignores labelIds. Caching its range total under a filtered
  // key would keep showing the wrong figure even after the backend upgrades.
  if (p.labelIds && !Array.isArray(item.labelIds)) throw new Error('Flow report lacks applied label IDs')
  return item
}

export async function getNetWorthReport(p: ReportParams): Promise<NetWorthReportDto> {
  const response = await api.get<Envelope<{ item: NetWorthReportDto }>>(
    apiUrl(`/api/v1/report/get-net-worth-report${query({ budgetId: p.budgetId, from: p.from, to: p.to })}`),
  )
  return response.data.data.item
}
