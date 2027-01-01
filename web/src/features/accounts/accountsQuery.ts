import type { QueryClient } from '@tanstack/react-query'
import * as accountApi from '@/api/account'
import type { AccountDto } from '@/api/dto/account'

const running = new WeakMap<QueryClient, AbortController>()

/**
 * The queryFn of queryKeys.accounts. The query calls it again only once the previous
 * request was cancelled or has settled, so a request still running then has no reader
 * left and is aborted. Not through the context's `signal`: a query that reads it is also
 * cancelled when its last observer unmounts, which would fail the transaction sync
 * waiting for the same request on a first load.
 */
export async function fetchAccounts({ client }: { client: QueryClient }): Promise<AccountDto[]> {
  running.get(client)?.abort()
  const controller = new AbortController()
  running.set(client, controller)
  return accountApi.getAccountListWithin(undefined, controller.signal)
}
