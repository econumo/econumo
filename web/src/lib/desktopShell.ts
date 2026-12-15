import type { DesktopChannel } from './config'

const MARKER = /EconumoDesktop\/(\S+) \((direct|mas|msstore)\)/

export interface DesktopShellInfo {
  version: string
  channel: DesktopChannel
}

// The desktop app's window appends EconumoDesktop/<version> (<channel>) to its web view's user
// agent; a page loaded anywhere else (a browser, the installed PWA) has no marker.
export function desktopShellInfo(ua: string = navigator.userAgent): DesktopShellInfo | null {
  const match = MARKER.exec(ua)
  return match ? { version: match[1], channel: match[2] as DesktopChannel } : null
}

// Inside the desktop window, whichever location it shows. isDesktop() is narrower: the local
// desktop server only.
export function inDesktopShell(): boolean {
  return desktopShellInfo() !== null
}
