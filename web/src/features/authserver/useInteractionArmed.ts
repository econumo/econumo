import { useEffect, useState } from 'react'

export const ARM_DELAY_MS = 500

// Double-clickjacking guard: a page that opens this one under the user's
// cursor can make the second click of a double-click land on Allow. Allow is
// armed only while this page is visible AND focused, and only after the user
// demonstrably interacts with it (a pointer that actually moves, or a key) or
// after it has stayed visible and focused for ARM_DELAY_MS. The listeners stay
// installed for the component's lifetime: losing focus or visibility disarms
// the button again and cancels the pending timer, so returning to an
// already-open window restarts the wait instead of leaving Allow clickable.
//
// The arming belongs to one identity (what the screen shows): a new identity is
// unarmed in the very render that shows it, and the wait starts over for it.
export function useInteractionArmed(identity = ''): boolean {
  const [armedFor, setArmedFor] = useState<string | null>(null)
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined
    const clearTimer = () => {
      if (timer !== undefined) {
        clearTimeout(timer)
        timer = undefined
      }
    }
    const ready = () => document.visibilityState === 'visible' && document.hasFocus()
    const arm = () => {
      clearTimer()
      setArmedFor(identity)
    }
    const armIfReady = () => {
      if (ready()) arm()
    }
    const disarm = () => {
      clearTimer()
      setArmedFor(null)
    }
    const sync = () => {
      if (ready()) {
        timer ??= setTimeout(() => {
          timer = undefined
          armIfReady()
        }, ARM_DELAY_MS)
      } else {
        disarm()
      }
    }
    // Browsers dispatch motionless pointer events when content appears under a
    // resting cursor; only real movement counts.
    const onPointerMove = (e: PointerEvent) => {
      if (e.movementX !== 0 || e.movementY !== 0) armIfReady()
    }
    sync()
    document.addEventListener('visibilitychange', sync)
    window.addEventListener('focus', sync)
    window.addEventListener('blur', disarm)
    window.addEventListener('pointermove', onPointerMove)
    window.addEventListener('keydown', armIfReady)
    return () => {
      clearTimer()
      // Facts going A -> B -> A must wait again on the return to A.
      setArmedFor(null)
      document.removeEventListener('visibilitychange', sync)
      window.removeEventListener('focus', sync)
      window.removeEventListener('blur', disarm)
      window.removeEventListener('pointermove', onPointerMove)
      window.removeEventListener('keydown', armIfReady)
    }
  }, [identity])
  return armedFor === identity
}
