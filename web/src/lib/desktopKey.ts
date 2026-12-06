import { isDesktop } from './config'

const STORAGE_KEY = 'econumo.desktopKey'
const HASH_PARAM = 'desktop-key'

// The desktop shell hands the key over in the URL fragment so it never reaches
// the server's access logs or a Referer header; sessionStorage keeps it for
// this window only.
export function captureDesktopKey(): void {
  const params = new URLSearchParams(location.hash.replace(/^#/, ''))
  const key = params.get(HASH_PARAM)
  if (key === null) {
    return
  }
  if (key !== '') {
    sessionStorage.setItem(STORAGE_KEY, key)
  }
  params.delete(HASH_PARAM)
  const rest = params.toString()
  const hash = rest ? `#${rest}` : ''
  history.replaceState(history.state, '', `${location.pathname}${location.search}${hash}`)
}

export function desktopKey(): string | null {
  return sessionStorage.getItem(STORAGE_KEY)
}

export function hasDesktopProfiles(): boolean {
  return isDesktop() && desktopKey() !== null
}
