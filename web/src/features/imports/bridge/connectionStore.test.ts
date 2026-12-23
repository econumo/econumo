import { IDBFactory } from 'fake-indexeddb'
import { resetDbForTests } from '@/lib/db'
import { setToken } from '@/lib/storage'
import { connectionStore, type StoredConnection } from './connectionStore'

const first: StoredConnection = { connectionId: 's1.0', loginId: 'l1', connection: null }

beforeEach(() => {
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  setToken('t', 'u1')
})

it('keeps a copy and replaces it only for the sign-in it belongs to', async () => {
  await connectionStore.begin('s1', first)
  expect(await connectionStore.put('s1', { ...first, connection: 'c1' })).toBe(true)
  expect(await connectionStore.get('s1')).toEqual({ ...first, connection: 'c1' })
  expect(await connectionStore.put('s1', { ...first, loginId: 'l0', connection: 'late' })).toBe(false)
  expect(await connectionStore.put('s1', { ...first, connectionId: 's1.1', connection: 'late' })).toBe(false)
  expect(await connectionStore.get('s1')).toEqual({ ...first, connection: 'c1' })
})

it('a late answer never brings a removed copy back', async () => {
  await connectionStore.begin('s1', first)
  await connectionStore.remove('s1')
  expect(await connectionStore.put('s1', { ...first, connection: 'late' })).toBe(false)
  expect(await connectionStore.get('s1')).toBeNull()
})

it('another user never reads, replaces or keeps a copy', async () => {
  await connectionStore.begin('s1', { ...first, connection: 'c1' })
  setToken('t2', 'u2')
  expect(await connectionStore.get('s1')).toBeNull()
  expect(await connectionStore.put('s1', { ...first, connection: 'c2' })).toBe(false)
  expect((await connectionStore.signedIn()).size).toBe(0)
  await connectionStore.dropOthers('u2')
  setToken('t', 'u1')
  expect(await connectionStore.get('s1')).toBeNull()
})

it('lists the sources with a connection, not the unfinished ones', async () => {
  await connectionStore.begin('s1', { ...first, connection: 'c1' })
  await connectionStore.begin('s2', { ...first, connectionId: 's2.0' })
  expect([...(await connectionStore.signedIn())]).toEqual([['s1', 's1.0']])
})

it('clear leaves a session stored meanwhile alone', async () => {
  await connectionStore.begin('s1', { ...first, connection: 'c1' })
  await connectionStore.clear(() => false)
  expect(await connectionStore.get('s1')).not.toBeNull()
  await connectionStore.clear()
  expect(await connectionStore.get('s1')).toBeNull()
})
