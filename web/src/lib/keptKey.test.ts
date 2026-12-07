import { http, HttpResponse } from 'msw'
import { api, apiUrl, writeConfig } from '@/api/client'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { KeptKey, classify, sendWithKeptKey } from './keptKey'

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@/app/routerRef', () => ({ navigateTo: vi.fn() }))

const URL = '*/api/v1/test/kept-write'

type Reply = () => Response | Promise<Response>

const ok: Reply = () => HttpResponse.json({ success: true, message: '', data: { item: 'saved' } })
// the real replay envelope: translated message, numeric code, empty errors, no string code
const replay = (resourceId?: string): Reply => () =>
  HttpResponse.json(
    { success: false, message: 'Этот запрос уже выполнен.', code: 409, errors: {}, ...(resourceId ? { resourceId } : {}) },
    { status: 409 },
  )
const refusal: Reply = () =>
  HttpResponse.json(
    { success: false, message: 'Form validation error', code: 400, errors: { expectedNextPaymentAt: ['This payment was already posted or skipped.'] } },
    { status: 400 },
  )
const status = (code: number): Reply => () => HttpResponse.json({ success: false, message: 'x', code: 0 }, { status: code })
const network: Reply = () => HttpResponse.error()

// replies in order; the last one repeats
function serve(...replies: Reply[]): string[] {
  const keys: string[] = []
  server.use(
    http.post(URL, ({ request }) => {
      keys.push(request.headers.get('Idempotency-Key') ?? '')
      const reply = replies[Math.min(keys.length - 1, replies.length - 1)]
      return reply()
    }),
  )
  return keys
}

const send = async (key: string) => {
  const response = await api.post<{ data: { item: string } }>(apiUrl('/api/v1/test/kept-write'), {}, writeConfig({ idempotencyKey: key }))
  return response.data.data.item
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('eco_ses_test', 'u1')
})

it('a 2xx is ok under the key it was sent with', async () => {
  const keys = serve(ok)
  const kk = new KeptKey()
  const first = kk.key()
  expect(await sendWithKeptKey(kk, send)).toEqual({ kind: 'ok', data: 'saved' })
  expect(keys).toEqual([first])
  expect(kk.kept).toBe(false)
})

it.each([
  ['with resourceId', 'tx-1', 'tx-1'],
  ['without resourceId', undefined, null],
])('a 409 replay %s is a replay: same key, no second send', async (_label, resourceId, expected) => {
  const keys = serve(replay(resourceId))
  const kk = new KeptKey()
  const first = kk.key()
  expect(await sendWithKeptKey(kk, send)).toEqual({ kind: 'replay', resourceId: expected })
  expect(keys).toEqual([first])
  expect(kk.key()).toBe(first)
})

it.each([
  ['402', status(402)],
  ['401', status(401)],
  ['429', status(429)],
  ['500', status(500)],
  ['503', status(503)],
  ['no answer', network],
])('%s after the send is unsettled and keeps the key', async (_label, reply) => {
  const keys = serve(reply)
  const kk = new KeptKey()
  const first = kk.key()
  const answer = await sendWithKeptKey(kk, send)
  expect(answer.kind).toBe('unsettled')
  expect(keys).toEqual([first])
  expect(kk.kept).toBe(true)
  expect(kk.key()).toBe(first)
})

it('a refusal while not kept rotates the key for the next Save, with no resend', async () => {
  const keys = serve(refusal)
  const kk = new KeptKey()
  const first = kk.key()
  const answer = await sendWithKeptKey(kk, send)
  expect(answer.kind).toBe('refused')
  expect(keys).toEqual([first])
  expect(kk.kept).toBe(false)
  expect(kk.key()).not.toBe(first)
})

it.each([
  ['2xx', ok, 'ok'],
  ['409', replay('r-1'), 'replay'],
  ['another refusal', refusal, 'refused'],
])('a refusal under a kept key resends once under the same key, then %s', async (_label, second, kind) => {
  const keys = serve(network, refusal, second)
  const kk = new KeptKey()
  const first = kk.key()
  await sendWithKeptKey(kk, send)
  const answer = await sendWithKeptKey(kk, send)
  expect(answer.kind).toBe(kind)
  expect(keys).toEqual([first, first, first])
  expect(kk.kept).toBe(true)
  expect(kk.key()).toBe(first)
})

it('a resend under a kept key that gets no answer leaves the first refusal standing', async () => {
  const keys = serve(network, refusal, network)
  const kk = new KeptKey()
  const first = kk.key()
  await sendWithKeptKey(kk, send)
  const answer = await sendWithKeptKey(kk, send)
  expect(answer.kind).toBe('refused')
  expect(answer.kind === 'refused' && (answer.error as { response?: { status?: number } }).response?.status).toBe(400)
  expect(keys).toEqual([first, first, first])
  expect(kk.kept).toBe(true)
})

it('records only the edits made from the first unanswered attempt on', async () => {
  let release: (() => void) | null = null
  server.use(http.post(URL, () => new Promise<Response>((resolve) => { release = () => resolve(HttpResponse.error()) })))
  const kk = new KeptKey()
  kk.markEdited('amount')
  const pending = sendWithKeptKey(kk, send)
  await vi.waitFor(() => expect(release).not.toBeNull())
  kk.markEdited('description')
  release!()
  expect((await pending).kind).toBe('unsettled')
  kk.markEdited('payeeId')
  expect([...kk.edited()].sort()).toEqual(['description', 'payeeId'])
})

it('drops an attempt\'s edits when it settles while the key is not kept', async () => {
  serve(refusal, ok)
  const kk = new KeptKey()
  await sendWithKeptKey(kk, send)
  kk.markEdited('amount')
  await sendWithKeptKey(kk, send)
  expect(kk.kept).toBe(false)
  expect([...kk.edited()]).toEqual([])
})

it('a different signed-in user answers user_changed with no request', async () => {
  const keys = serve(network, ok)
  const kk = new KeptKey()
  const first = kk.key()
  await sendWithKeptKey(kk, send)
  setToken('eco_ses_other', 'u2')
  expect(kk.userChanged()).toBe(true)
  expect(await sendWithKeptKey(kk, send)).toEqual({ kind: 'user_changed' })
  expect(keys).toEqual([first])
  expect(kk.key()).toBe(first)
  expect(kk.kept).toBe(true)
})

it('checks the user again before the automatic resend', async () => {
  const keys: string[] = []
  let call = 0
  server.use(
    http.post(URL, ({ request }) => {
      keys.push(request.headers.get('Idempotency-Key') ?? '')
      call += 1
      if (call === 1) return HttpResponse.error()
      setToken('eco_ses_other', 'u2')
      return refusal()
    }),
  )
  const kk = new KeptKey()
  const first = kk.key()
  await sendWithKeptKey(kk, send)
  expect(await sendWithKeptKey(kk, send)).toEqual({ kind: 'user_changed' })
  expect(keys).toEqual([first, first])
  expect(kk.key()).toBe(first)
  expect(kk.kept).toBe(true)
})

it('classify reads the status only', () => {
  const err = (s?: number) => ({ isAxiosError: true, response: s === undefined ? undefined : { status: s, data: {} } })
  expect(classify(err(409))).toBe('replay')
  expect(classify(err(400))).toBe('refused')
  expect(classify(err(403))).toBe('refused')
  expect(classify(err(404))).toBe('refused')
  expect(classify(err(401))).toBe('unsettled')
  expect(classify(err(402))).toBe('unsettled')
  expect(classify(err(429))).toBe('unsettled')
  expect(classify(err(502))).toBe('unsettled')
  expect(classify(err())).toBe('unsettled')
  expect(classify(new Error('boom'))).toBe('unsettled')
})

it('a replay is noted once per key', () => {
  const kk = new KeptKey()
  expect(kk.noteReplay()).toBe(true)
  expect(kk.noteReplay()).toBe(false)
})
