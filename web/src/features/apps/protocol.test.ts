import {
  acceptAppMessage,
  appFrameSrc,
  appSearchParams,
  cleanLauncherText,
  isCanonicalAppOrigin,
  isSafeLogo,
  isShellOrigin,
  isValidAppPath,
  LAUNCHER_RAW_MAX,
  navigateTarget,
  parseAppMessage,
  readAppPath,
  SAVE_MAX_BYTES,
} from './protocol'

// The vectors of TestValidAppPath in internal/model/app_test.go, plus a multibyte path over the byte limit.
const okPaths = ['/', '/embed', '/embed?x=1#y', '/a/b.c/d', '/embed?next=/a/../b', '/a%20b', '/100%25', '/' + 'a'.repeat(199)]
const badPaths = ['', 'x', '//h', '/..', '/a/..', '/../a', '/\\', '/a\tb', '/a‮b', '/%2E%2E', '/a/%2e%2e/b',
  '/a%zz', 'https://h.test/x', '/%00', '/a%E2%80%AEb', '/%252e%252e/x', '/a/%252E%252E', '/' + 'a'.repeat(200),
  '/' + 'é'.repeat(100)]

test.each(okPaths)('valid path %s', (p) => expect(isValidAppPath(p)).toBe(true))
test.each(badPaths)('invalid path %s', (p) => expect(isValidAppPath(p)).toBe(false))

test('isValidAppPath decodes to bytes like Go and refuses what the server refuses', () => {
  expect(isValidAppPath('/%ff')).toBe(false)
  expect(isValidAppPath('/a%FFb')).toBe(false)
  expect(isValidAppPath('/a\u2028b')).toBe(false)
  expect(isValidAppPath('/a%E2%80%A9b')).toBe(false)
  expect(isValidAppPath('/a+b')).toBe(true)
  expect(isValidAppPath('/%')).toBe(false)
  expect(isValidAppPath('/%2')).toBe(false)
  expect(isValidAppPath('/%25zz')).toBe(true)
  expect(isValidAppPath('/%5c')).toBe(false)
  expect(isValidAppPath('/x?%zz')).toBe(true)
})

// The frame paths of TestValidAppFramePath in internal/model/app_test.go.
const reservedPaths = ['/.well-known', '/.well-known/', '/.well-known/x', '/./.well-known/x', '/%2ewell-known/x',
  '/%2e/.well-known/x', '/%252ewell-known/x', '/.well-known%2fx', '/.well-known?x', '//.well-known/x',
  '/%2f.well-known/x', '/%252ewell-known/%25FF', '/.well-known/econumo-reset.html']
const notReservedPaths = ['/well-known', '/a/.well-known', '/a/.well-known/x', '/.well-knownx', '/x?p=/.well-known/x',
  '/100%25', '/.Well-Known/x']

test.each(reservedPaths)('a frame path under /.well-known is refused: %s', (p) => {
  expect(isValidAppPath(p)).toBe(false)
  expect(appFrameSrc('https://app.test', p)).toBeNull()
  expect(parseAppMessage({ econumo: 1, type: 'route', path: p })).toBeNull()
})
test.each(notReservedPaths)('a path beside /.well-known is accepted: %s', (p) => expect(isValidAppPath(p)).toBe(true))

test('readAppPath takes exactly one valid p', () => {
  expect(readAppPath(new URLSearchParams('?p=%2Fx'))).toBe('/x')
  expect(readAppPath(new URLSearchParams('?p=%2F%2Fevil.test'))).toBeNull()
  expect(readAppPath(new URLSearchParams('?p=%2Fa&p=%2Fb'))).toBeNull()
  expect(readAppPath(new URLSearchParams(''))).toBeNull()
})

test('appSearchParams round-trips through readAppPath', () => {
  const params = appSearchParams('/a b?c=1#d')
  expect(params.toString()).toBe('p=%2Fa+b%3Fc%3D1%23d')
  expect(readAppPath(new URLSearchParams(params.toString()))).toBe('/a b?c=1#d')
})

test('appFrameSrc joins a canonical origin and a valid path', () => {
  expect(appFrameSrc('https://app.test', '/embed?x=1')).toBe('https://app.test/embed?x=1')
  expect(appFrameSrc('http://localhost:3000', '/')).toBe('http://localhost:3000/')
})

test.each([
  ['https://app.test/', '/embed'],
  ['http://app.test', '/embed'],
  ['https://u@app.test', '/embed'],
  ['https://app.test', '//evil.test'],
  ['https://app.test', 'embed'],
  ['https://APP.test', '/embed'],
])('appFrameSrc refuses %s %s', (origin, path) => {
  expect(appFrameSrc(origin, path)).toBeNull()
})

test('isCanonicalAppOrigin allows http only on loopback', () => {
  expect(isCanonicalAppOrigin('http://localhost:3000')).toBe(true)
  expect(isCanonicalAppOrigin('http://127.0.0.1')).toBe(true)
  expect(isCanonicalAppOrigin('http://[::1]:8080')).toBe(true)
  expect(isCanonicalAppOrigin('https://app.test:8443')).toBe(true)
  expect(isCanonicalAppOrigin('http://192.168.1.2')).toBe(false)
  expect(isCanonicalAppOrigin('https://app.test:443')).toBe(false)
  expect(isCanonicalAppOrigin('null')).toBe(false)
  expect(isCanonicalAppOrigin('')).toBe(false)
  expect(isCanonicalAppOrigin('ftp://app.test')).toBe(false)
})

test('isCanonicalAppOrigin allows any http origin while the server allows http apps', () => {
  window.econumoConfig = { APPS: true, APPS_USER_INSTALL: true, APPS_ALLOW_HTTP: true, MCP_URL: window.location.origin + '/mcp' }
  try {
    expect(isCanonicalAppOrigin('http://192.168.1.2:8206')).toBe(true)
    expect(isCanonicalAppOrigin('http://notes.lan')).toBe(true)
    expect(isCanonicalAppOrigin('http://notes.lan:80')).toBe(false)
    expect(isCanonicalAppOrigin('ftp://app.test')).toBe(false)
    window.econumoConfig = { APPS: true, APPS_USER_INSTALL: false, APPS_ALLOW_HTTP: true, MCP_URL: window.location.origin + '/mcp' }
    expect(isCanonicalAppOrigin('http://192.168.1.2:8206')).toBe(false)
  } finally {
    window.econumoConfig = {}
  }
})

test('isShellOrigin matches only a listed origin exactly', () => {
  const shell = ['https://econumo.test', 'http://localhost:9000']
  expect(isShellOrigin('https://econumo.test', shell)).toBe(true)
  expect(isShellOrigin('http://localhost:9000', shell)).toBe(true)
  expect(isShellOrigin('https://app.test', shell)).toBe(false)
  expect(isShellOrigin('https://econumo.test', [])).toBe(false)
})

test('accepts the six app types with valid payloads', () => {
  const challenge = 'a'.repeat(43)
  expect(parseAppMessage({ econumo: 1, type: 'ready' })).toEqual({ type: 'ready', paints: false })
  expect(parseAppMessage({ econumo: 1, type: 'ready', paints: true })).toEqual({ type: 'ready', paints: true })
  expect(parseAppMessage({ econumo: 1, type: 'ready', paints: 'yes' })).toEqual({ type: 'ready', paints: false })
  expect(parseAppMessage({ econumo: 1, type: 'painted' })).toEqual({ type: 'painted' })
  expect(parseAppMessage({ econumo: 1, type: 'failed' })).toEqual({ type: 'failed' })
  expect(parseAppMessage({ econumo: 1, type: 'route', path: '/x' })).toEqual({ type: 'route', path: '/x', replace: false })
  expect(parseAppMessage({ econumo: 1, type: 'route', path: '/x', replace: true })).toEqual({ type: 'route', path: '/x', replace: true })
  expect(parseAppMessage({ econumo: 1, type: 'navigate', to: '/budget' })).toEqual({ type: 'navigate', to: '/budget' })
  expect(parseAppMessage({ econumo: 1, type: 'launcher', text: 'Dinner' })).toEqual({ type: 'launcher', text: 'Dinner' })
  expect(parseAppMessage({ econumo: 1, type: 'authorize', codeChallenge: challenge })).toEqual({ type: 'authorize', codeChallenge: challenge })
  expect(parseAppMessage({ econumo: 1, type: 'authorize', codeChallenge: 'A-_z09'.padEnd(43, 'x') }))
    .toEqual({ type: 'authorize', codeChallenge: 'A-_z09'.padEnd(43, 'x') })
})

test('a launcher message carries the cleaned text', () => {
  expect(parseAppMessage({ econumo: 1, type: 'launcher', text: ' a‮b ' })).toEqual({ type: 'launcher', text: 'ab' })
  expect(parseAppMessage({ econumo: 1, type: 'launcher', text: 'x'.repeat(LAUNCHER_RAW_MAX) }))
    .toEqual({ type: 'launcher', text: 'x'.repeat(40) })
})

test.each<[string, unknown]>([
  ['null', null],
  ['a string', 'ready'],
  ['an array', []],
  ['no econumo', { type: 'ready' }],
  ['econumo 2', { econumo: 2, type: 'ready' }],
  ["econumo '1'", { econumo: '1', type: 'ready' }],
  ['econumo true', { econumo: true, type: 'ready' }],
  ['type only under a parsed __proto__ key', JSON.parse('{"econumo":1,"__proto__":{"type":"ready"}}')],
  ['shell type init', { econumo: 1, type: 'init' }],
  ['shell type code', { econumo: 1, type: 'code', codeChallenge: 'a'.repeat(43), code: 'c' }],
  ['shell type theme', { econumo: 1, type: 'theme', theme: 'dark' }],
  ['shell type language', { econumo: 1, type: 'language', language: 'en' }],
  ['unknown title', { econumo: 1, type: 'title', title: 'x' }],
  ['unknown resize', { econumo: 1, type: 'resize', height: 100 }],
  ['unknown focus', { econumo: 1, type: 'focus' }],
  ['unknown api', { econumo: 1, type: 'api', path: '/api/v1/user/get-user' }],
  ['unknown approve', { econumo: 1, type: 'approve' }],
  ['unknown install', { econumo: 1, type: 'install' }],
  ['inherited type name', { econumo: 1, type: 'toString' }],
  ['route path //x', { econumo: 1, type: 'route', path: '//x' }],
  ['route without path', { econumo: 1, type: 'route' }],
  ["route replace 'yes'", { econumo: 1, type: 'route', path: '/x', replace: 'yes' }],
  ['navigate to 5', { econumo: 1, type: 'navigate', to: 5 }],
  ['navigate to /settings', { econumo: 1, type: 'navigate', to: '/settings' }],
  ['navigate to /settings/profile/sessions', { econumo: 1, type: 'navigate', to: '/settings/profile/sessions' }],
  ['navigate to //evil.test', { econumo: 1, type: 'navigate', to: '//evil.test' }],
  ['navigate to /budget?x=1', { econumo: 1, type: 'navigate', to: '/budget?x=1' }],
  ['launcher text 7', { econumo: 1, type: 'launcher', text: 7 }],
  ['launcher text of 1001 chars', { econumo: 1, type: 'launcher', text: 'x'.repeat(LAUNCHER_RAW_MAX + 1) }],
  ['authorize challenge of 42', { econumo: 1, type: 'authorize', codeChallenge: 'a'.repeat(42) }],
  ['authorize challenge of 44', { econumo: 1, type: 'authorize', codeChallenge: 'a'.repeat(44) }],
  ["authorize challenge with '='", { econumo: 1, type: 'authorize', codeChallenge: 'a'.repeat(42) + '=' }],
  ['authorize without challenge', { econumo: 1, type: 'authorize' }],
])('rejects everything else: %s', (_name, data) => {
  expect(parseAppMessage(data)).toBeNull()
})

test('acceptAppMessage needs the expected origin and the same window', () => {
  const frame = {} as MessageEventSource
  const other = {} as MessageEventSource
  const data = { econumo: 1, type: 'ready' }
  const expected = { origin: 'https://app.test', source: frame }
  expect(acceptAppMessage({ data, origin: 'https://app.test', source: frame }, expected)).toEqual({ type: 'ready', paints: false })
  expect(acceptAppMessage({ data, origin: 'https://evil.test', source: frame }, expected)).toBeNull()
  expect(acceptAppMessage({ data, origin: 'https://app.test', source: other }, expected)).toBeNull()
  expect(acceptAppMessage({ data, origin: 'https://app.test', source: null }, { origin: 'https://app.test', source: null })).toBeNull()
  expect(acceptAppMessage({ data: { type: 'ready' }, origin: 'https://app.test', source: frame }, expected)).toBeNull()
  expect(acceptAppMessage({ data, origin: '', source: frame }, { origin: '', source: frame })).toBeNull()
})

test.each(['null', 'https://app.test/', 'https://APP.test', 'http://app.test', 'https://app.test:443', 'app.test'])(
  'acceptAppMessage refuses a non-canonical expected origin %s even when the event matches it',
  (origin) => {
    const frame = {} as MessageEventSource
    expect(acceptAppMessage({ data: { econumo: 1, type: 'ready' }, origin, source: frame }, { origin, source: frame })).toBeNull()
  },
)

test.each(['/', '/budget', '/plan', '/reports', '/inbox', '/account/0190c4c2-7a3b-7c8d-9e0f-123456789abc',
  '/account/0190C4C2-7A3B-7C8D-9E0F-123456789ABC'])('navigateTarget allows %s', (to) => {
  expect(navigateTarget(to)).toBe(to)
})

test.each(['/budget/', '/budget?x=1', '/budget#x', '/login', '/logout', '/register', '/oauth/authorize',
  '/settings', '/settings/profile/sessions', '/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc', '/account/1',
  'https://evil.test/', '//evil.test', 'javascript:alert(1)', '/onboarding', '/BUDGET', '',
  '/account/0190c4c2-7a3b-7c8d-9e0f-123456789abc/', '/account/0190c4c2-7a3b-7c8d-9e0f-123456789abc?x=1'])(
  'navigateTarget refuses %s', (to) => {
    expect(navigateTarget(to)).toBeNull()
  },
)

test('cleanLauncherText removes control and format characters and cuts to 40 code points', () => {
  expect(cleanLauncherText('a\u0000b‮c')).toBe('abc')
  expect(cleanLauncherText('  x  ')).toBe('x')
  expect(cleanLauncherText('😀'.repeat(50))).toBe('😀'.repeat(40))
  expect(cleanLauncherText('a​b\n')).toBe('ab')
  expect(cleanLauncherText('')).toBe('')
})

test('cleanLauncherText leaves no trailing space when the cut ends on one', () => {
  expect(cleanLauncherText('x'.repeat(39) + ' yz')).toBe('x'.repeat(39))
  expect(parseAppMessage({ econumo: 1, type: 'launcher', text: 'x'.repeat(39) + '  y' })).toEqual({ type: 'launcher', text: 'x'.repeat(39) })
})

test('isSafeLogo accepts only base64 png or svg data URLs', () => {
  expect(isSafeLogo('data:image/png;base64,iVBO')).toBe(true)
  expect(isSafeLogo('data:image/svg+xml;base64,PHN2')).toBe(true)
  expect(isSafeLogo('data:image/png;base64,iVBORw==')).toBe(true)
  expect(isSafeLogo('https://app.test/logo.png')).toBe(false)
  expect(isSafeLogo('data:text/html;base64,PGh0')).toBe(false)
  expect(isSafeLogo('data:image/svg+xml,<svg/>')).toBe(false)
  expect(isSafeLogo('javascript:x')).toBe(false)
  expect(isSafeLogo('data:image/png;base64,iVBO\n')).toBe(false)
  expect(isSafeLogo('')).toBe(false)
  const prefix = 'data:image/png;base64,'
  expect(isSafeLogo(prefix + 'A'.repeat(90_000 - prefix.length))).toBe(true)
  expect(isSafeLogo(prefix + 'A'.repeat(90_001 - prefix.length))).toBe(false)
})

test('save carries a string up to 1 MB of UTF-8, or null', () => {
  expect(parseAppMessage({ econumo: 1, type: 'save', data: null })).toEqual({ type: 'save', data: null })
  expect(parseAppMessage({ econumo: 1, type: 'save', data: '' })).toEqual({ type: 'save', data: '' })
  const full = 'x'.repeat(SAVE_MAX_BYTES)
  expect(parseAppMessage({ econumo: 1, type: 'save', data: full })).toEqual({ type: 'save', data: full })
  const multibyte = 'é'.repeat(SAVE_MAX_BYTES / 2)
  expect(parseAppMessage({ econumo: 1, type: 'save', data: multibyte })).toEqual({ type: 'save', data: multibyte })
})

test.each<[string, unknown]>([
  ['over 1 MB', 'x'.repeat(SAVE_MAX_BYTES + 1)],
  ['over 1 MB in UTF-8 bytes', 'é'.repeat(SAVE_MAX_BYTES / 2 + 1)],
  ['a number', 1],
  ['an object', { a: 1 }],
  ['missing', undefined],
])('save with data %s is refused', (_name, data) => {
  const message = data === undefined ? { econumo: 1, type: 'save' } : { econumo: 1, type: 'save', data }
  expect(parseAppMessage(message)).toBeNull()
})
