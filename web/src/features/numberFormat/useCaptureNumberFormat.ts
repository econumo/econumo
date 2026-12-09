import { useEffect } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import * as userApi from '@/api/user'
import { UserOptions, type CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { useUserData, userOption } from '@/features/user/queries'
import { beginUserWrite, writeUser } from '@/features/user/userCache'
import { useOnline } from '@/hooks/useOnline'
import { parseRecipe } from '@/lib/numberFormat/recipe'
import { browserRecipe } from './useNumberFormat'

type CaptureState = 'waiting' | 'pending' | 'failed' | 'done'

// Per signed-in user, in module memory: the layout remounts behind the app lock, and the refetch
// after a failure hands the effect a new user object; neither may send again.
const states = new Map<string, CaptureState>()
let retry: (() => void) | null = null

function dropRetry(): void {
  if (retry) window.removeEventListener('online', retry)
  retry = null
}

export function resetNumberFormatCapture(): void {
  states.clear()
  dropRetry()
}

function needsCapture(user: CurrentUserDto | undefined): boolean {
  return user !== undefined && parseRecipe(userOption(user, UserOptions.NUMBER_FORMAT)) === null
}

function send(queryClient: QueryClient, userId: string): void {
  states.set(userId, 'pending')
  const seq = beginUserWrite()
  userApi.updateNumberFormat(browserRecipe(), true).then(
    (user) => {
      if (states.get(userId) !== 'pending') return
      states.set(userId, 'done')
      writeUser(queryClient, user, { format: seq })
    },
    () => {
      if (states.get(userId) !== 'pending') return
      states.set(userId, 'failed')
      void queryClient.invalidateQueries({ queryKey: queryKeys.user })
      // one retry per reconnect, never a loop
      dropRetry()
      retry = () => {
        dropRetry()
        const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
        if (states.get(userId) === 'failed' && user?.id === userId && needsCapture(user)) send(queryClient, userId)
      }
      window.addEventListener('online', retry)
    },
  )
}

// Stores the browser's format once when the user has none; the server keeps a value already there.
export function useCaptureNumberFormat(): void {
  const queryClient = useQueryClient()
  const { data: user } = useUserData()
  const online = useOnline()
  const userId = user?.id
  const needed = needsCapture(user)
  useEffect(() => {
    if (!userId || !needed) return
    const state = states.get(userId)
    if (state !== undefined && state !== 'waiting') return
    if (online) send(queryClient, userId)
    else states.set(userId, 'waiting')
  }, [queryClient, userId, needed, online])
}
