import { useCallback } from 'react'
import { exchange } from '@/lib/exchange'
import { useCurrencies, useCurrencyRates } from './queries'

export function useExchange(enabled = true) {
  const { data: rates } = useCurrencyRates(enabled)
  const { data: currencies } = useCurrencies(enabled)
  return useCallback(
    (fromCurrencyId: string, toCurrencyId: string, amount: string): string =>
      exchange(fromCurrencyId, toCurrencyId, amount, rates ?? [], currencies ?? []),
    [rates, currencies],
  )
}
