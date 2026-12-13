import { act, renderHook, waitFor } from '@testing-library/react'
import { onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { refreshPushChannel, resetPushChannelForTests, usePushChannel } from './usePushChannel'

vi.mock('./support', () => ({ pushSupport: () => 'supported', workerSupportsPush: async () => true, upcomingWorker: async () => null, isBrave: async () => false }))

function settings(publicKey: string) {
  return HttpResponse.json({ success: true, message: '', data: { range: { from: 9, to: 22 }, lowBalance: { enabled: true }, channels: [{ provider: 'webpush', kind: 'device', available: true, publicKey, devices: [] }] } })
}

let answers: (() => Promise<Response>)[]

beforeEach(() => {
  localStorage.clear()
  resetPushChannelForTests()
  setToken('tok', 'u1')
  answers = []
  server.use(http.get('*/api/v1/notification/get-settings', () => answers.shift()!()))
})

function deferred() {
  let release!: () => void
  const promise = new Promise<void>((r) => {
    release = r
  })
  return { promise, release }
}

it('keeps an earlier success when a later overlapping read fails', async () => {
  const slow = deferred()
  answers.push(async () => {
    await slow.promise
    return settings('EARLY')
  })
  answers.push(async () => HttpResponse.json({}, { status: 500 }))
  const { result } = renderHook(() => usePushChannel())
  const later = refreshPushChannel()
  await later
  expect(result.current.held).toBeUndefined()
  slow.release()
  await waitFor(() => expect(result.current.held?.channel?.publicKey).toBe('EARLY'))
})

it('lets a newer success supersede an older one that answers later', async () => {
  const slow = deferred()
  answers.push(async () => {
    await slow.promise
    return settings('OLD')
  })
  answers.push(async () => settings('NEW'))
  const { result } = renderHook(() => usePushChannel())
  await refreshPushChannel()
  await waitFor(() => expect(result.current.held?.channel?.publicKey).toBe('NEW'))
  slow.release()
  await new Promise((r) => setTimeout(r, 30))
  expect(result.current.held?.channel?.publicKey).toBe('NEW')
})

describe('a failed first read', () => {
  afterEach(() => {
    vi.useRealTimers()
    onlineManager.setOnline(true)
  })

  it('is read again on reconnect', async () => {
    answers.push(async () => HttpResponse.json({}, { status: 500 }))
    answers.push(async () => settings('BACK'))
    const { result } = renderHook(() => usePushChannel())
    await waitFor(() => expect(answers).toHaveLength(1))
    await new Promise((r) => setTimeout(r, 20))
    expect(result.current.held).toBeUndefined()
    act(() => onlineManager.setOnline(false))
    act(() => onlineManager.setOnline(true))
    await waitFor(() => expect(result.current.held?.channel?.publicKey).toBe('BACK'))
  })

  it('is read again on a timer, and only while nothing is held', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    answers.push(async () => HttpResponse.json({}, { status: 500 }))
    answers.push(async () => settings('LATER'))
    const { result } = renderHook(() => usePushChannel())
    await waitFor(() => expect(answers).toHaveLength(1))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000)
    })
    await waitFor(() => expect(result.current.held?.channel?.publicKey).toBe('LATER'))
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(answers).toHaveLength(0)
  })
})
