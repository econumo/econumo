import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { IssueAppCodeDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { connectEconumoFrame } from '../../../../docs/apps/econumo-app.js'
import { authorityEpoch, bumpAuthorityEpoch } from './appKeys'
import type { AppRefusal } from './errors'
import { moveDrop } from './listState'
import { createFrameController, sameTransport, type FrameControllerDeps, type TransportBinding } from './frameController'
import { CODE_REQUEST_TIMEOUT_MS, FRAME_FIRST_READY_LIMIT_MS, FRAME_PAINT_WAIT_MS, FRAME_READY_TIMEOUT_MS, type InitPayload, type ShellMessage } from './protocol'
import type { CodeAttempt, DeliveryCandidate } from './savedTypes'

const frame = {} as MessageEventSource
const binding: TransportBinding = {
  frameId: 'f1', appId: 'a1', origin: 'https://app.test', source: frame as unknown as Window, token: 't1', userId: 'u1', backend: 'https://e.test',
}
const C1 = 'a'.repeat(43)
const C2 = 'b'.repeat(43)
const C3 = 'c'.repeat(43)
const initPayload: Omit<InitPayload, 'online'> = {
  issuer: 'https://e.test', clientId: 'a1', userId: 'u1', path: '/', language: 'en', theme: 'light', timezone: 'UTC', permissions: ['read'],
  ai: { ask: false, decisions: false }, saved: null,
}
const SAVED = { data: 'kept', savedAt: '2026-12-16T10:00:00Z' }
const CANDIDATE: DeliveryCandidate = { saved: SAVED, observed: { savedAt: 1, confirmedAt: 2 } }

type InitResult = Awaited<ReturnType<FrameControllerDeps['initPayload']>>

const msg = (data: object, over: Partial<{ origin: string; source: MessageEventSource | null }> = {}) => ({
  data: { econumo: 1, ...data },
  origin: 'https://app.test',
  source: frame,
  ...over,
})

interface Deferred<T> {
  resolve(v: T): void
  reject(e: unknown): void
}

interface CodeRequest extends Deferred<IssueAppCodeResultDto> {
  req: IssueAppCodeDto
}

function coded(messageCode?: string, status = 400): AxiosError {
  const data = messageCode === undefined ? { success: false, message: 'x', code: 400, errors: {} } : { success: false, message: 'x', code: 400, errors: {}, messageCode }
  const response = { status, data, statusText: '', headers: {}, config: { headers: new AxiosHeaders() } } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function setup(over: Partial<FrameControllerDeps> = {}, opts: { manualInit?: boolean; onPost?: (m: ShellMessage) => void; binding?: TransportBinding } = {}) {
  const bound = opts.binding ?? binding
  const posted: ShellMessage[] = []
  const pending: CodeRequest[] = []
  const inits: Deferred<InitResult>[] = []
  let live: TransportBinding | null = bound
  let win: MessageEventSource | null = frame
  let online = true
  const deps = {
    post: vi.fn((m: ShellMessage) => {
      posted.push(m)
      opts.onPost?.(m)
    }),
    frameWindow: () => win,
    transportBinding: () => live,
    issueCode: vi.fn((req: IssueAppCodeDto) => new Promise<IssueAppCodeResultDto>((resolve, reject) => {
      pending.push({ req, resolve, reject })
    })),
    initPayload: vi.fn((): Promise<InitResult> => {
      if (opts.manualInit) {
        return new Promise((resolve, reject) => { inits.push({ resolve, reject }) })
      }
      return Promise.resolve({ payload: initPayload, candidate: null })
    }),
    onInitPosted: vi.fn<(c: DeliveryCandidate | null) => void>(),
    onInitAborted: vi.fn(),
    initStillValid: vi.fn((): 'ok' | 'saved-null' | 'abort' => 'ok'),
    offlineMode: vi.fn(() => false),
    isOnline: () => online,
    onCode: vi.fn((_approval: string, _attempt: CodeAttempt): Promise<'post' | 'refuse'> => Promise.resolve('post')),
    codeStillValid: vi.fn((_approval: string) => true),
    onCodePosted: vi.fn<(approval: string, receivedAt: number) => void>(),
    onSave: vi.fn<(data: string) => void>(),
    onWithdraw: vi.fn(),
    onDrop: vi.fn(),
    onRoute: vi.fn(),
    onNavigate: vi.fn(),
    onLauncher: vi.fn(),
    onFirstReady: vi.fn(),
    onReveal: vi.fn(),
    onRefusal: vi.fn<(r: AppRefusal) => void>(),
    onTimeout: vi.fn(),
    onFailed: vi.fn(),
    grantHolds: () => true,
    ...over,
  }
  const controller = createFrameController(bound, deps)
  return {
    controller,
    deps,
    posted,
    pending,
    inits,
    setLive: (b: TransportBinding | null) => { live = b },
    setWindow: (w: MessageEventSource | null) => { win = w },
    setOnline: (o: boolean) => { online = o },
    codes: () => posted.filter((m) => m.type === 'code'),
    initsPosted: () => posted.filter((m) => m.type === 'init'),
  }
}

// Every promise in these tests is already settled or settles in a microtask.
const tick = async () => {
  for (let i = 0; i < 10; i++) {
    await Promise.resolve()
  }
}

async function ready(s: ReturnType<typeof setup>): Promise<void> {
  s.controller.handleMessage(msg({ type: 'ready' }))
  await tick()
}

async function codeFor(s: ReturnType<typeof setup>, challenge: string, n = s.pending.length): Promise<void> {
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: challenge }))
  s.pending[n].resolve({ code: `k-${challenge[0]}`, approval: 'appr-1' })
  await tick()
}

afterEach(() => {
  vi.useRealTimers()
})

test('ready posts init with the payload and online read at the post', async () => {
  const s = setup()
  await ready(s)
  expect(s.posted).toEqual([{ econumo: 1, type: 'init', ...initPayload, online: true }])
})

test('a duplicate ready after init re-sends init and never requests a code', async () => {
  const s = setup()
  await ready(s)
  await ready(s)
  expect(s.initsPosted()).toHaveLength(2)
  expect(s.deps.issueCode).not.toHaveBeenCalled()
})

test('authorize issues one code bound to the binding and delivers it with the echoed challenge', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).toHaveBeenCalledWith({ id: 'a1', codeChallenge: C1, origin: 'https://app.test' })
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }])
  expect(s.deps.onCode).toHaveBeenCalledWith('appr-1', expect.anything())
  expect(s.deps.onCodePosted).toHaveBeenCalledWith('appr-1', expect.any(Number))
})

test('issueCode is called with the binding\'s appId', async () => {
  const s = setup({}, { binding: { ...binding, appId: 'app-x' } })
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).toHaveBeenCalledWith({ id: 'app-x', codeChallenge: C1, origin: 'https://app.test' })
})

test('an authorize before ready is ignored', () => {
  const s = setup()
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).not.toHaveBeenCalled()
})

test('an authorize before init is ignored', async () => {
  const s = setup({}, { manualInit: true })
  s.controller.handleMessage(msg({ type: 'ready' }))
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).not.toHaveBeenCalled()
  s.inits[0].resolve({ payload: initPayload, candidate: null })
  await tick()
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).toHaveBeenCalledTimes(1)
})

test('a second authorize while one is in flight is ignored', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  expect(s.deps.issueCode).toHaveBeenCalledTimes(1)
})

test('a repeated challenge already answered in this generation is ignored', async () => {
  const s = setup()
  await ready(s)
  await codeFor(s, C1)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).toHaveBeenCalledTimes(1)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  expect(s.deps.issueCode).toHaveBeenCalledTimes(2)
})

test('a code that arrives after dispose is dropped', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.controller.dispose()
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  expect(s.codes()).toEqual([])
  expect(s.deps.onCode).not.toHaveBeenCalled()
  s.controller.handleMessage(msg({ type: 'ready' }))
  s.controller.sendTheme('dark')
  await tick()
  expect(s.deps.post).toHaveBeenCalledTimes(1)
})

test('a code that settles while onCode waits and the controller is disposed is dropped', async () => {
  let answer: (v: 'post' | 'refuse') => void = () => {}
  const s = setup({ onCode: vi.fn(() => new Promise<'post' | 'refuse'>((r) => { answer = r })) })
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  s.controller.dispose()
  answer('post')
  await tick()
  expect(s.codes()).toEqual([])
  expect(s.deps.onCodePosted).not.toHaveBeenCalled()
})

test('a refusal that arrives after dispose is dropped', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.controller.dispose()
  s.pending[0].reject(coded('authserver.app_not_approved'))
  await tick()
  expect(s.codes()).toEqual([])
  expect(s.deps.onRefusal).not.toHaveBeenCalled()
})

test('a code that arrives after the session changed is dropped', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.setLive({ ...binding, token: 't2' })
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  expect(s.codes()).toEqual([])
})

test('no code is requested when the binding already changed', async () => {
  const s = setup()
  await ready(s)
  s.setLive({ ...binding, userId: 'u2' })
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.setLive(null)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(s.deps.issueCode).not.toHaveBeenCalled()
})

test('a code that arrives after a frame reload is dropped', async () => {
  const s = setup()
  const first = s.controller.generation
  s.controller.frameLoaded()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.controller.frameLoaded()
  expect(s.controller.generation).toBeGreaterThan(first)
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  expect(s.codes()).toEqual([])
})

test('a second document that sends ready before its load can authorize after it without a new ready', async () => {
  vi.useFakeTimers()
  const s = setup()
  const { controller, deps, pending } = s
  controller.frameLoaded()
  await ready(s)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const first = controller.generation
  await ready(s)
  const second = controller.generation
  expect(second).toBeGreaterThan(first)
  expect(s.initsPosted()).toHaveLength(2)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  controller.frameLoaded()
  expect(controller.generation).toBeGreaterThan(second)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C3 }))
  expect(deps.issueCode).toHaveBeenLastCalledWith({ id: 'a1', codeChallenge: C3, origin: 'https://app.test' })
  pending[0].resolve({ code: 'k1', approval: 'appr-1' })
  pending[1].resolve({ code: 'k2', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(s.codes()).toEqual([])
  pending[2].resolve({ code: 'k3', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C3, code: 'k3' }])
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('a reload after a duplicate ready drops the pending code', async () => {
  vi.useFakeTimers()
  const s = setup()
  s.controller.frameLoaded()
  await ready(s)
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const before = s.controller.generation
  s.controller.frameLoaded()
  expect(s.controller.generation).toBeGreaterThan(before)
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(s.codes()).toEqual([])
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(s.deps.onTimeout).not.toHaveBeenCalled()
})

test('a document that says ready and authorize, then navigates away before its first load, gets no code', async () => {
  vi.useFakeTimers()
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const before = s.controller.generation
  s.controller.frameLoaded()
  expect(s.controller.generation).toBeGreaterThan(before)
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(s.codes()).toEqual([])
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(s.deps.onTimeout).not.toHaveBeenCalled()
})

test('a first load with nothing received keeps the generation and the never-ready timer', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  const gen = controller.generation
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1000)
  controller.frameLoaded()
  expect(controller.generation).toBe(gen)
  await vi.advanceTimersByTimeAsync(1000)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('ready before the first load: authorize after the load succeeds without a second ready', async () => {
  vi.useFakeTimers()
  const s = setup()
  await ready(s)
  s.controller.frameLoaded()
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }])
  expect(s.initsPosted()).toHaveLength(1)
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(s.deps.onTimeout).not.toHaveBeenCalled()
})

test('a reload with no ready since restarts the never-ready timer, which only ready stops', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  await vi.advanceTimersByTimeAsync(0)
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'route', path: '/a' }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'route', path: '/b' }))
  controller.handleMessage(msg({ type: 'launcher', text: 'x' }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
  const fresh = setup()
  fresh.controller.frameLoaded()
  fresh.controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS)
  expect(fresh.deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('a reload after ready that then stays silent times out', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  await vi.advanceTimersByTimeAsync(0)
  controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test.each<[string, object]>([
  ['authorize', { type: 'authorize', codeChallenge: C1 }],
  ['route', { type: 'route', path: '/a' }],
])('ready before the load, then only %s within the timeout: no timeout', async (_name, data) => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1000)
  controller.handleMessage(msg(data))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('a message from another window does not stop the timer of a reloaded frame', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'route', path: '/a' }, { source: {} as MessageEventSource }))
  controller.handleMessage(msg({ type: 'route', path: '/a' }, { origin: 'https://evil.test' }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('the never-ready timer follows the current generation', () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS - 1000)
  controller.frameLoaded()
  vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS - 1000)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  vi.advanceTimersByTime(1000)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('ready stops the never-ready timer and dispose drops it', async () => {
  vi.useFakeTimers()
  const a = setup()
  a.controller.handleMessage(msg({ type: 'ready' }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(a.deps.onTimeout).not.toHaveBeenCalled()
  const b = setup()
  b.controller.dispose()
  vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS * 2)
  expect(b.deps.onTimeout).not.toHaveBeenCalled()
})

test('a frame that reloads every 9 seconds without ready times out 20 seconds after it was created', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  for (let t = 9_000; t < FRAME_FIRST_READY_LIMIT_MS; t += 9_000) {
    await vi.advanceTimersByTimeAsync(9_000)
    controller.frameLoaded()
  }
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(FRAME_FIRST_READY_LIMIT_MS - 18_000 - 1)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 3)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('offline mode: no ready within 10 s of creation, no load event, times out', async () => {
  vi.useFakeTimers()
  const { deps } = setup({ offlineMode: vi.fn(() => true) })
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('offline mode: a frame that reloads every 9 seconds still times out 10 seconds after it was created', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup({ offlineMode: vi.fn(() => true) })
  controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(9_000)
  controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 9_000 - 1)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('after the first ready the 20-second limit is gone and later loads keep 10 seconds', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  for (let i = 0; i < 4; i++) {
    await vi.advanceTimersByTimeAsync(9_000)
    controller.frameLoaded()
    controller.handleMessage(msg({ type: 'ready' }))
  }
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(0)
  controller.frameLoaded()
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1)
  expect(deps.onTimeout).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test.each([['before ready', false], ['after ready', true]])('failed %s calls onFailed once and stops the ready timers', async (_name, readyFirst) => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  if (readyFirst) {
    controller.handleMessage(msg({ type: 'ready' }))
    controller.frameLoaded()
  }
  controller.handleMessage(msg({ type: 'failed' }))
  controller.handleMessage(msg({ type: 'failed' }))
  expect(deps.onFailed).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(FRAME_FIRST_READY_LIMIT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('after failed the controller answers nothing more', async () => {
  const s = setup()
  const { controller, deps } = s
  await ready(s)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.handleMessage(msg({ type: 'failed' }))
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  vi.mocked(deps.post).mockClear()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  controller.handleMessage(msg({ type: 'route', path: '/x' }))
  controller.handleMessage(msg({ type: 'navigate', to: '/budget' }))
  controller.handleMessage(msg({ type: 'launcher', text: 'x' }))
  controller.handleMessage(msg({ type: 'save', data: null }))
  controller.frameLoaded()
  controller.sendTheme('dark')
  controller.sendLanguage('de')
  controller.sendRoute('/y')
  controller.setOnline(false)
  controller.noteDrop()
  await tick()
  expect(s.codes()).toEqual([])
  expect(deps.post).not.toHaveBeenCalled()
  expect(deps.issueCode).toHaveBeenCalledTimes(1)
  expect(deps.onRoute).not.toHaveBeenCalled()
  expect(deps.onNavigate).not.toHaveBeenCalled()
  expect(deps.onLauncher).not.toHaveBeenCalled()
  expect(deps.onWithdraw).not.toHaveBeenCalled()
})

test('failed from another window, another origin or without a live binding does nothing', async () => {
  vi.useFakeTimers()
  const { controller, deps, setLive } = setup()
  controller.handleMessage(msg({ type: 'failed' }, { source: {} as MessageEventSource }))
  controller.handleMessage(msg({ type: 'failed' }, { source: null }))
  controller.handleMessage(msg({ type: 'failed' }, { origin: 'https://evil.test' }))
  setLive({ ...binding, token: 't2' })
  controller.handleMessage(msg({ type: 'failed' }))
  setLive(null)
  controller.handleMessage(msg({ type: 'failed' }))
  expect(deps.onFailed).not.toHaveBeenCalled()
  setLive(binding)
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS)
  expect(deps.onTimeout).toHaveBeenCalledTimes(1)
})

test('an uncoded 400 (invalid) on the code request is reported as invalid with no code message', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.pending[0].reject(coded())
  await tick()
  expect(s.deps.onRefusal).toHaveBeenCalledWith('invalid')
  expect(s.codes()).toEqual([])
})

test('a code is not delivered when the frame window changed', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.setWindow({} as MessageEventSource)
  s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await tick()
  expect(s.codes()).toEqual([])
})

test('not_approved on the current attempt posts the not_approved reply before the frame goes', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.pending[0].reject(coded('authserver.app_not_approved'))
  await tick()
  expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }])
  expect(s.deps.onRefusal).toHaveBeenCalledWith('not_approved')
  const posted = vi.mocked(s.deps.post).mock.invocationCallOrder.at(-1)!
  expect(posted).toBeLessThan(vi.mocked(s.deps.onRefusal).mock.invocationCallOrder[0])
})

test.each<[string, AxiosError | Error, AppRefusal, boolean]>([
  ['manifest_changed', coded('authserver.manifest_changed'), 'manifest_changed', true],
  ['not_found', coded('authserver.app_not_found'), 'not_found', false],
  ['not_installed', coded('authserver.app_not_installed'), 'not_installed', false],
  ['busy', coded('authserver.app_busy'), 'busy', false],
  ['failed', new Error('network'), 'failed', false],
])('initial authorization: %s is reported, with a code message only for manifest_changed', async (_name, err, refusal, posts) => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.pending[0].reject(err)
  await tick()
  expect(s.deps.onRefusal).toHaveBeenCalledWith(refusal)
  expect(s.codes()).toEqual(posts ? [{ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }] : [])
})

test.each<[string, AxiosError | Error]>([
  ['busy', coded('authserver.app_busy')],
  ['too_many', coded('authserver.too_many_apps')],
  ['invalid', coded()],
  ['rate_limited', coded(undefined, 429)],
  ['failed', new Error('network')],
])('renewal: %s keeps the controller and the frame, posts nothing for that challenge, and the next authorize is answered', async (_name, err) => {
  const s = setup()
  await ready(s)
  await codeFor(s, C1)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  s.pending[1].reject(err)
  await tick()
  expect(s.deps.onRefusal).not.toHaveBeenCalled()
  expect(s.codes().filter((m) => m.codeChallenge === C2)).toEqual([])
  await codeFor(s, C3)
  expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C3, code: 'k-c' })
})

test('renewal: not_approved still posts the reply and reports the refusal', async () => {
  const s = setup()
  await ready(s)
  await codeFor(s, C1)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  s.pending[1].reject(coded('authserver.app_not_approved'))
  await tick()
  expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, error: 'not_approved' })
  expect(s.deps.onRefusal).toHaveBeenCalledWith('not_approved')
})

test('a refusal after the session changed is dropped', async () => {
  const s = setup()
  await ready(s)
  s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  s.setLive({ ...binding, token: 't2' })
  s.pending[0].reject(coded('authserver.app_not_approved'))
  await tick()
  expect(s.codes()).toEqual([])
  expect(s.deps.onRefusal).not.toHaveBeenCalled()
})

test('messages from another origin or another window do nothing', () => {
  const { controller, deps } = setup()
  const other = {} as MessageEventSource
  for (const data of [{ type: 'ready' }, { type: 'navigate', to: '/budget' }, { type: 'route', path: '/x' }, { type: 'launcher', text: 'x' }]) {
    controller.handleMessage(msg(data, { origin: 'https://evil.test' }))
    controller.handleMessage(msg(data, { source: other }))
    controller.handleMessage(msg(data, { source: null }))
  }
  expect(deps.post).not.toHaveBeenCalled()
  expect(deps.initPayload).not.toHaveBeenCalled()
  expect(deps.onNavigate).not.toHaveBeenCalled()
  expect(deps.onRoute).not.toHaveBeenCalled()
  expect(deps.onLauncher).not.toHaveBeenCalled()
  expect(deps.onFirstReady).not.toHaveBeenCalled()
})

test('navigate inside the allowlist calls onNavigate; outside it does nothing', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'navigate', to: '/budget' }))
  controller.handleMessage(msg({ type: 'navigate', to: '/settings/profile/sessions' }))
  controller.handleMessage(msg({ type: 'navigate', to: '//evil.test' }))
  expect(deps.onNavigate).toHaveBeenCalledTimes(1)
  expect(deps.onNavigate).toHaveBeenCalledWith('/budget')
})

test('launcher text is cleaned and capped before onLauncher', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'launcher', text: 'a\u0000b' + 'x'.repeat(60) }))
  expect(deps.onLauncher).toHaveBeenCalledWith('ab' + 'x'.repeat(38))
})

test('route calls onRoute with replace false unless the app says true', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'route', path: '/a' }))
  controller.handleMessage(msg({ type: 'route', path: '/b', replace: true }))
  expect(vi.mocked(deps.onRoute).mock.calls).toEqual([['/a', false], ['/b', true]])
})

test('theme, language and route are posted only after init', async () => {
  const s = setup({}, { manualInit: true })
  const { controller, posted } = s
  controller.sendTheme('dark')
  controller.sendLanguage('ru')
  controller.sendRoute('/b')
  controller.handleMessage(msg({ type: 'ready' }))
  controller.sendTheme('dark')
  expect(posted).toEqual([])
  s.inits[0].resolve({ payload: initPayload, candidate: null })
  await tick()
  controller.sendTheme('dark')
  controller.sendLanguage('ru')
  controller.sendRoute('/b')
  expect(posted.slice(1)).toEqual([
    { econumo: 1, type: 'theme', theme: 'dark' },
    { econumo: 1, type: 'language', language: 'ru' },
    { econumo: 1, type: 'route', path: '/b' },
  ])
})

test('onFirstReady fires once per controller, after the first init, not per generation', async () => {
  const s = setup({}, { manualInit: true })
  s.controller.handleMessage(msg({ type: 'ready' }))
  expect(s.deps.onFirstReady).not.toHaveBeenCalled()
  s.inits[0].resolve({ payload: initPayload, candidate: null })
  await tick()
  expect(s.deps.onFirstReady).toHaveBeenCalledTimes(1)
  s.controller.frameLoaded()
  s.controller.frameLoaded()
  s.controller.handleMessage(msg({ type: 'ready' }))
  s.inits[1].resolve({ payload: initPayload, candidate: null })
  await tick()
  s.controller.handleMessage(msg({ type: 'ready' }))
  s.inits[2].resolve({ payload: initPayload, candidate: null })
  await tick()
  expect(s.initsPosted()).toHaveLength(3)
  expect(s.deps.onFirstReady).toHaveBeenCalledTimes(1)
})

describe('reveal', () => {
  test('an app without paints is revealed at its first init, once', async () => {
    const s = setup()
    await ready(s)
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
    await ready(s)
    s.controller.handleMessage(msg({ type: 'painted' }))
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
  })

  test('an app with paints is revealed at its painted, not before the init', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    s.controller.handleMessage(msg({ type: 'painted' }))
    expect(s.deps.onReveal).not.toHaveBeenCalled()
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await tick()
    expect(s.deps.onFirstReady).toHaveBeenCalledTimes(1)
    expect(s.deps.onReveal).not.toHaveBeenCalled()
    s.controller.handleMessage(msg({ type: 'painted' }))
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
    s.controller.handleMessage(msg({ type: 'painted' }))
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
  })

  test('painted from another origin or window reveals nothing', async () => {
    const s = setup()
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    await tick()
    s.controller.handleMessage(msg({ type: 'painted' }, { origin: 'https://evil.test' }))
    s.controller.handleMessage(msg({ type: 'painted' }, { source: {} as MessageEventSource }))
    expect(s.deps.onReveal).not.toHaveBeenCalled()
  })

  test('without painted the frame is revealed FRAME_PAINT_WAIT_MS after the first init, not restarted by a reload', async () => {
    vi.useFakeTimers()
    const s = setup()
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    await tick()
    vi.advanceTimersByTime(FRAME_PAINT_WAIT_MS - 1000)
    s.controller.frameLoaded()
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    await tick()
    vi.advanceTimersByTime(999)
    expect(s.deps.onReveal).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
  })

  test('a new document without paints is revealed at its init', async () => {
    const s = setup()
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    await tick()
    expect(s.deps.onReveal).not.toHaveBeenCalled()
    await ready(s)
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
  })

  test('a ready while the init waits sets the flag for that init', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await tick()
    expect(s.deps.onReveal).toHaveBeenCalledTimes(1)
    const t = setup({}, { manualInit: true })
    t.controller.handleMessage(msg({ type: 'ready' }))
    t.controller.handleMessage(msg({ type: 'ready', paints: true }))
    t.inits[0].resolve({ payload: initPayload, candidate: null })
    await tick()
    expect(t.deps.onReveal).not.toHaveBeenCalled()
  })

  test('a disposed controller reveals nothing', async () => {
    vi.useFakeTimers()
    const s = setup()
    s.controller.handleMessage(msg({ type: 'ready', paints: true }))
    await tick()
    s.controller.dispose()
    vi.advanceTimersByTime(FRAME_PAINT_WAIT_MS)
    expect(s.deps.onReveal).not.toHaveBeenCalled()
  })
})

test('two controllers never share a generation', () => {
  const a = setup().controller
  const b = setup().controller
  expect(a.generation).not.toBe(b.generation)
})

test('sameTransport needs two equal bindings', () => {
  expect(sameTransport(binding, { ...binding })).toBe(true)
  expect(sameTransport(null, null)).toBe(false)
  expect(sameTransport(binding, null)).toBe(false)
  for (const key of Object.keys(binding) as (keyof TransportBinding)[]) {
    expect(sameTransport(binding, { ...binding, [key]: key === 'source' ? {} : 'x' })).toBe(false)
  }
})

describe('async init', () => {
  test('init waits for initPayload; a completion for an older generation is discarded silently and the newer one posts', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
    await tick()
    expect(s.posted).toEqual([])
    s.controller.frameLoaded()
    expect(s.deps.initPayload).toHaveBeenCalledTimes(2)
    s.inits[0].resolve({ payload: { ...initPayload, path: '/old' }, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([])
    expect(s.deps.onInitPosted).not.toHaveBeenCalled()
    expect(s.deps.initStillValid).not.toHaveBeenCalled()
    s.inits[1].resolve({ payload: { ...initPayload, path: '/new' }, candidate: null })
    await tick()
    expect(s.posted).toEqual([{ econumo: 1, type: 'init', ...initPayload, path: '/new', online: true }])
    expect(s.deps.onInitPosted).toHaveBeenCalledTimes(1)
    expect(s.deps.onInitPosted).toHaveBeenCalledWith(null)
  })

  test('a ready repeated while the carried ready\'s init waits is carried by the next load', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.controller.frameLoaded()
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.controller.frameLoaded()
    expect(s.deps.initPayload).toHaveBeenCalledTimes(3)
    s.inits[2].resolve({ payload: initPayload, candidate: null })
    await tick()
    expect(s.initsPosted()).toHaveLength(1)
  })

  test('ready repeated once after 2 s while initPayload waits: one initPayload, one init', async () => {
    vi.useFakeTimers()
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    await vi.advanceTimersByTimeAsync(2_000)
    s.controller.handleMessage(msg({ type: 'ready' }))
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.initsPosted()).toHaveLength(1)
  })

  test('initPayload \'abort\' calls onInitAborted and posts nothing', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.inits[0].resolve('abort')
    await tick()
    expect(s.posted).toEqual([])
    expect(s.deps.onInitAborted).toHaveBeenCalledTimes(1)
    expect(s.deps.onInitPosted).not.toHaveBeenCalled()
    expect(s.deps.onFirstReady).not.toHaveBeenCalled()
    s.controller.handleMessage(msg({ type: 'ready' }))
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
  })

  test('initStillValid \'saved-null\' online posts init with saved null and commits no delivery', async () => {
    const s = setup({ initStillValid: vi.fn(() => 'saved-null' as const) }, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.inits[0].resolve({ payload: { ...initPayload, saved: SAVED }, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([{ econumo: 1, type: 'init', ...initPayload, saved: null, online: true }])
    expect(s.deps.onInitPosted).toHaveBeenCalledWith(null)
  })

  test('initStillValid \'abort\' offline at the last moment: no init, onInitAborted', async () => {
    const s = setup({ initStillValid: vi.fn(() => 'abort' as const) }, { manualInit: true })
    s.setOnline(false)
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.inits[0].resolve({ payload: { ...initPayload, saved: SAVED }, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([])
    expect(s.deps.onInitAborted).toHaveBeenCalledTimes(1)
    expect(s.deps.onInitPosted).not.toHaveBeenCalled()
  })

  test('delivery commits only after the post, with the candidate', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.inits[0].resolve({ payload: { ...initPayload, saved: SAVED }, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([{ econumo: 1, type: 'init', ...initPayload, saved: SAVED, online: true }])
    expect(s.deps.onInitPosted).toHaveBeenCalledWith(CANDIDATE)
    expect(vi.mocked(s.deps.post).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(s.deps.onInitPosted).mock.invocationCallOrder[0])
  })

  test('online in init is read at the post', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.setOnline(false)
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await tick()
    expect(s.posted).toEqual([{ econumo: 1, type: 'init', ...initPayload, online: false }])
  })

  test.each([
    ['the lock closes', null],
    ['the user changes', { ...binding, userId: 'u2' }],
  ])('%s while initPayload waits: no init', async (_name, live) => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.setLive(live)
    s.inits[0].resolve({ payload: initPayload, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([])
    expect(s.deps.onInitPosted).not.toHaveBeenCalled()
    expect(s.deps.onInitAborted).not.toHaveBeenCalled()
  })

  test('an initPayload that never settles fails the frame within the ready timeout', async () => {
    vi.useFakeTimers()
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS - 1)
    expect(s.deps.onTimeout).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(s.deps.onTimeout).toHaveBeenCalledTimes(1)
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.posted).toEqual([])
  })

  test('a completion after dispose posts nothing', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.controller.dispose()
    s.inits[0].resolve({ payload: initPayload, candidate: CANDIDATE })
    await tick()
    expect(s.posted).toEqual([])
    expect(s.deps.onInitPosted).not.toHaveBeenCalled()
  })
})

describe('the transport binding', () => {
  test('route, navigate and launcher still need the grant; ready does not', async () => {
    let grant = false
    const s = setup({ grantHolds: () => grant })
    s.controller.handleMessage(msg({ type: 'route', path: '/a' }))
    s.controller.handleMessage(msg({ type: 'navigate', to: '/budget' }))
    s.controller.handleMessage(msg({ type: 'launcher', text: 'x' }))
    expect(s.deps.onRoute).not.toHaveBeenCalled()
    expect(s.deps.onNavigate).not.toHaveBeenCalled()
    expect(s.deps.onLauncher).not.toHaveBeenCalled()
    await ready(s)
    expect(s.initsPosted()).toHaveLength(1)
    grant = true
    s.controller.handleMessage(msg({ type: 'navigate', to: '/budget' }))
    s.controller.handleMessage(msg({ type: 'launcher', text: 'x' }))
    expect(s.deps.onNavigate).toHaveBeenCalledWith('/budget')
    expect(s.deps.onLauncher).toHaveBeenCalledWith('x')
  })

  test('ready, failed, an offline authorize answer and save(null) need only the transport binding', async () => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.setOnline(false)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, error: 'offline' })
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    expect(s.deps.onWithdraw).toHaveBeenCalledTimes(1)
    s.controller.handleMessage(msg({ type: 'failed' }))
    expect(s.deps.onFailed).toHaveBeenCalledTimes(1)
  })

  test.each<[string, TransportBinding | null]>([
    ['token', { ...binding, token: 't2' }],
    ['user', { ...binding, userId: 'u2' }],
    ['backend', { ...binding, backend: 'https://other.test' }],
    ['app lock', null],
  ])('a %s change drops ready, failed, authorize and save', async (_name, live) => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.setLive(live)
    vi.mocked(s.deps.post).mockClear()
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    s.controller.handleMessage(msg({ type: 'failed' }))
    await tick()
    expect(s.deps.post).not.toHaveBeenCalled()
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
    expect(s.deps.issueCode).toHaveBeenCalledTimes(1)
    expect(s.deps.onWithdraw).not.toHaveBeenCalled()
    expect(s.deps.onSave).not.toHaveBeenCalled()
    expect(s.deps.onFailed).not.toHaveBeenCalled()
  })
})

describe('save', () => {
  test('save before a code is refused', async () => {
    const s = setup()
    await ready(s)
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    expect(s.deps.onSave).not.toHaveBeenCalled()
    await codeFor(s, C1)
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    expect(s.deps.onSave).toHaveBeenCalledWith('x')
  })

  test('save after a drop needs a new code', async () => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.controller.noteDrop()
    expect(s.deps.onDrop).toHaveBeenCalledTimes(1)
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    expect(s.deps.onSave).not.toHaveBeenCalled()
    await codeFor(s, C2)
    s.controller.handleMessage(msg({ type: 'save', data: 'y' }))
    expect(s.deps.onSave).toHaveBeenCalledWith('y')
  })

  test('a string save while offline is refused', async () => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.setOnline(false)
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    expect(s.deps.onSave).not.toHaveBeenCalled()
  })

  test('save(null) after any code reaches onWithdraw, also offline and after a drop', async () => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.controller.noteDrop()
    s.setOnline(false)
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    expect(s.deps.onWithdraw).toHaveBeenCalledTimes(2)
    expect(s.deps.onSave).not.toHaveBeenCalled()
  })

  test('save(null) before any code is ignored', async () => {
    const s = setup()
    await ready(s)
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    expect(s.deps.onWithdraw).not.toHaveBeenCalled()
  })
})

describe('code attempts', () => {
  test('authorize while offline answers error offline at once, no issueCode', async () => {
    const s = setup()
    await ready(s)
    s.setOnline(false)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }])
    expect(s.deps.issueCode).not.toHaveBeenCalled()
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    expect(s.codes()).toHaveLength(1)
  })

  test('the attempt carries its deadline and epoch, and stillValid follows it', async () => {
    vi.useFakeTimers()
    const s = setup()
    await ready(s)
    bumpAuthorityEpoch('a1')
    const epoch = authorityEpoch('a1')
    const start = Date.now()
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    const attempt = vi.mocked(s.deps.onCode).mock.calls[0][1]
    expect(attempt.deadline).toBe(start + CODE_REQUEST_TIMEOUT_MS)
    expect(attempt.epoch).toBe(epoch)
    expect(attempt.stillValid()).toBe(false)
  })

  test('stillValid is true while the attempt is current and false after a drop', async () => {
    let answer: (v: 'post' | 'refuse') => void = () => {}
    const s = setup({ onCode: vi.fn(() => new Promise<'post' | 'refuse'>((r) => { answer = r })) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    const attempt = vi.mocked(s.deps.onCode).mock.calls[0][1]
    expect(attempt.stillValid()).toBe(true)
    s.controller.noteDrop()
    expect(attempt.stillValid()).toBe(false)
    answer('post')
    await tick()
    expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }])
    expect(s.deps.onCodePosted).not.toHaveBeenCalled()
  })

  test('a drop with an outstanding authorize posts error offline for that challenge; its late success posts nothing', async () => {
    const s = setup()
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.controller.noteDrop()
    expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, error: 'offline' }])
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toHaveLength(1)
    expect(s.deps.onCode).not.toHaveBeenCalled()
    await codeFor(s, C2)
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, code: 'k-b' })
  })

  test('a drop the browser saw before noteDrop: a late success posts nothing and a string save is refused', async () => {
    const s = setup()
    await ready(s)
    await codeFor(s, C1)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
    moveDrop()
    s.pending[1].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.deps.onCode).toHaveBeenCalledTimes(1)
    expect(s.codes()).toHaveLength(1)
    s.controller.handleMessage(msg({ type: 'save', data: 'x' }))
    expect(s.deps.onSave).not.toHaveBeenCalled()
    s.controller.handleMessage(msg({ type: 'save', data: null }))
    expect(s.deps.onWithdraw).toHaveBeenCalledTimes(1)
  })

  test('an onCode that rejects is a refusal: nothing posted, and the next authorize is answered', async () => {
    const s = setup({ onCode: vi.fn().mockRejectedValueOnce(new Error('store')).mockResolvedValue('post') })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toEqual([])
    expect(s.deps.onCodePosted).not.toHaveBeenCalled()
    await codeFor(s, C2)
    expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C2, code: 'k-b' }])
  })

  test('an onCodePosted that throws leaves no rejection behind and the next authorize is answered', async () => {
    const s = setup({ onCodePosted: vi.fn().mockImplementationOnce(() => { throw new Error('store') }) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }])
    await codeFor(s, C2)
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, code: 'k-b' })
  })

  test('codeStillValid false after onCode: nothing posted, onCodePosted not called', async () => {
    const s = setup({ codeStillValid: vi.fn(() => false) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.deps.codeStillValid).toHaveBeenCalledWith('appr-1')
    expect(s.codes()).toEqual([])
    expect(s.deps.onCodePosted).not.toHaveBeenCalled()
  })

  test('a renewal onCode \'refuse\' posts nothing, keeps the frame, and the next authorize is answered', async () => {
    const s = setup({ onCode: vi.fn().mockResolvedValueOnce('post').mockResolvedValueOnce('refuse').mockResolvedValue('post') })
    await ready(s)
    await codeFor(s, C3)
    expect(s.codes()).toHaveLength(1)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[1].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toHaveLength(1)
    expect(s.deps.onRefusal).not.toHaveBeenCalled()
    await codeFor(s, C2)
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, code: 'k-b' })
  })

  test('a first authorize the host refuses fails the frame at once, as a first code that never comes does', async () => {
    const s = setup({ onCode: vi.fn().mockResolvedValue('refuse') })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toEqual([])
    expect(s.deps.onRefusal).toHaveBeenCalledWith('failed')
  })

  test('a first authorize whose code is no longer valid fails the frame', async () => {
    const s = setup({ codeStillValid: vi.fn(() => false) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    expect(s.codes()).toEqual([])
    expect(s.deps.onRefusal).toHaveBeenCalledWith('failed')
  })

  test('onCode still waiting at the attempt\'s deadline: nothing posted', async () => {
    vi.useFakeTimers()
    let answer: (v: 'post' | 'refuse') => void = () => {}
    const s = setup({ onCode: vi.fn(() => new Promise<'post' | 'refuse'>((r) => { answer = r })) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS - 1000)
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(1000)
    answer('post')
    await vi.advanceTimersByTimeAsync(0)
    expect(s.codes()).toEqual([])
    expect(s.deps.onCodePosted).not.toHaveBeenCalled()
  })

  test('renewal: attempt A times out at 15 s, B starts, A succeeds late: A dropped, B posted', async () => {
    vi.useFakeTimers()
    const s = setup()
    await ready(s)
    await codeFor(s, C3)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS)
    expect(s.codes()).toHaveLength(1)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
    expect(s.deps.issueCode).toHaveBeenCalledTimes(3)
    s.pending[1].resolve({ code: 'kA', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.codes()).toHaveLength(1)
    s.pending[2].resolve({ code: 'kB', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, code: 'kB' })
    expect(s.deps.onRefusal).not.toHaveBeenCalled()
  })

  test('initial authorization that times out at 15 s fails as a late failure would', async () => {
    vi.useFakeTimers()
    const s = setup()
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS - 1)
    expect(s.deps.onRefusal).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1)
    expect(s.deps.onRefusal).toHaveBeenCalledWith('failed')
    expect(s.deps.onRefusal).toHaveBeenCalledTimes(1)
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.codes()).toEqual([])
  })

  test('a late refusal for a superseded attempt: the controller posts nothing and hands the refusal to issueCode\'s caller', async () => {
    vi.useFakeTimers()
    const seen: unknown[] = []
    const requests: CodeRequest[] = []
    const issueCode = vi.fn((req: IssueAppCodeDto) => {
      const p = new Promise<IssueAppCodeResultDto>((resolve, reject) => { requests.push({ req, resolve, reject }) })
      return p.catch((err: unknown) => {
        seen.push(err)
        throw err
      })
    })
    const s = setup({ issueCode })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C3 }))
    requests[0].resolve({ code: 'k0', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    await vi.advanceTimersByTimeAsync(CODE_REQUEST_TIMEOUT_MS)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
    const err = coded('authserver.app_not_approved')
    requests[1].reject(err)
    await vi.advanceTimersByTimeAsync(0)
    expect(seen).toEqual([err])
    expect(s.codes()).toHaveLength(1)
    expect(s.deps.onRefusal).not.toHaveBeenCalled()
    requests[2].resolve({ code: 'kB', approval: 'appr-1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.codes().at(-1)).toEqual({ econumo: 1, type: 'code', codeChallenge: C2, code: 'kB' })
  })

  test.each([
    ['a reload', (s: ReturnType<typeof setup>) => s.controller.frameLoaded()],
    ['another window', (s: ReturnType<typeof setup>) => s.setWindow({} as MessageEventSource)],
    ['a session change', (s: ReturnType<typeof setup>) => s.setLive({ ...binding, token: 't2' })],
  ])('the frame changes during onCode (%s): nothing posted', async (_name, change) => {
    let answer: (v: 'post' | 'refuse') => void = () => {}
    const s = setup({ onCode: vi.fn(() => new Promise<'post' | 'refuse'>((r) => { answer = r })) })
    await ready(s)
    s.controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await tick()
    change(s)
    answer('post')
    await tick()
    expect(s.codes()).toEqual([])
    expect(s.deps.onCodePosted).not.toHaveBeenCalled()
  })
})

describe('setOnline', () => {
  test('posts online only after init and only on a change', async () => {
    const s = setup({}, { manualInit: true })
    s.controller.setOnline(false)
    s.controller.handleMessage(msg({ type: 'ready' }))
    s.controller.setOnline(false)
    expect(s.posted).toEqual([])
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    await tick()
    s.controller.setOnline(true)
    expect(s.posted.filter((m) => m.type === 'online')).toEqual([])
    s.controller.setOnline(false)
    s.controller.setOnline(false)
    s.controller.setOnline(true)
    expect(s.posted.filter((m) => m.type === 'online')).toEqual([
      { econumo: 1, type: 'online', online: false },
      { econumo: 1, type: 'online', online: true },
    ])
  })
})

describe('with the real reference client', () => {
  function connected() {
    const listeners = new Set<(event: unknown) => void>()
    const ref: { controller?: ReturnType<typeof setup>['controller'] } = {}
    const parent = {
      postMessage: vi.fn((message: unknown) => {
        ref.controller?.handleMessage({ data: message, origin: 'https://app.test', source: frame })
      }),
    }
    const win = {
      parent,
      document: { readyState: 'complete' },
      location: { origin: 'https://app.test' },
      addEventListener(type: string, fn: (event: unknown) => void) {
        if (type === 'message') {
          listeners.add(fn)
        }
      },
      removeEventListener() {},
    }
    const s = setup({}, {
      manualInit: true,
      onPost: (m) => listeners.forEach((fn) => fn({ data: m, origin: 'https://e.test', source: parent })),
    })
    ref.controller = s.controller
    const client = connectEconumoFrame({ window: win as unknown as Window, trustedIssuers: ['https://e.test'] })
    const readies = () => parent.postMessage.mock.calls.filter(([m]) => (m as { type: string }).type === 'ready').length
    return { s, client, readies }
  }

  test('ready before load, then the load during initPayload: one init, for the new generation', async () => {
    vi.useFakeTimers()
    const { s, client } = connected()
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
    s.controller.frameLoaded()
    expect(s.deps.initPayload).toHaveBeenCalledTimes(2)
    s.inits[0].resolve({ payload: { ...initPayload, path: '/old' }, candidate: null })
    s.inits[1].resolve({ payload: initPayload, candidate: null })
    await vi.advanceTimersByTimeAsync(0)
    expect(s.initsPosted()).toHaveLength(1)
    await expect(client.init).resolves.toMatchObject({ path: '/', online: true, saved: null })
    const code = client.authorize()
    await vi.waitFor(() => expect(s.deps.issueCode).toHaveBeenCalledTimes(1))
    s.pending[0].resolve({ code: 'k', approval: 'appr-1' })
    await expect(code).resolves.toMatchObject({ code: 'k' })
  })

  test('no ready after the single retry: the carried ready still gets its init', async () => {
    vi.useFakeTimers()
    const { s, client, readies } = connected()
    await vi.advanceTimersByTimeAsync(2_000)
    expect(readies()).toBe(2)
    expect(s.deps.initPayload).toHaveBeenCalledTimes(1)
    s.controller.frameLoaded()
    await vi.advanceTimersByTimeAsync(3_000)
    s.inits[0].resolve({ payload: initPayload, candidate: null })
    s.inits[1].resolve({ payload: initPayload, candidate: null })
    await vi.advanceTimersByTimeAsync(0)
    expect(readies()).toBe(2)
    expect(s.initsPosted()).toHaveLength(1)
    await expect(client.init).resolves.toMatchObject({ clientId: 'a1' })
  })
})
