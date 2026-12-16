import { useEffect } from 'react'
import { layoutHeight } from './useKeyboardInset'

// Same settle delays as useKeyboardInset: iOS reports a closing keyboard
// before it has finished moving the page, then fires nothing more.
const SETTLE_MS = [100, 300, 600]

// The shell never scrolls the window. iOS still pans it to show a focused
// field above the keyboard, and when that field disappears with the keyboard
// up (an embedded app's frame unmounts on the way home) the pan can outlive
// the keyboard: the whole shell sits shifted up under the status bar with an
// empty band below it. Only reset once no keyboard is up, so the pan that
// sheets rely on while typing is left alone.
export function resetStrayWindowScroll(): void {
  const vv = window.visualViewport
  if (vv && Math.round(vv.height) < layoutHeight()) {
    return
  }
  if (window.scrollX !== 0 || window.scrollY !== 0 || (vv?.offsetTop ?? 0) !== 0) {
    window.scrollTo(0, 0)
  }
}

export function useWindowScrollGuard(pathname: string): void {
  useEffect(() => {
    const timers: ReturnType<typeof setTimeout>[] = []
    const settle = () => {
      timers.forEach(clearTimeout)
      timers.length = 0
      resetStrayWindowScroll()
      SETTLE_MS.forEach((ms) => timers.push(setTimeout(resetStrayWindowScroll, ms)))
    }
    settle()
    const vv = window.visualViewport
    vv?.addEventListener('resize', settle)
    window.addEventListener('pageshow', settle)
    document.addEventListener('visibilitychange', settle)
    return () => {
      timers.forEach(clearTimeout)
      vv?.removeEventListener('resize', settle)
      window.removeEventListener('pageshow', settle)
      document.removeEventListener('visibilitychange', settle)
    }
  }, [pathname])
}
