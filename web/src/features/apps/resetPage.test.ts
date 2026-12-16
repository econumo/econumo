import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, test, vi } from 'vitest'

const PAGE = readFileSync(resolve(process.cwd(), '../docs/apps/econumo-reset.html'), 'utf8')
const SHELL = 'https://e.test'

function pageScript(): string {
  const start = PAGE.indexOf('<script>')
  const end = PAGE.indexOf('</script>')
  return PAGE.slice(start + '<script>'.length, end)
}

type Handler = (event: unknown) => Promise<void>

function loadPage(opts: { workers?: number; caches?: string[]; stuckCache?: string; apis?: boolean; topLevel?: boolean } = {}) {
  const apis = opts.apis ?? true
  const registrations: { unregister: () => Promise<boolean> }[] = []
  for (let i = 0; i < (opts.workers ?? 0); i++) {
    const registration = {
      unregister: async () => {
        registrations.splice(registrations.indexOf(registration), 1)
        return true
      },
    }
    registrations.push(registration)
  }
  const names = new Set(opts.caches ?? [])
  const cacheStorage = {
    keys: vi.fn(async () => [...names]),
    delete: vi.fn(async (name: string) => {
      if (name === opts.stuckCache) {
        return false
      }
      return names.delete(name)
    }),
  }
  const win: Record<string, unknown> = apis ? { caches: cacheStorage } : {}
  const parent = opts.topLevel ? Object.assign(win, { postMessage: vi.fn() }) : { postMessage: vi.fn() }
  const nav = apis ? { serviceWorker: { getRegistrations: vi.fn(async () => [...registrations]) } } : {}
  let handler: Handler | null = null
  const addEventListener = (type: string, fn: Handler) => {
    if (type === 'message') {
      handler = fn
    }
  }
  new Function('addEventListener', 'parent', 'window', 'navigator', 'caches', pageScript())(
    addEventListener,
    parent,
    win,
    nav,
    apis ? cacheStorage : undefined,
  )
  return {
    parent,
    registrations,
    names,
    send: async (data: unknown, source: unknown = parent, origin = SHELL) => {
      await handler!({ data, source, origin })
    },
  }
}

describe('the reset page', () => {
  test('keeps the title the shell looks for', () => {
    expect(PAGE).toContain('<title>Econumo app reset</title>')
  })

  test('removes every worker and cache and answers ok to the sender', async () => {
    const p = loadPage({ workers: 2, caches: ['build-1', 'build-2'] })
    await p.send({ econumo: 1, type: 'reset', id: 'a' })
    expect(p.registrations).toHaveLength(0)
    expect(p.names.size).toBe(0)
    expect(p.parent.postMessage.mock.calls).toEqual([[{ econumo: 1, type: 'reset', id: 'a', ok: true }, SHELL]])
  })

  test('answers not ok when a cache stays', async () => {
    const p = loadPage({ workers: 1, caches: ['build-1', 'stuck'], stuckCache: 'stuck' })
    await p.send({ econumo: 1, type: 'reset', id: 'a' })
    expect(p.parent.postMessage.mock.calls).toEqual([[{ econumo: 1, type: 'reset', id: 'a', ok: false }, SHELL]])
  })

  test('counts missing APIs as empty', async () => {
    const p = loadPage({ apis: false })
    await p.send({ econumo: 1, type: 'reset', id: 'a' })
    expect(p.parent.postMessage.mock.calls).toEqual([[{ econumo: 1, type: 'reset', id: 'a', ok: true }, SHELL]])
  })

  test('opened at the top level, it answers nothing and removes nothing', async () => {
    const p = loadPage({ workers: 1, caches: ['build-1'], topLevel: true })
    await p.send({ econumo: 1, type: 'reset', id: 'a' })
    expect(p.parent.postMessage).not.toHaveBeenCalled()
    expect(p.registrations).toHaveLength(1)
    expect(p.names.size).toBe(1)
  })

  test.each([
    { name: 'another source', data: { econumo: 1, type: 'reset', id: 'a' }, fromParent: false },
    { name: 'another type', data: { econumo: 1, type: 'ready', id: 'a' }, fromParent: true },
    { name: 'no string id', data: { econumo: 1, type: 'reset', id: 7 }, fromParent: true },
    { name: 'no id', data: { econumo: 1, type: 'reset' }, fromParent: true },
  ])('a message with $name gets no answer and removes nothing', async ({ data, fromParent }) => {
    const p = loadPage({ workers: 1, caches: ['build-1'] })
    await p.send(data, fromParent ? p.parent : { postMessage: vi.fn() })
    expect(p.parent.postMessage).not.toHaveBeenCalled()
    expect(p.registrations).toHaveLength(1)
    expect(p.names.size).toBe(1)
  })
})
