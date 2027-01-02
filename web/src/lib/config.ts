import { getItem, hasToken, removeItem, setItem } from './storage'
import { desktopShellInfo, inDesktopShell } from './desktopShell'

export interface LocaleOption {
  value: string
  label: string
  short: string
}

export interface EconumoConfig {
  ALLOW_REGISTRATION?: boolean | string
  PASSWORD_LOGIN?: boolean | string
  ALLOW_CUSTOM_API?: boolean | string
  VERSION?: string
  VERSION_LABEL?: string
  VERSION_REF?: string
  INSTANCE_ID?: string
  AI_ENABLED?: boolean
  AI_DECISIONS_ENABLED?: boolean
  AI_STATEMENTS_ENABLED?: boolean
  IMPORT_SIMPLEFIN?: boolean
  FEEDBACK?: boolean
  PRODUCT_ANALYTICS?: boolean
  BILLING_URL?: string
  USER_DELETION_DAYS?: number
  RATES_PROVIDER?: string
  MCP_URL?: string
  APPS?: boolean
  APPS_USER_INSTALL?: boolean
  APPS_ALLOW_HTTP?: boolean
  APP_MODE?: 'server' | 'desktop'
  IMPORT_APPLE_WALLET?: boolean
  DESKTOP_MCP_URL?: string
  DESKTOP_EXECUTABLE?: string
  DESKTOP_CHANNEL?: string
  LILTAG_CONFIG_URL?: string
  LILTAG_CACHE_TTL?: string
  IMPORT_MATCHER?: { matchDays: number; tipDays: number; tipTolerancePct: number; tokenMinLength: number }
  ACCOUNT_KINDS?: AccountKindOption[]
}

export interface AccountKindOption {
  key: string
  limit: boolean
}

declare global {
  interface Window {
    econumoConfig: EconumoConfig
    /** set by index.html on /import/bridge-callback only */
    econumoBridgeCallback?: string
  }
}

export function selfHosted(value?: boolean): boolean {
  if (!isCustomApiAllowed()) {
    return false
  }
  if (value === undefined) {
    return !!getItem('selfHosted')
  }
  setItem('selfHosted', value)
  return value
}

export function backendHost(value?: string): string {
  if (!isCustomApiAllowed()) {
    const url = new URL(window.location.href)
    return `${url.protocol}//${url.host}`
  }
  if (value === undefined) {
    const defaultHost = window.location.origin
    if (!selfHosted()) {
      return defaultHost
    }
    return (getItem('backendHost') as string | null) ?? defaultHost
  }
  setItem('backendHost', value)
  return value
}

export function clearBackendHost(): void {
  removeItem('backendHost')
}

export function rememberedEmail(value?: string): string {
  if (value === undefined) {
    return (getItem('rememberedEmail') as string | null) ?? ''
  }
  setItem('rememberedEmail', value)
  return value
}

export function clearRememberedEmail(): void {
  removeItem('rememberedEmail')
}

export function isHttps(): boolean {
  return window.location.protocol === 'https:'
}

// The language of the link that led here, kept apart from the picked one so a
// link can never pass for a choice made in the app.
const LINK_LOCALE_KEY = 'econumo.linkLocale'
// The pages a signed-out visitor can be sent to; '/' leads on to sign-in.
// Elsewhere (an OAuth client's authorize request) the parameter is not ours.
const LINK_LOCALE_PATHS = new Set(['/', '/login', '/register'])
// Read once per page load: a link opened in another tab must not change the
// language this tab sends while it still shows its own.
let linkLocale: string | null = null

export function captureLinkLocale(): void {
  const stored = getItem(LINK_LOCALE_KEY)
  linkLocale = isSupportedLocale(stored) ? stored : null
  if (!LINK_LOCALE_PATHS.has(location.pathname.replace(/(.)\/+$/, '$1'))) {
    return
  }
  const params = new URLSearchParams(location.search)
  const lang = params.get('lang')
  if (lang === null) {
    return
  }
  if (!hasToken() && isSupportedLocale(lang)) {
    linkLocale = lang
    try {
      setItem(LINK_LOCALE_KEY, lang)
    } catch {
      // storage full: the language lasts until the next page load
    }
  }
  params.delete('lang')
  const rest = params.toString()
  history.replaceState(history.state, '', `${location.pathname}${rest ? `?${rest}` : ''}${location.hash}`)
}

function isSupportedLocale(value: unknown): value is string {
  return getLocaleOptions().some((o) => o.value === value)
}

export function locale(value?: string): string {
  if (value === undefined) {
    const picked = getItem('locale')
    if (isSupportedLocale(picked)) {
      return picked
    }
    if (linkLocale !== null) {
      return linkLocale
    }
    const candidates = navigator.languages?.length ? navigator.languages : [navigator.language]
    for (const tag of candidates) {
      const primary = (tag || '').toLowerCase().split('-')[0]
      if (isSupportedLocale(primary)) {
        return primary
      }
    }
    return 'en'
  }
  setItem('locale', value)
  return value
}

export function getLocaleOptions(): LocaleOption[] {
  return [
    // English first, every other language by locale code.
    { value: 'en', label: 'English', short: 'EN' },
    { value: 'de', label: 'Deutsch', short: 'DE' },
    { value: 'es', label: 'Español', short: 'ES' },
    { value: 'fr', label: 'Français', short: 'FR' },
    { value: 'it', label: 'Italiano', short: 'IT' },
    { value: 'nl', label: 'Nederlands', short: 'NL' },
    { value: 'pl', label: 'Polski', short: 'PL' },
    { value: 'pt', label: 'Português (Brasil)', short: 'PT' },
    { value: 'ru', label: 'Русский', short: 'РУ' },
    { value: 'uk', label: 'Українська', short: 'УК' },
    { value: 'zh', label: '简体中文', short: '中文' },
  ]
}

// The website has its home page in every app language.
export function websiteHomePath(lang: string): string {
  return lang === 'en' ? '/' : `/${lang}/`
}

// The website has an address for every release in every app language, which opens the English notes
// until they are translated. The list of releases is English only.
export function websiteReleasePath(path: string, lang: string): string {
  if (!/^\/releases\/v\d+\.\d+\.\d+\/?$/.test(path) || !isSupportedLocale(lang)) {
    return path
  }
  return websiteHomePath(lang) + path.slice(1)
}

// The website has an address for every docs page in every app language, which opens the English page
// until it is translated. The legal pages are English only.
export function websiteDocsPath(path: string, lang: string): string {
  if (!/^\/docs(?!\/legal(\/|$))(\/|$)/.test(path) || !isSupportedLocale(lang)) {
    return path
  }
  return websiteHomePath(lang) + path.slice(1)
}

export function getWebsiteUrl(): string {
  return import.meta.env.WEBSITE_URL ?? 'https://econumo.com'
}

// The REAL version of whatever is running: the server's binary version for a
// server-served SPA, this build's own version otherwise. Everything that
// COMPARES a version (analytics, the update check) must read this, never the
// display label, which ECONUMO_VERSION can set to arbitrary text.
export function getVersion(): string {
  return window.econumoConfig?.VERSION || String(import.meta.env.ECONUMO_VERSION ?? 'dev')
}

// The source revision of the running build, '' when unknown. Every dev build
// reports VERSION "dev", so this is what tells two of them apart.
export function getVersionRef(): string {
  return window.econumoConfig?.VERSION_REF || String(import.meta.env.ECONUMO_COMMIT ?? '')
}

// What the persisted caches are keyed on: a cache written by any other build,
// a dev deploy included, is never restored.
export function getCacheBuster(): string {
  const ref = getVersionRef()
  return ref ? `${getVersion()}+${ref}` : getVersion()
}

// The version text the UI displays. A server sets VERSION_LABEL from
// ECONUMO_VERSION to relabel a demo/staging instance; it always resolves to
// something, falling back to the real version.
export function getVersionLabel(): string {
  return window.econumoConfig?.VERSION_LABEL || getVersion()
}

// The server merges BILLING_URL unconditionally into the served
// econumo-config.js (server truth); '' means billing UI is disabled. The Mac
// App Store build may show no purchase anywhere (Apple's rules), so its
// window hides billing whatever the server says.
export function getBillingUrl(): string {
  if (desktopChannel() === 'mas') {
    return ''
  }
  return window.econumoConfig?.BILLING_URL || ''
}

// Days from a deletion request to the data being deleted; 0 means an operator
// deletes by hand, so there is no date to promise. Like MCP_URL the value
// describes the instance SERVING the page: for a tab pointed at another backend
// the period is that server's and unknown here, hence null.
export function getUserDeletionDays(): number | null {
  try {
    if (new URL(backendHost()).origin !== window.location.origin) {
      return null
    }
  } catch {
    return null
  }
  const days = window.econumoConfig?.USER_DELETION_DAYS
  return typeof days === 'number' && Number.isInteger(days) && days > 0 ? days : 0
}

// The server merges MCP_URL unconditionally (server truth): the address MCP
// clients connect to, '' when the OAuth server is disabled (no https
// ECONUMO_URL), in which case the Connected apps UI is hidden. On the web the
// value describes the instance SERVING the page, so a tab pointed at another
// backend (custom API host) must not show it next to that backend's grants.
// Origins (not raw strings) and a malformed stored host fails closed, as for
// oauthFlowCanReturnHere.
export function mcpUrl(): string {
  const url = window.econumoConfig?.MCP_URL || ''
  if (!url) {
    return url
  }
  return apiIsPageOrigin() ? url : ''
}

export type RatesProvider = 'frankfurter' | 'ecb' | 'openexchangerates'

// The provider the SERVING instance downloads rates from ('' = none); like
// MCP_URL it says nothing about another backend a tab is pointed at.
export function ratesProvider(): RatesProvider | null {
  const p = window.econumoConfig?.RATES_PROVIDER
  if (p !== 'frankfurter' && p !== 'ecb' && p !== 'openexchangerates') {
    return null
  }
  return apiIsPageOrigin() ? p : null
}

// A malformed stored host fails closed.
export function apiIsPageOrigin(): boolean {
  try {
    return new URL(backendHost()).origin === window.location.origin
  } catch {
    return false
  }
}

// MCP_URL is the issuer plus /mcp.
function issuerOf(url: string): string {
  try {
    return new URL(url).origin
  } catch {
    return ''
  }
}

// APPS is the server's ECONUMO_APPS switch, and on only while its OAuth server
// is enabled too. Off, apps do not exist for the user: their routes go home.
export function isAppsEnabled(): boolean {
  return window.econumoConfig?.APPS === true
}

// Apps need the OAuth server of the backend this tab talks to, so a tab
// pointed at another backend has none, as for Connected apps. The page must
// also be served at the issuer's origin: an app accepts its init only from
// there, so a tab opened under another address (a LAN one) could never
// finish an app's sign-in.
export function appsAvailable(): boolean {
  const url = mcpUrl()
  return isAppsEnabled() && url !== '' && issuerOf(url) === window.location.origin
}

export function appsIssuer(): string {
  return appsAvailable() ? issuerOf(mcpUrl()) : ''
}

export function isAppInstallByAddressEnabled(): boolean {
  return appsAvailable() && window.econumoConfig?.APPS_USER_INSTALL === true
}

// The server lets an app installed by address use plain http and a local or
// private address (ECONUMO_APPS_ALLOW_HTTP).
export function isAppsAllowHttpEnabled(): boolean {
  return isAppInstallByAddressEnabled() && window.econumoConfig?.APPS_ALLOW_HTTP === true
}

const UNIVERSAL_ACCOUNT_KINDS: AccountKindOption[] = [
  { key: 'none', limit: false },
  { key: 'checking', limit: true },
  { key: 'savings', limit: false },
  { key: 'credit_card', limit: true },
]

// The account types a user may pick, in picker order (server truth, from
// model.AccountKinds()).
export function getAccountKinds(): AccountKindOption[] {
  return window.econumoConfig?.ACCOUNT_KINDS ?? UNIVERSAL_ACCOUNT_KINDS
}

export function isAiEnabled(): boolean {
  return window.econumoConfig?.AI_ENABLED === true
}

export function isAiStatementsEnabled(): boolean {
  return window.econumoConfig?.AI_STATEMENTS_ENABLED === true
}

export function isAiDecisionsEnabled(): boolean {
  return window.econumoConfig?.AI_DECISIONS_ENABLED === true
}

// ECONUMO_IMPORT_SIMPLEFIN: off unless the server says otherwise, and the
// server does not mount its routes while it is off.
export function isSimpleFINImportEnabled(): boolean {
  return window.econumoConfig?.IMPORT_SIMPLEFIN === true
}

// The desktop app serves the SPA from its own loopback binary for one local user.
export function isDesktop(): boolean {
  return window.econumoConfig?.APP_MODE === 'desktop'
}

// Off when the server cannot receive Apple Wallet events (the desktop app).
export function isAppleWalletImportEnabled(): boolean {
  return window.econumoConfig?.IMPORT_APPLE_WALLET !== false
}

export function desktopMcpUrl(): string {
  return window.econumoConfig?.DESKTOP_MCP_URL || ''
}

export function desktopExecutable(): string {
  return window.econumoConfig?.DESKTOP_EXECUTABLE || ''
}

export type DesktopChannel = 'direct' | 'mas' | 'msstore'

// The local desktop server stamps its channel; Econumo Cloud serves every
// client alike, so in the desktop window it comes from the marker.
export function desktopChannel(): DesktopChannel {
  const channel = window.econumoConfig?.DESKTOP_CHANNEL
  if (channel === 'direct' || channel === 'mas' || channel === 'msstore') {
    return channel
  }
  return desktopShellInfo()?.channel ?? 'direct'
}

// The Mac App Store and Microsoft Store builds are updated by their store.
export function isStoreBuild(): boolean {
  return desktopChannel() !== 'direct'
}

// ECONUMO_FEEDBACK: on unless the server says otherwise.
export function isFeedbackEnabled(): boolean {
  return window.econumoConfig?.FEEDBACK !== false
}

// Stamped at link time into the builds CI publishes through ship; every other
// build (local runs, demos, self-built binaries) sends no analytics at all.
export function isProductAnalyticsBuild(): boolean {
  return window.econumoConfig?.PRODUCT_ANALYTICS === true
}

// The desktop window shows exactly one server, the one it loaded.
export function isCustomApiAllowed(): boolean {
  if (inDesktopShell()) {
    return false
  }
  const allowCustomApi = window.econumoConfig?.ALLOW_CUSTOM_API
  if (typeof allowCustomApi === 'boolean') {
    return allowCustomApi
  }
  return allowCustomApi === 'true'
}

export function isRegistrationAllowed(): boolean {
  const allowRegistration = window.econumoConfig?.ALLOW_REGISTRATION
  if (allowRegistration === undefined) {
    return true
  }
  if (typeof allowRegistration === 'boolean') {
    return allowRegistration
  }
  return allowRegistration === 'true'
}

export function isPasswordLoginAllowed(): boolean {
  const passwordLogin = window.econumoConfig?.PASSWORD_LOGIN
  if (passwordLogin === undefined) {
    return true
  }
  if (typeof passwordLogin === 'boolean') {
    return passwordLogin
  }
  return passwordLogin === 'true'
}

export function getInstanceId(): string {
  return window.econumoConfig?.INSTANCE_ID || ''
}
