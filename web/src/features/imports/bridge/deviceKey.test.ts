import { QueryClient } from '@tanstack/react-query'
import { IDBFactory } from 'fake-indexeddb'
import { http, HttpResponse } from 'msw'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { resetDbForTests } from '@/lib/db'
import { importKey } from '@/test/importKey'
import { server } from '@/test/msw'
import { readDeviceKey } from './deviceKey'

const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const NO_KEY = { wrappedDataKey: '', kdf: '', updatedAt: '', revision: 0, publicKey: '', privateKeyCiphertext: '' }

let onServer: ImportCredentialKeyDto

beforeEach(() => {
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  localStorage.clear()
  server.use(http.get('*/api/v1/import/get-credential-key', () => ok(onServer)))
})

it('is what the server has now, not what this page remembers', async () => {
  onServer = await importKey()
  const client = new QueryClient()
  client.setQueryData(queryKeys.importCredentialKey, null)
  expect(await readDeviceKey(client)).toEqual({ key: onServer })
})

it('asks for a first passphrase, and for one this device does not hold', async () => {
  onServer = NO_KEY
  expect(await readDeviceKey(new QueryClient())).toEqual({ ask: null, stale: false })
  onServer = await importKey(false)
  expect(await readDeviceKey(new QueryClient())).toEqual({ ask: onServer, stale: false })
  await importKey()
  onServer = { ...onServer, wrappedDataKey: 'v1:other:key', revision: 2 }
  expect(await readDeviceKey(new QueryClient())).toEqual({ ask: onServer, stale: true })
})

it('a key from before bank connections gets its pair without a question', async () => {
  const { wrappedDataKey, kdf } = await importKey()
  onServer = { ...NO_KEY, wrappedDataKey, kdf, revision: 1 }
  let body: Record<string, unknown> = {}
  server.use(http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
    body = (await request.json()) as Record<string, unknown>
    onServer = { ...onServer, ...body, revision: 2 }
    return ok(onServer)
  }))
  expect(await readDeviceKey(new QueryClient())).toEqual({ key: expect.objectContaining({ revision: 2, wrappedDataKey, publicKey: body.publicKey }) })
  expect(body).toMatchObject({ wrappedDataKey, kdf, replaces: 1 })
})

it('a pair another device added first is used', async () => {
  const theirs = await importKey()
  onServer = { ...theirs, publicKey: '', privateKeyCiphertext: '' }
  server.use(http.post('*/api/v1/import/set-credential-key', () => {
    onServer = { ...theirs, revision: 2 }
    return HttpResponse.json({ success: false, message: 'Changed', code: 0, errors: {} }, { status: 400 })
  }))
  expect(await readDeviceKey(new QueryClient())).toEqual({ key: { ...theirs, revision: 2 } })
})
