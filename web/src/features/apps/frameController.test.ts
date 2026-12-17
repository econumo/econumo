import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios'
import type { IssueAppCodeDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import type { AppRefusal } from './errors'
import { createFrameController, sameBinding, type FrameBinding, type FrameControllerDeps } from './frameController'
import { FRAME_FIRST_READY_LIMIT_MS, FRAME_READY_TIMEOUT_MS, type InitPayload, type ShellMessage } from './protocol'

const binding: FrameBinding = { token: 't1', userId: 'u1', backend: 'https://e.test', appId: 'a1', origin: 'https://app.test' }
const frame = {} as MessageEventSource
const C1 = 'a'.repeat(43)
const C2 = 'b'.repeat(43)
const initPayload: InitPayload = {
  issuer: 'https://e.test', clientId: 'a1', userId: 'u1', path: '/', language: 'en', theme: 'light', timezone: 'UTC', permissions: ['read'],
  ai: { ask: false, decisions: false },
}

const msg = (data: object, over: Partial<{ origin: string; source: MessageEventSource | null }> = {}) => ({
  data: { econumo: 1, ...data },
  origin: 'https://app.test',
  source: frame,
  ...over,
})

interface Deferred {
  req: IssueAppCodeDto
  resolve(v: IssueAppCodeResultDto): void
  reject(e: unknown): void
}

function coded(messageCode?: string, status = 400): AxiosError {
  const data = messageCode === undefined ? { success: false, message: 'x', code: 400, errors: {} } : { success: false, message: 'x', code: 400, errors: {}, messageCode }
  const response = { status, data, statusText: '', headers: {}, config: { headers: new AxiosHeaders() } } as AxiosResponse
  return new AxiosError('refused', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

function setup(over: Partial<FrameControllerDeps> = {}) {
  const posted: ShellMessage[] = []
  const pending: Deferred[] = []
  let live: FrameBinding | null = binding
  let win: MessageEventSource | null = frame
  const deps = {
    post: vi.fn((m: ShellMessage) => { posted.push(m) }),
    frameWindow: () => win,
    liveBinding: () => live,
    issueCode: vi.fn((req: IssueAppCodeDto) => new Promise<IssueAppCodeResultDto>((resolve, reject) => {
      pending.push({ req, resolve, reject })
    })),
    initPayload: () => initPayload,
    onRoute: vi.fn(),
    onNavigate: vi.fn(),
    onLauncher: vi.fn(),
    onFirstReady: vi.fn(),
    onRefusal: vi.fn<(r: AppRefusal) => void>(),
    onTimeout: vi.fn(),
    onFailed: vi.fn(),
    ...over,
  }
  const controller = createFrameController(binding, deps)
  return {
    controller,
    deps,
    posted,
    pending,
    setLive: (b: FrameBinding | null) => { live = b },
    setWindow: (w: MessageEventSource | null) => { win = w },
    codes: () => posted.filter((m) => m.type === 'code'),
  }
}

const flush = () => new Promise((r) => setTimeout(r, 0))

afterEach(() => {
  vi.useRealTimers()
})

test('ready posts init with the live payload', () => {
  const { controller, posted } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  expect(posted).toEqual([{ econumo: 1, type: 'init', ...initPayload }])
})

test('a duplicate ready re-sends init and never requests a code', () => {
  const { controller, posted, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'ready' }))
  expect(posted.filter((m) => m.type === 'init')).toHaveLength(2)
  expect(deps.issueCode).not.toHaveBeenCalled()
})

test('authorize issues one code bound to the binding and delivers it with the echoed challenge', async () => {
  const { controller, deps, pending, codes } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(deps.issueCode).toHaveBeenCalledWith({ id: 'a1', codeChallenge: C1, origin: 'https://app.test' })
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }])
})

test('an authorize before ready is ignored', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(deps.issueCode).not.toHaveBeenCalled()
})

test('a second authorize while one is in flight is ignored', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  expect(deps.issueCode).toHaveBeenCalledTimes(1)
})

test('a repeated challenge already answered in this generation is ignored', async () => {
  const { controller, deps, pending } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(deps.issueCode).toHaveBeenCalledTimes(1)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  expect(deps.issueCode).toHaveBeenCalledTimes(2)
})

test('a code that arrives after dispose is dropped', async () => {
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.dispose()
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(codes()).toEqual([])
  controller.handleMessage(msg({ type: 'ready' }))
  controller.sendTheme('dark')
  expect(deps.post).toHaveBeenCalledTimes(1)
})

test('a refusal that arrives after dispose is dropped', async () => {
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.dispose()
  pending[0].reject(coded('authserver.app_not_approved'))
  await flush()
  expect(codes()).toEqual([])
  expect(deps.onRefusal).not.toHaveBeenCalled()
})

test('a code that arrives after the session changed is dropped', async () => {
  const { controller, pending, codes, setLive } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  setLive({ ...binding, token: 't2' })
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(codes()).toEqual([])
})

test('no code is requested when the binding already changed', () => {
  const { controller, deps, setLive } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  setLive({ ...binding, userId: 'u2' })
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  setLive(null)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  expect(deps.issueCode).not.toHaveBeenCalled()
})

test('a code that arrives after a frame reload is dropped', async () => {
  const { controller, pending, codes } = setup()
  const first = controller.generation
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.frameLoaded()
  expect(controller.generation).toBeGreaterThan(first)
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(codes()).toEqual([])
})

test('a second document that sends ready before its load can authorize after it without a new ready', async () => {
  vi.useFakeTimers()
  const { controller, deps, pending, posted, codes } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const first = controller.generation
  controller.handleMessage(msg({ type: 'ready' }))
  const second = controller.generation
  expect(second).toBeGreaterThan(first)
  expect(posted.filter((m) => m.type === 'init')).toHaveLength(2)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  controller.frameLoaded()
  expect(controller.generation).toBeGreaterThan(second)
  const C3 = 'c'.repeat(43)
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C3 }))
  expect(deps.issueCode).toHaveBeenLastCalledWith({ id: 'a1', codeChallenge: C3, origin: 'https://app.test' })
  pending[0].resolve({ code: 'k1', approval: 'appr-1' })
  pending[1].resolve({ code: 'k2', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(codes()).toEqual([])
  pending[2].resolve({ code: 'k3', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C3, code: 'k3' }])
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('a reload after a duplicate ready drops the pending code', async () => {
  vi.useFakeTimers()
  const { controller, pending, codes, deps } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const before = controller.generation
  controller.frameLoaded()
  expect(controller.generation).toBeGreaterThan(before)
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(codes()).toEqual([])
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('a document that says ready and authorize, then navigates away before its first load, gets no code', async () => {
  vi.useFakeTimers()
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  const before = controller.generation
  controller.frameLoaded()
  expect(controller.generation).toBeGreaterThan(before)
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(codes()).toEqual([])
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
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
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await vi.advanceTimersByTimeAsync(0)
  expect(codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, code: 'k' }])
  await vi.advanceTimersByTimeAsync(FRAME_READY_TIMEOUT_MS * 2)
  expect(deps.onTimeout).not.toHaveBeenCalled()
})

test('a reload with no ready since restarts the never-ready timer, which only ready stops', async () => {
  vi.useFakeTimers()
  const { controller, deps } = setup()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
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

test('ready stops the never-ready timer and dispose drops it', () => {
  vi.useFakeTimers()
  const a = setup()
  a.controller.handleMessage(msg({ type: 'ready' }))
  vi.advanceTimersByTime(FRAME_READY_TIMEOUT_MS * 2)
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
  const { controller, deps, pending, codes } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  controller.handleMessage(msg({ type: 'failed' }))
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  vi.mocked(deps.post).mockClear()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C2 }))
  controller.handleMessage(msg({ type: 'route', path: '/x' }))
  controller.handleMessage(msg({ type: 'navigate', to: '/budget' }))
  controller.handleMessage(msg({ type: 'launcher', text: 'x' }))
  controller.frameLoaded()
  controller.sendTheme('dark')
  controller.sendLanguage('de')
  controller.sendRoute('/y')
  expect(codes()).toEqual([])
  expect(deps.post).not.toHaveBeenCalled()
  expect(deps.issueCode).toHaveBeenCalledTimes(1)
  expect(deps.onRoute).not.toHaveBeenCalled()
  expect(deps.onNavigate).not.toHaveBeenCalled()
  expect(deps.onLauncher).not.toHaveBeenCalled()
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
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  pending[0].reject(coded())
  await flush()
  expect(deps.onRefusal).toHaveBeenCalledWith('invalid')
  expect(codes()).toEqual([])
})

test('a code is not delivered when the frame window changed', async () => {
  const { controller, pending, codes, setWindow } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  setWindow({} as MessageEventSource)
  pending[0].resolve({ code: 'k', approval: 'appr-1' })
  await flush()
  expect(codes()).toEqual([])
})

test('not_approved posts the code error and reports the refusal', async () => {
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  pending[0].reject(coded('authserver.app_not_approved'))
  await flush()
  expect(codes()).toEqual([{ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }])
  expect(deps.onRefusal).toHaveBeenCalledWith('not_approved')
})

test.each<[string, AxiosError | Error, AppRefusal, boolean]>([
  ['manifest_changed', coded('authserver.manifest_changed'), 'manifest_changed', true],
  ['not_found', coded('authserver.app_not_found'), 'not_found', false],
  ['not_installed', coded('authserver.app_not_installed'), 'not_installed', false],
  ['busy', coded('authserver.app_busy'), 'busy', false],
  ['failed', new Error('network'), 'failed', false],
])('%s is reported, with a code message only for manifest_changed', async (_name, err, refusal, posts) => {
  const { controller, pending, codes, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  pending[0].reject(err)
  await flush()
  expect(deps.onRefusal).toHaveBeenCalledWith(refusal)
  expect(codes()).toEqual(posts ? [{ econumo: 1, type: 'code', codeChallenge: C1, error: 'not_approved' }] : [])
})

test('a refusal after the session changed is dropped', async () => {
  const { controller, pending, codes, deps, setLive } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'authorize', codeChallenge: C1 }))
  setLive({ ...binding, token: 't2' })
  pending[0].reject(coded('authserver.app_not_approved'))
  await flush()
  expect(codes()).toEqual([])
  expect(deps.onRefusal).not.toHaveBeenCalled()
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

test('theme, language and route are posted only after init', () => {
  const { controller, posted } = setup()
  controller.sendTheme('dark')
  controller.sendLanguage('ru')
  controller.sendRoute('/b')
  expect(posted).toEqual([])
  controller.handleMessage(msg({ type: 'ready' }))
  controller.sendTheme('dark')
  controller.sendLanguage('ru')
  controller.sendRoute('/b')
  expect(posted.slice(1)).toEqual([
    { econumo: 1, type: 'theme', theme: 'dark' },
    { econumo: 1, type: 'language', language: 'ru' },
    { econumo: 1, type: 'route', path: '/b' },
  ])
})

test('onFirstReady fires once per controller, not per generation', () => {
  const { controller, deps } = setup()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.frameLoaded()
  controller.frameLoaded()
  controller.handleMessage(msg({ type: 'ready' }))
  controller.handleMessage(msg({ type: 'ready' }))
  expect(deps.onFirstReady).toHaveBeenCalledTimes(1)
})

test('two controllers never share a generation', () => {
  const a = setup().controller
  const b = setup().controller
  expect(a.generation).not.toBe(b.generation)
})

test('sameBinding needs two equal bindings', () => {
  expect(sameBinding(binding, { ...binding })).toBe(true)
  expect(sameBinding(null, null)).toBe(false)
  expect(sameBinding(binding, null)).toBe(false)
  for (const key of Object.keys(binding) as (keyof FrameBinding)[]) {
    expect(sameBinding(binding, { ...binding, [key]: 'x' })).toBe(false)
  }
})
