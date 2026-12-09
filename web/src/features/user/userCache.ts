import type { QueryClient } from '@tanstack/react-query'
import { getUserData } from '@/api/user'
import { UserOptions, type CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'

// Every write of the user into the cache goes through here, so no older answer undoes a number
// format pick on screen. `format` writes (the manual save and the capture) merge only their
// option, and only when started after the last one applied; every other mutation answer keeps the
// cached format; a fetch keeps it only when a format write landed after the fetch started.
export type UserWriteSource = 'mutation' | 'fetch' | { format: number }

// Module memory, not the transaction store's epoch: a reload bumps that too, and this has to
// survive only within one signed-in session.
let tick = 0
let sessionUserId: string | null = null
let lastFormatSeq = 0
let formatAppliedAt = 0

export function resetUserCacheSession(): void {
  sessionUserId = null
  lastFormatSeq = 0
  formatAppliedAt = 0
}

function enterSession(userId: string): void {
  if (sessionUserId !== userId) {
    resetUserCacheSession()
    sessionUserId = userId
  }
}

export function beginUserWrite(): number {
  return ++tick
}

function formatOption(user: CurrentUserDto) {
  return user.options.find((o) => o.name === UserOptions.NUMBER_FORMAT)
}

function withFormatOf(user: CurrentUserDto, from: CurrentUserDto): CurrentUserDto {
  const kept = formatOption(from)
  const options = user.options.filter((o) => o.name !== UserOptions.NUMBER_FORMAT)
  return { ...user, options: kept ? [...options, kept] : options }
}

function merged(current: CurrentUserDto | undefined, user: CurrentUserDto, source: UserWriteSource, fetchStartedAt?: number): CurrentUserDto {
  const sameUser = current?.id === user.id
  // a format answer for another user than the cached one (a sign-out in between) is dropped
  if (typeof source === 'object' && current && !sameUser) return current
  enterSession(user.id)
  if (typeof source === 'object') {
    if (source.format <= lastFormatSeq) return current ?? user
    lastFormatSeq = source.format
    formatAppliedAt = ++tick
    return current ? withFormatOf(current, user) : user
  }
  if (!current || !sameUser) return user
  if (source === 'mutation') return withFormatOf(user, current)
  return fetchStartedAt !== undefined && formatAppliedAt > fetchStartedAt ? withFormatOf(user, current) : user
}

export function writeUser(queryClient: QueryClient, user: CurrentUserDto, source: UserWriteSource): void {
  queryClient.setQueryData(queryKeys.user, merged(queryClient.getQueryData<CurrentUserDto>(queryKeys.user), user, source))
}

// The one queryFn of the user query: TanStack stores what it returns, so the fetch rule is
// applied here rather than through setQueryData.
export async function fetchUser(queryClient: QueryClient): Promise<CurrentUserDto> {
  const startedAt = beginUserWrite()
  const user = await getUserData()
  return merged(queryClient.getQueryData<CurrentUserDto>(queryKeys.user), user, 'fetch', startedAt)
}
