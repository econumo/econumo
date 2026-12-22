import { act, renderHook, waitFor } from '@testing-library/react'
import { onlineManager, QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { getAppList } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { setToken } from '@/lib/storage'
import { fakeLocks, installLocks, removeLocks } from '@/test/fakeLocks'
import { authorityTick, bumpAuthorityEpoch, bumpIssuerEpoch, resetAppKeysForTests } from './appKeys'
import { appListOptions } from './appListQuery'
import { SessionChangedError } from './errors'
import {
  answerOf,
  answerState,
  applicableEntry,
  carryStamp,
  freshSince,
  lastAppliedAnswer,
  listSessionOf,
  publishResults,
  registerRestoredStamp,
  useAnswerSerial,
  whenSettled,
  type AppAnswerResult,
  type ListAnswer,
} from './listAnswer'
import { dropSerial } from './listState'
import { ensureSessionHash, hashToken } from './sessionHash'

vi.mock('@/api/apps', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/apps')>()),
  getAppList: vi.fn(),
}))

const APP: AppDto = {
  id: 'a1', name: 'Notes', description: '', logo: '', icon: 'note', origin: 'https://notes.example.test', page: '/', website: '',
  permissions: ['read'], granted: ['read'], launcherText: '', isGlobal: true, isInstalled: true, isApproved: true,
  approvedByOperator: false, notForServer: false, notificationSettings: { send: true, dot: true, status: true }, hasNotifications: false,
  offline: true, approval: 'appr-1',
  deletesData: false,
}

let pending: { resolve: (list: AppDto[]) => void; reject: (e: unknown) => void }[] = []

function deferred(): void {
  vi.mocked(getAppList).mockImplementation(() => new Promise<AppDto[]>((resolve, reject) => pending.push({ resolve, reject })))
}

function setup() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}

function useList() {
  const client = useQueryClient()
  return useQuery(appListOptions(client))
}

function publishForTest(client: QueryClient, results: Record<string, AppAnswerResult>, a: ListAnswer = lastAppliedAnswer(client)!): boolean {
  const map = new Map(Object.entries(results).map(([id, result]) => [id, { result, since: a.start.tick }]))
  let ok = false
  act(() => {
    ok = publishResults(client, a, map)
  })
  return ok
}

async function fetchOnce(client: QueryClient, list: AppDto[]): Promise<ListAnswer> {
  const fetching = client.fetchQuery({ ...appListOptions(client), staleTime: 0 })
  await waitFor(() => expect(pending).toHaveLength(1))
  pending.shift()!.resolve(list)
  await act(() => fetching)
  return lastAppliedAnswer(client)!
}

beforeEach(async () => {
  localStorage.clear()
  window.econumoConfig = { APPS: true, MCP_URL: `${window.location.origin}/mcp` }
  setToken('tok', 'u1')
  await ensureSessionHash()
  resetAppKeysForTests()
  onlineManager.setOnline(true)
  pending = []
  vi.mocked(getAppList).mockReset()
  deferred()
  locks = fakeLocks()
  installLocks(locks)
})

let releases: Array<() => void> = []

// applyAnswer runs on every applied answer; holding the app's authority lock keeps its results
// unpublished, so a test sees the answer 'pending' until it lets go.
function holdResults(appId = 'a1'): () => void {
  const release = locks.hold('econumo-app-authority:' + appId)
  releases.push(release)
  return release
}

let locks: ReturnType<typeof fakeLocks>

afterEach(async () => {
  for (const release of releases.splice(0)) {
    release()
  }
  await act(() => new Promise((r) => setTimeout(r, 0)))
  removeLocks()
  onlineManager.setOnline(true)
})

test('the applied answer follows the second fetch', async () => {
  const { client } = setup()
  const first = await fetchOnce(client, [APP])
  const second = await fetchOnce(client, [{ ...APP, name: 'Notes 2' }])
  expect(second).not.toBe(first)
  expect(lastAppliedAnswer(client)).toBe(second)
  expect(second.entries.get('a1')?.name).toBe('Notes 2')
  expect(second.session).toBe(await hashToken('tok'))
  expect(second.token).toBe('tok')
  expect(second.start.tick).toBeGreaterThan(first.start.tick)
  expect(answerOf(client.getQueryData<AppDto[]>(['apps']))).toBe(second)
})

test('a mutation\'s setQueryData keeps lastAppliedAnswer and changes neither the answer nor its entries', async () => {
  const { client } = setup()
  const a = await fetchOnce(client, [APP])
  act(() => client.setQueryData<AppDto[]>(['apps'], (list) => list?.map((x) => ({ ...x, name: 'Edited' }))))
  expect(lastAppliedAnswer(client)).toBe(a)
  expect(answerOf(client.getQueryData<AppDto[]>(['apps']))).toBeNull()
  expect(a.entries.get('a1')?.name).toBe('Notes')
  expect(Object.isFrozen(a.entries.get('a1'))).toBe(true)
})

test('freshSince ignores setQueryData', async () => {
  const { client } = setup()
  const mountTick = authorityTick()
  act(() => client.setQueryData(['apps'], [APP]))
  expect(freshSince(client, mountTick)).toBe(false)
  await fetchOnce(client, [APP])
  expect(freshSince(client, mountTick)).toBe(true)
  const later = authorityTick()
  act(() => client.setQueryData(['apps'], [APP]))
  expect(freshSince(client, later)).toBe(false)
})

test('results published after a drop, a session change or a newer answer are discarded', async () => {
  const { client } = setup()
  holdResults()
  const a = await fetchOnce(client, [APP])
  onlineManager.setOnline(false)
  onlineManager.setOnline(true)
  expect(publishForTest(client, { a1: 'applicable' }, a)).toBe(false)

  const b = await fetchOnce(client, [APP])
  await fetchOnce(client, [APP])
  expect(publishForTest(client, { a1: 'applicable' }, b)).toBe(false)

  const c = lastAppliedAnswer(client)!
  setToken('tok2', 'u1')
  expect(publishForTest(client, { a1: 'applicable' }, c)).toBe(false)
  expect(c.results).toBeNull()
})

test('a component re-renders when results are published', async () => {
  const { client, wrapper } = setup()
  const release = holdResults()
  const { result } = renderHook(() => {
    useAnswerSerial(useQueryClient())
    return answerState(lastAppliedAnswer(useQueryClient()), 'a1').state
  }, { wrapper })
  await fetchOnce(client, [APP])
  await waitFor(() => expect(result.current).toBe('pending'))
  release()
  await waitFor(() => expect(result.current).toBe('applicable'))
  expect(applicableEntry(lastAppliedAnswer(client), 'a1')?.name).toBe('Notes')
})

test('an inconclusive result and a pre-drop answer read inconclusive, not absent', async () => {
  const { client } = setup()
  holdResults()
  await fetchOnce(client, [])
  publishForTest(client, { a1: 'inconclusive' })
  expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('inconclusive')

  await fetchOnce(client, [])
  publishForTest(client, { a1: 'absent' })
  expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('absent')
  onlineManager.setOnline(false)
  expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('inconclusive')
})

test('a pre-drop answer whose publication was rejected reads inconclusive, not pending', async () => {
  const { client } = setup()
  holdResults()
  const a = await fetchOnce(client, [APP])
  expect(answerState(a, 'a1').state).toBe('pending')
  onlineManager.setOnline(false)
  expect(publishForTest(client, { a1: 'applicable' }, a)).toBe(false)
  expect(answerState(a, 'a1').state).toBe('inconclusive')
})

test('an answer started before a drop is not after the latest drop', async () => {
  const { client } = setup()
  const fetching = client.fetchQuery({ ...appListOptions(client), staleTime: 0 })
  await waitFor(() => expect(pending).toHaveLength(1))
  const drops = dropSerial()
  onlineManager.setOnline(false)
  onlineManager.setOnline(true)
  pending.shift()!.resolve([APP])
  await act(() => fetching)
  const a = lastAppliedAnswer(client)!
  expect(a.start.dropSerial).toBe(drops)
  expect(a.start.dropSerial).not.toBe(dropSerial())
  expect(answerState(a, 'a1').state).toBe('inconclusive')
})

test('an app with no result reads absent without an eligible entry and inconclusive with one', async () => {
  const { client } = setup()
  holdResults()
  await fetchOnce(client, [APP, { ...APP, id: 'b2', isApproved: false }])
  publishForTest(client, {})
  expect(answerState(lastAppliedAnswer(client), 'a1').state).toBe('inconclusive')
  expect(answerState(lastAppliedAnswer(client), 'b2').state).toBe('absent')
  expect(answerState(lastAppliedAnswer(client), 'c3').state).toBe('absent')
})

test('an epoch moved after the result reads inconclusive, except the answer\'s own move', async () => {
  const { client } = setup()
  holdResults()
  holdResults('b2')
  const a = await fetchOnce(client, [APP, { ...APP, id: 'b2' }])
  const own = bumpAuthorityEpoch('a1')
  a.ownMoves.set('a1', own)
  publishResults(client, a, new Map([['a1', { result: 'applicable', since: a.start.tick }], ['b2', { result: 'applicable', since: a.start.tick }]]))
  expect(answerState(a, 'a1').state).toBe('applicable')
  bumpAuthorityEpoch('b2')
  expect(answerState(a, 'b2').state).toBe('inconclusive')
  bumpIssuerEpoch()
  expect(answerState(a, 'a1').state).toBe('inconclusive')
})

test('useAnswerSerial moves on an issuer-wide epoch move', async () => {
  const { wrapper } = setup()
  const { result } = renderHook(() => useAnswerSerial(useQueryClient()), { wrapper })
  const before = result.current
  act(() => {
    bumpIssuerEpoch()
  })
  await waitFor(() => expect(result.current).toBeGreaterThan(before))
})

test('whenSettled follows a newer answer selected while pending', async () => {
  const { client } = setup()
  const release = holdResults()
  await fetchOnce(client, [APP])
  const settled = whenSettled(client, 'a1', 5_000)
  await fetchOnce(client, [APP])
  release()
  expect((await settled).state).toBe('applicable')
})

test.each([
  ['a drop', () => onlineManager.setOnline(false)],
  ['an issuer-wide epoch move', () => bumpIssuerEpoch()],
])('whenSettled resolves promptly when %s turns a pending answer inconclusive', async (_name, move) => {
  const { client } = setup()
  holdResults()
  await fetchOnce(client, [APP])
  const settled = whenSettled(client, 'a1', 60_000)
  let done: string | null = null
  void settled.then((s) => { done = s.state })
  await Promise.resolve()
  expect(done).toBeNull()
  move()
  await waitFor(() => expect(done).toBe('inconclusive'), { timeout: 500 })
})

test('whenSettled ends with the state at its allowance', async () => {
  const { client } = setup()
  holdResults()
  await fetchOnce(client, [APP])
  expect((await whenSettled(client, 'a1', 10)).state).toBe('pending')
})

test('overlapping fetches: a cancelled fetch completing before or after the successful one never lends its metadata', async () => {
  for (const order of ['before', 'after'] as const) {
    for (const same of [true, false]) {
      pending = []
      const { client, wrapper } = setup()
      renderHook(() => useList(), { wrapper })
      await waitFor(() => expect(pending).toHaveLength(1))
      act(() => client.setQueryData(['apps'], [APP]))
      await act(() => client.cancelQueries({ queryKey: ['apps'] }))
      void client.refetchQueries({ queryKey: ['apps'] })
      await waitFor(() => expect(pending).toHaveLength(2))
      const [cancelled, live] = pending
      const cancelledList = same ? [APP] : [{ ...APP, name: 'Old' }]
      if (order === 'before') {
        cancelled.resolve(cancelledList)
        await act(async () => {})
      }
      live.resolve([APP])
      await waitFor(() => expect(lastAppliedAnswer(client)).not.toBeNull())
      if (order === 'after') {
        cancelled.resolve(cancelledList)
        await act(async () => {})
      }
      const a = lastAppliedAnswer(client)!
      expect(answerOf(client.getQueryData<AppDto[]>(['apps']))).toBe(a)
      expect(a.entries.get('a1')?.name).toBe('Notes')
      expect(client.getQueryData<AppDto[]>(['apps'])![0].name).toBe('Notes')
    }
  }
})

test('token replaced while the request runs: SessionChangedError, no answer', async () => {
  const { client } = setup()
  const fetching = client.fetchQuery({ ...appListOptions(client), staleTime: 0 })
  await waitFor(() => expect(pending).toHaveLength(1))
  setToken('tok2', 'u1')
  pending.shift()!.resolve([APP])
  await expect(fetching).rejects.toBeInstanceOf(SessionChangedError)
  expect(lastAppliedAnswer(client)).toBeNull()
})

test('a list carries its session: the answer\'s, a restored stamp, or the stamp carried to an edited array', async () => {
  const { client } = setup()
  const a = await fetchOnce(client, [APP])
  const list = client.getQueryData<AppDto[]>(['apps'])!
  expect(listSessionOf(list)).toBe(a.session)
  const edited = list.map((x) => x)
  expect(listSessionOf(edited)).toBeNull()
  carryStamp(list, edited)
  expect(listSessionOf(edited)).toBe(a.session)
  const restored = [APP]
  registerRestoredStamp(restored, 'h-restored')
  expect(listSessionOf(restored)).toBe('h-restored')
  expect(answerOf(restored)).toBeNull()
  expect(listSessionOf(undefined)).toBeNull()
})
