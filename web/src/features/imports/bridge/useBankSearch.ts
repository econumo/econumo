import { useEffect, useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { searchBankList } from '@/api/imports'
import type { BankSearchItemDto } from '@/api/dto/imports'
import { queryKeys, TEN_MINUTES } from '@/app/queryKeys'
import { boundedRetry } from '../useBridges'

const PAUSE_MS = 400
const REMOTE_FROM = 3
const MAX_COUNTRIES = 8

/** The regions of the browser's languages put a bank of the user's country first. */
export function countryHint(languages: readonly string[] = navigator.languages ?? []): string {
  const regions = languages.flatMap((l) => {
    try {
      return new Intl.Locale(l).region ?? []
    } catch {
      return []
    }
  })
  return [...new Set(regions.filter((r) => /^[A-Z]{2}$/.test(r)))].slice(0, MAX_COUNTRIES).join(',')
}

/** the services of the operator's bridges, without a search */
export function useBridgeServices() {
  return useQuery({
    queryKey: queryKeys.bridgeServices,
    queryFn: ({ signal }) => searchBankList('', { country: countryHint(), signal }),
    staleTime: TEN_MINUTES,
    retry: boundedRetry,
  })
}

function usePaused(value: string): string {
  const [paused, setPaused] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setPaused(value), PAUSE_MS)
    return () => clearTimeout(timer)
  }, [value])
  return paused
}

/** What Econumo knows itself at once; what the bridges find elsewhere is added below it. */
export function useBankSearch(text: string): { items: BankSearchItemDto[]; searching: boolean; failed: boolean } {
  const query = text.trim()
  const paused = usePaused(query)
  const asksRemote = [...paused].length >= REMOTE_FROM
  const local = useQuery({
    queryKey: queryKeys.bankSearch(query, false),
    queryFn: ({ signal }) => searchBankList(query, { country: countryHint(), signal }),
    enabled: query !== '',
    placeholderData: keepPreviousData,
    gcTime: 0,
    retry: false,
  })
  const remote = useQuery({
    queryKey: queryKeys.bankSearch(paused, true),
    queryFn: ({ signal }) => searchBankList(paused, { remote: true, signal }),
    enabled: asksRemote && paused === query,
    gcTime: 0,
    retry: false,
  })
  if (query === '') {
    return { items: [], searching: false, failed: false }
  }
  const found = paused === query && asksRemote ? (remote.data?.items ?? []) : []
  return {
    items: [...(local.data?.items ?? []), ...found],
    searching: local.isFetching || paused !== query || (asksRemote && remote.isFetching),
    failed: local.isError || (paused === query && asksRemote && remote.isError),
  }
}
