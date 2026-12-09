import { act, renderHook } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import i18n from '@/app/i18n'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { fixtureUser } from '@/test/fixtures'
import { recipeJson, type NumberRecipe } from '@/lib/numberFormat/recipe'
import { useMoneyFormat } from './useMoneyFormat'

const DE: NumberRecipe = { locale: 'de-DE', decimal: ',', group: '.', groupSizes: [3], minGrouping: 1, symbol: 'after', space: true }
const EUR = { symbol: '€', code: 'EUR', fractionDigits: 2 }

function wrapperWith(format: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  const options = fixtureUser.options.filter((o) => o.name !== 'number_format')
  queryClient.setQueryData(queryKeys.user, { ...fixtureUser, options: [...options, { name: 'number_format', value: format }] } as CurrentUserDto)
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

afterEach(async () => {
  await act(() => i18n.changeLanguage('en'))
})

describe('useMoneyFormat', () => {
  it('binds the stored recipe and follows the UI language', async () => {
    const { result, rerender } = renderHook(() => useMoneyFormat(), { wrapper: wrapperWith(recipeJson(DE)) })
    expect(result.current.exact('1234.5', EUR)).toBe('1.234,50 €')
    expect(result.current.short('1234567', EUR)).toBe('1,2M €')
    const first = result.current
    rerender()
    expect(result.current).toBe(first)

    await act(() => i18n.changeLanguage('ru'))
    expect(result.current.short('1234567', EUR)).toBe('1,2 млн €')
    expect(result.current).not.toBe(first)
  })

  it('editable is pure', () => {
    const { result } = renderHook(() => useMoneyFormat(), { wrapper: wrapperWith(recipeJson(DE)) })
    expect(result.current.editable('-1000000000.00000001')).toBe('-1000000000.00000001')
  })
})
