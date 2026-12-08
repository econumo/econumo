import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { api } from '@/api/client'
import { PUSH_TIMEOUT_MS, TEST_SEND_TIMEOUT_MS, addChannelDevice, getPushSettings, removeChannelDevice, sendTestNotification } from '@/api/notification'
import type { AddChannelDeviceBody, NotificationSettingsDto } from '@/api/dto/notification'
import { backendHost, clearBackendHost, selfHosted } from '@/lib/config'
import { channelOf } from './queries'

const body: AddChannelDeviceBody = {
  provider: 'webpush',
  publicKey: 'k',
  subscription: { endpoint: 'https://push.example/1', keys: { p256dh: 'p', auth: 'a' } },
  label: 'Mac · Safari',
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  localStorage.setItem('token', 'tok1')
})

afterEach(() => clearBackendHost())

test('a guarded call sends the token it was decided under, and a fresh Idempotency-Key each time', async () => {
  const seen: Array<{ auth: string | null; key: string | null; body: unknown }> = []
  server.use(http.post('*/api/v1/notification/add-channel-device', async ({ request }) => {
    seen.push({ auth: request.headers.get('authorization'), key: request.headers.get('idempotency-key'), body: await request.json() })
    return HttpResponse.json({ success: true, message: '', data: { result: 'taken' } })
  }))
  expect(await addChannelDevice({ token: 'tok1' }, body)).toEqual({ result: 'taken' })
  await addChannelDevice({ token: 'tok1' }, body)
  expect(seen[0].auth).toBe('Bearer tok1')
  expect(seen[0].body).toEqual(body)
  expect(seen[0].key).toBeTruthy()
  expect(seen[0].key).not.toBe(seen[1].key)
})

test('a token swapped before the interceptor runs never reaches the network', async () => {
  const handler = vi.fn(() => HttpResponse.json({ success: true, message: '', data: {} }))
  server.use(http.post('*/api/v1/notification/remove-channel-device', handler))
  const call = removeChannelDevice({ token: 'tok1' }, { provider: 'webpush', deviceId: 'd' })
  localStorage.setItem('token', 'tok2')
  await expect(call).rejects.toThrow()
  expect(handler).not.toHaveBeenCalled()
})

test('a call after the API host moved to another origin is rejected', async () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: true }
  selfHosted(true)
  backendHost('https://other.example')
  const handler = vi.fn(() => HttpResponse.json({ success: true, message: '', data: { channels: [] } }))
  server.use(http.get('*/api/v1/notification/get-settings', handler))
  await expect(getPushSettings({ token: 'tok1' })).rejects.toThrow()
  expect(handler).not.toHaveBeenCalled()
})

test('every push call carries the push timeout', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ data: { data: { result: 'taken' } } })
  const get = vi.spyOn(api, 'get').mockResolvedValue({ data: { data: { channels: [] } } })
  try {
    await addChannelDevice({ token: 'tok1' }, body)
    await removeChannelDevice({ token: 'tok1' }, { provider: 'webpush', deviceId: 'd' })
    await getPushSettings({ token: 'tok1' })
    expect(PUSH_TIMEOUT_MS).toBe(15000)
    expect(post.mock.calls.map((c) => c[2]?.timeout)).toEqual([15000, 15000])
    expect(get.mock.calls[0][1]?.timeout).toBe(15000)
  } finally {
    post.mockRestore()
    get.mockRestore()
  }
})

test('a push test is sent only as the token it was decided under; a Telegram test as the current session', async () => {
  const seen: Array<{ auth: string | null; body: unknown }> = []
  server.use(http.post('*/api/v1/notification/send-test-notification', async ({ request }) => {
    seen.push({ auth: request.headers.get('authorization'), body: await request.json() })
    return HttpResponse.json({ success: true, message: '', data: { result: 'sent' } })
  }))
  expect(await sendTestNotification({ provider: 'webpush', deviceId: 'd1' }, { token: 'tok1' })).toEqual({ result: 'sent' })
  expect(await sendTestNotification({ provider: 'telegram' })).toEqual({ result: 'sent' })
  expect(seen).toEqual([
    { auth: 'Bearer tok1', body: { provider: 'webpush', deviceId: 'd1' } },
    { auth: 'Bearer tok1', body: { provider: 'telegram' } },
  ])

  const call = sendTestNotification({ provider: 'webpush', deviceId: 'd1' }, { token: 'tok1' })
  localStorage.setItem('token', 'tok2')
  await expect(call).rejects.toThrow()
  await expect(sendTestNotification({ provider: 'webpush', deviceId: 'd1' })).rejects.toThrow()
  expect(seen).toHaveLength(2)
})

test('both test sends wait 20 s, and only the push one is guarded', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ data: { data: { result: 'sent' } } })
  try {
    await sendTestNotification({ provider: 'webpush', deviceId: 'd1' }, { token: 'tok1' })
    await sendTestNotification({ provider: 'telegram' })
    expect(TEST_SEND_TIMEOUT_MS).toBe(20000)
    expect(post.mock.calls.map((c) => c[2])).toEqual([{ pushToken: 'tok1', timeout: 20000 }, { timeout: 20000 }])
  } finally {
    post.mockRestore()
  }
})

test('channelOf types the webpush channel', () => {
  const settings = {
    range: { from: 9, to: 22 },
    lowBalance: { enabled: true },
    channels: [{ provider: 'webpush', kind: 'device', available: true, publicKey: 'k', devices: [{ id: 'd', label: 'x', connectedAt: '', state: 'active', thisSession: true }] }],
  } as NotificationSettingsDto
  const channel = channelOf(settings, 'webpush')
  expect(channel?.devices[0].thisSession).toBe(true)
})
