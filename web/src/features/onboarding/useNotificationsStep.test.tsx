import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import type { NotificationSettingsDto, WebPushChannelDto } from '@/api/dto/notification'
import { useCompleteOnboarding } from '@/features/user/queries'
import { isStandalone } from '@/features/install/installPrompt'
import { pushSupport, workerSupportsPush } from '@/features/notifications/push/support'
import { resetPushChannelForTests } from '@/features/notifications/push/usePushChannel'
import { writePushState } from '@/features/notifications/push/store'
import { onboardingProgress } from './onboardingProgress'
import { userWith } from './onboardingRoutes.test-utils'
import { useNotificationsStep } from './useNotificationsStep'
import { markNotificationsDone, skipNotifications, turnOnReminderStep, writeHandoff } from './notificationsStepApi'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))
vi.mock('@/features/install/installPrompt', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/features/install/installPrompt')>()), isStandalone: vi.fn(() => false) }))
vi.mock('@/features/notifications/push/support', () => ({ pushSupport: vi.fn(() => 'ios-install'), workerSupportsPush: vi.fn(async () => true), upcomingWorker: async () => null, isBrave: async () => false }))

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'
const ANDROID = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36'
const IPAD = 'Mozilla/5.0 (iPad; CPU OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'
const ANDROID_TABLET = 'Mozilla/5.0 (Linux; Android 15; SM-X910) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36'
const LINUX = 'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36'

const ua = vi.spyOn(navigator, 'userAgent', 'get')

let channel: WebPushChannelDto | null
let reminderOn: boolean
let settingsReads = 0

function settings(): NotificationSettingsDto {
  return {
    range: { from: 9, to: 22 },
    lowBalance: { enabled: true },
    reminder: { enabled: reminderOn, hour: 20 },
    channels: channel ? [channel] : [],
  }
}

function serveUser(option: string) {
  server.use(http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: userWith(option) } })))
}

function clientWith(option: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  queryClient.setQueryData(queryKeys.user, userWith(option))
  serveUser(option)
  return queryClient
}

function renderStep(queryClient: QueryClient) {
  return renderHook(() => useNotificationsStep(), {
    wrapper: ({ children }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
  })
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('tok', 'u1')
  resetPushChannelForTests()
  ua.mockReturnValue(IPHONE)
  channel = { provider: 'webpush', kind: 'device', available: true, publicKey: 'KEY', devices: [] }
  reminderOn = false
  settingsReads = 0
  vi.mocked(isStandalone).mockReturnValue(false)
  vi.mocked(pushSupport).mockReturnValue('ios-install')
  vi.mocked(workerSupportsPush).mockReset().mockResolvedValue(true)
  vi.mocked(trackEvent).mockClear()
  server.use(http.get('*/api/v1/notification/get-settings', () => {
    settingsReads++
    return HttpResponse.json({ success: true, message: '', data: settings() })
  }))
})

afterEach(() => {
  vi.useRealTimers()
})

describe('useNotificationsStep', () => {
  it('is hidden on a desktop browser, and reads nothing', () => {
    ua.mockReturnValue(LINUX)
    const { result } = renderStep(clientWith('categories'))
    expect(result.current.status).toBe('hidden')
    expect(settingsReads).toBe(0)
  })

  it('is hidden on a desktop browser even with the hand-off pending', () => {
    ua.mockReturnValue(LINUX)
    const { result } = renderStep(clientWith('~notifications,categories'))
    expect(result.current.status).toBe('hidden')
  })

  it('is hidden in the desktop app', () => {
    window.econumoConfig = { APP_MODE: 'desktop' }
    const { result } = renderStep(clientWith('~notifications'))
    expect(result.current.status).toBe('hidden')
  })

  it.each([['an iPad', IPAD], ['an Android tablet', ANDROID_TABLET]])('is hidden on %s', (_, agent) => {
    ua.mockReturnValue(agent)
    const { result } = renderStep(clientWith('categories'))
    expect(result.current.status).toBe('hidden')
  })

  it('shows the install screen on a phone browser when the server offers push', async () => {
    const { result } = renderStep(clientWith('categories'))
    expect(result.current.status).toBe('pending')
    await waitFor(() => expect(result.current.status).toBe('shown'))
    expect(result.current.screen).toBe('install')
    expect(result.current.handoffPending).toBe(false)
  })

  it('shows on an Android phone browser too', async () => {
    ua.mockReturnValue(ANDROID)
    vi.mocked(pushSupport).mockReturnValue('supported')
    const { result } = renderStep(clientWith('categories'))
    await waitFor(() => expect(result.current.status).toBe('shown'))
    expect(result.current.screen).toBe('install')
  })

  it('is hidden on a phone when the server offers no push', async () => {
    channel = { provider: 'webpush', kind: 'device', available: false, publicKey: '', devices: [] }
    const { result } = renderStep(clientWith('categories'))
    await waitFor(() => expect(result.current.status).toBe('hidden'))
  })

  it('stays shown with the hand-off pending after the server key is removed', async () => {
    channel = { provider: 'webpush', kind: 'device', available: false, publicKey: '', devices: [] }
    const { result } = renderStep(clientWith('~notifications,categories'))
    expect(result.current.status).toBe('shown')
    expect(result.current.screen).toBe('install')
    expect(result.current.handoffPending).toBe(true)
    await waitFor(() => expect(settingsReads).toBeGreaterThan(0))
    expect(result.current.status).toBe('shown')
  })

  it('is hidden once the reminder is on and this phone already gets push', async () => {
    vi.mocked(isStandalone).mockReturnValue(true)
    vi.mocked(pushSupport).mockReturnValue('supported')
    reminderOn = true
    channel = { provider: 'webpush', kind: 'device', available: true, publicKey: 'KEY', devices: [{ id: 'd1', label: 'iPhone', connectedAt: '2026-12-01 10:00:00', state: 'active', thisSession: true }] }
    writePushState('u1', { remembered: { deviceId: 'd1', endpointHash: 'h' } })
    const { result } = renderStep(clientWith('categories'))
    await waitFor(() => expect(result.current.status).toBe('hidden'))
  })

  it('shows the turn-on screen in the installed app once the worker answers', async () => {
    vi.mocked(isStandalone).mockReturnValue(true)
    vi.mocked(pushSupport).mockReturnValue('supported')
    const { result } = renderStep(clientWith('~notifications'))
    await waitFor(() => expect(result.current.status).toBe('shown'))
    expect(result.current.screen).toBe('turnOn')
  })

  it('turns into an error 5 s after a failed worker handshake, and Try again starts over', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(isStandalone).mockReturnValue(true)
    vi.mocked(pushSupport).mockReturnValue('supported')
    vi.mocked(workerSupportsPush).mockResolvedValue(false)
    const { result } = renderStep(clientWith('~notifications'))
    expect(result.current.screen).toBe('turnOn')
    await act(() => vi.advanceTimersByTimeAsync(4000))
    expect(result.current.status).toBe('pending')
    await act(() => vi.advanceTimersByTimeAsync(1500))
    expect(result.current.status).toBe('error')

    vi.mocked(workerSupportsPush).mockResolvedValue(true)
    act(() => result.current.retry())
    expect(result.current.status).toBe('pending')
    await waitFor(() => expect(result.current.status).toBe('shown'))
    expect(result.current.screen).toBe('turnOn')
  })

  it('in the installed app, a failed settings read is the error, and Try again with the settings back shows the step', async () => {
    vi.mocked(isStandalone).mockReturnValue(true)
    vi.mocked(pushSupport).mockReturnValue('supported')
    // the push channel's own read (the first) succeeds; only the settings query fails
    let reads = 0
    let failing = true
    server.use(
      http.get('*/api/v1/notification/get-settings', () =>
        ++reads > 1 && failing
          ? HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 })
          : HttpResponse.json({ success: true, message: '', data: settings() }),
      ),
    )
    const { result } = renderStep(clientWith('~notifications'))
    await waitFor(() => expect(result.current.channel).toBeDefined())
    await waitFor(() => expect(result.current.status).toBe('error'), { timeout: 2000 })
    failing = false
    act(() => result.current.retry())
    expect(result.current.status).toBe('pending')
    await waitFor(() => expect(result.current.status).toBe('shown'))
    expect(result.current.reminderHour).toBe(20)
  })

  it('in a phone browser, where the step is optional, a failed settings read leaves it out instead of failing', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    server.use(
      http.get('*/api/v1/notification/get-settings', () =>
        HttpResponse.json({ success: false, message: 'Boom', code: 0, exceptionType: 'x' }, { status: 500 }),
      ),
    )
    const { result } = renderStep(clientWith('categories'))
    await act(() => vi.advanceTimersByTimeAsync(5500))
    expect(result.current.status).toBe('hidden')
  })

  it('in the installed app with no marker, reads unsettled after 5 s give an error, not hidden', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(isStandalone).mockReturnValue(true)
    vi.mocked(pushSupport).mockReturnValue('supported')
    server.use(http.get('*/api/v1/notification/get-settings', () => new Promise<Response>(() => {})))
    const { result } = renderStep(clientWith('categories'))
    await act(() => vi.advanceTimersByTimeAsync(4000))
    expect(result.current.status).toBe('pending')
    await act(() => vi.advanceTimersByTimeAsync(1500))
    expect(result.current.status).toBe('error')
  })

  it('a read arriving after the 5 s bound does not flip a hidden step to shown until Try again', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let release!: () => void
    const late = new Promise<void>((r) => (release = r))
    server.use(http.get('*/api/v1/notification/get-settings', async () => {
      await late
      return HttpResponse.json({ success: true, message: '', data: settings() })
    }))
    const { result } = renderStep(clientWith('categories'))
    await act(() => vi.advanceTimersByTimeAsync(5500))
    expect(result.current.status).toBe('hidden')
    await act(async () => {
      release()
      await vi.advanceTimersByTimeAsync(100)
    })
    await waitFor(() => expect(result.current.channel).toBeTruthy())
    expect(result.current.reminderHour).toBe(20)
    expect(result.current.status).toBe('hidden')

    act(() => result.current.retry())
    await waitFor(() => expect(result.current.status).toBe('shown'))
  })
})

type Post = { path: string; body: unknown; key: string | null }

function recordPosts(answer: (post: Post, n: number) => Response | Promise<Response>) {
  const posts: Post[] = []
  const calls: string[] = []
  const handler = async ({ request }: { request: Request }) => {
    const post = { path: new URL(request.url).pathname, body: await request.json().catch(() => null), key: request.headers.get('Idempotency-Key') }
    posts.push(post)
    calls.push(`POST ${post.path.split('/').at(-1)}`)
    return answer(post, posts.length)
  }
  server.use(
    http.post('*/api/v1/onboarding/set-notifications-step', handler),
    http.post('*/api/v1/onboarding/turn-on-reminder', handler),
  )
  return { posts, calls }
}

const replay = () => HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })
const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })

describe('notificationsStepApi', () => {
  it('a lost hand-off answer: the retry replays under the same key and settles on the marker; Skip then uses its own key', async () => {
    const queryClient = clientWith('categories')
    const { posts, calls } = recordPosts((_, n) => {
      if (n === 1) return HttpResponse.error()
      if (n === 2) return replay()
      return ok({ user: userWith('~notifications,categories') })
    })
    const reads: string[] = []
    server.use(http.get('*/api/v1/user/get-user-data', () => {
      reads.push('GET')
      calls.push('GET user')
      return ok({ user: userWith('~notifications,categories') })
    }))

    await expect(writeHandoff(queryClient)).rejects.toBeTruthy()
    const user = await writeHandoff(queryClient)
    expect(calls).toEqual(['POST set-notifications-step', 'POST set-notifications-step', 'GET user'])
    expect(posts[0].key).toBeTruthy()
    expect(posts[1].key).toBe(posts[0].key)
    expect(posts.map((p) => p.body)).toEqual([{ state: 'handoff' }, { state: 'handoff' }])
    expect(onboardingProgress(user)).toBe('~notifications,categories')
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('~notifications,categories')

    server.use(http.post('*/api/v1/onboarding/set-notifications-step', async ({ request }) => {
      posts.push({ path: 'skip', body: await request.json(), key: request.headers.get('Idempotency-Key') })
      return ok({ user: userWith('!notifications,categories') })
    }))
    await skipNotifications(queryClient)
    expect(posts[2].body).toEqual({ state: 'skipped' })
    expect(posts[2].key).toBeTruthy()
    expect(posts[2].key).not.toBe(posts[0].key)
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('!notifications,categories')
  })

  it('a replay whose read does not show the operation sends it once more under a fresh key', async () => {
    const queryClient = clientWith('categories')
    const { posts } = recordPosts((_, n) => (n === 1 ? replay() : ok({ user: userWith('categories,notifications') })))
    const user = await markNotificationsDone(queryClient)
    expect(posts).toHaveLength(2)
    expect(posts[1].key).not.toBe(posts[0].key)
    expect(posts.map((p) => p.body)).toEqual([{ state: 'done' }, { state: 'done' }])
    expect(onboardingProgress(user)).toBe('categories,notifications')
  })

  it('each operation keeps its own key: a failed hand-off does not lend its key to Done', async () => {
    const queryClient = clientWith('categories')
    const { posts } = recordPosts((_, n) => (n === 1 ? HttpResponse.error() : ok({ user: userWith('categories,notifications') })))
    await expect(writeHandoff(queryClient)).rejects.toBeTruthy()
    await markNotificationsDone(queryClient)
    expect(posts[1].key).not.toBe(posts[0].key)
  })

  it('turn-on fires the reminder metric only when this call switched it on', async () => {
    const queryClient = clientWith('categories')
    recordPosts(() => ok({ user: userWith('categories,notifications'), turnedOn: true }))
    const result = await turnOnReminderStep(queryClient)
    expect(result.turnedOn).toBe(true)
    expect(trackEvent).toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_ON, { source: 'onboarding' })
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('categories,notifications')
  })

  it('turn-on does not fire the reminder metric when it changed nothing', async () => {
    const queryClient = clientWith('categories')
    recordPosts(() => ok({ user: userWith('categories,notifications'), turnedOn: false }))
    await turnOnReminderStep(queryClient)
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_ON, expect.anything())
  })

  it('turn-on answered by a replay settles on the done step and fires nothing', async () => {
    const queryClient = clientWith('categories')
    const { posts } = recordPosts(() => replay())
    serveUser('categories,notifications')
    const result = await turnOnReminderStep(queryClient)
    expect(posts).toHaveLength(1)
    expect(result.turnedOn).toBe(false)
    expect(onboardingProgress(result.user)).toBe('categories,notifications')
    expect(trackEvent).not.toHaveBeenCalledWith(METRICS.NOTIFICATION_REMINDER_ON, expect.anything())
  })

  it('a replay read showing a finished onboarding settles without sending again', async () => {
    const queryClient = clientWith('categories')
    const { posts } = recordPosts(() => replay())
    serveUser('completed')
    const user = await skipNotifications(queryClient)
    expect(posts).toHaveLength(1)
    expect(onboardingProgress(user)).toBeNull()
  })
})

describe('complete-onboarding', () => {
  it('sends skipHandoff and refetches the user when the server refuses', async () => {
    const queryClient = clientWith('~notifications,categories,accounts,plan')
    const bodies: unknown[] = []
    let reads = 0
    server.use(
      http.post('*/api/v1/user/complete-onboarding', async ({ request }) => {
        bodies.push(await request.json().catch(() => null))
        return HttpResponse.json({ success: false, message: 'Finish setting up on your phone, or skip it.', code: 400, errors: {} }, { status: 400 })
      }),
      http.get('*/api/v1/user/get-user-data', () => {
        reads++
        return ok({ user: userWith('~notifications,categories,accounts,plan,connect') })
      }),
    )
    const { result } = renderHook(() => useCompleteOnboarding(), {
      wrapper: ({ children }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
    })
    await expect(result.current.mutateAsync({ skipHandoff: true })).rejects.toMatchObject({ response: { status: 400 } })
    expect(bodies).toEqual([{ skipHandoff: true }])
    expect(reads).toBe(1)
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('~notifications,categories,accounts,plan,connect')
  })

  it('sends no skipHandoff unless asked', async () => {
    const queryClient = clientWith('categories,accounts,plan')
    const bodies: unknown[] = []
    server.use(http.post('*/api/v1/user/complete-onboarding', async ({ request }) => {
      bodies.push(await request.json().catch(() => null))
      return ok({ user: userWith('completed') })
    }))
    const { result } = renderHook(() => useCompleteOnboarding(), {
      wrapper: ({ children }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>,
    })
    await result.current.mutateAsync()
    expect(bodies).toEqual([{}])
  })
})
