import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { addChannelDevice, getPushSettings, removeChannelDevice } from '@/api/notification'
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

test('channelOf types the webpush channel', () => {
  const settings = {
    range: { from: 9, to: 22 },
    lowBalance: { enabled: true },
    channels: [{ provider: 'webpush', kind: 'device', available: true, publicKey: 'k', devices: [{ id: 'd', label: 'x', connectedAt: '', state: 'active', thisSession: true }] }],
  } as NotificationSettingsDto
  const channel = channelOf(settings, 'webpush')
  expect(channel?.devices[0].thisSession).toBe(true)
})
