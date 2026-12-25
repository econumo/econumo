import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { IDBFactory } from 'fake-indexeddb'
import { http, HttpResponse } from 'msw'
import { act } from 'react'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { resetDbForTests } from '@/lib/db'
import { loadStoredKey, prepareKey } from '@/lib/importCrypto'
import { METRICS, trackEvent } from '@/lib/metrics'
import { importKey, PASSPHRASE } from '@/test/importKey'
import { server } from '@/test/msw'
import { PassphraseStep } from './PassphraseStep'

vi.mock('@/lib/metrics', async (importOriginal) => ({ ...(await importOriginal<typeof import('@/lib/metrics')>()), trackEvent: vi.fn() }))

const SLOW = { timeout: 15_000 }
const ok = (data: unknown) => HttpResponse.json({ success: true, message: '', data })
const refused = () => HttpResponse.json({ success: false, message: 'Changed', code: 0, errors: {} }, { status: 400 })

let saved: Record<string, unknown>[]

function show(wrapped: ImportCredentialKeyDto | null, stale = false) {
  const onDone = vi.fn()
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PassphraseStep wrapped={wrapped} stale={stale} onDone={onDone} onCancel={() => {}} />
    </QueryClientProvider>,
  )
  return { onDone, user: userEvent.setup() }
}
const submit = (name = 'Continue') => screen.getByRole('button', { name })

beforeEach(() => {
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
  localStorage.clear()
  vi.mocked(trackEvent).mockClear()
  saved = []
  server.use(http.post('*/api/v1/import/set-credential-key', async ({ request }) => {
    const body = (await request.json()) as Record<string, unknown>
    saved.push(body)
    return ok({ ...body, revision: Number(body.replaces) + 1, updatedAt: '' })
  }))
})

it('a first passphrase needs 12 characters, typed twice', { timeout: 30_000 }, async () => {
  const { user, onDone } = show(null)
  const [first, second] = [screen.getByLabelText('Passphrase'), screen.getByLabelText('Repeat passphrase')]
  await user.type(first, 'elevenchars')
  await user.type(second, 'elevenchars')
  await user.click(submit())
  expect(await screen.findByRole('alert')).toHaveTextContent('12')
  await user.type(first, '1')
  await user.click(submit())
  expect(await screen.findByRole('alert')).toHaveTextContent('match')
  expect(saved).toEqual([])
  await user.type(second, '1')
  await user.click(submit())
  await waitFor(() => expect(onDone).toHaveBeenCalledWith(false), SLOW)
  expect(saved).toEqual([expect.objectContaining({ replaces: 0, publicKey: expect.stringMatching(/\S/), privateKeyCiphertext: expect.stringMatching(/^v1:/) })])
  expect(JSON.stringify(saved)).not.toContain('elevenchars')
  expect((await loadStoredKey())?.tag).toBe(saved[0].wrappedDataKey)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.BRIDGE_PASSPHRASE, { action: 'choose' })
})

it('an existing passphrase unlocks this device, a wrong one does not', { timeout: 30_000 }, async () => {
  const key = await importKey(false)
  const { user, onDone } = show(key)
  const field = screen.getByLabelText('Your passphrase')
  await user.type(field, 'wrong')
  await user.click(submit())
  expect(await screen.findByRole('alert', {}, SLOW)).toHaveTextContent('Wrong passphrase.')
  expect(await loadStoredKey()).toBeNull()
  await user.clear(field)
  await user.type(field, PASSPHRASE)
  await user.click(submit())
  await waitFor(() => expect(onDone).toHaveBeenCalledWith(false), SLOW)
  expect((await loadStoredKey())?.tag).toBe(key.wrappedDataKey)
  expect(saved).toEqual([])
})

it('the new passphrase works though this page still has the old key', { timeout: 30_000 }, async () => {
  const theirs = await importKey(false)
  server.use(http.get('*/api/v1/import/get-credential-key', () => ok(theirs)))
  const { wrapped } = await prepareKey('an older passphrase')
  const { user, onDone } = show({ ...theirs, ...wrapped, revision: 1 })
  const field = screen.getByLabelText('Your passphrase')
  await user.type(field, 'wrong')
  await user.click(submit())
  expect(await screen.findByRole('alert', {}, SLOW)).toHaveTextContent('Wrong passphrase.')
  await user.clear(field)
  await user.type(field, PASSPHRASE)
  await user.click(submit())
  await waitFor(() => expect(onDone).toHaveBeenCalledWith(false), SLOW)
  expect((await loadStoredKey())?.tag).toBe(theirs.wrappedDataKey)
})

it('a passphrase changed elsewhere is asked for by saying so', async () => {
  show(await importKey(false), true)
  expect(screen.getByText('Your passphrase was set or changed on another device. Enter that one.')).toBeInTheDocument()
})

it('a forgotten one is replaced only after saying what ends', { timeout: 30_000 }, async () => {
  const { user, onDone } = show(await importKey(false))
  await user.type(screen.getByLabelText('Your passphrase'), 'a guess')
  await user.click(screen.getByRole('button', { name: 'I forgot my passphrase' }))
  expect(screen.getByText(/ends all your bank connections/)).toBeInTheDocument()
  expect(screen.getByLabelText('Passphrase')).toHaveValue('')
  await user.type(screen.getByLabelText('Passphrase'), 'a new passphrase')
  await user.type(screen.getByLabelText('Repeat passphrase'), 'a new passphrase')
  await user.click(submit('Set new passphrase'))
  await waitFor(() => expect(onDone).toHaveBeenCalledWith(true), SLOW)
  expect(saved[0].replaces).toBe(1)
  expect(trackEvent).toHaveBeenCalledWith(METRICS.BRIDGE_PASSPHRASE, { action: 'reset' })
})

it('when another device was first, its passphrase is asked for and this one is dropped', { timeout: 30_000 }, async () => {
  const theirs = await importKey(false)
  server.use(
    http.post('*/api/v1/import/set-credential-key', refused),
    http.get('*/api/v1/import/get-credential-key', () => ok(theirs)),
  )
  const { user, onDone } = show(null)
  await user.type(screen.getByLabelText('Passphrase'), 'a new passphrase')
  await user.type(screen.getByLabelText('Repeat passphrase'), 'a new passphrase')
  await user.click(submit())
  expect(await screen.findByLabelText('Your passphrase', {}, SLOW)).toHaveValue('')
  expect(await loadStoredKey()).toBeNull()
  expect(onDone).not.toHaveBeenCalled()
})

it('offline it waits', async () => {
  const { user } = show(await importKey(false))
  await user.type(screen.getByLabelText('Your passphrase'), 'x')
  expect(submit()).toBeEnabled()
  act(() => onlineManager.setOnline(false))
  onTestFinished(() => onlineManager.setOnline(true))
  expect(submit()).toBeDisabled()
})
