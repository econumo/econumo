import { act, renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { readStatement, type ReadStatementDto } from '@/api/transaction'
import { useStatementRead, type PendingStatement } from './useStatementRead'

vi.mock('@/api/transaction', () => ({ readStatement: vi.fn() }))

const picked: PendingStatement = { file: new File(['%PDF-1.4'], 'march.pdf', { type: 'application/pdf' }), name: 'march.pdf', kind: 'pdf' }
const dto: ReadStatementDto = { rows: [['2026-01-02', 'Coffee', '-5.50']], currency: 'USD', complete: 1 }

function held() {
  let signal: AbortSignal | undefined
  let release: () => void = () => {}
  vi.mocked(readStatement).mockImplementation((_, opts) => {
    signal = opts?.signal
    return new Promise((resolve) => (release = () => resolve(dto)))
  })
  return { signal: () => signal, release: () => release() }
}

describe('useStatementRead', () => {
  beforeEach(() => {
    vi.mocked(readStatement).mockReset()
  })

  it('a double tap on Read with AI sends one read', async () => {
    const read = held()
    const onRead = vi.fn()
    const { result } = renderHook(() => useStatementRead(true, onRead))
    act(() => result.current.offer(picked))
    const confirm = result.current.confirm
    await act(async () => {
      void confirm()
      void confirm()
    })
    expect(readStatement).toHaveBeenCalledTimes(1)
    await act(async () => read.release())
    expect(onRead).toHaveBeenCalledTimes(1)
  })

  it('unmounting stops the read and drops its answer', async () => {
    const read = held()
    const onRead = vi.fn()
    const { result, unmount } = renderHook(() => useStatementRead(true, onRead))
    act(() => result.current.offer(picked))
    await act(async () => {
      void result.current.confirm()
    })
    unmount()
    expect(read.signal()?.aborted).toBe(true)
    await act(async () => read.release())
    expect(onRead).not.toHaveBeenCalled()
  })
})
