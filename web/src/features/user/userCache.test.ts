import { QueryClient } from '@tanstack/react-query'
import { fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import type { CurrentUserDto } from '@/api/dto/user'
import { beginUserWrite, resetUserCacheSession, writeUser } from './userCache'

function userWith(format: string | null): CurrentUserDto {
  const options = fixtureUser.options.filter((o) => o.name !== 'number_format')
  return { ...fixtureUser, options: format === null ? options : [...options, { name: 'number_format', value: format }] } as CurrentUserDto
}

const formatOf = (qc: QueryClient) => qc.getQueryData<CurrentUserDto>(queryKeys.user)?.options.find((o) => o.name === 'number_format')?.value ?? null

describe('writeUser, mutation answers', () => {
  beforeEach(() => resetUserCacheSession())

  it('adopts the answer’s format when this session has written none (another device changed it)', () => {
    const qc = new QueryClient()
    qc.setQueryData(queryKeys.user, userWith('old'))
    writeUser(qc, userWith('other-device'), 'mutation')
    expect(formatOf(qc)).toBe('other-device')
  })

  it('keeps the cached format once this session has applied a format write', () => {
    const qc = new QueryClient()
    qc.setQueryData(queryKeys.user, userWith('old'))
    writeUser(qc, userWith('mine'), { format: beginUserWrite() })
    writeUser(qc, userWith('older-answer'), 'mutation')
    expect(formatOf(qc)).toBe('mine')
  })
})

describe('writeUser, another user', () => {
  beforeEach(() => resetUserCacheSession())

  it('a late mutation answer for a signed-out user leaves the new user in the cache', () => {
    const qc = new QueryClient()
    const b = { ...userWith(null), id: 'user-b', name: 'B' } as CurrentUserDto
    qc.setQueryData(queryKeys.user, b)
    writeUser(qc, { ...userWith(null), id: 'user-a', name: 'A' } as CurrentUserDto, 'mutation')
    expect(qc.getQueryData<CurrentUserDto>(queryKeys.user)?.name).toBe('B')
  })
})
