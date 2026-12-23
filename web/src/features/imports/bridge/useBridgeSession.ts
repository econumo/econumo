import { useCallback, useEffect, useRef, useState } from 'react'
import { startBridgeConnection } from '@/api/imports'
import type { BridgeErrorCode, BridgeQuestionDto, CallBridgeResultDto, EBridgeProvider } from '@/api/dto/imports'
import { apiErrorMessage } from '@/lib/apiError'
import { runSession, type BridgeAnswers } from './runSession'

export interface BridgeJob {
  provider: EBridgeProvider
  /** what the user picked or connected, the dialog's title */
  name: string
  /** the connected source; left out to connect a new one */
  source?: { sourceId: string; connectionId: string }
  /** left out to sign in: accounts only */
  period?: { startDate: string; endDate: string }
  /** `closed`: they arrived after the user closed the dialog or left the page */
  onAccounts: (answer: CallBridgeResultDto, sourceId: string, connectionId: string, closed: boolean) => void
  /** the bridge ended with an error, or a request failed */
  onFailed?: () => void
}

export type BridgeView = { name: string } & (
  | { kind: 'working' }
  | { kind: 'ask'; question: BridgeQuestionDto; answer: (answers: BridgeAnswers) => void }
  | { kind: 'wait'; question: BridgeQuestionDto }
  | { kind: 'error'; error: BridgeErrorCode; retry?: () => void }
  | { kind: 'failed'; message: string; retry: () => void }
)

/** Runs one sign-in or sync at a time for a page and says what its dialog shows. */
export function useBridgeSession() {
  const [view, setView] = useState<BridgeView | null>(null)
  const [running, setRunning] = useState(false)
  const current = useRef<AbortController | null>(null)

  const stop = useCallback(() => {
    current.current?.abort()
    current.current = null
    setRunning(false)
    setView(null)
  }, [])
  useEffect(() => () => current.current?.abort(), [])

  const start = useCallback(async function start(job: BridgeJob): Promise<void> {
    if (current.current) {
      return
    }
    const control = new AbortController()
    current.current = control
    const { signal } = control
    const show = (next: BridgeView | null) => {
      if (!signal.aborted) {
        setView(next)
      }
    }
    const { name } = job
    // a sync usually asks nothing: its dialog opens only for a question
    const working = () => show(job.period ? null : { kind: 'working', name })
    const again = (next: BridgeJob) => () => void start(next)
    setRunning(true)
    working()
    let ended = () => {}
    try {
      const opened = job.source ? { ...job.source, answerKey: undefined } : await startBridgeConnection(job.provider)
      if (signal.aborted) {
        return
      }
      const { sourceId, connectionId, answerKey } = opened
      const result = await runSession(
        { sourceId, connectionId, answerKey, provider: job.provider, interactive: true, period: job.period },
        {
          signal,
          onAsk: (question) => new Promise((resolve) => {
            show({
              kind: 'ask', name, question,
              answer: (answers) => {
                working()
                resolve(answers)
              },
            })
          }),
          onWait: (question) => show({ kind: 'wait', name, question }),
        },
      )
      if (signal.aborted) {
        // the accounts of a closed dialog still arrived and were imported
        if (result.kind === 'accounts') {
          job.onAccounts(result.answer, sourceId, connectionId, true)
        }
        return
      }
      if (result.kind === 'accounts') {
        show(null)
        ended = () => job.onAccounts(result.answer, sourceId, connectionId, false)
      } else if (result.kind === 'error') {
        const signIn = result.error === 'sign_in_again'
        show({
          kind: 'error', name, error: result.error,
          retry: result.error === 'unsupported' ? undefined : again(signIn ? { ...job, period: undefined } : job),
        })
        ended = () => job.onFailed?.()
      } else {
        show(null)
      }
    } catch (err) {
      show({ kind: 'failed', name, message: apiErrorMessage(err), retry: again(job) })
      ended = () => job.onFailed?.()
    } finally {
      if (current.current === control) {
        current.current = null
        setRunning(false)
      }
    }
    ended()
  }, [])

  return { view, running, start, stop }
}
