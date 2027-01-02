import { useCallback, useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { startBridgeConnection } from '@/api/imports'
import type { BridgeErrorCode, BridgeQuestionDto, CallBridgeResultDto, EBridgeProvider, ImportCredentialKeyDto, ImportSourceDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { apiErrorMessage } from '@/lib/apiError'
import { readDeviceKey } from './deviceKey'
import { runSession, type BridgeAnswers, type BridgeResult } from './runSession'
import { sessionMarks } from './sessionMarks'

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
  | { kind: 'passphrase'; wrapped: ImportCredentialKeyDto | null; stale: boolean; done: (replaced: boolean) => void }
  | { kind: 'ask'; question: BridgeQuestionDto; answer: (answers: BridgeAnswers) => void }
  | { kind: 'wait'; question: BridgeQuestionDto }
  | { kind: 'error'; error: BridgeErrorCode; retry?: () => void }
  | { kind: 'failed'; message: string; retry: () => void }
)

/** Runs one sign-in or sync at a time for a page and says what its dialog shows. */
export function useBridgeSession() {
  const queryClient = useQueryClient()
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

  const start = useCallback(async function start(first: BridgeJob): Promise<void> {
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
    let job = first
    const { name, provider } = job
    // a sync usually asks nothing: its dialog opens only for a question
    const working = () => show(job.period ? null : { kind: 'working', name })
    const again = (next: BridgeJob) => () => void start(next)

    const unlocked = async (): Promise<ImportCredentialKeyDto> => {
      for (;;) {
        const device = await readDeviceKey(queryClient)
        if ('key' in device) {
          return device.key
        }
        const replaced = await new Promise<boolean>((resolve) => {
          show({ kind: 'passphrase', name, wrapped: device.ask, stale: device.stale, done: resolve })
        })
        if (replaced) {
          job = { ...job, period: undefined } // the connection ended with the old passphrase
        }
        working()
      }
    }
    const walk = async (key: ImportCredentialKeyDto, sourceId: string | undefined, resumed: boolean): Promise<BridgeResult> => {
      const opened = job.period && job.source ? { ...job.source, answerKey: undefined } : await startBridgeConnection(provider, sourceId)
      if (signal.aborted) {
        return { kind: 'cancelled' }
      }
      const { connectionId, answerKey } = opened
      job = { ...job, source: { sourceId: opened.sourceId, connectionId } }
      return runSession(
        { sourceId: opened.sourceId, connectionId, answerKey, provider, key, interactive: true, period: job.period, skipIfBusy: resumed },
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
    }

    setRunning(true)
    working()
    let ended = () => {}
    try {
      let result: BridgeResult
      do {
        const key = await unlocked()
        if (signal.aborted) {
          return
        }
        const known = queryClient.getQueryData<ImportSourceDto[]>(queryKeys.importSources)?.map((s) => s.id) ?? []
        const resumed = job.source ? null : sessionMarks.unfinished(provider, known)
        result = await walk(key, job.source?.sourceId ?? resumed ?? undefined, resumed !== null)
        if (result.kind === 'busy') {
          // another tab is still signing in there: this is one more login
          result = await walk(key, undefined, false)
        }
      } while (result.kind === 'locked')
      if (signal.aborted) {
        // the accounts of a closed dialog still arrived and were imported
        if (result.kind === 'accounts' && job.source) {
          job.onAccounts(result.answer, job.source.sourceId, job.source.connectionId, true)
        }
        return
      }
      if (result.kind === 'accounts' && job.source) {
        show(null)
        const { answer } = result
        const { sourceId, connectionId } = job.source
        ended = () => job.onAccounts(answer, sourceId, connectionId, false)
      } else if (result.kind === 'error' || result.kind === 'ended') {
        const error = result.kind === 'ended' ? 'sign_in_again' : result.error
        show({
          kind: 'error', name, error,
          retry: error === 'unsupported' ? undefined : again(error === 'sign_in_again' ? { ...job, period: undefined } : job),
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
  }, [queryClient])

  return { view, running, start, stop }
}
