import { getInstanceId, backendHost, selfHosted, locale, captureLinkLocale, websiteDocsPath, websiteHomePath, websiteReleasePath, isCustomApiAllowed, isRegistrationAllowed, getVersion, getVersionLabel, getVersionRef, getCacheBuster, getBillingUrl, getUserDeletionDays, mcpUrl, isAiDecisionsEnabled, isDesktop, isAppleWalletImportEnabled, desktopMcpUrl, desktopExecutable, appsAvailable, appsIssuer, isAppsEnabled, isAppInstallByAddressEnabled, isAppsAllowHttpEnabled, getAccountKinds, isAiStatementsEnabled, desktopChannel, isStoreBuild, ratesProvider } from './config'
import { clearSignedOutStorage } from './signOutStorage'
import { removeToken, setToken } from './storage'

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

describe('backendHost', () => {
  it('falls back to the page origin when custom API is not allowed', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: 'false' }
    expect(backendHost()).toBe(window.location.origin)
  })

  it('uses the stored custom host when self-hosted mode is on and custom API allowed', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: 'true' }
    selfHosted(true)
    backendHost('https://my.box.test')
    expect(backendHost()).toBe('https://my.box.test')
  })
})

describe('flags', () => {
  it('parses booleans and strings for ALLOW_CUSTOM_API', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true }
    expect(isCustomApiAllowed()).toBe(true)
    window.econumoConfig = { ALLOW_CUSTOM_API: 'false' }
    expect(isCustomApiAllowed()).toBe(false)
  })

  it('defaults registration=true when unset', () => {
    expect(isRegistrationAllowed()).toBe(true)
  })

  it('returns the billing URL, empty when unset', () => {
    expect(getBillingUrl()).toBe('')
    window.econumoConfig = { BILLING_URL: 'https://pay.example.test/cloud/' }
    expect(getBillingUrl()).toBe('https://pay.example.test/cloud/')
  })

  it('returns the deletion period, 0 when unset or not a positive whole number', () => {
    expect(getUserDeletionDays()).toBe(0)
    window.econumoConfig = { USER_DELETION_DAYS: 30 }
    expect(getUserDeletionDays()).toBe(30)
    window.econumoConfig = { USER_DELETION_DAYS: -1 }
    expect(getUserDeletionDays()).toBe(0)
    window.econumoConfig = { USER_DELETION_DAYS: 1.5 }
    expect(getUserDeletionDays()).toBe(0)
  })

  it('does not know the deletion period of another backend', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true, USER_DELETION_DAYS: 30 }
    selfHosted(true)
    backendHost('https://other.example.test')
    expect(getUserDeletionDays()).toBeNull()
    backendHost(`${window.location.origin}/`)
    expect(getUserDeletionDays()).toBe(30)
    backendHost('not a url')
    expect(getUserDeletionDays()).toBeNull()
  })

  it('returns the MCP URL, empty when unset', () => {
    expect(mcpUrl()).toBe('')
    window.econumoConfig = { MCP_URL: 'https://money.example.test/mcp' }
    expect(mcpUrl()).toBe('https://money.example.test/mcp')
  })

  describe('mcpUrl with a custom backend', () => {
    beforeEach(() => {
      window.econumoConfig = { ALLOW_CUSTOM_API: true, MCP_URL: 'https://serving.example.test/mcp' }
      selfHosted(true)
    })
    it('is empty on the web when the page is pointed at another origin', () => {
      backendHost('https://other.example.test')
      expect(mcpUrl()).toBe('')
    })

    it('is kept on the web when the backend is the serving origin', () => {
      backendHost(`${window.location.origin}/`)
      expect(mcpUrl()).toBe('https://serving.example.test/mcp')
    })

    it('is empty on the web when the stored host is malformed', () => {
      backendHost('not a url')
      expect(mcpUrl()).toBe('')
    })
  })

  it('names the rates provider, null when unset or unknown', () => {
    expect(ratesProvider()).toBeNull()
    window.econumoConfig = { RATES_PROVIDER: 'ecb' }
    expect(ratesProvider()).toBe('ecb')
    window.econumoConfig = { RATES_PROVIDER: 'other' }
    expect(ratesProvider()).toBeNull()
  })

  it('does not name the rates provider of another backend', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true, RATES_PROVIDER: 'frankfurter' }
    selfHosted(true)
    backendHost('https://other.example.test')
    expect(ratesProvider()).toBeNull()
    backendHost(`${window.location.origin}/`)
    expect(ratesProvider()).toBe('frankfurter')
    backendHost('not a url')
    expect(ratesProvider()).toBeNull()
  })
})

describe('locale and version', () => {
  it('persists a chosen locale and defaults to en', () => {
    expect(locale()).toBe('en')
    locale('en')
    expect(locale()).toBe('en')
  })

  it('prefers econumoConfig.VERSION for the running version', () => {
    window.econumoConfig = { VERSION: 'v9.9.9' }
    expect(getVersion()).toBe('v9.9.9')
  })

  it('reads the displayed label from VERSION_LABEL, falling back to VERSION', () => {
    window.econumoConfig = { VERSION: 'v9.9.9' }
    expect(getVersionLabel()).toBe('v9.9.9')
    window.econumoConfig = { VERSION: 'v9.9.9', VERSION_LABEL: 'demo-42' }
    expect(getVersionLabel()).toBe('demo-42')
    // The label never leaks back into the real version: analytics, the update
    // check all read getVersion().
    expect(getVersion()).toBe('v9.9.9')
  })

  it('keys the caches on the version plus the build revision', () => {
    window.econumoConfig = { VERSION: 'dev', VERSION_REF: 'abc123' }
    expect(getVersionRef()).toBe('abc123')
    expect(getCacheBuster()).toBe('dev+abc123')
    // the revision never reaches what compares versions
    expect(getVersion()).toBe('dev')
    window.econumoConfig = { VERSION: 'v1.2.3' }
    expect(getCacheBuster()).toBe(import.meta.env.ECONUMO_COMMIT ? `v1.2.3+${import.meta.env.ECONUMO_COMMIT}` : 'v1.2.3')
  })

  it('ignores an unsupported stored locale', () => {
    // getItem/setItem JSON-encode under the raw 'locale' key (no prefix, see lib/storage.ts)
    localStorage.setItem('locale', JSON.stringify('ja'))
    expect(locale()).toBe('en')
  })

  it('detects the first supported language from navigator.languages', () => {
    vi.stubGlobal('navigator', { ...navigator, languages: ['ja-JP', 'ru-RU'], language: 'ja-JP' })
    expect(locale()).toBe('ru')
  })

  it('falls back to english when nothing is supported', () => {
    vi.stubGlobal('navigator', { ...navigator, languages: ['ja-JP', 'ko-KR'], language: 'ja-JP' })
    expect(locale()).toBe('en')
  })
})

describe('the language of a link', () => {
  beforeEach(() => {
    vi.stubGlobal('navigator', { ...navigator, languages: ['fr-FR'], language: 'fr-FR' })
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    localStorage.clear()
    history.replaceState(null, '', '/')
    captureLinkLocale()
  })

  function open(address: string) {
    history.replaceState({ key: 'k1' }, '', address)
    captureLinkLocale()
  }
  const address = () => location.pathname + location.search + location.hash

  it.each(['/', '/login', '/register', '/register/'])('wins over the browser on %s and leaves the address', (path) => {
    open(`${path}?utm_source=site&lang=de&utm_campaign=a%20b#part`)
    expect(locale()).toBe('de')
    expect(address()).toBe(`${path}?utm_source=site&utm_campaign=a+b#part`)
    expect(history.state).toEqual({ key: 'k1' })
  })

  it('stays after a reload without the parameter, until a newer link', () => {
    open('/register?lang=de')
    open('/login')
    expect(locale()).toBe('de')
    open('/login?lang=es')
    expect(locale()).toBe('es')
  })

  it('never replaces a language picked in the app', () => {
    locale('en')
    open('/register?lang=de')
    expect(locale()).toBe('en')
    expect(address()).toBe('/register')
  })

  it('gives way to a language picked later', () => {
    open('/register?lang=de')
    locale('pl')
    expect(locale()).toBe('pl')
  })

  it.each(['ja', 'DE', 'de-AT', '', '__proto__'])('ignores the unsupported code "%s"', (code) => {
    open('/register?lang=es')
    open(`/register?lang=${code}`)
    expect(locale()).toBe('es')
    expect(address()).toBe('/register')
  })

  it('is ignored for a signed-in user, also after they sign out', () => {
    setToken('eco_ses_test')
    open('/?lang=de')
    expect(locale()).toBe('fr')
    expect(address()).toBe('/')
    removeToken()
    expect(locale()).toBe('fr')
  })

  it('stays for the user who then signs in, and after they sign out', () => {
    open('/register?lang=de')
    setToken('eco_ses_test')
    expect(locale()).toBe('de')
    removeToken()
    clearSignedOutStorage()
    open('/login')
    expect(locale()).toBe('de')
  })

  it('works on this page when the browser cannot store it', () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    open('/register?lang=de')
    expect(locale()).toBe('de')
    expect(address()).toBe('/register')
  })

  it('does not follow a link opened in another tab', () => {
    open('/register?lang=de')
    localStorage.setItem('econumo.linkLocale', JSON.stringify('es'))
    expect(locale()).toBe('de')
  })

  it('leaves the parameter of any other page alone', () => {
    open('/oauth/authorize?client_id=x&lang=de')
    expect(locale()).toBe('fr')
    expect(address()).toBe('/oauth/authorize?client_id=x&lang=de')
  })
})

it('names the home page of the website in a language', () => {
  expect(websiteHomePath('en')).toBe('/')
  expect(websiteHomePath('de')).toBe('/de/')
})

it('names a release note of the website in a language the website has', () => {
  expect(websiteReleasePath('/releases/v1.10.0/', 'en')).toBe('/releases/v1.10.0/')
  expect(websiteReleasePath('/releases/v1.10.0/', 'de')).toBe('/de/releases/v1.10.0/')
  expect(websiteReleasePath('/releases/v1.10.0', 'de')).toBe('/de/releases/v1.10.0')
  expect(websiteReleasePath('/releases/v1.10.0/', 'tr')).toBe('/releases/v1.10.0/')
  for (const path of ['/releases/', '/releases/latest.json', '/releases/v1.10.0/extra', '/de/releases/v1.10.0/', '/docs/']) {
    expect(websiteReleasePath(path, 'de')).toBe(path)
  }
})

it('names a docs page of the website in a language the website has, except the legal ones', () => {
  const page = '/docs/user-guide/accounts/'
  expect(websiteDocsPath(page, 'en')).toBe(page)
  expect(websiteDocsPath(page, 'de')).toBe('/de/docs/user-guide/accounts/')
  expect(websiteDocsPath('/docs/', 'de')).toBe('/de/docs/')
  expect(websiteDocsPath('/docs', 'de')).toBe('/de/docs')
  expect(websiteDocsPath('/docs/legalese/', 'de')).toBe('/de/docs/legalese/')
  expect(websiteDocsPath(page, 'tr')).toBe(page)
  for (const path of ['/docs/legal', '/docs/legal/', '/docs/legal/privacy-policy/', '/de/docs/user-guide/accounts/', '/docsify/', '/releases/']) {
    expect(websiteDocsPath(path, 'de')).toBe(path)
  }
})

describe('getInstanceId', () => {
  it('returns the empty string when unset', () => {
    expect(getInstanceId()).toBe('')
  })

  it('returns the configured instance id', () => {
    window.econumoConfig = { INSTANCE_ID: 'a3f19c02b7d4' }
    expect(getInstanceId()).toBe('a3f19c02b7d4')
  })
})

describe('isAiDecisionsEnabled', () => {
  it('is on only when the server says so, whatever the chat flag is', () => {
    expect(isAiDecisionsEnabled()).toBe(false)
    window.econumoConfig = { AI_ENABLED: true }
    expect(isAiDecisionsEnabled()).toBe(false)
    window.econumoConfig = { AI_DECISIONS_ENABLED: true }
    expect(isAiDecisionsEnabled()).toBe(true)
  })
})

describe('isAiStatementsEnabled', () => {
  it('is on only when the server says so', () => {
    expect(isAiStatementsEnabled()).toBe(false)
    window.econumoConfig = { AI_ENABLED: true }
    expect(isAiStatementsEnabled()).toBe(false)
    window.econumoConfig = { AI_STATEMENTS_ENABLED: true }
    expect(isAiStatementsEnabled()).toBe(true)
  })
})

describe('desktop keys', () => {
  it('isDesktop reads APP_MODE', () => {
    window.econumoConfig = {}
    expect(isDesktop()).toBe(false)
    window.econumoConfig = { APP_MODE: 'server' }
    expect(isDesktop()).toBe(false)
    window.econumoConfig = { APP_MODE: 'desktop' }
    expect(isDesktop()).toBe(true)
  })

  it('isAppleWalletImportEnabled defaults on', () => {
    window.econumoConfig = {}
    expect(isAppleWalletImportEnabled()).toBe(true)
    window.econumoConfig = { IMPORT_APPLE_WALLET: false }
    expect(isAppleWalletImportEnabled()).toBe(false)
  })

  it('reads the desktop addresses, empty when absent', () => {
    window.econumoConfig = {}
    expect(desktopMcpUrl()).toBe('')
    expect(desktopExecutable()).toBe('')
    window.econumoConfig = { DESKTOP_MCP_URL: 'http://127.0.0.1:8181/mcp', DESKTOP_EXECUTABLE: '/Applications/Econumo.app/x' }
    expect(desktopMcpUrl()).toBe('http://127.0.0.1:8181/mcp')
    expect(desktopExecutable()).toBe('/Applications/Econumo.app/x')
  })
})

describe('apps', () => {
  const MCP = window.location.origin + '/mcp'

  it('isAppsEnabled is the server switch alone', () => {
    window.econumoConfig = { APPS: true }
    expect(isAppsEnabled()).toBe(true)
    window.econumoConfig = { APPS: false, MCP_URL: MCP }
    expect(isAppsEnabled()).toBe(false)
    window.econumoConfig = {}
    expect(isAppsEnabled()).toBe(false)
  })

  it('appsAvailable needs APPS and an MCP_URL for this backend', () => {
    window.econumoConfig = { APPS: true, MCP_URL: MCP }
    expect(appsAvailable()).toBe(true)
    window.econumoConfig = { APPS: false, MCP_URL: MCP }
    expect(appsAvailable()).toBe(false)
    window.econumoConfig = { APPS: true, MCP_URL: '' }
    expect(appsAvailable()).toBe(false)
    window.econumoConfig = { ALLOW_CUSTOM_API: true, APPS: true, MCP_URL: MCP }
    selfHosted(true)
    backendHost('https://other.example.test')
    expect(appsAvailable()).toBe(false)
  })

  it('appsAvailable is false when the page is not served at the issuer origin', () => {
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: 'https://m.test/mcp' }
    expect(appsAvailable()).toBe(false)
    expect(appsIssuer()).toBe('')
    expect(isAppInstallByAddressEnabled()).toBe(false)
    expect(mcpUrl()).toBe('https://m.test/mcp')
  })

  it('appsIssuer is the origin of MCP_URL', () => {
    window.econumoConfig = { APPS: true, MCP_URL: MCP }
    expect(appsIssuer()).toBe(window.location.origin)
    window.econumoConfig = { APPS: false, MCP_URL: MCP }
    expect(appsIssuer()).toBe('')
  })

  it('install by address needs APPS_USER_INSTALL too', () => {
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: MCP }
    expect(isAppInstallByAddressEnabled()).toBe(true)
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: false, MCP_URL: MCP }
    expect(isAppInstallByAddressEnabled()).toBe(false)
    window.econumoConfig = { APPS: false, APPS_USER_INSTALL: true, MCP_URL: MCP }
    expect(isAppInstallByAddressEnabled()).toBe(false)
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: '' }
    expect(isAppInstallByAddressEnabled()).toBe(false)
  })

  it('http apps need APPS_ALLOW_HTTP and install by address', () => {
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, APPS_ALLOW_HTTP: true, MCP_URL: MCP }
    expect(isAppsAllowHttpEnabled()).toBe(true)
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, MCP_URL: MCP }
    expect(isAppsAllowHttpEnabled()).toBe(false)
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: false, APPS_ALLOW_HTTP: true, MCP_URL: MCP }
    expect(isAppsAllowHttpEnabled()).toBe(false)
  })
})

describe('getAccountKinds', () => {
  it('falls back to the four universal kinds when the server sends none', () => {
    expect(getAccountKinds()).toEqual([
      { key: 'none', limit: false },
      { key: 'checking', limit: true },
      { key: 'savings', limit: false },
      { key: 'credit_card', limit: true },
    ])
  })

  it('takes the server list as served', () => {
    window.econumoConfig = { ACCOUNT_KINDS: [{ key: 'none', limit: false }, { key: 'credit_card', limit: true }] }
    expect(getAccountKinds().map((k) => k.key)).toEqual(['none', 'credit_card'])
  })
})

describe('desktop channel', () => {
  it('is direct for a missing, empty or unknown value', () => {
    for (const value of [undefined, '', 'bogus']) {
      window.econumoConfig = { DESKTOP_CHANNEL: value }
      expect(desktopChannel()).toBe('direct')
      expect(isStoreBuild()).toBe(false)
    }
  })

  it('echoes the store channels', () => {
    for (const value of ['mas', 'msstore'] as const) {
      window.econumoConfig = { DESKTOP_CHANNEL: value }
      expect(desktopChannel()).toBe(value)
      expect(isStoreBuild()).toBe(true)
    }
  })
})

describe('inside the desktop window', () => {
  const marker = (channel: string) => `Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (${channel})`

  beforeEach(() => {
    vi.unstubAllGlobals()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('takes the store channel from the marker when the server names none', () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(marker('mas'))
    window.econumoConfig = { BILLING_URL: 'https://pay.example.test/cloud/' }
    expect(desktopChannel()).toBe('mas')
    expect(isStoreBuild()).toBe(true)
    expect(getBillingUrl()).toBe('')
  })

  it('prefers the channel the local server stamped', () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(marker('mas'))
    window.econumoConfig = { DESKTOP_CHANNEL: 'direct' }
    expect(desktopChannel()).toBe('direct')
  })

  it('keeps billing in the msstore window', () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(marker('msstore'))
    window.econumoConfig = { BILLING_URL: 'https://pay.example.test/cloud/' }
    expect(isStoreBuild()).toBe(true)
    expect(getBillingUrl()).toBe('https://pay.example.test/cloud/')
  })

  it('talks only to the page origin, whatever is stored', () => {
    window.econumoConfig = { ALLOW_CUSTOM_API: true }
    selfHosted(true)
    backendHost('https://my.box.test')
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(marker('direct'))
    expect(isCustomApiAllowed()).toBe(false)
    expect(backendHost()).toBe(window.location.origin)
  })
})
