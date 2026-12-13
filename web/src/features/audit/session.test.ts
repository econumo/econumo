import { QueryClient } from '@tanstack/react-query'
import { endAuditSession, installAuditSessionListener, uninstallAuditSessionListenerForTests } from './session'

function storageEvent(key: string | null, oldValue: string | null, newValue: string | null, storageArea: Storage = localStorage): void {
  window.dispatchEvent(new StorageEvent('storage', { key, oldValue, newValue, storageArea }))
}

function clientWithEvents(): QueryClient {
  const client = new QueryClient()
  client.setQueryData(['auditEvents', null], { pages: [], pageParams: [] })
  client.setQueryData(['auditEvents', 'a1'], { pages: [], pageParams: [] })
  client.setQueryData(['user'], { id: 'u1' })
  return client
}

const eventQueries = (client: QueryClient) => client.getQueryCache().findAll({ queryKey: ['auditEvents'] })

afterEach(() => uninstallAuditSessionListenerForTests())

test('ending the session removes every audit event query and nothing else', () => {
  const client = clientWithEvents()
  endAuditSession(client)
  expect(eventQueries(client)).toEqual([])
  expect(client.getQueryData(['user'])).toEqual({ id: 'u1' })
})

test.each<[string, string | null, string | null, string | null]>([
  ['a new token', 'token', 't1', 't2'],
  ['a removed token', 'token', 't1', null],
  ['another session user', 'sessionUserId', 'u1', 'u2'],
  ['a cleared storage', null, null, null],
])('%s in another tab removes the audit event queries', (_name, key, oldValue, newValue) => {
  const client = clientWithEvents()
  installAuditSessionListener(client)
  storageEvent(key, oldValue, newValue)
  expect(eventQueries(client)).toEqual([])
})

test.each<[string, string | null, string | null, string | null, Storage]>([
  ['recording the session user', 'sessionUserId', null, 'u1', localStorage],
  ['an unchanged token', 'token', 't1', 't1', localStorage],
  ['another key', 'theme', 'a', 'b', localStorage],
  ['a sessionStorage change', null, null, null, sessionStorage],
])('%s keeps the audit event queries', (_name, key, oldValue, newValue, area) => {
  const client = clientWithEvents()
  installAuditSessionListener(client)
  storageEvent(key, oldValue, newValue, area)
  expect(eventQueries(client)).toHaveLength(2)
})

test('the listener is installed exactly once', () => {
  const add = vi.spyOn(window, 'addEventListener')
  installAuditSessionListener(clientWithEvents())
  installAuditSessionListener(new QueryClient())
  expect(add.mock.calls.filter((c) => c[0] === 'storage')).toHaveLength(1)
  add.mockRestore()
})
