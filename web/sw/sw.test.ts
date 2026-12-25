import fs from 'node:fs'
import path from 'node:path'

const ORIGIN = 'https://econumo.test'
const FILES = ['/', '/assets/index-abc.js', '/icons/logo.png']
const CONFIG_CACHE = 'econumo-config'
const page = (label: string) => `${label}<script src="/assets/index-abc.js"></script>`
// what the server answers while it runs this build
const sameBuild = (label: string) =>
  vi.fn(async (r: Req) => {
    const pathname = new URL(r.url, ORIGIN).pathname
    return new Response(pathname === '/' ? page(label) : `${label}:${pathname}`)
  })
const source = fs.readFileSync(path.resolve(import.meta.dirname, 'sw.js'), 'utf8')

type Req = { url: string; method?: string; mode?: string }
type Handler = (event: unknown) => void

function key(x: string | Req): string {
  return new URL(typeof x === 'string' ? x : x.url, ORIGIN).href
}

function makeCaches() {
  const store = new Map<string, Map<string, Response>>()
  const open = async (name: string) => {
    if (!store.has(name)) store.set(name, new Map())
    const c = store.get(name)!
    return {
      put: async (k: string | Req, r: Response) => void c.set(key(k), r),
      match: async (k: string | Req) => c.get(key(k))?.clone(),
      addAll: async (reqs: Req[]) => {
        for (const r of reqs) {
          const res = await fetchMock(r)
          if (!res.ok) throw new Error('addAll')
          c.set(key(r), res)
        }
      },
    }
  }
  return {
    store,
    api: {
      open,
      keys: async () => [...store.keys()],
      delete: async (name: string) => store.delete(name),
      match: async (k: string | Req) => {
        for (const c of store.values()) {
          const hit = c.get(key(k))
          if (hit) return hit.clone()
        }
        return undefined
      },
    },
  }
}

let fetchMock: ReturnType<typeof vi.fn>
let caches: ReturnType<typeof makeCaches>
let handlers: Record<string, Handler>
let immediateTimers = false
// shrinks the worker's own timers, so a test can run past them in milliseconds
let timerScale = 1
let showNotification: ReturnType<typeof vi.fn>
let matchAll: ReturnType<typeof vi.fn>
let openWindow: ReturnType<typeof vi.fn>

function fakeClient(url: string) {
  return { url, focus: vi.fn(async () => {}), navigate: vi.fn(async () => {}) }
}

function boot(buildHash = 'v1', files = FILES) {
  handlers = {}
  caches = caches ?? makeCaches()
  const self = {
    __ECONUMO_SW__: { buildHash, files },
    location: { origin: ORIGIN },
    addEventListener: (type: string, fn: Handler) => (handlers[type] = fn),
    skipWaiting: vi.fn(async () => {}),
    registration: { showNotification },
    clients: { claim: vi.fn(async () => {}), matchAll, openWindow },
  }
  const timer = (fn: () => void, ms: number) => setTimeout(fn, immediateTimers ? 0 : ms * timerScale)
  // the worker builds relative Requests, which Node's Request cannot resolve
  const RequestShim = function (url: string, init?: object) {
    return { url: new URL(url, ORIGIN).href, method: 'GET', mode: 'cors', ...init }
  }
  new Function('self', 'caches', 'fetch', 'setTimeout', 'clearTimeout', 'Request', source)(self, caches.api, (r: Req) => fetchMock(r), timer, clearTimeout, RequestShim)
}

async function lifecycle(type: 'install' | 'activate') {
  let done: Promise<unknown> = Promise.resolve()
  handlers[type]({ waitUntil: (p: Promise<unknown>) => (done = p) })
  await done
}

function fetchEvent(pathname: string, mode = 'cors', method = 'GET') {
  const event = {
    request: { url: ORIGIN + pathname, method, mode },
    response: undefined as Promise<Response> | undefined,
    respondWith(p: Promise<Response>) {
      this.response = p
    },
    waitUntil() {},
  }
  handlers.fetch(event)
  return event
}

const online = (body = 'net') => vi.fn(async () => new Response(body, { status: 200 }))
const offline = () => vi.fn(async () => Promise.reject(new TypeError('Failed to fetch')))

beforeEach(async () => {
  immediateTimers = false
  timerScale = 1
  showNotification = vi.fn(async () => {})
  matchAll = vi.fn(async () => [])
  openWindow = vi.fn(async () => {})
  caches = undefined as unknown as ReturnType<typeof makeCaches>
  fetchMock = sameBuild('v1')
  boot()
  await lifecycle('install')
  await pageRanWith('v1:/econumo-config.js')
})

// what the page does at boot (rememberRunningConfig): only it stores the config
async function pageRanWith(config: string) {
  await (await caches.api.open(CONFIG_CACHE)).put('/econumo-config.js', new Response(config))
}

it('precaches every shell file on install', async () => {
  expect([...caches.store.get('econumo-shell-v1')!.keys()]).toEqual(FILES.map((f) => ORIGIN + f))
})

const cacheModes = () => Object.fromEntries(fetchMock.mock.calls.map(([r]) => [new URL(r.url).pathname, r.cache]))

it('an install takes fingerprinted assets from the browser cache and every other shell file from the server', async () => {
  fetchMock = sameBuild('v2')
  boot('v2')
  await lifecycle('install')
  expect(cacheModes()).toEqual({ '/': 'reload', '/assets/index-abc.js': 'default', '/icons/logo.png': 'reload' })
})

it('opens the network copy of the shell when online, leaving the offline copy to the precache', async () => {
  fetchMock = online('newer build')
  const event = fetchEvent('/budget/123', 'navigate')
  expect(await (await event.response!).text()).toBe('newer build')
  await new Promise((r) => setTimeout(r, 0))
  // its bundle is not cached yet: kept, the next offline launch would be blank
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

it('opens the cached shell offline', async () => {
  fetchMock = offline()
  const event = fetchEvent('/account/1', 'navigate')
  expect(await (await event.response!).text()).toBe(page('v1'))
})

it('opens the cached shell when the network hangs', async () => {
  immediateTimers = true
  boot()
  await lifecycle('install')
  fetchMock = vi.fn(() => new Promise<Response>(() => {}))
  const event = fetchEvent('/', 'navigate')
  expect(await (await event.response!).text()).toBe(page('v1'))
})

it('opens the cached shell when the server answers a 5xx', async () => {
  fetchMock = vi.fn(async () => new Response('bad gateway', { status: 502 }))
  const event = fetchEvent('/account/1', 'navigate')
  expect(await (await event.response!).text()).toBe(page('v1'))
})

it('opens the cached shell when a proxy answers a navigation with a 404', async () => {
  // the server answers every client route with the shell, so this 404 is from in front of it
  fetchMock = vi.fn(async () => new Response('404 page not found', { status: 404 }))
  const event = fetchEvent('/account/1', 'navigate')
  expect(await (await event.response!).text()).toBe(page('v1'))
})

it('answers the runtime config from the cache when a proxy answers it with a 404', async () => {
  fetchMock = vi.fn(async () => new Response('404 page not found', { status: 404 }))
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('v1:/econumo-config.js')
})

it('passes a 404 through when nothing is cached for the request', async () => {
  fetchMock = vi.fn(async () => new Response('gone', { status: 404 }))
  expect((await fetchEvent('/not-cached.png').response!).status).toBe(404)
})

it('a page opened from the cached shell gets the cached config, even with the server answering it', async () => {
  // a new config would make the old bundle discard the stored data as another build's
  fetchMock = vi.fn(async () => new Response('bad gateway', { status: 502 }))
  await fetchEvent('/account/1', 'navigate').response
  fetchMock = online('config of a newer build')
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('v1:/econumo-config.js')
  expect(fetchMock).not.toHaveBeenCalled()
})

it('a page opened from the network right after a cached one gets the network config', async () => {
  fetchMock = vi.fn(async () => new Response('bad gateway', { status: 502 }))
  await fetchEvent('/account/1', 'navigate').response
  fetchMock = online('config of this build')
  await fetchEvent('/account/1', 'navigate').response
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('config of this build')
})

it('a page opened from the network gets the network config, and only the page may store it', async () => {
  fetchMock = online('config of this build')
  await fetchEvent('/account/1', 'navigate').response
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('config of this build')
  await new Promise((r) => setTimeout(r, 0))
  expect(await (await caches.api.match('/econumo-config.js'))!.text()).toBe('v1:/econumo-config.js')
})

it('passes a 5xx through when nothing is cached for the request', async () => {
  fetchMock = vi.fn(async () => new Response('bad gateway', { status: 502 }))
  expect((await fetchEvent('/not-cached.png').response!).status).toBe(502)
})

it('answers the runtime config from the cache when the network hangs', async () => {
  immediateTimers = true
  boot()
  fetchMock = vi.fn(() => new Promise<Response>(() => {}))
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('v1:/econumo-config.js')
})

it('answers the runtime config from the cache when its body stalls after the headers', async () => {
  immediateTimers = true
  boot()
  fetchMock = vi.fn(async () => new Response(new ReadableStream({ start() {} })))
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('v1:/econumo-config.js')
})

it('answers the runtime config from the cache on a 5xx', async () => {
  fetchMock = vi.fn(async () => new Response('bad gateway', { status: 502 }))
  expect(await (await fetchEvent('/econumo-config.js').response!).text()).toBe('v1:/econumo-config.js')
})

it.each([
  ['/api/v1/user/get-user-data', 'cors'],
  ['/api/doc', 'navigate'],
  ['/mcp', 'cors'],
  ['/oauth/token', 'cors'],
  ['/oauth/introspect', 'cors'],
  ['/.well-known/oauth-authorization-server', 'navigate'],
  ['/health', 'cors'],
  ['/import/bridge-callback?code=demo&state=s', 'navigate'],
  ['/liltag-config.json', 'cors'],
  ['/shortcuts/econumo.shortcut', 'navigate'],
])('leaves %s to the network', (pathname, mode) => {
  expect(fetchEvent(pathname, mode).response).toBeUndefined()
})

it('leaves writes and other origins to the network', () => {
  expect(fetchEvent('/econumo-config.js', 'cors', 'POST').response).toBeUndefined()
  const event = { request: { url: 'https://t.econumo.com/js/twillingate.js', method: 'GET', mode: 'no-cors' }, respondWith: vi.fn() }
  handlers.fetch(event)
  expect(event.respondWith).not.toHaveBeenCalled()
})

it('serves fingerprinted assets from the cache without the network', async () => {
  fetchMock = vi.fn()
  const event = fetchEvent('/assets/index-abc.js')
  expect(await (await event.response!).text()).toBe('v1:/assets/index-abc.js')
  expect(fetchMock).not.toHaveBeenCalled()
})

it('keeps a network copy of a shell file for offline use', async () => {
  fetchMock = online('new logo')
  expect(await (await fetchEvent('/icons/logo.png').response!).text()).toBe('new logo')
  await new Promise((r) => setTimeout(r, 0))
  fetchMock = offline()
  expect(await (await fetchEvent('/icons/logo.png').response!).text()).toBe('new logo')
})

it.each([
  ['redirected', () => Object.defineProperty(new Response('sign in'), 'redirected', { value: true })],
  ['an HTML page', () => new Response('<h1>Back soon</h1>', { headers: { 'content-type': 'text/html' } })],
])('does not keep an asset answered with %s', async (_label, answer) => {
  fetchMock = vi.fn(async () => answer())
  await fetchEvent('/assets/not-precached.js').response
  await new Promise((r) => setTimeout(r, 0))
  expect(await caches.api.match('/assets/not-precached.js')).toBeUndefined()
})

it('drops the caches of older builds on activate, and nothing else', async () => {
  caches.store.set('econumo-shell-v0', new Map())
  caches.store.set('someone-else', new Map())
  await lifecycle('activate')
  expect([...caches.store.keys()].sort()).toEqual([CONFIG_CACHE, 'econumo-shell-v1', 'someone-else'])
})

it('drops the runtime cache on activate', async () => {
  await (await caches.api.open('econumo-runtime')).put('/assets/old.js', new Response('old'))
  await lifecycle('activate')
  expect(caches.store.has('econumo-runtime')).toBe(false)
})

it('a new worker takes the new shell but keeps the runtime config the app last ran with', async () => {
  // the transactions on disk are keyed by that config's revision; the new one
  // would discard them on an offline launch, before anything can be downloaded
  fetchMock = sameBuild('v2')
  boot('v2')
  await lifecycle('install')
  await lifecycle('activate')
  expect([...caches.store.keys()].sort()).toEqual([CONFIG_CACHE, 'econumo-shell-v2'])
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v2'))
  expect(await (await caches.api.match('/econumo-config.js'))!.text()).toBe('v1:/econumo-config.js')
  expect(fetchMock).not.toHaveBeenCalledWith(expect.objectContaining({ url: `${ORIGIN}/econumo-config.js` }))
})

// Chromium's installing worker: three requests at a time, and a no-store response keeps its slot until
// its body is read
function throttled(inner: (r: Req) => Promise<Response>) {
  let free = 3
  const queue: (() => void)[] = []
  const take = () => (free > 0 ? (free--, Promise.resolve()) : new Promise<void>((resolve) => queue.push(resolve)))
  const release = () => {
    const next = queue.shift()
    if (next) next()
    else free++
  }
  return vi.fn(async (r: Req) => {
    await take()
    const answer = await inner(r)
    const bytes = new Uint8Array(await answer.arrayBuffer())
    const body = new ReadableStream(
      {
        pull(controller) {
          controller.enqueue(bytes)
          controller.close()
          release()
        },
      },
      { highWaterMark: 0 },
    )
    return new Response(body, { status: answer.status, headers: { 'cache-control': 'no-store', 'content-type': 'font/woff2', 'content-encoding': 'gzip', 'content-length': '999' } })
  })
}

const manyFiles = [...FILES, '/assets/a.woff2', '/assets/b.woff2', '/assets/c.woff2', '/assets/d.woff2', '/icons/e.png']

it('installs when every file holds its request until its body is read', async () => {
  fetchMock = throttled(sameBuild('v2'))
  boot('v2', manyFiles)
  await lifecycle('install')
  expect([...caches.store.get('econumo-shell-v2')!.keys()]).toEqual(manyFiles.map((f) => ORIGIN + f))
  const stored = caches.store.get('econumo-shell-v2')!.get(ORIGIN + '/assets/a.woff2')!
  expect(await stored.text()).toBe('v2:/assets/a.woff2')
  // the stored body is already decoded and complete
  expect([stored.headers.get('content-type'), stored.headers.get('content-encoding'), stored.headers.get('content-length')]).toEqual(['font/woff2', null, null])
})

it('installs over a slow connection that keeps receiving data, however long the whole shell takes', async () => {
  // the 30 s stall limit becomes 30 ms; each file trickles in over 120 ms, a chunk every 10 ms
  timerScale = 0.001
  let running = 0
  let most = 0
  const trickle = (text: string, signal?: AbortSignal) => {
    const bytes = new TextEncoder().encode(text)
    let sent = 0
    return new ReadableStream<Uint8Array>({
      async pull(controller) {
        await new Promise((r) => setTimeout(r, 10))
        if (signal?.aborted) {
          controller.error(new DOMException('aborted', 'AbortError'))
          return
        }
        if (sent >= 12) {
          running--
          controller.close()
          return
        }
        controller.enqueue(sent === 0 ? bytes : new Uint8Array())
        sent++
      },
    }, { highWaterMark: 0 })
  }
  fetchMock = vi.fn(async (r: Req & { signal?: AbortSignal }) => {
    most = Math.max(most, ++running)
    const pathname = new URL(r.url, ORIGIN).pathname
    return new Response(trickle(pathname === '/' ? page('v2') : `v2:${pathname}`, r.signal))
  })
  boot('v2', manyFiles)
  await lifecycle('install')
  expect(await caches.store.get('econumo-shell-v2')!.get(ORIGIN + '/assets/d.woff2')!.text()).toBe('v2:/assets/d.woff2')
  expect(fetchMock).toHaveBeenCalledTimes(manyFiles.length)
  expect(most).toBe(3)
})

it('installs when a shell file is answered with a status that carries no body', async () => {
  fetchMock = vi.fn(async (r: Req) =>
    new URL(r.url, ORIGIN).pathname === '/icons/logo.png' ? new Response(null, { status: 204 }) : sameBuild('v2')(r),
  )
  boot('v2')
  await lifecycle('install')
  expect(caches.store.get('econumo-shell-v2')!.get(ORIGIN + '/icons/logo.png')!.status).toBe(204)
})

it('stops downloading the shell at the first failed file', async () => {
  fetchMock = vi.fn(async (r: Req) => {
    const pathname = new URL(r.url, ORIGIN).pathname
    return pathname === '/' ? new Response('gone', { status: 404 }) : sameBuild('v2')(r)
  })
  boot('v2', manyFiles)
  await expect(lifecycle('install')).rejects.toThrow()
  expect(fetchMock.mock.calls.length).toBeLessThan(manyFiles.length)
})

const abortable = (r: Req & { signal?: AbortSignal }, reject: (e: unknown) => void) =>
  r.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))

it('fails an install whose download hangs, keeping the old worker', async () => {
  immediateTimers = true
  fetchMock = vi.fn((r: Req & { signal?: AbortSignal }) => new Promise<Response>((_, reject) => abortable(r, reject)))
  boot('v2')
  await expect(lifecycle('install')).rejects.toThrow()
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

it('fails an install whose body stalls after the headers, keeping the old worker', async () => {
  immediateTimers = true
  fetchMock = vi.fn(async (r: Req & { signal?: AbortSignal }) => new Response(new ReadableStream({ start: (c) => abortable(r, (e) => c.error(e)) })))
  boot('v2')
  await expect(lifecycle('install')).rejects.toThrow()
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

it('fails an install when a proxy answers the shell with its own page, keeping the old worker', async () => {
  fetchMock = vi.fn(async () => new Response('<h1>Back soon</h1>'))
  boot('v2')
  await expect(lifecycle('install')).rejects.toThrow()
  expect(caches.store.get('econumo-shell-v2')?.size ?? 0).toBe(0)
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

const htmlUnderAssetName = () =>
  vi.fn(async (r: Req) =>
    new URL(r.url, ORIGIN).pathname === '/assets/index-abc.js'
      ? new Response('<h1>Back soon</h1>', { headers: { 'content-type': 'text/html' } })
      : sameBuild('v2')(r),
  )

it('fails an install when a proxy answers an asset with its own page', async () => {
  fetchMock = htmlUnderAssetName()
  boot('v2')
  await expect(lifecycle('install')).rejects.toThrow()
  expect(await (await caches.api.match('/assets/index-abc.js'))!.text()).toBe('v1:/assets/index-abc.js')
})

it('does not keep a proxy page under the name of a shell file', async () => {
  fetchMock = vi.fn(async () => new Response('<h1>Back soon</h1>', { headers: { 'content-type': 'text/html' } }))
  await fetchEvent('/icons/logo.png').response
  await new Promise((r) => setTimeout(r, 0))
  expect(await (await caches.api.match('/icons/logo.png'))!.text()).toBe('v1:/icons/logo.png')
})

it('fails an install redirected elsewhere', async () => {
  fetchMock = vi.fn(async (r: Req) => {
    const response = await sameBuild('v2')(r)
    Object.defineProperty(response, 'redirected', { value: new URL(r.url, ORIGIN).pathname === '/assets/index-abc.js' })
    return response
  })
  boot('v2')
  await expect(lifecycle('install')).rejects.toThrow()
})

async function refresh(): Promise<{ ok: boolean }> {
  let done: Promise<unknown> = Promise.resolve()
  let reply: { ok: boolean } | undefined
  handlers.message({
    data: { type: 'refresh' },
    ports: [{ postMessage: (m: { ok: boolean }) => (reply = m) }],
    waitUntil: (p: Promise<unknown>) => (done = p),
  })
  await done
  return reply!
}

it('refresh downloads the shell again and drops every other cached file', async () => {
  await (await caches.api.open('econumo-runtime')).put('/assets/old.js', new Response('old'))
  fetchMock = sameBuild('v2')
  expect(await refresh()).toEqual({ ok: true })
  expect([...caches.store.keys()].sort()).toEqual([CONFIG_CACHE, 'econumo-shell-v1'])
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v2'))
})

it('refresh downloads every shell file from the server, fingerprinted assets included', async () => {
  fetchMock = sameBuild('v2')
  expect(await refresh()).toEqual({ ok: true })
  expect(cacheModes()).toEqual({ '/': 'reload', '/assets/index-abc.js': 'reload', '/icons/logo.png': 'reload' })
})

it('refresh keeps the runtime config the app is running with', async () => {
  fetchMock = sameBuild('v2')
  expect(await refresh()).toEqual({ ok: true })
  expect(await (await caches.api.match('/econumo-config.js'))!.text()).toBe('v1:/econumo-config.js')
})

it('refresh leaves the cache of a newer worker installing beside it', async () => {
  caches.store.set('econumo-shell-v2', new Map())
  fetchMock = sameBuild('v2')
  expect(await refresh()).toEqual({ ok: true })
  expect([...caches.store.keys()].sort()).toEqual([CONFIG_CACHE, 'econumo-shell-v1', 'econumo-shell-v2'])
})

it('refuses a refresh once the server has moved to another build', async () => {
  fetchMock = vi.fn(async (r: Req) =>
    new URL(r.url).pathname === '/'
      ? new Response('<script src="/assets/index-new.js"></script>')
      : new Response(`v2:${new URL(r.url).pathname}`),
  )
  expect(await refresh()).toEqual({ ok: false })
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

it('refuses a refresh when a proxy answers every path with its own page', async () => {
  fetchMock = vi.fn(async () => new Response('<h1>Back soon</h1>'))
  expect(await refresh()).toEqual({ ok: false })
  expect(await (await caches.api.match('/assets/index-abc.js'))!.text()).toBe('v1:/assets/index-abc.js')
})

it('refuses a refresh redirected elsewhere, such as to a sign-in gateway', async () => {
  fetchMock = vi.fn(async (r: Req) => {
    const response = await sameBuild('v2')(r)
    Object.defineProperty(response, 'redirected', { value: new URL(r.url, ORIGIN).pathname === '/assets/index-abc.js' })
    return response
  })
  expect(await refresh()).toEqual({ ok: false })
  expect(await (await caches.api.match('/')!)!.text()).toBe(page('v1'))
})

it('refuses a refresh when a proxy answers an asset with its own page', async () => {
  fetchMock = htmlUnderAssetName()
  expect(await refresh()).toEqual({ ok: false })
  expect(await (await caches.api.match('/')!)!.text()).toBe(page('v1'))
})

it('a failed refresh keeps the offline copy', async () => {
  fetchMock = vi.fn(async (r: Req) => (new URL(r.url).pathname === '/' ? new Response('down', { status: 502 }) : new Response('v2')))
  expect(await refresh()).toEqual({ ok: false })
  expect(await (await caches.api.match('/'))!.text()).toBe(page('v1'))
})

const ICON = '/icons/android-chrome-192x192-precomposed.png'
const FALLBACK = ['Econumo', { body: "Open Econumo to see what's new.", data: { url: '/' }, icon: ICON, badge: ICON }]
const future = () => Math.floor(Date.now() / 1000) + 3600

async function push(data: string | undefined) {
  let done: Promise<unknown> = Promise.resolve()
  handlers.push({ data: data === undefined ? null : { text: () => data }, waitUntil: (p: Promise<unknown>) => (done = p) })
  await done
}

const payload = (extra: object = {}) =>
  JSON.stringify({ v: 1, tag: 'low-1', title: 'Low balance', body: 'Cash is short', url: '/account/1', expires: future(), ...extra })

it('shows a push with its localized title and body', async () => {
  await push(payload())
  expect(showNotification).toHaveBeenCalledWith('Low balance', { body: 'Cash is short', tag: 'low-1', data: { url: '/account/1' }, icon: ICON, badge: ICON })
})

it('shows a push without a body', async () => {
  await push(payload({ body: undefined }))
  expect(showNotification).toHaveBeenCalledWith('Low balance', { tag: 'low-1', data: { url: '/account/1' }, icon: ICON, badge: ICON })
})

it.each([
  ['expired', payload({ expires: 1 })],
  ['without expires', payload({ expires: undefined })],
  ['a text expires', payload({ expires: 'x' })],
  ['version 2', payload({ v: 2 })],
  ['an offsite url', payload({ url: 'https://evil.test/x' })],
  ['empty data', ''],
  ['garbage', 'not json'],
])('shows the fallback for a push %s', async (_, data) => {
  await push(data)
  expect(showNotification).toHaveBeenCalledWith(...FALLBACK)
})

it('shows the fallback for a push with no data', async () => {
  await push(undefined)
  expect(showNotification).toHaveBeenCalledWith(...FALLBACK)
})

async function click(url: unknown) {
  let done: Promise<unknown> = Promise.resolve()
  const close = vi.fn()
  handlers.notificationclick({ notification: { close, data: { url } }, waitUntil: (p: Promise<unknown>) => (done = p) })
  await done
  expect(close).toHaveBeenCalled()
}

it.each(['https://evil.test/x', '//evil.test/x', 42, undefined])('opens the app root for a click carrying %s', async (url) => {
  await click(url)
  expect(openWindow).toHaveBeenCalledWith('/')
})

it('focuses an open window and navigates it', async () => {
  const other = fakeClient('https://other.test/')
  const mine = fakeClient(ORIGIN + '/budget')
  matchAll = vi.fn(async () => [other, mine])
  // boot captures matchAll when it runs, so the new fake needs a fresh worker
  boot()
  await click('/account/1')
  expect(mine.focus).toHaveBeenCalled()
  expect(mine.navigate).toHaveBeenCalledWith(ORIGIN + '/account/1')
  expect(other.focus).not.toHaveBeenCalled()
  expect(openWindow).not.toHaveBeenCalled()
})

it('opens a window when the open one cannot be navigated', async () => {
  const mine = fakeClient(ORIGIN + '/budget')
  mine.navigate = vi.fn(async () => Promise.reject(new TypeError('uncontrolled')))
  matchAll = vi.fn(async () => [mine])
  boot()
  await click('/account/1')
  expect(mine.focus).toHaveBeenCalled()
  expect(openWindow).toHaveBeenCalledWith('/account/1')
})

it('opens a window when none is open', async () => {
  await click('/account/1')
  expect(openWindow).toHaveBeenCalledWith('/account/1')
})

it('a version 1 push whose url is an app deep link is shown and a click opens that path', async () => {
  const url = '/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7'
  await push(payload({ tag: 'app-1', title: 'App: Notes', body: 'Rent is due', url }))
  expect(showNotification).toHaveBeenCalledWith('App: Notes', { body: 'Rent is due', tag: 'app-1', data: { url }, icon: ICON, badge: ICON })
  await click(url)
  expect(openWindow).toHaveBeenCalledWith(url)
})

async function ask(type: string): Promise<unknown> {
  let reply: unknown
  handlers.message({ data: { type }, ports: [{ postMessage: (m: unknown) => (reply = m) }], waitUntil() {} })
  return reply
}

it('reports its capabilities', async () => {
  expect(await ask('capabilities')).toEqual({ push: 1 })
})
