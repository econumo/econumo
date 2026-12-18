import { TIMED_OUT, withTimeout } from './withTimeout'

export const SIGN_OUT_BUDGET_MS = 10_000

export interface SignOutBudget {
  left(): number
  bounded<T>(p: Promise<T>, capMs: number): Promise<T | undefined>
}

// One elapsed budget from retirement: a step that hangs or fails reads as
// undefined, and the sign-out goes on to the next one. A step cut off keeps
// running; the noNewSession checks inside it protect a session started since.
export function startSignOutBudget(): SignOutBudget {
  const deadline = Date.now() + SIGN_OUT_BUDGET_MS
  const left = () => Math.max(0, deadline - Date.now())
  return {
    left,
    bounded: async <T>(p: Promise<T>, capMs: number) => {
      try {
        const result = await withTimeout(p, Math.min(capMs, left()))
        return result === TIMED_OUT ? undefined : result
      } catch {
        return undefined
      }
    },
  }
}
