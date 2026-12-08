import { http, HttpResponse } from 'msw'
import { formatDateTime, parseDateTime } from '@/lib/datetime'
import { fixtureAccounts, fixtureOwner } from './fixtures'
import { server } from './msw'

export interface OccurrenceTemplate {
  id: string
  nextPaymentAt: string
  endsAt?: string | null
  completedAt?: string | null
  [field: string]: unknown
}

export interface OccurrenceRequest {
  action: 'post' | 'skip'
  key: string
  expectedNextPaymentAt: unknown
  body: Record<string, unknown>
  status: number
}

const DAY = 24 * 3600 * 1000

// The server's occurrence check, in miniature: a template's occurrence is
// posted or skipped at most once (a different expectedNextPaymentAt answers
// recurring.occurrence_moved, even once the series completed), and a key seen
// before answers the 409 replay.
export function serveRecurringOccurrences(initial: OccurrenceTemplate[]) {
  const templates = new Map(initial.map((t) => [t.id, { completedAt: null, endsAt: null, ...t }]))
  const requests: OccurrenceRequest[] = []
  const transactions: Record<string, unknown>[] = []
  const answered = new Map<string, string>()
  let replayNext = false

  const advance = (t: OccurrenceTemplate) => {
    const next = formatDateTime(new Date(parseDateTime(t.nextPaymentAt).getTime() + 30 * DAY))
    const pastEnd = t.endsAt != null && next.slice(0, 10) > t.endsAt.slice(0, 10)
    t.nextPaymentAt = next
    if (pastEnd) t.completedAt = formatDateTime(new Date())
  }

  const handle = (action: 'post' | 'skip') => async ({ request }: { request: Request }) => {
    const body = (await request.json()) as Record<string, unknown>
    const key = request.headers.get('Idempotency-Key') ?? ''
    const record = (status: number) => requests.push({ action, key, expectedNextPaymentAt: body.expectedNextPaymentAt, body, status })
    if (replayNext || answered.has(key)) {
      replayNext = false
      record(409)
      return HttpResponse.json(
        { success: false, message: 'Этот запрос уже выполнен.', code: 409, errors: {}, resourceId: answered.get(key) ?? 'earlier' },
        { status: 409 },
      )
    }
    const t = templates.get(String(action === 'post' ? body.recurringId : body.id))
    if (!t) {
      record(400)
      return HttpResponse.json({ success: false, message: 'Recurring transaction not found', code: 400, errors: {} }, { status: 400 })
    }
    if (body.expectedNextPaymentAt !== undefined && body.expectedNextPaymentAt !== t.nextPaymentAt) {
      record(400)
      return HttpResponse.json(
        { success: false, message: 'Form validation error', code: 400, errors: { expectedNextPaymentAt: ['This payment was already posted or skipped.'] } },
        { status: 400 },
      )
    }
    if (t.completedAt) {
      record(400)
      return HttpResponse.json({ success: false, message: 'This recurring transaction is completed', code: 400, errors: {} }, { status: 400 })
    }
    advance(t)
    record(200)
    if (action === 'skip') {
      answered.set(key, t.id)
      return HttpResponse.json({ success: true, message: '', data: { item: { ...t } } })
    }
    const item = {
      id: `t-posted-${transactions.length + 1}`, author: fixtureOwner, type: body.type, accountId: body.accountId,
      accountRecipientId: body.accountRecipientId, amount: body.amount, amountRecipient: body.amountRecipient,
      categoryId: body.categoryId, description: body.description, payeeId: body.payeeId, tagId: body.tagId,
      labelIds: [], date: body.date, recurringId: t.id, isImported: 0, isAiAssigned: 0,
    }
    transactions.push(item)
    answered.set(key, item.id)
    return HttpResponse.json({ success: true, message: '', data: { item, accounts: fixtureAccounts, nextPaymentAt: t.nextPaymentAt } })
  }

  server.use(
    http.get('*/api/v1/recurring/get-recurring-transaction-list', () =>
      HttpResponse.json({ success: true, message: '', data: { items: [...templates.values()].map((t) => ({ ...t })) } })),
    http.post('*/api/v1/recurring/post-recurring-transaction', handle('post')),
    http.post('*/api/v1/recurring/skip-recurring-transaction', handle('skip')),
  )

  return {
    requests,
    transactions,
    template: (id: string) => ({ ...templates.get(id)! }),
    replayNext: () => {
      replayNext = true
    },
  }
}
