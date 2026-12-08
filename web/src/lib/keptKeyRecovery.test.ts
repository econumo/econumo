import { http, HttpResponse } from 'msw'
import { api, apiUrl, writeConfig } from '@/api/client'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { KeptKey } from './keptKey'
import { editedOverlay, matchesOnEdited, saveUnderKeptKey } from './keptKeyRecovery'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn() }) }))
vi.mock('@/app/routerRef', () => ({ navigateTo: vi.fn() }))

describe('matchesOnEdited', () => {
  const saved = { amount: '10', labelIds: ['b', 'a'], payeeId: null, description: 'rent', categoryId: 'c1' }

  it('compares only the edited fields', () => {
    expect(matchesOnEdited(new Set(['description']), { ...saved, categoryId: 'other' }, saved, {})).toBe(true)
    expect(matchesOnEdited(new Set(['categoryId']), { ...saved, categoryId: 'other' }, saved, {})).toBe(false)
  })

  it('reads labels as a set and a missing id as none', () => {
    expect(matchesOnEdited(new Set(['labelIds', 'payeeId']), { labelIds: ['a', 'b'], payeeId: undefined }, saved, {})).toBe(true)
  })

  it('compares a valid amount by value and never matches an invalid one', () => {
    expect(matchesOnEdited(new Set(['amount']), { amount: '10.00' }, { amount: 10 }, { amount: true })).toBe(true)
    expect(matchesOnEdited(new Set(['amount']), { amount: '10' }, saved, { amount: false })).toBe(false)
  })
})

describe('editedOverlay', () => {
  const form = { type: 'income', categoryId: null as string | null, amount: '5+5', description: 'x' }

  it('carries the raw edited values only', () => {
    expect(editedOverlay(new Set(['amount']), form, { type: 'income' })).toEqual({ amount: '5+5' })
  })

  it('a picked type clears a saved category of the other type', () => {
    expect(editedOverlay(new Set(['type']), form, { type: 'expense' })).toEqual({ type: 'income', categoryId: null })
    expect(editedOverlay(new Set(['type', 'categoryId']), { ...form, categoryId: 'c2' }, { type: 'expense' })).toEqual({ type: 'income', categoryId: 'c2' })
  })
})

describe('saveUnderKeptKey', () => {
  beforeEach(() => {
    localStorage.clear()
    window.econumoConfig = {}
    setToken('eco_ses_test', 'u1')
  })

  const send = async (key: string) => {
    const response = await api.post<{ data: string }>(apiUrl('/api/v1/test/kept-create'), {}, writeConfig({ idempotencyKey: key }))
    return response.data.data
  }

  it('a replay without a resource id is unavailable without a read', async () => {
    server.use(http.post('*/api/v1/test/kept-create', () => HttpResponse.json({ success: false, message: 'x', code: 409, errors: {} }, { status: 409 })))
    const find = vi.fn()
    expect(await saveUnderKeptKey(new KeptKey(), send, { find, matches: () => true })).toEqual({ kind: 'unavailable' })
    expect(find).not.toHaveBeenCalled()
  })

  it('reads the replayed id and asks the form only after the read', async () => {
    server.use(http.post('*/api/v1/test/kept-create', () => HttpResponse.json({ success: false, message: 'x', code: 409, errors: {}, resourceId: 'e1' }, { status: 409 })))
    const order: string[] = []
    const find = vi.fn(async (id: string) => {
      order.push(`find ${id}`)
      return { id }
    })
    const matches = vi.fn(() => {
      order.push('matches')
      return false
    })
    expect(await saveUnderKeptKey(new KeptKey(), send, { find, matches })).toEqual({ kind: 'reopen', saved: { id: 'e1' } })
    expect(order).toEqual(['find e1', 'matches'])
  })

  it('a replay whose read back fails is still counted once', async () => {
    server.use(http.post('*/api/v1/test/kept-create', () => HttpResponse.json({ success: false, message: 'x', code: 409, errors: {}, resourceId: 'e1' }, { status: 409 })))
    const kk = new KeptKey()
    const onReplayConfirmed = vi.fn()
    const find = vi.fn(async () => {
      throw new Error('read failed')
    })
    expect(await saveUnderKeptKey(kk, send, { find, matches: () => true, onReplayConfirmed })).toEqual({ kind: 'check_failed' })
    expect(await saveUnderKeptKey(kk, send, { find, matches: () => true, onReplayConfirmed })).toEqual({ kind: 'check_failed' })
    expect(onReplayConfirmed).toHaveBeenCalledTimes(1)
  })

  it('a failed read back under another signed-in user counts nothing', async () => {
    server.use(http.post('*/api/v1/test/kept-create', () => HttpResponse.json({ success: false, message: 'x', code: 409, errors: {}, resourceId: 'e1' }, { status: 409 })))
    const onReplayConfirmed = vi.fn()
    const find = vi.fn(async () => {
      setToken('eco_ses_other', 'u2')
      throw new Error('read failed')
    })
    expect(await saveUnderKeptKey(new KeptKey(), send, { find, matches: () => true, onReplayConfirmed })).toEqual({ kind: 'check_failed' })
    expect(onReplayConfirmed).not.toHaveBeenCalled()
  })
})
