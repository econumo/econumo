import { useMemo } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import * as userApi from '@/api/user'
import { UserOptions } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { useUserData, userOption } from '@/features/user/queries'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { toastWriteError } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { canonicalLocale, deriveRecipe, parseRecipe, type NumberRecipe } from '@/lib/numberFormat/recipe'

let derived: { language: string; recipe: NumberRecipe } | null = null

export function browserRecipe(): NumberRecipe {
  const language = navigator.language
  if (derived?.language !== language) {
    derived = { language, recipe: deriveRecipe(canonicalLocale(language)) }
  }
  return derived.recipe
}

export function useNumberRecipe(): NumberRecipe {
  const { data: user } = useUserData()
  const stored = userOption(user, UserOptions.NUMBER_FORMAT)
  return useMemo(() => parseRecipe(stored) ?? browserRecipe(), [stored])
}

export function useUpdateNumberFormat() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (recipe: NumberRecipe) => {
      const seq = beginUserWrite()
      const user = await userApi.updateNumberFormat(recipe, false)
      return { user, seq }
    },
    onSuccess: ({ user, seq }) => {
      writeUser(queryClient, user, { format: seq })
      // the low balance list carries the format its push text uses
      void queryClient.invalidateQueries({ queryKey: queryKeys.notifications })
      trackEvent(METRICS.NUMBER_FORMAT_CHANGE)
    },
    onError: toastWriteError,
    // Sequence numbers follow request start, not commit order: two overlapping saves (or a failed
    // one) can leave the cache on a value the server did not keep, so every save ends with a
    // refetch.
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
    },
  })
}
