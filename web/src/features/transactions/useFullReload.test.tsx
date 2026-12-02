import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import { markForReload } from '@/lib/transactionStore'
import { useFullReload } from './useFullReload'

vi.mock('sonner', () => ({ toast: vi.fn() }))
vi.mock('@/lib/transactionStore', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/transactionStore')>()),
  markForReload: vi.fn(async () => {}),
}))

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={new QueryClient()}>{children}</QueryClientProvider>
}

afterEach(() => {
  onlineManager.setOnline(true)
  vi.clearAllMocks()
})

it('is refused while the query client is offline, whatever navigator.onLine says', async () => {
  onlineManager.setOnline(false)
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(toast).toHaveBeenCalledTimes(1)
  expect(markForReload).not.toHaveBeenCalled()
})

it('reloads while the query client is online even if the browser reports offline', async () => {
  onlineManager.setOnline(true)
  const offline = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
  onTestFinished(() => offline.mockRestore())
  const { result } = renderHook(() => useFullReload(), { wrapper })
  await result.current('settings')
  expect(markForReload).toHaveBeenCalled()
})
