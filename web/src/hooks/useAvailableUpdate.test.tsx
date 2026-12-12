import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { queryKeys } from '@/app/queryKeys'
import { useAvailableUpdate } from './useAvailableUpdate'

const getUpdateInfo = vi.hoisted(() => vi.fn())
vi.mock('@/api/system', () => ({ getUpdateInfo }))

function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(queryKeys.updateInfo, { version: 'v9.9.9', url: 'https://econumo.com/releases/v9.9.9/' })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  )
  return renderHook(() => useAvailableUpdate(), { wrapper })
}

beforeEach(() => {
  getUpdateInfo.mockReset()
  getUpdateInfo.mockResolvedValue({ version: 'v9.9.9', url: 'https://econumo.com/releases/v9.9.9/' })
  window.econumoConfig = { VERSION: 'v1.0.0' }
})

it('returns the cached update in a direct build', () => {
  const { result } = setup()
  expect(result.current).toEqual({ version: 'v9.9.9', url: 'https://econumo.com/releases/v9.9.9/' })
})

it.each(['mas', 'msstore'])('returns null and never fetches in a %s build', (channel) => {
  window.econumoConfig = { VERSION: 'v1.0.0', APP_MODE: 'desktop', DESKTOP_CHANNEL: channel }
  const { result } = setup()
  expect(result.current).toBeNull()
  expect(getUpdateInfo).not.toHaveBeenCalled()
})
