import { QueryClient, onlineManager } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { createAccount } from '@/api/account'
import { UserOptions } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { newAccountIconSuggester } from '@/features/iconSuggestion/newAccount'
import { placeholderIcon } from '@/lib/icons'
import { server } from '@/test/msw'
import { ensureAccounts } from './upload'
import type { WizardAnswers } from './prepare'

vi.mock('@/api/account', () => ({
  createAccount: vi.fn(async () => ({ item: { id: 'server-id', folderId: 'general' }, transaction: null })),
  getFolderList: vi.fn(async () => []),
}))

const currencyCode = (id: string) => (id === 'c1' ? 'EUR' : null)
const answers = { account: { kind: 'new', name: 'Visa', currencyId: 'c1' } } as WizardAnswers

function wizardIconFor(options: { name: string; value: string }[]) {
  const queryClient = new QueryClient()
  queryClient.setQueryData(queryKeys.user, { id: 'u1', options })
  return newAccountIconSuggester(queryClient, currencyCode)
}

let asked: number

beforeEach(() => {
  window.econumoConfig = { AI_DECISIONS_ENABLED: true }
  onlineManager.setOnline(true)
  asked = 0
  vi.mocked(createAccount).mockClear()
  server.use(
    http.get('*/api/v1/onboarding/suggest-icon', () => {
      asked++
      return HttpResponse.json({ success: true, message: '', data: { icon: 'credit_card' } })
    }),
  )
})

afterEach(() => {
  window.econumoConfig = {}
})

describe('the wizard creating a new account', () => {
  it('uses the icon suggested for it when "Suggest icons" is on', async () => {
    await ensureAccounts(answers, new Map(), new Set(), undefined, null, wizardIconFor([]))
    expect(asked).toBe(1)
    expect(vi.mocked(createAccount).mock.calls[0][0]).toMatchObject({ name: 'Visa', icon: 'credit_card' })
  })

  it('creates it on the placeholder icon when "Suggest icons" is off', async () => {
    const iconFor = wizardIconFor([{ name: UserOptions.AI_SUGGEST_ICONS, value: '0' }])
    expect(iconFor).toBeUndefined()
    await ensureAccounts(answers, new Map(), new Set(), undefined, null, iconFor)
    expect(asked).toBe(0)
    expect(vi.mocked(createAccount).mock.calls[0][0]).toMatchObject({ name: 'Visa', icon: placeholderIcon })
  })
})
