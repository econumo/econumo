import type { AppPermission } from '@/api/dto/apps'
import { backendHost, isAppsAllowHttpEnabled } from '@/lib/config'

export const APP_PATH_MAX = 200
export const LAUNCHER_TEXT_MAX = 40
// Shown for an app with no logo and no icon; must be in icons/icons.json.
export const APP_FALLBACK_ICON = 'extension'
export const LAUNCHER_RAW_MAX = 1000
export const FRAME_READY_TIMEOUT_MS = 10_000
// However often the frame reloads itself, its first ready is due this long after it was created.
export const FRAME_FIRST_READY_LIMIT_MS = 20_000
// An app that announced `painted` stays hidden after its first init at most this long.
export const FRAME_PAINT_WAIT_MS = 3_000
export const USER_WAIT_MS = 5_000
// The most UTF-8 bytes one app's save may carry.
export const SAVE_MAX_BYTES = 1_048_576
export const CODE_REQUEST_TIMEOUT_MS = 15_000
export const FRAME_SANDBOX = 'allow-scripts allow-same-origin allow-forms allow-popups allow-downloads'

const LOGO_MAX_CHARS = 90_000

export type AppTheme = 'light' | 'dark'

export interface InitPayload {
  issuer: string
  clientId: string
  userId: string
  path: string
  language: string
  theme: AppTheme
  timezone: string
  // What the user granted when the frame started.
  permissions: AppPermission[]
  // Which AI routes the app may call now, so it can hide what would be refused.
  ai: { ask: boolean; decisions: boolean }
  online: boolean
  saved: { data: string; savedAt: string } | null
}

export type ShellMessage =
  | ({ econumo: 1; type: 'init' } & InitPayload)
  | { econumo: 1; type: 'theme'; theme: AppTheme }
  | { econumo: 1; type: 'language'; language: string }
  | { econumo: 1; type: 'route'; path: string }
  | { econumo: 1; type: 'code'; codeChallenge: string; code: string }
  | { econumo: 1; type: 'code'; codeChallenge: string; error: 'not_approved' }
  | { econumo: 1; type: 'code'; codeChallenge: string; error: 'offline' }
  | { econumo: 1; type: 'online'; online: boolean }

export type AppMessage =
  | { type: 'ready'; paints: boolean }
  | { type: 'painted' }
  | { type: 'failed' }
  | { type: 'route'; path: string; replace: boolean }
  | { type: 'navigate'; to: string }
  | { type: 'launcher'; text: string }
  | { type: 'authorize'; codeChallenge: string }
  | { type: 'save'; data: string | null }

// model.HasAppInvisible: control, format, line and paragraph separators, and
// U+FFFD (what is left of invalid UTF-8). model.CleanAppText strips the same
// set without U+FFFD.
const INVISIBLE = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\uFFFD]/u
const INVISIBLE_ALL = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu
const HEX = /^[0-9A-Fa-f]{2}$/
const CODE_CHALLENGE = /^[A-Za-z0-9_-]{43}$/
const SAFE_LOGO = /^data:image\/(png|svg\+xml);base64,[A-Za-z0-9+/]+={0,2}$/
const UUID = '[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}'
const NAVIGATE_ALLOWED = new RegExp(`^(/|/budget|/plan|/reports|/inbox|/account/${UUID})$`)
const LOOPBACK_HOSTS = new Set(['localhost', '127.0.0.1', '[::1]'])

const encoder = new TextEncoder()
const decoder = new TextDecoder('utf-8', { ignoreBOM: true })

// Go's url.PathUnescape decodes to bytes; an invalid UTF-8 sequence reads as
// U+FFFD, which the caller refuses like the server, where decodeURIComponent
// would throw.
function pathUnescape(s: string): string | null {
  const bytes = encoder.encode(s)
  const out = new Uint8Array(bytes.length)
  let n = 0
  for (let i = 0; i < bytes.length; i++) {
    if (bytes[i] !== 0x25) {
      out[n++] = bytes[i]
      continue
    }
    const hex = String.fromCharCode(bytes[i + 1] ?? 0, bytes[i + 2] ?? 0)
    if (!HEX.test(hex)) {
      return null
    }
    out[n++] = parseInt(hex, 16)
    i += 2
  }
  return decoder.decode(out.subarray(0, n))
}

function hasDotDotSegment(p: string): boolean {
  return p.split('/').includes('..')
}

// model.underWellKnown: path.Clean, which, with no ".." segment left, only
// drops empty and "." segments. /.well-known/ holds the manifest and the reset
// page, which a frame must never open.
function underWellKnown(p: string): boolean {
  return p.split('/').filter((seg) => seg !== '' && seg !== '.')[0] === '.well-known'
}

export function isValidAppPath(path: string): boolean {
  if (encoder.encode(path).length > APP_PATH_MAX || !path.startsWith('/') || path.startsWith('//')) {
    return false
  }
  if (path.includes('\\') || INVISIBLE.test(path)) {
    return false
  }
  const cut = path.search(/[?#]/)
  const pathPart = cut >= 0 ? path.slice(0, cut) : path
  const unescaped = pathUnescape(pathPart)
  if (unescaped === null || INVISIBLE.test(unescaped)) {
    return false
  }
  // A server or proxy that decodes once more would turn %252e%252e into "..".
  // Invalid UTF-8 here is no failed decoding, as in Go: it reads as U+FFFD and
  // the path is still checked.
  const twice = pathUnescape(unescaped)
  if (twice !== null && (hasDotDotSegment(twice) || underWellKnown(twice))) {
    return false
  }
  return !hasDotDotSegment(pathPart) && !hasDotDotSegment(unescaped) && !unescaped.includes('\\')
    && !underWellKnown(unescaped)
}

export function readAppPath(search: URLSearchParams): string | null {
  const all = search.getAll('p')
  return all.length === 1 && isValidAppPath(all[0]) ? all[0] : null
}

export function appSearchParams(path: string): URLSearchParams {
  return new URLSearchParams({ p: path })
}

export function isCanonicalAppOrigin(origin: string): boolean {
  let url: URL
  try {
    url = new URL(origin)
  } catch {
    return false
  }
  if (url.origin !== origin) {
    return false
  }
  if (url.protocol === 'https:') {
    return true
  }
  return url.protocol === 'http:' && (LOOPBACK_HOSTS.has(url.hostname) || isAppsAllowHttpEnabled())
}

export function appFrameSrc(origin: string, path: string): string | null {
  if (!isCanonicalAppOrigin(origin) || !isValidAppPath(path)) {
    return null
  }
  const src = origin + path
  try {
    return new URL(src).origin === origin ? src : null
  } catch {
    return null
  }
}

export function originHost(origin: string): string {
  try {
    return new URL(origin).host
  } catch {
    return origin
  }
}

export function isShellOrigin(origin: string, shellOrigins: readonly string[]): boolean {
  return shellOrigins.some((shell) => shell === origin)
}

export function shellOrigins(): string[] {
  const origins = [window.location.origin]
  try {
    origins.push(new URL(backendHost()).origin)
  } catch {
    // an unparsable backend host is no origin an app could share
  }
  return origins
}

function isRecord(data: unknown): data is Record<string, unknown> {
  return typeof data === 'object' && data !== null && !Array.isArray(data)
}

export function parseAppMessage(data: unknown): AppMessage | null {
  if (!isRecord(data) || data.econumo !== 1) {
    return null
  }
  switch (data.type) {
    case 'ready':
      return { type: 'ready', paints: data.paints === true }
    case 'painted':
      return { type: 'painted' }
    case 'failed':
      return { type: 'failed' }
    case 'route': {
      const { path, replace } = data
      if (typeof path !== 'string' || !isValidAppPath(path)) {
        return null
      }
      if (replace !== undefined && typeof replace !== 'boolean') {
        return null
      }
      return { type: 'route', path, replace: replace === true }
    }
    case 'navigate': {
      const to = typeof data.to === 'string' ? navigateTarget(data.to) : null
      return to === null ? null : { type: 'navigate', to }
    }
    case 'launcher': {
      const { text } = data
      if (typeof text !== 'string' || text.length > LAUNCHER_RAW_MAX) {
        return null
      }
      return { type: 'launcher', text: cleanLauncherText(text) }
    }
    case 'authorize': {
      const { codeChallenge } = data
      if (typeof codeChallenge !== 'string' || !CODE_CHALLENGE.test(codeChallenge)) {
        return null
      }
      return { type: 'authorize', codeChallenge }
    }
    case 'save': {
      const { data: saved } = data
      if (saved === null) {
        return { type: 'save', data: null }
      }
      // Every UTF-16 unit takes at least one UTF-8 byte, so a longer string is over without encoding it.
      if (typeof saved !== 'string' || saved.length > SAVE_MAX_BYTES || encoder.encode(saved).length > SAVE_MAX_BYTES) {
        return null
      }
      return { type: 'save', data: saved }
    }
    default:
      return null
  }
}

export function acceptAppMessage(
  event: Pick<MessageEvent, 'data' | 'origin' | 'source'>,
  expected: { origin: string; source: MessageEventSource | null },
): AppMessage | null {
  if (expected.source === null || event.source !== expected.source) {
    return null
  }
  if (!isCanonicalAppOrigin(expected.origin) || event.origin !== expected.origin) {
    return null
  }
  return parseAppMessage(event.data)
}

export function navigateTarget(to: string): string | null {
  return NAVIGATE_ALLOWED.test(to) ? to : null
}

export function cleanLauncherText(raw: string): string {
  return Array.from(raw.replace(INVISIBLE_ALL, '').trim()).slice(0, LAUNCHER_TEXT_MAX).join('').trim()
}

export function isSafeLogo(logo: string): boolean {
  return logo.length <= LOGO_MAX_CHARS && SAFE_LOGO.test(logo)
}
