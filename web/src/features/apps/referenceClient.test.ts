import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { connectEconumoFrame, exchangeCode, isCanonicalIssuer, refreshTokens } from '../../../../docs/apps/econumo-app.js'

const ISSUER = 'https://e.test'
const APP_ORIGIN = 'https://app.test'

const INIT = {
  econumo: 1,
  type: 'init',
  issuer: ISSUER,
  clientId: 'client-1',
  userId: 'user-1',
  path: '/start',
  language: 'en',
  theme: 'light',
  timezone: 'Europe/Berlin',
  permissions: ['read'],
}

type Listener = (event: unknown) => void

function fakeFrame(readyState: DocumentReadyState = 'complete') {
  const listeners = new Map<string, Set<Listener>>()
  const parent = { postMessage: vi.fn() }
  const doc = { readyState }
  const win = {
    parent,
    document: doc,
    location: { origin: APP_ORIGIN },
    addEventListener(type: string, fn: Listener) {
      if (!listeners.has(type)) {
        listeners.set(type, new Set())
      }
      listeners.get(type)!.add(fn)
    },
    removeEventListener(type: string, fn: Listener) {
      listeners.get(type)?.delete(fn)
    },
  }
  const emit = (type: string, event: unknown) => {
    for (const fn of [...(listeners.get(type) ?? [])]) {
      fn(event)
    }
  }
  return {
    window: win as unknown as Window,
    parent,
    doc,
    load: () => emit('load', {}),
    send: (data: unknown, origin = ISSUER, source: unknown = parent) => emit('message', { data, origin, source }),
    posted: () => parent.postMessage.mock.calls.map(([message, target]) => ({ message, target })),
    postedOfType: (type: string) => parent.postMessage.mock.calls.filter(([message]) => message.type === type),
  }
}

async function sha256url(text: string): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text)))
  return btoa(String.fromCharCode(...digest)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

let warn: ReturnType<typeof vi.spyOn>

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  warn.mockRestore()
})

describe('connectEconumoFrame', () => {
  test('posts ready to the parent on connect, and once more after 2 s without init', () => {
    const f = fakeFrame()
    connectEconumoFrame({ window: f.window })
    expect(f.posted()).toEqual([{ message: { econumo: 1, type: 'ready' }, target: '*' }])
    vi.advanceTimersByTime(1999)
    expect(f.postedOfType('ready')).toHaveLength(1)
    vi.advanceTimersByTime(1)
    expect(f.postedOfType('ready')).toHaveLength(2)
    vi.advanceTimersByTime(10_000)
    expect(f.postedOfType('ready')).toHaveLength(2)
  })

  test('waits for the window load before ready while the document is still loading', () => {
    const f = fakeFrame('loading')
    connectEconumoFrame({ window: f.window })
    expect(f.posted()).toEqual([])
    f.load()
    expect(f.postedOfType('ready')).toHaveLength(1)
  })

  test('sends no second ready once init arrived', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    await expect(frame.init).resolves.toMatchObject({ issuer: ISSUER, clientId: 'client-1' })
    vi.advanceTimersByTime(5000)
    expect(f.postedOfType('ready')).toHaveLength(1)
  })

  test('init returns the granted permissions', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send({ ...INIT, permissions: ['read', 'notifications'] })
    await expect(frame.init).resolves.toEqual({
      issuer: ISSUER,
      clientId: 'client-1',
      userId: 'user-1',
      path: '/start',
      language: 'en',
      theme: 'light',
      timezone: 'Europe/Berlin',
      permissions: ['read', 'notifications'],
      ai: { ask: false, decisions: false },
      online: true,
    })
  })

  test('init without online reads true, and online false is kept', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send({ ...INIT, online: false })
    await expect(frame.init).resolves.toMatchObject({ online: false })
    const g = fakeFrame()
    const other = connectEconumoFrame({ window: g.window })
    g.send({ ...INIT, online: 'no' })
    await expect(other.init).resolves.toMatchObject({ online: true })
  })

  test('init keeps saved absent apart from null', async () => {
    const old = fakeFrame()
    const oldInfo = await (async () => {
      const frame = connectEconumoFrame({ window: old.window })
      old.send(INIT)
      return frame.init
    })()
    expect('saved' in oldInfo).toBe(false)

    const cases: [unknown, unknown][] = [
      [null, null],
      [{ data: 'x', savedAt: '2026-12-16T10:00:00Z' }, { data: 'x', savedAt: '2026-12-16T10:00:00Z' }],
      [{ data: 'x' }, null],
      [{ data: 1, savedAt: 'a' }, null],
      ['x', null],
      [[], null],
    ]
    for (const [sent, read] of cases) {
      const f = fakeFrame()
      const frame = connectEconumoFrame({ window: f.window })
      f.send({ ...INIT, saved: sent })
      const info = await frame.init
      expect('saved' in info).toBe(true)
      expect(info.saved).toEqual(read)
    }
  })

  test('init copies the ai flags the shell sent', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send({ ...INIT, permissions: ['read', 'ai'], ai: { ask: true, decisions: false } })
    await expect(frame.init).resolves.toMatchObject({ permissions: ['read', 'ai'], ai: { ask: true, decisions: false } })
  })

  test.each([
    { ai: undefined },
    { ai: null },
    { ai: true },
    { ai: [true, true] },
    { ai: { ask: true } },
    { ai: { ask: 'true', decisions: true } },
    { ai: { ask: true, decisions: 1 } },
  ])('an init with the ai $ai reads as no AI and is still accepted', async ({ ai }) => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send({ ...INIT, ai })
    await expect(frame.init).resolves.toMatchObject({ issuer: ISSUER, ai: { ask: false, decisions: false } })
  })

  test('an init without permissions reads as none granted', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const { permissions: _, ...withoutPermissions } = INIT
    f.send(withoutPermissions)
    await expect(frame.init).resolves.toMatchObject({ permissions: [] })
  })

  test.each([
    { permissions: 'read' },
    { permissions: null },
    { permissions: { 0: 'read' } },
    { permissions: [1] },
    { permissions: ['read', null] },
  ])('an init with the permissions $permissions is ignored', async ({ permissions }) => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const seen = vi.fn()
    void frame.init.then(seen)
    f.send({ ...INIT, permissions })
    await Promise.resolve()
    expect(seen).not.toHaveBeenCalled()
  })

  test('init from the parent pins the shell origin; a later message from another origin is ignored', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const theme = vi.fn()
    frame.on('theme', theme)
    f.send(INIT)
    await frame.init
    f.send({ econumo: 1, type: 'theme', theme: 'dark' }, 'https://evil.test')
    f.send({ econumo: 1, type: 'theme', theme: 'dark' }, ISSUER, { postMessage: vi.fn() })
    expect(theme).not.toHaveBeenCalled()
    f.send({ econumo: 1, type: 'theme', theme: 'dark' })
    expect(theme).toHaveBeenCalledWith('dark')
    frame.route('/next')
    expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'route', path: '/next', replace: false }, target: ISSUER })
  })

  test('an init from an origin other than its issuer is ignored', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const seen = vi.fn()
    void frame.init.then(seen)
    f.send(INIT, 'https://evil.test')
    f.send(INIT, ISSUER, { postMessage: vi.fn() })
    await Promise.resolve()
    expect(seen).not.toHaveBeenCalled()
  })

  test.each([ISSUER, 'https://lan.e.test'])('with shellOrigin set, an init from %s is accepted', async (origin) => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window, shellOrigin: 'https://lan.e.test' })
    f.send(INIT, origin)
    await expect(frame.init).resolves.toMatchObject({ issuer: ISSUER })
    frame.navigate('/plan')
    expect(f.posted().at(-1)?.target).toBe(origin)
  })

  test('with shellOrigin set, an init from a third origin is ignored', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window, shellOrigin: 'https://lan.e.test' })
    const seen = vi.fn()
    void frame.init.then(seen, () => {})
    f.send(INIT, 'https://evil.test')
    await Promise.resolve()
    expect(seen).not.toHaveBeenCalled()
  })

  test('init rejects with not_in_econumo at once outside a frame', async () => {
    const f = fakeFrame()
    const self = f.window as unknown as { parent: unknown }
    self.parent = self
    const frame = connectEconumoFrame({ window: f.window })
    await expect(frame.init).rejects.toThrow('not_in_econumo')
    await expect(frame.authorize()).rejects.toThrow('not_in_econumo')
    expect(f.parent.postMessage).not.toHaveBeenCalled()
  })

  test('init rejects with not_in_econumo after 10 s without an acceptable init, and a later init is ignored', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const failed = expect(frame.init).rejects.toThrow('not_in_econumo')
    await vi.advanceTimersByTimeAsync(9999)
    f.send(INIT, 'https://evil.test')
    await vi.advanceTimersByTimeAsync(1)
    await failed
    f.send(INIT)
    frame.navigate('/plan')
    expect(f.posted().map((p) => p.message.type)).toEqual(['ready', 'ready'])
  })

  test.each(['https://e.test/', 'http://e.test', 'https://u@e.test'])('an init with the non-canonical issuer %s is ignored', async (issuer) => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const seen = vi.fn()
    void frame.init.then(seen)
    f.send({ ...INIT, issuer }, issuer.startsWith('http://') ? issuer : ISSUER)
    await Promise.resolve()
    expect(seen).not.toHaveBeenCalled()
  })

  test('an init with an issuer outside trustedIssuers is ignored', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: ['https://other.test'] })
    const seen = vi.fn()
    void frame.init.then(seen)
    f.send(INIT)
    await Promise.resolve()
    expect(seen).not.toHaveBeenCalled()
  })

  test('without trustedIssuers it warns once at connect, naming the option, and accepts any canonical issuer', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    expect(warn).toHaveBeenCalledOnce()
    expect(String(warn.mock.calls[0][0])).toContain('trustedIssuers')
    f.send(INIT)
    await expect(frame.init).resolves.toMatchObject({ issuer: ISSUER })
  })

  test("trustedIssuers 'any' accepts any canonical issuer without a warning; a list without one either", async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: 'any' })
    connectEconumoFrame({ window: fakeFrame().window, trustedIssuers: [ISSUER] })
    expect(warn).not.toHaveBeenCalled()
    f.send(INIT)
    await expect(frame.init).resolves.toMatchObject({ issuer: ISSUER })
  })

  test('any other trustedIssuers value is refused at connect', () => {
    const f = fakeFrame()
    expect(() => connectEconumoFrame({ window: f.window, trustedIssuers: ISSUER as never })).toThrow(TypeError)
  })

  test('setLauncherText posts the launcher message and stores the text with the app token', async () => {
    const f = fakeFrame()
    const fetch = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ success: true, message: '', data: {} }), { status: 200 }))
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
    const done = frame.setLauncherText({ issuer: ISSUER, access_token: 'eco_oat_a' }, '3 due')
    expect(fetch).not.toHaveBeenCalled()
    f.send(INIT)
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1))
    await done
    expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'launcher', text: '3 due' }, target: ISSUER })
    const [url, init] = fetch.mock.calls[0]
    expect(url).toBe('https://e.test/api/v1/apps/set-app-launcher')
    expect(init!.method).toBe('POST')
    expect(init!.credentials).toBe('omit')
    expect(init!.redirect).toBe('error')
    const headers = new Headers(init!.headers)
    expect(headers.get('Authorization')).toBe('Bearer eco_oat_a')
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(JSON.parse(String(init!.body))).toEqual({ text: '3 due' })
  })

  test('setLauncherText sends nothing when the tokens were issued by another instance than the one framing the app', async () => {
    const f = fakeFrame()
    const fetch = vi.fn(async () => new Response('{}', { status: 200 }))
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: 'any', fetch })
    f.send({ ...INIT, issuer: 'https://b.test' }, 'https://b.test')
    await frame.init
    await expect(frame.setLauncherText({ issuer: ISSUER, access_token: 'eco_oat_a' }, '3 due')).rejects.toThrow('issuer_mismatch')
    expect(fetch).not.toHaveBeenCalled()
    expect(f.postedOfType('launcher')).toHaveLength(0)
  })

  test('setLauncherText rejects with the status, no code and the field errors when the server refuses the text', async () => {
    const f = fakeFrame()
    const errors = { text: ['This value is too long. It should have 40 characters or less.'] }
    const fetch = vi.fn(async () => new Response(JSON.stringify({ success: false, message: 'Form validation error', code: 400, errors }), { status: 400 }))
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
    f.send(INIT)
    await expect(frame.setLauncherText({ issuer: ISSUER, access_token: 'eco_oat_a' }, 'x'.repeat(41)))
      .rejects.toMatchObject({ message: 'http_400', description: 'Form validation error', code: '', errors, retryAfter: undefined })
    expect(f.postedOfType('launcher')).toHaveLength(0)
  })

  test('setLauncherText posts the launcher message only after the server stored the text', async () => {
    const f = fakeFrame()
    let answer: (r: Response) => void = () => {}
    const fetch = vi.fn(() => new Promise<Response>((resolve) => { answer = resolve }))
    const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
    f.send(INIT)
    const done = frame.setLauncherText({ issuer: ISSUER, access_token: 'eco_oat_a' }, '3 due')
    await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(1))
    expect(f.postedOfType('launcher')).toHaveLength(0)
    answer(new Response(JSON.stringify({ success: true, message: '', data: {} }), { status: 200 }))
    await done
    expect(f.postedOfType('launcher')).toHaveLength(1)
  })

  const ASK = { system: 'Be brief.', prompt: 'Name a fruit.', schema: { name: 'reply', json: { type: 'object', properties: { fruit: { type: 'string' } }, required: ['fruit'], additionalProperties: false } } }
  const DECIDE = {
    state: { title: 'Weekly shop' },
    questions: {
      q1: { type: 'yesno' as const, instructions: 'Is it groceries?', criteria: { true: 'food', false: 'other' } },
      q2: { type: 'choice' as const, instructions: 'Which store?', criteria: { a: 'A', b: 'B' } },
    },
  }

  describe.each([
    {
      name: 'askAI',
      route: 'ask-ai',
      call: (frame: ReturnType<typeof connectEconumoFrame>) => frame.askAI({ issuer: ISSUER, access_token: 'eco_oat_a' }, ASK),
      sent: ASK,
      data: { text: '{"fruit":"pear"}' },
    },
    {
      name: 'makeAIDecision',
      route: 'make-ai-decision',
      call: (frame: ReturnType<typeof connectEconumoFrame>) => frame.makeAIDecision({ issuer: ISSUER, access_token: 'eco_oat_a' }, DECIDE),
      sent: DECIDE,
      data: { answers: { q1: { type: 'yesno', value: 0.9, confidence: 0.8 }, q2: { type: 'none' } } },
    },
  ])('$name', ({ route, call, sent, data }) => {
    test('posts to the issuer with the app token, no credentials, no redirects, no cache, after init', async () => {
      const f = fakeFrame()
      const fetch = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ success: true, message: '', data }), { status: 200 }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      const done = call(frame)
      expect(fetch).not.toHaveBeenCalled()
      f.send(INIT)
      await expect(done).resolves.toEqual(data)
      const [url, init] = fetch.mock.calls[0]
      expect(url).toBe('https://e.test/api/v1/apps/' + route)
      expect(init!.method).toBe('POST')
      expect(init!.credentials).toBe('omit')
      expect(init!.redirect).toBe('error')
      expect(init!.cache).toBe('no-store')
      const headers = new Headers(init!.headers)
      expect(headers.get('Authorization')).toBe('Bearer eco_oat_a')
      expect(headers.get('Content-Type')).toBe('application/json')
      expect(JSON.parse(String(init!.body))).toEqual(sent)
      expect(f.posted().map((p) => p.message.type)).toEqual(['ready'])
    })

    test('sends nothing when the tokens were issued by another instance than the one framing the app', async () => {
      const f = fakeFrame()
      const fetch = vi.fn(async () => new Response('{}', { status: 200 }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: 'any', fetch })
      f.send({ ...INIT, issuer: 'https://b.test' }, 'https://b.test')
      await frame.init
      await expect(call(frame)).rejects.toThrow('issuer_mismatch')
      expect(fetch).not.toHaveBeenCalled()
    })

    test('rejects with the status, the message and the messageCode of a coded refusal', async () => {
      const f = fakeFrame()
      const body = { success: false, message: 'AI is switched off for this account.', code: 400, errors: {}, messageCode: 'authserver.app_ai_off' }
      const fetch = vi.fn(async () => new Response(JSON.stringify(body), { status: 400 }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toMatchObject({ message: 'http_400', description: 'AI is switched off for this account.', code: 'authserver.app_ai_off', errors: {}, retryAfter: undefined })
    })

    test('rejects a 429 with http_429, no code and the Retry-After seconds', async () => {
      const f = fakeFrame()
      const body = { success: false, message: 'Too many attempts. Try again later.', code: 429, errors: {} }
      const fetch = vi.fn(async () => new Response(JSON.stringify(body), { status: 429, headers: { 'Retry-After': '42' } }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toMatchObject({ message: 'http_429', code: '', retryAfter: 42 })
    })

    test('reads Retry-After only on a 429', async () => {
      const f = fakeFrame()
      const fetch = vi.fn(async () => new Response('{}', { status: 503, headers: { 'Retry-After': '42' } }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toMatchObject({ message: 'http_503', retryAfter: undefined })
    })

    test('a body that fails to download rejects with the network error, not bad_response', async () => {
      const f = fakeFrame()
      const failure = new TypeError('network error')
      const fetch = vi.fn(async () => ({ ok: true, status: 200, headers: new Headers(), json: async () => { throw failure } }) as unknown as Response)
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toBe(failure)
    })

    test('rejects a validation refusal with its field errors', async () => {
      const f = fakeFrame()
      const errors = { prompt: ['This value should not be blank.'] }
      const fetch = vi.fn(async () => new Response(JSON.stringify({ success: false, message: 'Validation failed', code: 400, errors }), { status: 400 }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toMatchObject({ message: 'http_400', code: '', errors })
    })

    test('a network failure rejects with the fetch error itself', async () => {
      const f = fakeFrame()
      const failure = new TypeError('Failed to fetch')
      const fetch = vi.fn(async () => { throw failure })
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toBe(failure)
    })

    test('rejects a success that carries no answer with bad_response', async () => {
      const f = fakeFrame()
      const fetch = vi.fn(async () => new Response(JSON.stringify({ success: true, message: '', data: {} }), { status: 200 }))
      const frame = connectEconumoFrame({ window: f.window, trustedIssuers: [ISSUER], fetch })
      f.send(INIT)
      await expect(call(frame)).rejects.toThrow('bad_response')
    })
  })

  test('nothing but ready is posted before init', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    void frame.authorize()
    frame.route('/a')
    frame.navigate('/budget')
    frame.launcher('3 due')
    await vi.advanceTimersByTimeAsync(1000)
    expect(f.posted().map((p) => p.message.type)).toEqual(['ready'])
  })

  test('authorize posts a 43-character S256 challenge and resolves only on the matching code', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const result = frame.authorize()
    const settled = vi.fn()
    void result.then(settled)
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    const [[message, target]] = f.postedOfType('authorize')
    expect(target).toBe(ISSUER)
    expect(message.codeChallenge).toMatch(/^[A-Za-z0-9_-]{43}$/)

    f.send({ econumo: 1, type: 'code', codeChallenge: 'x'.repeat(43), code: 'other' })
    await Promise.resolve()
    expect(settled).not.toHaveBeenCalled()

    f.send({ econumo: 1, type: 'code', codeChallenge: message.codeChallenge, code: 'the-code' })
    const auth = await result
    expect(auth).toMatchObject({ issuer: ISSUER, clientId: 'client-1', code: 'the-code', redirectUri: APP_ORIGIN })
    expect(auth.verifier).toMatch(/^[A-Za-z0-9_-]{43}$/)
    expect(await sha256url(auth.verifier)).toBe(message.codeChallenge)
  })

  test('two authorize calls at once share one attempt', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const a = frame.authorize()
    const b = frame.authorize()
    expect(a).toBe(b)
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
  })

  test('authorize waits 20 s, one attempt, then rejects with timeout; a late code changes nothing', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const result = frame.authorize()
    const failed = expect(result).rejects.toThrow('timeout')
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    const first = f.postedOfType('authorize')[0][0].codeChallenge as string
    await vi.advanceTimersByTimeAsync(19_999)
    expect(f.postedOfType('authorize')).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    await failed
    expect(f.postedOfType('authorize')).toHaveLength(1)

    const next = frame.authorize()
    const settled = vi.fn()
    void next.then(settled)
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(2))
    f.send({ econumo: 1, type: 'code', codeChallenge: first, code: 'late' })
    await Promise.resolve()
    expect(settled).not.toHaveBeenCalled()
    const second = f.postedOfType('authorize')[1][0].codeChallenge
    f.send({ econumo: 1, type: 'code', codeChallenge: second, code: 'second' })
    const auth = await next
    expect(auth.code).toBe('second')
    expect(await sha256url(auth.verifier)).toBe(second)
  })

  test('authorize rejects offline on the shell answer', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const result = frame.authorize()
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    const challenge = f.postedOfType('authorize')[0][0].codeChallenge
    f.send({ econumo: 1, type: 'code', codeChallenge: challenge, error: 'offline' })
    await expect(result).rejects.toThrow('offline')
  })

  test('an authorize waiting when online goes false rejects at once, and the next call posts a new challenge', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const result = frame.authorize()
    const failed = expect(result).rejects.toThrow('offline')
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    f.send({ econumo: 1, type: 'online', online: false })
    await failed

    const next = frame.authorize()
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(2))
    const [a, b] = f.postedOfType('authorize').map(([m]) => m.codeChallenge)
    expect(b).not.toBe(a)
    f.send({ econumo: 1, type: 'code', codeChallenge: b, code: 'back' })
    await expect(next).resolves.toMatchObject({ code: 'back' })
  })

  test("on('online') fires on a boolean and ignores anything else", async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    const seen: boolean[] = []
    frame.on('online', (v) => seen.push(v))
    f.send(INIT)
    await frame.init
    f.send({ econumo: 1, type: 'online', online: false })
    f.send({ econumo: 1, type: 'online', online: true })
    f.send({ econumo: 1, type: 'online', online: 'yes' })
    f.send({ econumo: 1, type: 'online' })
    f.send({ econumo: 1, type: 'online', online: false }, 'https://evil.test')
    expect(seen).toEqual([false, true])
  })

  describe('save', () => {
    async function framed(extra: Record<string, unknown> = { saved: null }) {
      const f = fakeFrame()
      const frame = connectEconumoFrame({ window: f.window })
      f.send({ ...INIT, ...extra })
      await frame.init
      return { f, frame }
    }

    test('posts a string and null', async () => {
      const { f, frame } = await framed()
      expect(frame.save('x')).toBe(true)
      expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'save', data: 'x' }, target: ISSUER })
      expect(frame.save(null)).toBe(true)
      expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'save', data: null }, target: ISSUER })
    })

    test('refuses without a shell that announced saving', async () => {
      const f = fakeFrame()
      const frame = connectEconumoFrame({ window: f.window })
      expect(frame.save('x')).toBe(false)
      expect(frame.save(null)).toBe(false)
      f.send(INIT)
      await frame.init
      expect(frame.save('x')).toBe(false)
      expect(frame.save(null)).toBe(false)
      expect(f.postedOfType('save')).toHaveLength(0)
    })

    test('refuses over 1 MB of UTF-8 and anything that is not a string or null', async () => {
      const { f, frame } = await framed()
      expect(frame.save('é'.repeat(524_289))).toBe(false)
      expect(f.postedOfType('save')).toHaveLength(0)
      expect(frame.save('é'.repeat(524_288))).toBe(true)
      expect(f.postedOfType('save')).toHaveLength(1)
      expect(frame.save(5 as unknown as string)).toBe(false)
      expect(frame.save(undefined as unknown as string)).toBe(false)
      expect(f.postedOfType('save')).toHaveLength(1)
    })
  })

  test('authorize rejects with not_approved on the error reply', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const result = frame.authorize()
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    const challenge = f.postedOfType('authorize')[0][0].codeChallenge
    f.send({ econumo: 1, type: 'code', codeChallenge: challenge, error: 'not_approved' })
    await expect(result).rejects.toThrow('not_approved')
  })

  test('authorize rejects with pkce_unavailable without crypto.subtle, and a later call starts afresh', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    const realCrypto = globalThis.crypto
    vi.stubGlobal('crypto', { getRandomValues: <T extends ArrayBufferView<ArrayBuffer>>(a: T) => realCrypto.getRandomValues(a) })
    const first = frame.authorize()
    await expect(first).rejects.toThrow('pkce_unavailable')
    expect(f.postedOfType('authorize')).toHaveLength(0)
    vi.unstubAllGlobals()

    const second = frame.authorize()
    expect(second).not.toBe(first)
    await vi.waitFor(() => expect(f.postedOfType('authorize')).toHaveLength(1))
    const challenge = f.postedOfType('authorize')[0][0].codeChallenge
    f.send({ econumo: 1, type: 'code', codeChallenge: challenge, code: 'the-code' })
    await expect(second).resolves.toMatchObject({ code: 'the-code' })
  })

  test('navigate and launcher go to the pinned shell origin', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    await frame.init
    frame.navigate('/budget')
    frame.launcher('3 due')
    frame.route('/x', { replace: true })
    expect(f.posted().slice(-3)).toEqual([
      { message: { econumo: 1, type: 'navigate', to: '/budget' }, target: ISSUER },
      { message: { econumo: 1, type: 'launcher', text: '3 due' }, target: ISSUER },
      { message: { econumo: 1, type: 'route', path: '/x', replace: true }, target: ISSUER },
    ])
  })

  test('failed posts once the shell is known', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    f.send(INIT)
    await frame.init
    frame.failed()
    expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'failed' }, target: ISSUER })
  })

  test('paints rides on ready only when asked for', () => {
    const f = fakeFrame()
    connectEconumoFrame({ window: f.window, paints: true })
    expect(f.posted()).toEqual([{ message: { econumo: 1, type: 'ready', paints: true }, target: '*' }])
  })

  test('painted posts once, after the next frame', async () => {
    const f = fakeFrame()
    const frames: Array<() => void> = []
    ;(f.window as unknown as { requestAnimationFrame: (fn: () => void) => void }).requestAnimationFrame = (fn) => { frames.push(fn) }
    const frame = connectEconumoFrame({ window: f.window, paints: true })
    f.send(INIT)
    await frame.init
    frame.painted()
    frame.painted()
    expect(f.postedOfType('painted')).toHaveLength(0)
    frames.forEach((fn) => fn())
    vi.advanceTimersByTime(0)
    expect(f.posted().at(-1)).toEqual({ message: { econumo: 1, type: 'painted' }, target: ISSUER })
    vi.advanceTimersByTime(1000)
    expect(f.postedOfType('painted')).toHaveLength(1)
  })

  test('painted posts after 100 ms when the browser runs no frame', async () => {
    const f = fakeFrame()
    ;(f.window as unknown as { requestAnimationFrame: () => void }).requestAnimationFrame = () => {}
    const frame = connectEconumoFrame({ window: f.window, paints: true })
    f.send(INIT)
    await frame.init
    frame.painted()
    vi.advanceTimersByTime(99)
    expect(f.postedOfType('painted')).toHaveLength(0)
    vi.advanceTimersByTime(1)
    expect(f.postedOfType('painted')).toHaveLength(1)
  })

  test('painted posts once when the frame runs after the 100 ms fallback', async () => {
    const f = fakeFrame()
    const frames: Array<() => void> = []
    ;(f.window as unknown as { requestAnimationFrame: (fn: () => void) => void }).requestAnimationFrame = (fn) => { frames.push(fn) }
    const frame = connectEconumoFrame({ window: f.window, paints: true })
    f.send(INIT)
    await frame.init
    frame.painted()
    vi.advanceTimersByTime(100)
    frames.forEach((fn) => fn())
    vi.advanceTimersByTime(10)
    expect(f.postedOfType('painted')).toHaveLength(1)
  })

  test('painted before init reaches nobody, and a later call still posts', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window, paints: true })
    frame.painted()
    await vi.advanceTimersByTimeAsync(1000)
    expect(f.postedOfType('painted')).toHaveLength(0)
    f.send(INIT)
    await frame.init
    frame.painted()
    vi.advanceTimersByTime(100)
    expect(f.postedOfType('painted')).toHaveLength(1)
  })

  test('failed before init reaches nobody', async () => {
    const f = fakeFrame()
    const frame = connectEconumoFrame({ window: f.window })
    frame.failed()
    await vi.advanceTimersByTimeAsync(1000)
    expect(f.postedOfType('failed')).toHaveLength(0)
  })
})

function fakeFetch(body: unknown, status = 200) {
  return vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))
}

const TOKENS = { access_token: 'eco_oat_a', token_type: 'Bearer', expires_in: 3600, refresh_token: 'r1', scope: 'read' }

describe('token calls', () => {
  test('exchangeCode posts the form to issuer/oauth/token without Authorization and with credentials omit', async () => {
    const fetch = fakeFetch(TOKENS)
    const tokens = await exchangeCode(
      { issuer: ISSUER, clientId: 'client-1', code: 'the-code', verifier: 'v'.repeat(43), redirectUri: APP_ORIGIN },
      { fetch },
    )
    expect(tokens).toEqual({ ...TOKENS, issuer: ISSUER })
    const [url, maybeInit] = fetch.mock.calls[0]
    const init = maybeInit!
    expect(url).toBe('https://e.test/oauth/token')
    expect(init.method).toBe('POST')
    expect(init.credentials).toBe('omit')
    expect(init.redirect).toBe('error')
    const headers = new Headers(init.headers)
    expect(headers.has('Authorization')).toBe(false)
    expect(headers.get('Content-Type')).toBe('application/x-www-form-urlencoded')
    const form = new URLSearchParams(String(init.body))
    expect(Object.fromEntries(form)).toEqual({
      grant_type: 'authorization_code',
      code: 'the-code',
      redirect_uri: APP_ORIGIN,
      client_id: 'client-1',
      code_verifier: 'v'.repeat(43),
    })
  })

  test('exchangeCode refuses a non-canonical issuer without calling it', async () => {
    const fetch = fakeFetch(TOKENS)
    await expect(exchangeCode(
      { issuer: 'https://e.test/x', clientId: 'c', code: 'c', verifier: 'v', redirectUri: APP_ORIGIN },
      { fetch },
    )).rejects.toThrow('invalid_issuer')
    expect(fetch).not.toHaveBeenCalled()
  })

  test('an OAuth error reply rejects with its error code', async () => {
    const fetch = fakeFetch({ error: 'invalid_grant', error_description: 'x' }, 400)
    await expect(exchangeCode(
      { issuer: ISSUER, clientId: 'c', code: 'c', verifier: 'v', redirectUri: APP_ORIGIN },
      { fetch },
    )).rejects.toThrow('invalid_grant')
  })

  test('refreshTokens posts the tokens\' refresh_token with client_id to the tokens\' issuer', async () => {
    const fetch = fakeFetch(TOKENS)
    const tokens = await refreshTokens({ ...TOKENS, refresh_token: 'r0', issuer: ISSUER }, { clientId: 'client-1', fetch, clientSecret: 's3' })
    expect(tokens).toEqual({ ...TOKENS, issuer: ISSUER })
    expect(fetch.mock.calls[0][0]).toBe('https://e.test/oauth/token')
    const [url, maybeInit] = fetch.mock.calls[0]
    const init = maybeInit!
    expect(url).toBe('https://e.test/oauth/token')
    expect(init.credentials).toBe('omit')
    expect(Object.fromEntries(new URLSearchParams(String(init.body)))).toEqual({
      grant_type: 'refresh_token',
      refresh_token: 'r0',
      client_id: 'client-1',
      client_secret: 's3',
    })
  })

  test('refreshTokens sends nothing when the tokens carry a non-canonical issuer', async () => {
    const fetch = fakeFetch(TOKENS)
    await expect(refreshTokens({ issuer: 'https://e.test/x', refresh_token: 'r0' }, { clientId: 'c', fetch })).rejects.toThrow('invalid_issuer')
    expect(fetch).not.toHaveBeenCalled()
  })
})

test('isCanonicalIssuer accepts only a bare https origin', () => {
  expect(isCanonicalIssuer('https://e.test')).toBe(true)
  expect(isCanonicalIssuer('https://e.test:8443')).toBe(true)
  expect(isCanonicalIssuer('http://localhost:8181')).toBe(true)
  expect(isCanonicalIssuer('http://127.0.0.1:8181')).toBe(true)
  for (const bad of ['https://e.test/', 'http://e.test', 'https://u@e.test', 'https://e.test:443', 'https://E.test', 'https://e.test/mcp', 'https://e.test?x', 'e.test', '']) {
    expect(isCanonicalIssuer(bad)).toBe(false)
  }
})
