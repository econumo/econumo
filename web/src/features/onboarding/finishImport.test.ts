import { QueryClient } from '@tanstack/react-query'
import { AxiosError, AxiosHeaders } from 'axios'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { setToken } from '@/lib/storage'
import { sendStep, StepSessionChangedError } from './finishImport'
import { userWith } from './onboardingRoutes.test-utils'

const replayError = () => {
  const response = { status: 409, statusText: 'Conflict', headers: {}, config: { headers: new AxiosHeaders() }, data: { success: false, message: '', code: 409, errors: {} } }
  return new AxiosError('replay', 'ERR_BAD_REQUEST', response.config, null, response)
}

function serveUser(user: unknown) {
  server.use(http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user } })))
}

// the first call is the same-key resend that replays; any later one is the follow-up under a fresh key
function stepCall() {
  const keys: string[] = []
  const call = vi.fn(async (key: string) => {
    keys.push(key)
    if (keys.length === 1) throw replayError()
    return 'mappings'
  })
  return { call, keys }
}

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
  setToken('eco_ses_test', 'u1')
})

describe('sendStep under another session', () => {
  it('sends nothing when another user signed in after the step began', async () => {
    setToken('eco_ses_other', 'u2')
    const call = vi.fn(async () => 'mappings')
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toBeInstanceOf(StepSessionChangedError)
    expect(call).not.toHaveBeenCalled()
  })
})

describe('sendStep after a replay', () => {
  it('a finished onboarding counts the step done and sends the follow-up under a fresh key', async () => {
    serveUser(userWith('completed'))
    const { call, keys } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).resolves.toBe('mappings')
    expect(keys).toHaveLength(2)
    expect(keys[1]).not.toBe(keys[0])
  })

  it('a read showing another user rejects with the replay and sends nothing more', async () => {
    serveUser({ ...userWith('categories'), id: 'u2' })
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toMatchObject({ response: { status: 409 } })
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('a step the read does not show done rejects with the replay', async () => {
    serveUser(userWith('import'))
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).rejects.toMatchObject({ response: { status: 409 } })
    expect(call).toHaveBeenCalledTimes(1)
  })

  it('a step the read shows done sends the follow-up', async () => {
    serveUser({ ...fixtureUser, options: userWith('import,categories').options })
    const { call } = stepCall()
    await expect(sendStep(new QueryClient(), 'u1', 'categories', call)).resolves.toBe('mappings')
    expect(call).toHaveBeenCalledTimes(2)
  })
})
