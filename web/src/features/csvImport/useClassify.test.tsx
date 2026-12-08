import { act, renderHook, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider, onlineManager } from '@tanstack/react-query'
import { delay, http, HttpResponse } from 'msw'
import type { ReactNode } from 'react'
import type { ClassifyRowsRequestDto, ClassifyRowsResultDto } from '@/api/dto/imports'
import { coreHandlers, fixtureAccounts, fixtureUser } from '@/test/fixtures'
import { server } from '@/test/msw'
import { parseCsvText, type ParsedFile } from './parse'
import { INITIAL_AI, type RowFix, type WizardAnswers } from './prepare'
import { useClassify, useClassifyOffered } from './useClassify'

const FILE = parseCsvText('Date,Amount,Details,Memo\n2026-01-02,-5.50,Coffee,a\n2026-01-03,100.00,Salary,b\n')
const noFixes: ReadonlyMap<number, RowFix> = new Map()

function answers(overrides: Partial<WizardAnswers> = {}): WizardAnswers {
  return {
    account: { kind: 'existing', accountId: 'a1' },
    date: { column: 0, order: 'ymd' },
    amount: { mode: 'single', column: 1, inColumn: null, outColumn: null, flip: false, sep: '.' },
    description: 2,
    extras: { payee: null, category: null, tag: null, labels: null, labelsSeparator: ';' },
    ai: { ...INITIAL_AI },
    ...overrides,
  }
}

const sharedOwner = { id: 'u2', avatar: 'face:emerald', name: 'Bo' }
const shared = (id: string, role: 'admin' | 'user') => ({
  ...fixtureAccounts[0],
  id,
  name: `Shared ${role}`,
  owner: sharedOwner,
  sharedAccess: [{ user: { id: fixtureUser.id, name: 'Ada', avatar: 'face:emerald' }, role, isAccepted: 1 }],
})

function wrapper() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
}

const resultOf = (req: ClassifyRowsRequestDto, over: Partial<ClassifyRowsResultDto> = {}): ClassifyRowsResultDto => ({
  rows: req.rows.map((row) => ({
    key: row.key,
    skip: false,
    skipRuleId: null,
    category: { id: `cat-${row.text}`, name: row.text, by: 'rule', isNew: false },
    payee: null,
    tag: null,
    labels: [],
  })),
  aiSkipped: '',
  aiCapped: 0,
  canCreate: true,
  ...over,
})

const ok = (data: ClassifyRowsResultDto) => HttpResponse.json({ success: true, message: '', data })

function recordRequests(answer: (req: ClassifyRowsRequestDto, n: number) => Promise<Response> | Response = (req) => ok(resultOf(req))) {
  const seen: ClassifyRowsRequestDto[] = []
  server.use(
    http.post('*/api/v1/import/classify-rows', async ({ request }) => {
      const req = (await request.json()) as ClassifyRowsRequestDto
      seen.push(req)
      return answer(req, seen.length)
    }),
  )
  return seen
}

beforeEach(() => {
  window.econumoConfig = { AI_ENABLED: true, AI_DECISIONS_ENABLED: true }
  server.use(...coreHandlers({ accounts: [...fixtureAccounts, shared('s-user', 'user'), shared('s-admin', 'admin')] }))
})

describe('useClassifyOffered', () => {
  it('offers nothing for accounts from a column, rules alone without AI', async () => {
    const column = answers({ account: { kind: 'column', column: 3, currencyColumn: null, currencyId: 'cur-usd', overrides: {}, currencies: {} } })
    const { result } = renderHook(() => useClassifyOffered(column), { wrapper: wrapper() })
    await waitFor(() => expect(result.current).toEqual({ rules: false, ai: false, payees: false, create: false }))

    window.econumoConfig = {}
    const { result: noAi } = renderHook(() => useClassifyOffered(answers()), { wrapper: wrapper() })
    await waitFor(() => expect(noAi.current).toEqual({ rules: true, ai: false, payees: false, create: true }))
  })

  it('asks no AI while the user is unknown, nor with Auto-categorize off', async () => {
    server.use(
      http.get('*/api/v1/user/get-user-data', async () => {
        await delay('infinite')
        return HttpResponse.json({})
      }),
    )
    const { result } = renderHook(() => useClassifyOffered(answers({ account: { kind: 'new', name: 'X', currencyId: 'cur-usd' } })), { wrapper: wrapper() })
    expect(result.current).toEqual({ rules: true, ai: false, payees: false, create: true })

    server.use(
      http.get('*/api/v1/user/get-user-data', () =>
        HttpResponse.json({ success: true, message: '', data: { user: { ...fixtureUser, options: [...fixtureUser.options, { name: 'ai_suggest_fill', value: '0' }] } } }),
      ),
    )
    const { result: off } = renderHook(() => useClassifyOffered(answers()), { wrapper: wrapper() })
    await waitFor(() => expect(off.current.create).toBe(true))
    expect(off.current.ai).toBe(false)
  })

  it('creates nothing on an account shared with a user role, and does as its admin', async () => {
    let current = answers()
    const { result, rerender } = renderHook(() => useClassifyOffered(current), { wrapper: wrapper() })
    await waitFor(() => expect(result.current).toEqual({ rules: true, ai: true, payees: true, create: true }))
    current = answers({ account: { kind: 'existing', accountId: 's-user' } })
    rerender()
    expect(result.current).toEqual({ rules: true, ai: true, payees: true, create: false })
    current = answers({ account: { kind: 'existing', accountId: 's-admin' } })
    rerender()
    expect(result.current).toEqual({ rules: true, ai: true, payees: true, create: true })
  })
})

describe('useClassify', () => {
  const render = (initial: { file?: ParsedFile; answers?: WizardAnswers } = {}) => {
    let props: { file: ParsedFile | null; answers: WizardAnswers; fixes: ReadonlyMap<number, RowFix>; paused: boolean } = {
      file: initial.file ?? FILE,
      answers: initial.answers ?? answers(),
      fixes: noFixes,
      paused: false,
    }
    const hook = renderHook(() => useClassify(props.file, props.answers, props.fixes, props.paused), { wrapper: wrapper() })
    return {
      ...hook,
      update: (next: Partial<typeof props>) => {
        props = { ...props, ...next }
        hook.rerender()
      },
    }
  }

  it('classifies the rows once the inputs are known and refetches when inputs change', async () => {
    const releases: (() => void)[] = []
    const seen = recordRequests(
      (req) =>
        new Promise((resolve) => {
          releases.push(() => resolve(ok(resultOf(req))))
        }),
    )
    const hook = render()
    await waitFor(() => expect(seen).toHaveLength(1))
    expect(hook.result.current.status).toBe('loading')
    expect(seen[0].rows.map((r) => r.text)).toEqual(['Coffee', 'Salary'])

    hook.update({ answers: answers({ description: 3 }) })
    expect(hook.result.current.status).toBe('loading')
    await waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1].rows.map((r) => r.text)).toEqual(['a', 'b'])
    // the same file, account and options: still the same run
    expect(seen[1].runId).toBe(seen[0].runId)

    // the superseded answer lands late and is never applied
    act(() => releases[0]())
    await new Promise((r) => setTimeout(r, 20))
    expect(hook.result.current.status).toBe('loading')
    act(() => releases[1]())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('a')

    // an answer that changes nothing the server reads asks nothing again
    hook.update({ fixes: new Map([[2, { importAnyway: true }]]) })
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(2)
    expect(hook.result.current.status).toBe('done')
  })

  it('inputs that go away and come back unchanged keep their answer and ask nothing again', async () => {
    const seen = recordRequests()
    const hook = render()
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    hook.update({ file: null })
    expect(hook.result.current.status).toBe('idle')
    hook.update({ file: FILE })
    expect(hook.result.current.status).toBe('done')
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(1)
  })

  it('paused, it asks nothing new and keeps an answer only while the inputs still match it', async () => {
    const seen = recordRequests()
    const hook = render({})
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    hook.update({ paused: true })
    expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('Coffee')
    hook.update({ answers: answers({ description: 3 }) })
    expect(hook.result.current.status).toBe('idle')
    expect(hook.result.current.data).toBeUndefined()
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(1)
    hook.update({ answers: answers() })
    expect(hook.result.current.status).toBe('done')
    hook.update({ answers: answers({ description: 3 }), paused: false })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen).toHaveLength(2)
  })

  it('a run already sent finishes while paused and is not sent again', async () => {
    let release: () => void = () => {}
    const seen = recordRequests((req) => new Promise((resolve) => (release = () => resolve(ok(resultOf(req))))))
    const hook = render({})
    await waitFor(() => expect(seen).toHaveLength(1))
    hook.update({ paused: true })
    act(() => release())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    hook.update({ paused: false })
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(1)
  })

  it('a file read again is asked again, even with the same rows', async () => {
    const seen = recordRequests()
    const hook = render()
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    hook.update({ file: null })
    hook.update({ file: parseCsvText('Date,Amount,Details,Memo\n2026-01-02,-5.50,Coffee,a\n2026-01-03,100.00,Salary,b\n') })
    expect(hook.result.current.status).toBe('loading')
    expect(hook.result.current.data).toBeUndefined()
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen).toHaveLength(2)
  })

  it('sends the chunks one after another under one runId and merges them', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i},m`).join('\n')
    const file = parseCsvText(`Date,Amount,Details,Memo\n${lines}\n`)
    let inFlight = 0
    let overlapped = false
    const seen = recordRequests(async (req, n) => {
      inFlight++
      if (inFlight > 1) overlapped = true
      await delay(5)
      inFlight--
      return ok(resultOf(req, { aiCapped: n, aiSkipped: n === 2 ? 'limited' : '', canCreate: true }))
    })
    const { result } = render({ file })
    await waitFor(() => expect(result.current.status).toBe('done'))
    expect(seen.map((r) => r.rows.length)).toEqual([500, 1])
    expect(new Set(seen.map((r) => r.runId)).size).toBe(1)
    expect(overlapped).toBe(false)
    expect(result.current.data?.byKey.size).toBe(501)
    expect(result.current.data?.byKey.get('500')?.category?.name).toBe('Shop 500')
    expect(result.current.data).toMatchObject({ aiCapped: 3, aiSkipped: 'limited', canCreate: true })
  })

  it('stops a superseded run before its next chunk', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i},m`).join('\n')
    const file = parseCsvText(`Date,Amount,Details,Memo\n${lines}\n`)
    let release: () => void = () => {}
    const seen = recordRequests((req, n) =>
      n === 1 ? new Promise((resolve) => (release = () => resolve(ok(resultOf(req))))) : ok(resultOf(req)),
    )
    const hook = render({ file })
    await waitFor(() => expect(seen).toHaveLength(1))
    hook.update({ answers: answers({ description: 3 }) })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    act(() => release())
    await new Promise((r) => setTimeout(r, 30))
    // the new run's two chunks; the old run never sent its second
    expect(seen.map((r) => [r.rows[0].text, r.rows.length])).toEqual([
      ['Shop 0', 500],
      ['m', 500],
      ['m', 1],
    ])
  })

  it('a failed request is failed with no rules, and Retry asks again under a new runId', async () => {
    const seen = recordRequests((req, n) => (n === 1 ? HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }) : ok(resultOf(req))))
    const { result } = render()
    await waitFor(() => expect(result.current.status).toBe('failed'))
    expect(result.current.data).toBeUndefined()
    act(() => result.current.retry())
    expect(result.current.status).toBe('loading')
    await waitFor(() => expect(result.current.status).toBe('done'))
    expect(seen).toHaveLength(2)
    expect(seen[1].runId).not.toBe(seen[0].runId)
  })

  it('keeps the rules when the AI failed, and offers Retry', async () => {
    const seen = recordRequests((req) => ok(resultOf(req, { aiSkipped: 'failed' })))
    const { result } = render()
    await waitFor(() => expect(result.current.status).toBe('done'))
    expect(result.current.data?.aiSkipped).toBe('failed')
    expect(result.current.data?.byKey.get('0')?.category?.id).toBe('cat-Coffee')
    act(() => result.current.retry())
    await waitFor(() => expect(seen).toHaveLength(2))
  })

  it('payees are not offered to the AI without the decision model', async () => {
    window.econumoConfig = { AI_ENABLED: true }
    const { result } = renderHook(() => useClassifyOffered(answers()), { wrapper: wrapper() })
    await waitFor(() => expect(result.current).toEqual({ rules: true, ai: true, payees: false, create: true }))
  })

  it('a fixed row is asked alone under the same run, the other rows keeping their answers', async () => {
    let hold = false
    const releases: (() => void)[] = []
    const seen = recordRequests((req) => (hold ? new Promise((resolve) => releases.push(() => resolve(ok(resultOf(req))))) : ok(resultOf(req))))
    const file = parseCsvText('Date,Amount,Details,Memo\n2026-01-02,-5.50,Coffee,a\n2026-01-03,100.00,Salary,b\n2026-01-04,,Rent,c\n')
    const hook = render({ file })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen[0].rows.map((r) => r.text)).toEqual(['Coffee', 'Salary'])

    hold = true
    // row 3 of the file (line 4) gets its amount typed in
    hook.update({ fixes: new Map([[4, { amount: '-700' }]]) })
    await waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1].rows.map((r) => r.text)).toEqual(['Rent'])
    expect(seen[1].runId).toBe(seen[0].runId)
    // pending: Import waits, but the answered rows keep showing their answers
    expect(hook.result.current.status).toBe('loading')
    expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('Coffee')
    expect(hook.result.current.overlay?.result?.byKey.get('1')?.category?.name).toBe('Salary')
    act(() => releases[0]())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(hook.result.current.data?.byKey.get('2')?.category?.name).toBe('Rent')
    expect(hook.result.current.data?.byKey.size).toBe(3)

    // a changed row loses its old answer at once and only it is asked again
    hook.update({ fixes: new Map([[4, { amount: '700' }]]) })
    expect(hook.result.current.data?.byKey.has('2')).toBe(false)
    await waitFor(() => expect(seen).toHaveLength(3))
    expect(seen[2].rows).toEqual([{ key: '2', type: 'income', text: 'Rent', payee: null }])
    act(() => releases[1]())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen.map((r) => r.runId)).toEqual([seen[0].runId, seen[0].runId, seen[0].runId])
  })

  it('a request that fails after another row was fixed meanwhile is failed, not left loading', async () => {
    let fail: () => void = () => {}
    let n = 0
    const seen = recordRequests((req) => {
      n++
      if (n === 1) return ok(resultOf(req))
      return new Promise((resolve) => (fail = () => resolve(HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }))))
    })
    const file = parseCsvText('Date,Amount,Details,Memo\n2026-01-02,-5.50,Coffee,a\n2026-01-03,,Rent,b\n2026-01-04,,Gym,c\n')
    const hook = render({ file })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    hook.update({ fixes: new Map([[3, { amount: '-1' }]]) })
    await waitFor(() => expect(seen).toHaveLength(2))
    hook.update({ fixes: new Map<number, RowFix>([[3, { amount: '-1' }], [4, { amount: '-2' }]]) })
    act(() => fail())
    await waitFor(() => expect(hook.result.current.status).toBe('failed'))
    expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('Coffee')
  })

  it('the server not using the AI reads a payee column as names again', async () => {
    recordRequests((req) => ok(resultOf(req, { aiSkipped: 'off' })))
    const file = parseCsvText('Date,Amount,Details,Shop\n2026-01-02,-5.50,Coffee,Starbucks\n')
    const hook = render({ file, answers: answers({ extras: { payee: 3, category: null, tag: null, labels: null, labelsSeparator: ';' } }) })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(hook.result.current.asked?.payees).toBe(true)
    expect(hook.result.current.overlay?.ai).toEqual({ categories: false, newCategories: false, payees: false, newPayees: false })
  })

  it('every row asked again under the same run: the notices are the new answer’s, not added up', async () => {
    let n = 0
    recordRequests((req) => {
      n++
      return ok(resultOf(req, n === 1 ? { aiCapped: 2, aiSkipped: 'failed' } : { aiCapped: 2 }))
    })
    const hook = render()
    await waitFor(() => expect(hook.result.current.data?.aiCapped).toBe(2))
    hook.update({ answers: answers({ description: 3 }) })
    await waitFor(() => expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('a'))
    expect(hook.result.current.data).toMatchObject({ aiCapped: 2, aiSkipped: '' })
  })

  it('offline with no answer, the AI is not in play', async () => {
    onlineManager.setOnline(false)
    try {
      const hook = render()
      await new Promise((r) => setTimeout(r, 30))
      expect(hook.result.current.overlay?.ai.payees).toBe(false)
      expect(hook.result.current.asked?.payees).toBe(false)
    } finally {
      onlineManager.setOnline(true)
    }
  })

  it('paused, the chunks still queued are not sent; they go under the same run once back', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i},m`).join('\n')
    const file = parseCsvText(`Date,Amount,Details,Memo\n${lines}\n`)
    const releases: (() => void)[] = []
    const seen = recordRequests((req) => new Promise((resolve) => releases.push(() => resolve(ok(resultOf(req))))))
    const hook = render({ file })
    await waitFor(() => expect(seen).toHaveLength(1))
    hook.update({ paused: true })
    act(() => releases[0]())
    await waitFor(() => expect(hook.result.current.data?.byKey.size).toBe(500))
    await new Promise((r) => setTimeout(r, 30))
    expect(seen).toHaveLength(1)
    hook.update({ paused: false })
    await waitFor(() => expect(seen).toHaveLength(2))
    expect(seen[1].rows.map((r) => r.text)).toEqual(['Shop 500'])
    expect(seen[1].runId).toBe(seen[0].runId)
    act(() => releases[1]())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
  })

  it('a request lost while paused (offline) is no failure and is asked again once back', async () => {
    let n = 0
    let fail: () => void = () => {}
    const seen = recordRequests((req) => {
      n++
      if (n === 1) return new Promise((resolve) => (fail = () => resolve(HttpResponse.error())))
      return ok(resultOf(req))
    })
    const hook = render()
    await waitFor(() => expect(seen).toHaveLength(1))
    hook.update({ paused: true })
    act(() => fail())
    await new Promise((r) => setTimeout(r, 30))
    expect(hook.result.current.status).not.toBe('failed')
    hook.update({ paused: false })
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen).toHaveLength(2)
  })

  it('no file (the wizard closed) stops the request in flight', async () => {
    let aborted = false
    server.use(
      http.post('*/api/v1/import/classify-rows', async ({ request }) => {
        request.signal.addEventListener('abort', () => (aborted = true))
        await delay('infinite')
        return HttpResponse.json({})
      }),
    )
    const hook = render()
    await waitFor(() => expect(hook.result.current.status).toBe('loading'))
    await new Promise((r) => setTimeout(r, 30))
    hook.update({ file: null })
    await waitFor(() => expect(aborted).toBe(true))
  })

  it('a chunk that fails keeps the earlier chunks’ answers; Retry asks only for the rest, under the same run', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i},m`).join('\n')
    const file = parseCsvText(`Date,Amount,Details,Memo\n${lines}\n`)
    let n = 0
    const seen = recordRequests((req) => {
      n++
      return n === 2 ? HttpResponse.json({ success: false, message: 'boom', code: 0 }, { status: 500 }) : ok(resultOf(req))
    })
    const hook = render({ file })
    await waitFor(() => expect(hook.result.current.status).toBe('failed'))
    expect(hook.result.current.data?.byKey.size).toBe(500)
    expect(hook.result.current.data?.byKey.get('0')?.category?.name).toBe('Shop 0')
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(2)
    act(() => hook.result.current.retry())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(seen).toHaveLength(3)
    expect(seen[2].rows.map((r) => r.text)).toEqual(['Shop 500'])
    expect(seen[2].runId).toBe(seen[0].runId)
    expect(hook.result.current.data?.byKey.size).toBe(501)
  })

  it('leaving Check mid-run and coming back starts no new run', async () => {
    let release: () => void = () => {}
    const seen = recordRequests((req) => new Promise((resolve) => (release = () => resolve(ok(resultOf(req))))))
    const hook = render()
    await waitFor(() => expect(seen).toHaveLength(1))
    hook.update({ paused: true })
    hook.update({ paused: false })
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(1)
    act(() => release())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    await new Promise((r) => setTimeout(r, 20))
    expect(seen).toHaveLength(1)
  })

  it('reports progress for a request sent in chunks', async () => {
    const lines = Array.from({ length: 501 }, (_, i) => `2026-01-02,-1.00,Shop ${i},m`).join('\n')
    const file = parseCsvText(`Date,Amount,Details,Memo\n${lines}\n`)
    const releases: (() => void)[] = []
    recordRequests((req) => new Promise((resolve) => releases.push(() => resolve(ok(resultOf(req))))))
    const hook = render({ file })
    await waitFor(() => expect(releases).toHaveLength(1))
    expect(hook.result.current.progress).toEqual({ done: 0, total: 2 })
    act(() => releases[0]())
    await waitFor(() => expect(hook.result.current.progress).toEqual({ done: 1, total: 2 }))
    await waitFor(() => expect(releases).toHaveLength(2))
    act(() => releases[1]())
    await waitFor(() => expect(hook.result.current.status).toBe('done'))
    expect(hook.result.current.progress).toBeUndefined()
  })

  it('asks nothing for accounts from a column', async () => {
    const seen = recordRequests()
    const { result } = render({
      answers: answers({ account: { kind: 'column', column: 3, currencyColumn: null, currencyId: 'cur-usd', overrides: {}, currencies: {} } }),
    })
    await new Promise((r) => setTimeout(r, 20))
    expect(result.current.status).toBe('idle')
    expect(result.current.overlay).toBeUndefined()
    expect(seen).toHaveLength(0)
  })
})
