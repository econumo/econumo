import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { queryKeys } from '@/app/queryKeys'
import type { NumberRecipe } from '@/lib/numberFormat/recipe'
import { fixtureUser, userWithRecipe } from './fixtures'

/** a query client holding the signed-in user, for components that only read the number format */
export function userClient(recipe?: NumberRecipe): QueryClient {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  setStoredRecipe(client, recipe)
  return client
}

/** stores a number format on the cached user; none: the browser's */
export function setStoredRecipe(client: QueryClient, recipe?: NumberRecipe) {
  client.setQueryData(queryKeys.user, recipe ? userWithRecipe(recipe) : fixtureUser)
}

export function userClientWrapper(client: QueryClient = userClient()) {
  return function Wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
  }
}
