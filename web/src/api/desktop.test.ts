import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import * as desktopApi from './desktop'

beforeEach(() => {
  sessionStorage.setItem('econumo.desktopKey', 'key-1')
})

it('getProfileList sends the key and unwraps items', async () => {
  let key: string | null = null
  server.use(
    http.get('*/api/v1/desktop/get-profile-list', ({ request }) => {
      key = request.headers.get('X-Econumo-Desktop-Key')
      return HttpResponse.json({ success: true, message: '', data: { items: [{ id: 'u1', name: 'Ada', avatar: 'a:b', hasPassword: 1 }] } })
    }),
  )
  const items = await desktopApi.getProfileList()
  expect(key).toBe('key-1')
  expect(items[0].hasPassword).toBe(1)
})

it.each([
  ['open-profile', () => desktopApi.openProfile({ id: 'u1', password: 'p' }), { id: 'u1', password: 'p' }],
  ['create-profile', () => desktopApi.createProfile({ name: 'N', email: 'e@x.test' }), { name: 'N', email: 'e@x.test' }],
])('%s sends the key and returns the raw body', async (path, call, expected) => {
  let key: string | null = null
  let body: unknown
  server.use(
    http.post('*/api/v1/desktop/' + path, async ({ request }) => {
      key = request.headers.get('X-Econumo-Desktop-Key')
      body = await request.json()
      return HttpResponse.json({ token: 't', user: { id: 'u1' } })
    }),
  )
  const result = await call()
  expect(key).toBe('key-1')
  expect(body).toEqual(expected)
  expect(result.token).toBe('t')
})

it.each([
  ['set-password', () => desktopApi.setPassword({ password: 'p' })],
  ['remove-password', () => desktopApi.removePassword({ password: 'p' })],
])('%s sends the key', async (path, call) => {
  let key: string | null = null
  server.use(
    http.post('*/api/v1/desktop/' + path, ({ request }) => {
      key = request.headers.get('X-Econumo-Desktop-Key')
      return HttpResponse.json({ success: true, message: '', data: [] })
    }),
  )
  await call()
  expect(key).toBe('key-1')
})

it('rejects at once without a desktop key', async () => {
  sessionStorage.clear()
  await expect(desktopApi.getProfileList()).rejects.toThrow('desktop key missing')
  await expect(desktopApi.openProfile({ id: 'u1' })).rejects.toThrow('desktop key missing')
})
