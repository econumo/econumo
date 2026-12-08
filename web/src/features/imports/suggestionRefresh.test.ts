import { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { invalidateLedgerViews } from './suggestionRefresh'

it('a sync that wrote the ledger refreshes the low balance warnings too', () => {
  const client = new QueryClient()
  const invalidate = vi.spyOn(client, 'invalidateQueries')
  invalidateLedgerViews(client)
  for (const queryKey of [queryKeys.transactions, queryKeys.accounts, queryKeys.budget, queryKeys.notifications]) {
    expect(invalidate).toHaveBeenCalledWith({ queryKey })
  }
})
