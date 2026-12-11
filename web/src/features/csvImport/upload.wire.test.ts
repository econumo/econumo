import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { ensureAccounts } from './upload'
import type { WizardAnswers } from './prepare'

// ensureAccounts as the server sees it (upload.test.ts mocks the account API away).
it('a new account is created without a body id, and the retry after a lost answer resends its key', async () => {
  const posts: { key: string | null; body: Record<string, unknown> }[] = []
  let lose = true
  server.use(
    http.post('*/api/v1/account/create-account', async ({ request }) => {
      posts.push({ key: request.headers.get('Idempotency-Key'), body: (await request.json()) as Record<string, unknown> })
      if (lose) {
        lose = false
        return HttpResponse.error()
      }
      return HttpResponse.json({ success: true, message: '', data: { item: { id: 'acc-1', folderId: 'f1' }, transaction: null } })
    }),
  )
  const created = new Map<string, string>()
  const answers = { account: { kind: 'new', name: 'Cash', currencyId: 'c1' } } as WizardAnswers
  await expect(ensureAccounts(answers, created, new Set(), undefined, 'f1')).rejects.toBeDefined()
  expect(await ensureAccounts(answers, created, new Set(), undefined, 'f1')).toEqual({ accountId: 'acc-1', createdAccountIds: ['acc-1'] })
  expect(posts).toHaveLength(2)
  expect(posts[0].key).toEqual(expect.any(String))
  expect(posts[1].key).toBe(posts[0].key)
  for (const p of posts) {
    expect(p.body).toEqual({ name: 'Cash', currencyId: 'c1', balance: '0', icon: expect.any(String), folderId: 'f1' })
  }
})
