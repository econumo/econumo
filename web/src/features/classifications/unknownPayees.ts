import type { QueryClient } from '@tanstack/react-query'
import type { PayeeDto } from '@/api/dto/payee'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'

// Ids a refetch was already made for: one the list still lacks afterwards (a payee deleted since,
// or one outside this user's list) must not refetch it on every sync. An id joins only once its
// refetch succeeded, so a failed one (offline) is asked for again.
const asked = new Set<Id>()
const pending = new Set<Id>()
let generation = 0

export function resetUnknownPayees(): void {
  asked.clear()
  pending.clear()
  generation++
}

// The server creates payees this device never posted (the AI import job's new payees), so a row or
// a suggestion may name a payee the cached list lacks: the list is refetched then, once per id.
export function refetchPayeesIfUnknown(queryClient: QueryClient, ids: Iterable<Id | null | undefined>): void {
  const payees = queryClient.getQueryData<PayeeDto[]>(queryKeys.payees)
  if (!payees) return
  const known = new Set(payees.map((p) => p.id))
  const missing: Id[] = []
  for (const id of ids) {
    if (id && !known.has(id) && !asked.has(id) && !pending.has(id)) {
      pending.add(id)
      missing.push(id)
    }
  }
  if (missing.length === 0) return
  const started = generation
  void queryClient.invalidateQueries({ queryKey: queryKeys.payees }).then(() => {
    if (started !== generation) return
    const failed = queryClient.getQueryState(queryKeys.payees)?.status === 'error'
    for (const id of missing) {
      pending.delete(id)
      if (!failed) asked.add(id)
    }
  })
}
