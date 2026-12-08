import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { createAccount } from './account'
import { createCategory } from './category'
import { createPayee } from './payee'
import { createTag } from './tag'
import { createLabel } from './label'
import { createCurrency } from './currency'
import { createComment } from './budget'

// The server keys these creates by the Idempotency-Key header and mints every id itself: a
// body id is never sent.
const sent: { path: string; key: string | null; body: Record<string, unknown> }[] = []

beforeEach(() => {
  sent.length = 0
  server.use(
    http.post('*/api/v1/:module/:action', async ({ request, params }) => {
      sent.push({ path: `${String(params.module)}/${String(params.action)}`, key: request.headers.get('Idempotency-Key'), body: (await request.json()) as Record<string, unknown> })
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'server-id' }, transaction: null } })
    }),
  )
})

it('every create posts its fields without an id, each under a key', async () => {
  await createAccount({ name: 'Cash', currencyId: 'c1', balance: '0', icon: 'wallet', folderId: null })
  await createCategory({ name: 'Food', type: 'expense' })
  await createPayee({ name: 'Grocer' })
  await createTag({ name: 'Trip' })
  await createLabel({ name: 'Work' })
  await createCurrency({ code: 'XTS', name: 'Test', rate: '1' })
  await createComment({ budgetId: 'b1', elementId: 'e1', period: '2026-01-01', comment: 'Note' })
  expect(sent.map((s) => s.path)).toEqual([
    'account/create-account', 'category/create-category', 'payee/create-payee', 'tag/create-tag',
    'label/create-label', 'currency/create-currency', 'budget/create-comment',
  ])
  for (const s of sent) {
    expect(s.body).not.toHaveProperty('id')
    expect(s.key).toEqual(expect.any(String))
  }
})

it('a create given a key sends exactly that key', async () => {
  await createAccount({ name: 'Cash', currencyId: 'c1', balance: '0', icon: 'wallet', folderId: null }, { idempotencyKey: 'key-a' })
  await createPayee({ name: 'Grocer' }, { idempotencyKey: 'key-p' })
  await createComment({ budgetId: 'b1', elementId: 'e1', period: '2026-01-01', comment: 'Note' }, { idempotencyKey: 'key-c' })
  expect(sent.map((s) => s.key)).toEqual(['key-a', 'key-p', 'key-c'])
})
