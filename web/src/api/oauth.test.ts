import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { exchangeHandoff, getIdentityList, getProviderList, startLogin, unlinkIdentity } from './oauth'
import { authMethods, rememberLinkedProviders } from '@/lib/analyticsAuthMethods'

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

it('reads the provider list from the envelope', async () => {
  server.use(http.get('*/api/v1/oauth/get-provider-list', () =>
    HttpResponse.json({ success: true, message: '', data: [{ id: 'google', name: 'Google' }] })))
  expect(await getProviderList()).toEqual([{ id: 'google', name: 'Google' }])
})

it('start-login posts provider and client and returns the url with the flow secret', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/oauth/start-login', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: { url: 'https://idp/authorize?x=1', flow: 'f1' } })
  }))
  expect(await startLogin('google')).toEqual({ url: 'https://idp/authorize?x=1', flow: 'f1' })
  expect(body).toEqual({ provider: 'google', client: 'web' })
})

it('exchange-handoff posts the code with the flow secret and a 401 does not redirect to /login?reason=expired', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/oauth/exchange-handoff', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ token: 'eco_ses_x', user: { id: 'u1', options: [], accessLevel: 'full', accessUntil: '' } })
  }))
  const res = await exchangeHandoff('code', 'f1')
  expect(res.token).toBe('eco_ses_x')
  expect(body).toEqual({ code: 'code', flow: 'f1' })
  server.use(http.post('*/api/v1/oauth/exchange-handoff', () =>
    HttpResponse.json({ success: false, message: 'bad', code: 401, errors: {} }, { status: 401 })))
  localStorage.setItem('token', 'keep-me')
  await expect(exchangeHandoff('bad', 'f1')).rejects.toBeTruthy()
  expect(localStorage.getItem('token')).toBe('keep-me')
})

it('unlink posts the provider', async () => {
  let body: unknown
  server.use(http.post('*/api/v1/oauth/unlink-identity', async ({ request }) => {
    body = await request.json()
    return HttpResponse.json({ success: true, message: '', data: {} })
  }))
  await unlinkIdentity('apple')
  expect(body).toEqual({ provider: 'apple' })
})

it('records the linked providers as analytics flags', async () => {
  server.use(http.get('*/api/v1/oauth/get-identity-list', () =>
    HttpResponse.json({
      success: true,
      message: '',
      data: [
        { provider: 'google', email: 'me@gmail.test', createdAt: '2026-09-01 10:00:00' },
        { provider: 'oidc', email: 'me@work.test', createdAt: '2026-09-02 10:00:00' },
      ],
    })))

  await getIdentityList()

  expect(authMethods()).toMatchObject({ auth_google: 'on', auth_sso: 'on', auth_apple: 'off' })
})

// An unlink refetches the list; the flag must drop back to 0 rather than
// keeping the stale 1.
it('clears the flag for a provider that is no longer linked', async () => {
  rememberLinkedProviders(['google', 'apple'])
  server.use(http.get('*/api/v1/oauth/get-identity-list', () =>
    HttpResponse.json({ success: true, message: '', data: [{ provider: 'google', email: 'me@gmail.test', createdAt: '2026-09-01 10:00:00' }] })))

  await getIdentityList()

  expect(authMethods()).toMatchObject({ auth_google: 'on', auth_apple: 'off' })
})

// A best-effort analytics probe must never be able to log the user out. It is
// fired without awaiting right after login, so it can reach the server before
// the token is stored and come back 401; treating that as "session expired"
// deleted the token the login had just written.
it('a 401 from the identity list leaves the stored token alone', async () => {
  server.use(http.get('*/api/v1/oauth/get-identity-list', () =>
    HttpResponse.json({ success: false, message: 'Access token not found', code: 401, errors: {} }, { status: 401 })))
  localStorage.setItem('token', 'keep-me')

  await expect(getIdentityList()).rejects.toBeTruthy()

  expect(localStorage.getItem('token')).toBe('keep-me')
})

it('refuses another origin\'s provider list inside the desktop window', async () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)')
  const fetchSpy = vi.fn()
  vi.stubGlobal('fetch', fetchSpy)
  try {
    await expect(getProviderList('https://other.example.test')).rejects.toBeTruthy()
    expect(fetchSpy).not.toHaveBeenCalled()
  } finally {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  }
})
