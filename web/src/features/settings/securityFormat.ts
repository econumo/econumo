// Presentation helpers for the Security pages (sessions / personal tokens).

import { parseUtcDateTime } from '@/lib/datetime'

export { parseUtcDateTime }

// relativeTime renders "just now" / "5 minutes ago" / "3 days ago" for the
// sessions list. Server touch-throttling makes sub-minute precision noise, so
// anything under a minute is the caller-supplied justNow text (catalogue-translated).
export function relativeTime(
  utcDatetime: string,
  { lang = 'en', justNow = 'just now', now = new Date() }: { lang?: string; justNow?: string; now?: Date } = {},
): string {
  const then = parseUtcDateTime(utcDatetime)
  const seconds = Math.max(0, Math.floor((now.getTime() - then.getTime()) / 1000))
  if (seconds < 60) {
    return justNow
  }
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'always' })
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) {
    return rtf.format(-minutes, 'minute')
  }
  const hours = Math.floor(minutes / 60)
  if (hours < 24) {
    return rtf.format(-hours, 'hour')
  }
  return rtf.format(-Math.floor(hours / 24), 'day')
}

// describeUserAgent reduces a raw User-Agent to "Browser on OS" with a
// best-effort regex — no parsing dependency; unknown agents show truncated raw.
export function describeUserAgent(ua: string): string {
  if (!ua.trim()) {
    return ''
  }
  let browser = ''
  if (/edg(e|a|ios)?\//i.test(ua)) {
    browser = 'Edge'
  } else if (/opr\/|opera/i.test(ua)) {
    browser = 'Opera'
  } else if (/firefox|fxios/i.test(ua)) {
    browser = 'Firefox'
  } else if (/chrome|crios/i.test(ua)) {
    browser = 'Chrome'
  } else if (/safari/i.test(ua)) {
    browser = 'Safari'
  }
  let os = ''
  if (/windows/i.test(ua)) {
    os = 'Windows'
  } else if (/iphone|ipad|ios/i.test(ua)) {
    os = 'iOS'
  } else if (/android/i.test(ua)) {
    os = 'Android'
  } else if (/mac os|macintosh/i.test(ua)) {
    os = 'macOS'
  } else if (/linux/i.test(ua)) {
    os = 'Linux'
  }
  if (browser && os) {
    return `${browser} on ${os}`
  }
  if (browser || os) {
    return browser || os
  }
  return ua.length > 48 ? `${ua.slice(0, 48)}…` : ua
}
