import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  METRICS,
  analyticsEventName,
  analyticsHost,
  deploymentKind,
  isCloudHost,
  pageViewPath,
  scrubbedPage,
  trackEvent,
  setAnalyticsAccessState,
  billingAnalyticsFragment,
} from './metrics'
import { capture, capturePageView } from './analytics'
import * as analyticsModule from './analytics'
import { rememberAnalyticsPreference } from './analyticsPreference'
import { authMethods, forgetAuthMethods, rememberHasPassword, rememberLinkedProviders } from './analyticsAuthMethods'
import { setToken } from './storage'
import { QueryClient } from '@tanstack/react-query'
import { queryKeys } from '@/app/queryKeys'
import { setAnalyticsQueryClient } from './analyticsProfile'

vi.mock('./analytics', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./analytics')>()
  return { ...actual, capture: vi.fn(), capturePageView: vi.fn() }
})

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  // The collector receives authenticated sessions only.
  setToken('eco_ses_test')
  window.econumoConfig = { PRODUCT_ANALYTICS: true }
  window.history.replaceState({}, '', '/')
})

afterEach(() => setAnalyticsQueryClient(null))

it('includes apple-wallet on/off on both product events and page views', () => {
  const qc = new QueryClient()
  setAnalyticsQueryClient(qc)
  const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
  qc.setQueryData(queryKeys.importSources, [{ provider: 'apple-wallet' }])
  trackEvent(METRICS.IMPORT_SETUP_STEP, { provider: 'apple-wallet', step: 'install', done: true })
  expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ import_apple_wallet: 'on' }))
  qc.setQueryData(queryKeys.importSources, [])
  trackEvent(METRICS.PAGE_VIEW)
  expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ import_apple_wallet: 'off' }))
})

it('includes the theme preference, system when none is stored', () => {
  const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
  trackEvent(METRICS.PAGE_VIEW)
  expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ theme: 'system' }))
  localStorage.setItem('econumo.theme', 'dark')
  trackEvent(METRICS.PAGE_VIEW)
  expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ theme: 'dark' }))
  localStorage.setItem('econumo.theme', 'bogus')
  trackEvent(METRICS.PAGE_VIEW)
  expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ theme: 'system' }))
})

it('suppresses every setup funnel event when analytics is off', () => {
  rememberAnalyticsPreference(false)
  for (const metric of [METRICS.IMPORT_SETUP_STEP_VIEW, METRICS.IMPORT_SETUP_STEP, METRICS.IMPORT_SETUP_COMPLETE, METRICS.IMPORT_SETUP_RESTART, METRICS.IMPORT_SOURCE_DISCONNECT]) {
    trackEvent(metric, { provider: 'apple-wallet' })
  }
  expect(capture).not.toHaveBeenCalled()
})

it('sends nothing when opted out', () => {
  rememberAnalyticsPreference(false)

  trackEvent(METRICS.ACCOUNT_CREATE)
  trackEvent(METRICS.PAGE_VIEW)

  expect(capture).not.toHaveBeenCalled()
  expect(capturePageView).not.toHaveBeenCalled()
})

it('sends nothing from a build not stamped for analytics', () => {
  for (const cfg of [{}, { PRODUCT_ANALYTICS: false }]) {
    window.econumoConfig = cfg
    trackEvent(METRICS.ACCOUNT_CREATE)
    trackEvent(METRICS.PAGE_VIEW)
    expect(billingAnalyticsFragment('01980e2c-1111-7000-8000-123456789abc', '1')).toBe('')
  }
  expect(capture).not.toHaveBeenCalled()
  expect(capturePageView).not.toHaveBeenCalled()
})

it('hands billing the fragment from an analytics build', () => {
  expect(billingAnalyticsFragment('01980e2c-1111-7000-8000-123456789abc', '1')).toMatch(/^a=/)
})

it('leaves no dataLayer behind', () => {
  trackEvent(METRICS.TRANSACTION_CREATE)
  expect(window).not.toHaveProperty('dataLayer')
})

describe('collector capture', () => {
  it('a retired session passed as asSession still sends its event; consent still applies', () => {
    localStorage.clear()
    const retired = { token: 'old', userId: 'u1', base: window.location.origin }
    trackEvent(METRICS.USER_LOGOUT, undefined, { asSession: retired })
    expect(capture).toHaveBeenCalledTimes(1)
    expect(vi.mocked(capture).mock.calls[0][0]).toBe('user_logout')
    vi.mocked(capture).mockClear()
    localStorage.setItem('analyticsOptOut', 'true')
    trackEvent(METRICS.USER_LOGOUT, undefined, { asSession: retired })
    expect(capture).not.toHaveBeenCalled()
  })

  it('sends nothing without a session token', () => {
    localStorage.clear()
    trackEvent(METRICS.PAGE_VIEW)
    trackEvent(METRICS.USER_REGISTRATION)
    expect(capture).not.toHaveBeenCalled()
    expect(capturePageView).not.toHaveBeenCalled()
  })

  // The event's own data and the page it happened on are per-event;
  // everything else describes the session and comes from the context.
  it('captures the event data and the masked path', () => {
    window.history.replaceState({}, '', '/budgets/01980e2c-1111-7000-8000-123456789abc/details')
    trackEvent(METRICS.CLASSIFICATION_MERGE, { type: 'payee' })
    expect(capture).toHaveBeenCalledTimes(1)
    const [event, props] = vi.mocked(capture).mock.calls[0]
    expect(event).toBe('classification_merge')
    expect(props).toEqual({ type: 'payee', $path: '/budgets/:id/details' })
  })

  it('keeps the masked path over event data claiming one', () => {
    window.history.replaceState({}, '', '/account/01980e2c-1111-7000-8000-123456789abc')
    trackEvent(METRICS.TRANSACTION_CREATE, { $path: '/account/01980e2c-1111-7000-8000-123456789abc' })
    const [, props] = vi.mocked(capture).mock.calls[0]
    expect(props?.$path).toBe('/account/:id')
  })

  it('sends the session-wide facts, system keys included, through the context', () => {
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    trackEvent(METRICS.TRANSACTION_CREATE)
    expect(contextSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        $platform: 'web',
        // jsdom runs on localhost with no INSTANCE_ID configured
        $host: 'selfhosted_unknown',
        $app_locale: 'en',
        deployment: 'self-hosted',
      }),
    )
    const context = contextSpy.mock.calls.at(-1)![0]
    // $device is the SDK's own detection; the context must not override it.
    for (const key of ['host', 'locale', 'mode', 'current_url', '$device']) {
      expect(context).not.toHaveProperty(key)
    }
    const [, props] = vi.mocked(capture).mock.calls.at(-1)!
    for (const key of ['$host', 'deployment', '$app_locale']) {
      expect(props).not.toHaveProperty(key)
    }
  })

  it('sends a page view as a masked $page_view, not a product event', () => {
    window.history.replaceState({}, '', '/account/01980e2c-1111-7000-8000-123456789abc')
    trackEvent(METRICS.PAGE_VIEW)
    expect(capture).not.toHaveBeenCalled()
    expect(capturePageView).toHaveBeenCalledWith('/account/01980e2c-1111-7000-8000-123456789abc', {
      $path: '/account/:id',
      // null drops the SDK's document.referrer: a self-hosted instance's own
      // domain would otherwise be stored as a referral source.
      $referrer: null,
    })
  })
})

describe('host attributes', () => {
  it('keeps cloud hostnames verbatim', () => {
    expect(analyticsHost('econumo.com')).toBe('econumo.com')
    expect(analyticsHost('app.econumo.com')).toBe('app.econumo.com')
    expect(deploymentKind('app.econumo.com')).toBe('cloud')
  })

  it('replaces every other hostname with the instance id', () => {
    window.econumoConfig = { ...window.econumoConfig, INSTANCE_ID: 'a3f19c02b7d4' }
    expect(analyticsHost('money.example.com')).toBe('selfhosted_a3f19c02b7d4')
    expect(analyticsHost('192.168.1.20')).toBe('selfhosted_a3f19c02b7d4')
    expect(deploymentKind('money.example.com')).toBe('self-hosted')
  })

  it('falls back to a bare marker when the server sent no instance id', () => {
    window.econumoConfig = { ...window.econumoConfig, INSTANCE_ID: '' }
    expect(analyticsHost('money.example.com')).toBe('selfhosted_unknown')
  })

  // A lookalike domain must not be treated as cloud.
  it('does not match a suffix impostor', () => {
    expect(isCloudHost('notdeconumo.com')).toBe(false)
    expect(isCloudHost('econumo.com.evil.test')).toBe(false)
  })
})

describe('analyticsEventName', () => {
  it.each([
    ['appPageView', 'page_view'],
    ['appTransactionCreate', 'transaction_create'],
    ['appUIModalTransactionOpen', 'ui_modal_transaction_open'],
    ['appAccountOrderList', 'account_order_list'],
    ['appBudgetTransferEnvelopeBudget', 'budget_transfer_envelope_budget'],
  ])('%s -> %s', (metric, expected) => {
    expect(analyticsEventName(metric)).toBe(expected)
  })
})

describe('scrubbedPage', () => {
  it.each([
    ['/accounts', 'accounts'],
    ['/budgets/01980e2c-1111-7000-8000-123456789abc', 'budgets/:id'],
    [
      '/budgets/01980E2C-1111-7000-8000-123456789ABC/tags/01980e2c-2222-7000-8000-123456789abc',
      'budgets/:id/tags/:id',
    ],
    ['/', ''],
    ['/settings/bridges/monobank', 'settings/bridges/:bridge'],
    ['/settings/bridges/monobank/history', 'settings/bridges/:bridge/history'],
    ['/settings/bridges/monobank/history/01980e2c-1111-7000-8000-123456789abc', 'settings/bridges/:bridge/history/:id'],
    ['/settings/institutions', 'settings/institutions'],
    ['/settings/institutions/hub/monobank', 'settings/institutions/:bridge/:service'],
  ])('%s -> %s', (path, expected) => {
    expect(scrubbedPage(path)).toBe(expected)
  })
})

describe('bridge routes', () => {
  it.each([
    ['/settings/bridges/monobank', '/settings/bridges/:bridge'],
    ['/settings/bridges/monobank/history', '/settings/bridges/:bridge/history'],
    ['/settings/bridges/monobank/history/01980e2c-1111-7000-8000-123456789abc', '/settings/bridges/:bridge/history/:id'],
    ['/settings/institutions/hub/monobank/history/01980e2c-1111-7000-8000-123456789abc', '/settings/institutions/:bridge/:service/history/:id'],
  ])('a page view on %s sends only the templated path', (path, templated) => {
    window.history.replaceState({}, '', path)
    trackEvent(METRICS.PAGE_VIEW)
    expect(capturePageView).toHaveBeenCalledWith(templated, { $path: templated, $referrer: null })
    expect(JSON.stringify(vi.mocked(capturePageView).mock.calls)).not.toContain('monobank')
  })

  it('keeps the raw path as the page view key elsewhere', () => {
    window.history.replaceState({}, '', '/account/01980e2c-1111-7000-8000-123456789abc')
    trackEvent(METRICS.PAGE_VIEW)
    expect(vi.mocked(capturePageView).mock.calls.at(-1)?.[0]).toBe('/account/01980e2c-1111-7000-8000-123456789abc')
  })

  it('a product event on a bridge page carries no bridge name', () => {
    window.history.replaceState({}, '', '/settings/bridges/monobank/history/01980e2c-1111-7000-8000-123456789abc')
    trackEvent(METRICS.IMPORT_SOURCE_CONNECT, { provider: 'bridge' })
    const [, props] = vi.mocked(capture).mock.calls.at(-1)!
    expect(props).toMatchObject({ $path: '/settings/bridges/:bridge/history/:id' })
    expect(JSON.stringify(vi.mocked(capture).mock.calls)).not.toContain('monobank')
  })
})

describe('pageViewPath', () => {
  it('templates a bridge route and leaves any other route raw', () => {
    expect(pageViewPath('/settings/bridges/monobank')).toBe('/settings/bridges/:bridge')
    expect(pageViewPath('/account/01980e2c-1111-7000-8000-123456789abc')).toBe('/account/01980e2c-1111-7000-8000-123456789abc')
  })
})

describe('analytics group', () => {
  // The mobile app's main.tsx statically imports the module that used to set
  // the group at module scope, before the async fetchServerConfig() merges
  // the real INSTANCE_ID — so a fixed-at-import read would leave the group
  // unset for the whole session. The group must therefore be resolved fresh
  // on every trackEvent call, so a late-arriving INSTANCE_ID still takes
  // effect on the very next event.
  it('picks up an INSTANCE_ID that arrives after module evaluation', () => {
    const groupSpy = vi.spyOn(analyticsModule, 'setAnalyticsGroup')

    trackEvent(METRICS.USER_LOGIN)
    expect(groupSpy).not.toHaveBeenCalled()

    window.econumoConfig = { ...window.econumoConfig, INSTANCE_ID: 'a3f19c02b7d4' }
    trackEvent(METRICS.USER_LOGIN)
    expect(groupSpy).toHaveBeenCalledWith('a3f19c02b7d4', 'selfhosted_a3f19c02b7d4')
  })
})

describe('access_state property', () => {
  afterEach(() => setAnalyticsAccessState(null))

  it('is attached to the batch once set', () => {
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    setAnalyticsAccessState('trial')
    trackEvent(METRICS.USER_LOGIN)
    expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ access_state: 'trial' }))
    const [, props] = vi.mocked(capture).mock.calls.at(-1)!
    expect(props).not.toHaveProperty('access_state')
  })

  it('is absent before any state is known', () => {
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    trackEvent(METRICS.USER_LOGIN)
    expect(contextSpy).toHaveBeenLastCalledWith(expect.not.objectContaining({ access_state: expect.anything() }))
  })
})

describe('auth method flags', () => {
  afterEach(() => forgetAuthMethods())

  it('rides the batch context, not the per-event properties', () => {
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    rememberHasPassword(true)
    rememberLinkedProviders(['google'])

    trackEvent(METRICS.TRANSACTION_CREATE)

    expect(contextSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ auth_password: 'on', auth_google: 'on', auth_apple: 'off', auth_sso: 'off' }),
    )
    const [, props] = vi.mocked(capture).mock.calls.at(-1)!
    expect(props).not.toHaveProperty('auth_password')
  })

  it('maps the custom OIDC slot to auth_sso', () => {
    rememberLinkedProviders(['oidc'])
    expect(authMethods()).toMatchObject({ auth_sso: 'on', auth_google: 'off', auth_apple: 'off' })
  })

  it("reports an OAuth-only account as auth_password 'off'", () => {
    rememberHasPassword(false)
    rememberLinkedProviders(['apple'])
    expect(authMethods()).toEqual({ auth_password: 'off', auth_google: 'off', auth_apple: 'on', auth_sso: 'off' })
  })

  // The two halves arrive from different endpoints; whichever lands second
  // must not erase the other's answer.
  it('merges the two writers rather than overwriting', () => {
    rememberHasPassword(true)
    rememberLinkedProviders(['google', 'apple'])
    expect(authMethods()).toEqual({ auth_password: 'on', auth_google: 'on', auth_apple: 'on', auth_sso: 'off' })

    // the identity list refetches after an unlink; the password flag survives
    rememberLinkedProviders(['google'])
    expect(authMethods()).toEqual({ auth_password: 'on', auth_google: 'on', auth_apple: 'off', auth_sso: 'off' })
  })

  it('omits a flag whose source has not answered yet', () => {
    rememberHasPassword(true)
    // no identity list yet — the OAuth flags are unknown, not "off"
    expect(authMethods()).toEqual({ auth_password: 'on' })
  })

  it('is absent entirely before anything is known', () => {
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    trackEvent(METRICS.USER_LOGIN)
    expect(contextSpy).toHaveBeenLastCalledWith(expect.not.objectContaining({ auth_password: expect.anything() }))
  })

  it('survives a reload, so the boot page view still carries it', () => {
    rememberHasPassword(true)
    rememberLinkedProviders(['google'])
    expect(authMethods()).toMatchObject({ auth_password: 'on', auth_google: 'on' })
  })

  // A build shipped 0/1 before these became words; a value left in storage by
  // it must be ignored rather than sent on as a stray numeric label.
  it('drops a stale numeric value from an earlier build', () => {
    localStorage.setItem('authMethods', JSON.stringify({ auth_password: 1, auth_google: 0 }))
    expect(authMethods()).toBeNull()
  })

  it('does not outlive the session it describes', () => {
    rememberHasPassword(true)
    rememberLinkedProviders(['google'])
    forgetAuthMethods()
    expect(authMethods()).toBeNull()
  })
})

describe('app_mode', () => {
  it.each([[{ APP_MODE: 'desktop' as const }, 'desktop'], [{}, 'server']])('tags analytics with app_mode %#', (cfg, mode) => {
    window.econumoConfig = { ...cfg, PRODUCT_ANALYTICS: true }
    const contextSpy = vi.spyOn(analyticsModule, 'setAnalyticsContext')
    trackEvent(METRICS.TRANSACTION_CREATE)
    expect(contextSpy).toHaveBeenLastCalledWith(expect.objectContaining({ app_mode: mode, $platform: 'web' }))
    window.econumoConfig = {}
  })
})
