import { http, HttpResponse, type HttpResponseResolver } from 'msw'
import { fixtureUser } from '@/test/fixtures'

// The Day 0 step routes (finish-import and the three step saves) as the server answers them: each marks its step
// in the onboarding option and answers {user, <key->id map>, budgetId}. The Idempotency-Key of a
// committed call is recorded: the same key again answers the 409 replay (no resourceId). A fresh
// key on a step already done writes nothing and answers with the current state and the step's
// original mappings.

type Step = 'import' | 'categories' | 'accounts' | 'plan'

export interface StepServer {
  calls: { path: string; body: any; key: string }[]
  answers: { path: string; data: any }[]
  option: string
  budgetId: string
  // makes the next call of the step fail: a 500, or a response lost after the server committed
  failNext: Partial<Record<Step, 'http500' | 'lost'>>
}

export const userWith = (option: string, base: typeof fixtureUser = fixtureUser) => ({
  ...base,
  options: base.options.map((o) => (o.name === 'onboarding' ? { ...o, value: option } : o)),
})

const markStep = (option: string, step: Step) =>
  [...option.split(',').filter((k) => k !== '' && k !== 'started' && k !== step && k !== `!${step}`), step].join(',')

const replay = () =>
  HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })

export function stepRoutes(init: { option?: string; budgetId?: string; base?: typeof fixtureUser } = {}) {
  const srv: StepServer = { calls: [], answers: [], option: init.option ?? '', budgetId: init.budgetId ?? '', failNext: {} }
  // committed keys per user
  const committed = new Map<string, Set<string>>()
  // the ids each step's rows were created under, by row key
  const mappings = new Map<Step, Record<string, string>>()
  let n = 0
  const userId = (init.base ?? fixtureUser).id
  const handle = (step: Step, path: string, rowsOf: (body: any) => { key: string }[], prefix: string, mapKey?: 'categories' | 'accounts') =>
    http.post(`*/api/v1/onboarding/${path}`, async ({ request }) => {
      const body = (await request.json()) as any
      const key = request.headers.get('Idempotency-Key') ?? ''
      srv.calls.push({ path, body, key })
      const keys = committed.get(userId) ?? new Set<string>()
      committed.set(userId, keys)
      if (keys.has(key)) return replay()
      const fault = srv.failNext[step]
      if (fault === 'http500') {
        delete srv.failNext[step]
        return HttpResponse.json({ success: false, message: 'boom', code: 0, exceptionType: 'Error' }, { status: 500 })
      }
      const done = srv.option.split(',').includes(step)
      if (!done) {
        mappings.set(step, Object.fromEntries(rowsOf(body).map((r) => [r.key, `${prefix}-${++n}`])))
        srv.option = markStep(srv.option, step)
        if (step !== 'plan' && !srv.budgetId) srv.budgetId = 'b-onb'
        if (step === 'plan' && body.budgetId) srv.budgetId = body.budgetId
      }
      keys.add(key)
      if (fault === 'lost') {
        delete srv.failNext[step]
        return HttpResponse.error()
      }
      const data: Record<string, unknown> = { user: userWith(srv.option, init.base), budgetId: srv.budgetId }
      if (mapKey) data[mapKey] = mappings.get(step) ?? {}
      srv.answers.push({ path, data })
      return HttpResponse.json({ success: true, message: '', data })
    })
  const handlers = [
    handle('import', 'finish-import', () => [], 'imp'),
    handle('categories', 'save-categories', (b) => b.categories ?? [], 'cat', 'categories'),
    handle('accounts', 'save-accounts', (b) => b.accounts ?? [], 'acc', 'accounts'),
    handle('plan', 'save-plan', () => [], 'plan'),
  ]
  // The user as committed so far; register it before coreHandlers, whose fixed user would answer first.
  // `hold` delays its answers while set.
  let hold: Promise<void> | null = null
  const userReads = { count: 0 }
  const answerUser: HttpResponseResolver = async () => {
    userReads.count++
    if (hold) await hold
    return HttpResponse.json({ success: true, message: '', data: { user: userWith(srv.option, init.base) } })
  }
  const userHandler = http.get('*/api/v1/user/get-user-data', answerUser)
  const holdUser = (until: Promise<void> | null) => {
    hold = until
  }
  return { srv, handlers, userHandler, holdUser, userReads }
}
