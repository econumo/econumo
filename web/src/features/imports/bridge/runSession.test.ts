import * as importsApi from '@/api/imports'
import type { BridgeConnectionDto, BridgeQuestionDto, CallBridgeRequestDto, CallBridgeResultDto, ImportCredentialKeyDto } from '@/api/dto/imports'
import { KeyLockedError, openConnection } from '@/lib/importCrypto'
import { setToken } from '@/lib/storage'
import { sealAnswers } from './answers'
import { runSession, type SessionOptions } from './runSession'

vi.mock('@/api/imports', () => ({ callBridge: vi.fn(), cancelBridgeSession: vi.fn(async () => {}), getBridgeConnection: vi.fn() }))
vi.mock('@/lib/importCrypto', () => ({ KeyLockedError: class extends Error {}, openConnection: vi.fn() }))
vi.mock('./answers', async (original) => ({ ...(await original<typeof import('./answers')>()), sealAnswers: vi.fn(async () => 'sealed') }))

const question = (over: Partial<BridgeQuestionDto> = {}): BridgeQuestionDto => ({
  id: 'q1', title: '', text: 'Code', error: '', fields: [{ id: 'code', type: 'code', label: 'Code', hint: '', options: [] }],
  ok: false, image: '', resend: false, link: null, ...over,
})
const waiting = (id = 'w1') => question({ id, text: 'Approve it in the app', fields: [] })
const result = (over: Partial<CallBridgeResultDto>): CallBridgeResultDto => ({
  kind: 'accounts', ask: null, error: '', retryAfter: 0, noAnswer: false, connection: '', revision: 0, answerKey: '', accounts: [], run: null, pendingCount: 0, ...over,
})
const asked = (q: BridgeQuestionDto, over: Partial<CallBridgeResultDto> = {}) => result({ kind: 'ask', ask: q, ...over })
const failed = (error: CallBridgeResultDto['error']) => result({ kind: 'error', error })

const key = { wrappedDataKey: 'w', privateKeyCiphertext: 'p' } as ImportCredentialKeyDto
const refusal = (error: 'busy' | 'outdated', retryAfter = 0) => result({ kind: 'error', error, retryAfter, noAnswer: true })
const refused = () => Object.assign(new Error('refused'), { isAxiosError: true, response: { status: 400 } })
const connect: SessionOptions = { sourceId: 's1', connectionId: 's1.0', provider: 'ebridge:example:citybank', key, answerKey: '', interactive: true }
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

const read = vi.mocked(importsApi.getBridgeConnection)
const locked = (over: Partial<BridgeConnectionDto> = {}): BridgeConnectionDto => ({ connectionId: 's1.0', revision: 0, ciphertext: '', lastRunAt: '', ...over })
function stored(...each: Partial<BridgeConnectionDto>[]) {
  read.mockReset()
  each.slice(0, -1).forEach((c) => read.mockResolvedValueOnce(locked(c)))
  read.mockResolvedValue(locked(each[each.length - 1]))
}

function held<T>() {
  let release!: (value: T) => void
  const promise = new Promise<T>((r) => { release = r })
  return { promise, release }
}

beforeEach(() => {
  localStorage.clear()
  setToken('t', 'u1')
  call.mockReset()
  cancel.mockReset().mockResolvedValue(undefined)
  stored({})
  vi.mocked(openConnection).mockReset().mockImplementation(async (ciphertext) => ciphertext.replace('locked ', ''))
  vi.mocked(sealAnswers).mockClear()
})
afterEach(() => vi.useRealTimers())

it('walks from the first question to the accounts', async () => {
  answers(asked(question()), result({ connection: 'c1', revision: 1 }))
  const onAsk = vi.fn(code)
  const done = await runSession(connect, { onAsk })
  expect(done).toMatchObject({ kind: 'accounts' })
  expect(onAsk).toHaveBeenCalledTimes(1)
  const [one, two] = sent()
  expect(one).toMatchObject({ sourceId: 's1', connectionId: 's1.0', connection: null, revision: 0, balancesOnly: true, interactive: true })
  expect(one.ask).toBeUndefined()
  expect(one.session).toMatch(/^[A-Za-z0-9_-]{22,}$/)
  expect(two).toMatchObject({ session: one.session, ask: 'q1', answers: { code: '004217' } })
})

it('opens the stored connection and sends it with every request', async () => {
  stored({ ciphertext: 'locked c1', revision: 4 })
  answers(asked(question()), result({}))
  await runSession(sync, { onAsk: code })
  expect(openConnection).toHaveBeenCalledWith('locked c1', 's1.0', key)
  expect(sent().map((r) => [r.connection, r.revision])).toEqual([['c1', 4], ['c1', 4]])
})

it('goes on with a connection from any answer', async () => {
  answers(asked(question(), { connection: 'device', revision: 1 }), result({ connection: 'c1', revision: 2 }))
  await runSession(connect, { onAsk: code })
  expect(sent()[1]).toMatchObject({ connection: 'device', revision: 1 })
})

it('keeps the connection nowhere on the device', async () => {
  answers(asked(question(), { connection: 'secret-device', revision: 1 }), new Error('Network Error'))
  await expect(runSession(connect, { onAsk: code })).rejects.toThrow()
  expect(JSON.stringify({ ...localStorage })).toContain(sent()[0].session)
  expect(JSON.stringify({ ...localStorage, ...sessionStorage })).not.toMatch(/secret-device|004217/)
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
  answers(result({}))
  stored({}, { ciphertext: 'locked c1', revision: 1 })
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

it('stops when the connection was ended while a request ran', async () => {
  stored({}, { connectionId: 's1.1' })
  answers(refused())
  expect(await runSession(connect, {})).toEqual({ kind: 'ended' })
})

it('any other refusal is not taken for an end', async () => {
  answers(refused())
  await expect(runSession(connect, {})).rejects.toThrow('refused')
})

it('a connection ended before is not asked for at the bridge', async () => {
  stored({ connectionId: 's1.1' })
  expect(await runSession(sync, {})).toEqual({ kind: 'ended' })
  expect(call).not.toHaveBeenCalled()
})

it('says that the device needs the passphrase', async () => {
  stored({ ciphertext: 'locked c1', revision: 1 })
  vi.mocked(openConnection).mockRejectedValue(new KeyLockedError())
  expect(await runSession(sync, {})).toEqual({ kind: 'locked' })
  expect(call).not.toHaveBeenCalled()
})

it('an error of the bridge ends the session', async () => {
  answers(failed('needs_user'), failed('sign_in_again'), result({}))
  expect(await runSession(sync, {})).toMatchObject({ kind: 'error', error: 'needs_user' })
  expect(await runSession(sync, {})).toMatchObject({ kind: 'error', error: 'sign_in_again' })
  await runSession(sync, {})
  expect(new Set(sent().map((r) => r.session)).size).toBe(3)
})

it('waits for a sync on another device and starts from what that one left', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'], shouldAdvanceTime: true })
  stored({ ciphertext: 'locked c1', revision: 1 }, { ciphertext: 'locked c2', revision: 2 })
  answers(refusal('busy', 5), result({}))
  const done = runSession(sync, {})
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  await vi.advanceTimersByTimeAsync(4000)
  expect(call).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(2000)
  expect(await done).toMatchObject({ kind: 'accounts' })
  expect(sent()[1]).toMatchObject({ connection: 'c2', revision: 2, session: sent()[0].session })
})

it('does not wait for another device for ever', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'], shouldAdvanceTime: true })
  call.mockResolvedValue(refusal('busy', 5))
  const done = runSession(sync, {})
  await vi.waitFor(() => expect(call).toHaveBeenCalled())
  await vi.advanceTimersByTimeAsync(4 * 60_000)
  expect(await done).toMatchObject({ kind: 'error', error: 'try_later' })
})

it('closing while another device syncs cancels nothing at the bridge', async () => {
  answers(refusal('busy', 5))
  const abort = new AbortController()
  const done = runSession(sync, { signal: abort.signal })
  await vi.waitFor(() => expect(call).toHaveBeenCalledTimes(1))
  abort.abort()
  expect(await done).toEqual({ kind: 'cancelled' })
  expect(cancel).not.toHaveBeenCalled()
})

it('leaves a source alone that another device syncs when told to', async () => {
  answers(refusal('busy', 5))
  expect(await runSession({ ...sync, skipIfBusy: true }, {})).toEqual({ kind: 'busy' })
  expect(call).toHaveBeenCalledTimes(1)
})

it('reads an outdated connection again, once', async () => {
  stored({ ciphertext: 'locked c1', revision: 1 }, { ciphertext: 'locked c2', revision: 2 })
  answers(refusal('outdated'), result({}))
  expect(await runSession(sync, {})).toMatchObject({ kind: 'accounts' })
  expect(sent()[1]).toMatchObject({ connection: 'c2', revision: 2 })
  answers(refusal('outdated'), refusal('outdated'))
  expect(await runSession(sync, {})).toMatchObject({ kind: 'error', error: 'try_later' })
  expect(call).toHaveBeenCalledTimes(4)
})

it('leaves a source alone that another device synced a moment ago', async () => {
  const at = Date.UTC(2026, 7, 20, 11, 55)
  vi.useFakeTimers({ toFake: ['Date'], now: at + 5 * 60_000 })
  stored({ ciphertext: 'locked c1', revision: 1, lastRunAt: '2026-08-20 11:55:00' })
  answers(result({}))
  expect(await runSession({ ...sync, unlessSyncedSince: at - 5 * 60_000 }, {})).toEqual({ kind: 'recent', at })
  expect(call).not.toHaveBeenCalled()
  expect(await runSession({ ...sync, unlessSyncedSince: at }, {})).toMatchObject({ kind: 'accounts' })
})

it('goes on with the session of a bridge that gave no answer', async () => {
  answers(asked(question()), result({ kind: 'error', error: 'try_later', noAnswer: true }), result({ connection: 'c1' }))
  expect(await runSession(connect, { onAsk: code })).toMatchObject({ kind: 'error', error: 'try_later' })
  await runSession(connect, { onAsk: code })
  expect(sent()[2]).toMatchObject({ session: sent()[0].session })
  expect(sent()[2].ask).toBeUndefined()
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
