import { keepPreviousData, useQuery } from '@tanstack/react-query'
import * as reportApi from '@/api/report'
import type { FlowReportDto, NetWorthReportDto } from '@/api/dto/report'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'

export function flowReportQuery(params: reportApi.FlowParams) {
  const { from, to, groupBy, step, compareYear, labelIds } = params
  return {
    queryKey: [...queryKeys.reportFlow, from ?? '', to ?? '', groupBy ?? '', step ?? '', compareYear ?? '', ...(labelIds ? [labelIds] : [])],
    queryFn: () => reportApi.getFlowReport({ from, to, groupBy, step, compareYear, ...(labelIds && { labelIds }) }),
    staleTime: TEN_MINUTES,
  }
}

export function useFlowReport(params: reportApi.FlowParams & { enabled?: boolean }) {
  return useQuery<FlowReportDto>({ ...flowReportQuery(params), placeholderData: keepPreviousData, enabled: params.enabled ?? true })
}

export function useNetWorthReport(params: reportApi.ReportParams) {
  const { from, to } = params
  return useQuery<NetWorthReportDto>({
    queryKey: [...queryKeys.reportNetWorth, from ?? '', to ?? ''],
    queryFn: () => reportApi.getNetWorthReport({ from, to }),
    staleTime: TEN_MINUTES,
    placeholderData: keepPreviousData,
  })
}
