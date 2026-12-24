import { IDBFactory } from 'fake-indexeddb'
import * as importsApi from '@/api/imports'
import type { BridgeQuestionDto, CallBridgeRequestDto, CallBridgeResultDto } from '@/api/dto/imports'
import { resetDbForTests } from '@/lib/db'
import { setToken } from '@/lib/storage'
import { sealAnswers } from './answers'
import { connectionStore } from './connectionStore'
import { runSession, type SessionOptions } from './runSession'

vi.mock('@/api/imports', () => ({ callBridge: vi.fn(), cancelBridgeSession: vi.fn(async () => {}) }))
vi.mock('./answers', async (original) => ({ ...(await original<typeof import('./answers')>()), sealAnswers: vi.fn(async () => 'sealed') }))

const question = (over: Partial<BridgeQuestionDto> = {}): BridgeQuestionDto => ({
  id: 'q1', title: '', text: 'Code', error: '', fields: [{ id: 'code', type: 'code', label: 'Code', hint: '', options: [] }],
  ok: false, image: '', resend: false, link: null, ...over,
})
const waiting = (id = 'w1') => question({ id, text: 'Approve it in the app', fields: [] })
const result = (over: Partial<CallBridgeResultDto>): CallBridgeResultDto => ({
  kind: 'accounts', ask: null, error: '', retryAfter: 0, noAnswer: false, connection: '', answerKey: '', accounts: [], run: null, pendingCount: 0, ...over,
})
const asked = (q: BridgeQuestionDto, over: Partial<CallBridgeResultDto> = {}) => result({ kind: 'ask', ask: q, ...over })
const failed = (error: CallBridgeResultDto['error']) => result({ kind: 'error', error })

const connect: SessionOptions = { sourceId: 's1', connectionId: 's1.0', provider: 'ebridge:example:citybank', answerKey: '', interactive: true }
const sync: SessionOptions = { ...connect, period: { startDate: '2026-08-01', endDate: '2026-08-20' } }
const code = async () => ({ code: '004217' })

const call = vi.mocked(importsApi.callBridge)
const cancel = vi.mocked(importsApi.cancelBridgeSession)
const sent = (): CallBridgeRequestDto[] => call.mock.calls.map((c) => c[0])

function answers(...list: (CallBridgeResultDto | Error)[]) {
  for (const a of list) {
    if (a instanceof Error) call.mockRejectedValueOnce(a)
    else call.mockResolvedValueOnce(a)
  }
}

function held<T>() {
  let release!: (value: T) => void
  const promise = new Promise<T>((r) => { release = r })
  return { promise, release }
}

beforeEach(() => {
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  setToken('t', 'u1')
  call.mockReset()
  cancel.mockReset().mockResolvedValue(undefined)
  vi.mocked(sealAnswers).mockClear()
})
afterEach(() => vi.useRealTimers())

it('walks from the first question to the accounts and keeps the connection', async () => {
  answers(asked(question()), result({ connection: 'c1' }))
  const onAsk = vi.fn(code)
  const done = await runSession(connect, { onAsk })
  expect(done).toMatchObject({ kind: 'accounts' })
  expect(onAsk).toHaveBeenCalledTimes(1)
  const [one, two] = sent()
  expect(one).toMatchObject({ sourceId: 's1', connectionId: 's1.0', connection: null, balancesOnly: true, interactive: true })
  expect(one.ask).toBeUndefined()
  expect(one.session).toMatch(/^[A-Za-z0-9_-]{22,}$/)
  expect(two).toMatchObject({ session: one.session, loginId: one.loginId, ask: 'q1', answers: { code: '004217' } })
  expect(await connectionStore.get('s1')).toEqual({ connectionId: 's1.0', loginId: one.loginId, connection: 'c1' })
})

it('stores a connection from any answer before the next request', async () => {
  let stored: string | null | undefined
  call.mockResolvedValueOnce(asked(question(), { connection: 'device' }))
  call.mockImplementationOnce(async () => {
    stored = (await connectionStore.get('s1'))?.connection
    return result({ connection: 'c1' })
  })
  await runSession(connect, { onAsk: code })
  expect(stored).toBe('device')
  expect(sent()[1].connection).toBe('device')
})

it('asks "what now?" again after two seconds and shows a waiting text once', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'], shouldAdvanceTime: true })
  answers(asked(waiting()), asked(waiting()), asked(waiting('w2')), result({}))
  const onWait = vi.fn()
  const done = runSession(sync, { onWait })
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  await vi.advanceTimersByTimeAsync(1000)
  expect(call).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(5000)
  expect(await done).toMatchObject({ kind: 'accounts' })
  expect(onWait.mock.calls.map((c) => c[0].id)).toEqual(['w1', 'w2'])
  expect(sent()[1]).toMatchObject({ ask: 'w1' })
  expect(sent()[1].answers).toBeUndefined()
})

it('joins an interrupted session within five minutes, and starts a new one after that', async () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  answers(new Error('Network Error'), new Error('Network Error'), result({ connection: 'c1' }), result({}))
  await expect(runSession(sync, {})).rejects.toThrow('Network Error')
  vi.setSystemTime(Date.now() + 4 * 60_000)
  await expect(runSession(sync, {})).rejects.toThrow('Network Error')
  vi.setSystemTime(Date.now() + 6 * 60_000)
  await runSession(sync, {})
  await runSession(sync, {})
  const s = sent().map((r) => r.session)
  expect(s[1]).toBe(s[0])
  expect(s[2]).not.toBe(s[1])
  // the third one finished, so the next sync is a new one
  expect(s[3]).not.toBe(s[2])
})

it('does not join a session of another kind', async () => {
  answers(new Error('Network Error'), result({}))
  await expect(runSession(sync, {})).rejects.toThrow()
  await runSession({ ...sync, interactive: false }, {})
  expect(sent()[1]?.session).not.toBe(sent()[0].session)
})

it('runs two calls for one source one after the other', async () => {
  const one = held<CallBridgeResultDto>()
  call.mockReturnValueOnce(one.promise)
  answers(result({ connection: 'c2' }))
  const a = runSession(connect, {})
  const b = runSession(sync, {})
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  await new Promise((r) => setTimeout(r, 20))
  expect(call).toHaveBeenCalledTimes(1)
  one.release(result({ connection: 'c1' }))
  await Promise.all([a, b])
  expect(sent()[1].connection).toBe('c1')
})

it('leaves a busy source alone when told to', async () => {
  const one = held<CallBridgeResultDto>()
  call.mockReturnValueOnce(one.promise)
  const a = runSession(connect, {})
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  expect(await runSession({ ...sync, skipIfBusy: true }, {})).toEqual({ kind: 'busy' })
  one.release(result({}))
  await a
})

it('stores nothing when the copy was removed while a request ran', async () => {
  const one = held<CallBridgeResultDto>()
  call.mockReturnValueOnce(one.promise)
  const done = runSession(connect, {})
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  await connectionStore.remove('s1')
  one.release(result({ connection: 'late' }))
  expect(await done).toEqual({ kind: 'ended' })
  expect(await connectionStore.get('s1')).toBeNull()
})

it('sign_in_again deletes the copy', async () => {
  await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l1', connection: 'old' })
  answers(failed('sign_in_again'))
  expect(await runSession(sync, {})).toMatchObject({ kind: 'error', error: 'sign_in_again' })
  expect(await connectionStore.get('s1')).toBeNull()
})

it('any other error keeps the copy and ends the session', async () => {
  await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l1', connection: 'old' })
  answers(failed('needs_user'), failed('try_later'))
  await runSession(sync, {})
  await runSession(sync, {})
  expect(sent()[0]).toMatchObject({ connection: 'old', loginId: 'l1' })
  expect(sent()[1].session).not.toBe(sent()[0].session)
  expect(await connectionStore.get('s1')).toEqual({ connectionId: 's1.0', loginId: 'l1', connection: 'old' })
})

it('goes on with the session of a bridge that gave no answer', async () => {
  answers(asked(question()), result({ kind: 'error', error: 'try_later', noAnswer: true }), result({ connection: 'c1' }))
  expect(await runSession(connect, { onAsk: code })).toMatchObject({ kind: 'error', error: 'try_later' })
  await runSession(connect, { onAsk: code })
  expect(sent()[2]).toMatchObject({ session: sent()[0].session, loginId: sent()[0].loginId })
  expect(sent()[2].ask).toBeUndefined()
})

it('a bridge that needs no connection counts as signed in', async () => {
  answers(result({}), result({}))
  await runSession(connect, {})
  expect([...(await connectionStore.signedIn())]).toEqual([['s1', 's1.0']])
  await runSession(sync, {})
  expect(sent()[1]).toMatchObject({ connection: null, loginId: sent()[0].loginId })
})

it('a copy of an ended connection is not used', async () => {
  await connectionStore.begin('s1', { connectionId: 's1.0', loginId: 'l1', connection: 'old' })
  answers(result({}))
  await runSession({ ...sync, connectionId: 's1.1' }, {})
  expect(sent()[0]).toMatchObject({ connection: null, connectionId: 's1.1' })
  expect(sent()[0].loginId).not.toBe('l1')
})

it('closing cancels only after the request in flight has ended', async () => {
  const one = held<CallBridgeResultDto>()
  call.mockReturnValueOnce(one.promise)
  const abort = new AbortController()
  const done = runSession(connect, { onAsk: code, signal: abort.signal })
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  abort.abort()
  await new Promise((r) => setTimeout(r, 20))
  expect(cancel).not.toHaveBeenCalled()
  one.release(asked(question(), { connection: 'device' }))
  expect(await done).toEqual({ kind: 'cancelled' })
  expect(cancel).toHaveBeenCalledWith({ sourceId: 's1', connectionId: 's1.0', session: sent()[0].session })
  expect(call).toHaveBeenCalledTimes(1)
  expect(await connectionStore.get('s1')).toEqual({ connectionId: 's1.0', loginId: sent()[0].loginId, connection: 'device' })
})

it('closing while a question is open cancels at once, whatever the cancel answers', async () => {
  cancel.mockRejectedValue(new Error('Network Error'))
  answers(asked(question()))
  const abort = new AbortController()
  const done = runSession(connect, { onAsk: () => new Promise(() => {}), signal: abort.signal })
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  await new Promise((r) => setTimeout(r, 20))
  abort.abort()
  expect(await done).toEqual({ kind: 'cancelled' })
  expect(cancel).toHaveBeenCalledTimes(1)
})

it.each([
  ['given at the start', { ...connect, answerKey: 'key' }, ''],
  ['given with the question', connect, 'key'],
])('never sends readable answers with a key %s', async (_name, options, inAnswer) => {
  answers(asked(question(), { answerKey: inAnswer }), result({}))
  await runSession(options, { onAsk: code })
  expect(sent()[1].answersSealed).toBe('sealed')
  expect(sent()[1].answers).toBeUndefined()
  expect(sealAnswers).toHaveBeenCalledWith('key', { service: 'citybank', connectionId: 's1.0', session: sent()[0].session, ask: 'q1' }, { code: '004217' })
})
