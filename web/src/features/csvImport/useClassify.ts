import { useEffect, useMemo, useRef, useState } from 'react'
import { v7 as uuidv7 } from 'uuid'
import { classifyRows } from '@/api/imports'
import type { ClassifyRowsResultDto } from '@/api/dto/imports'
import { useAccounts } from '@/features/accounts/queries'
import { useUserData, userAiActive, userAiSuggestFill } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { isAiEnabled } from '@/lib/config'
import { classifyChunks, effectiveAi, mergeClassifications, type Classification, type ClassifyOffered } from './classify'
import type { ParsedFile } from './parse'
import type { ClassifyOverlay, RowFix, WizardAnswers } from './prepare'

// An unknown user (the read still pending, or failed) gets no AI: they may have switched
// Auto-categorize off. New names need the right to add to the account owner's lists.
export function useClassifyOffered(answers: WizardAnswers | null): ClassifyOffered {
  const online = useOnline()
  const offered = useOfferedOnline(answers)
  return useMemo(() => (online ? offered : { ...offered, ai: false }), [online, offered])
}

// what is offered with a connection: a classification asked online keeps its options while offline
function useOfferedOnline(answers: WizardAnswers | null): ClassifyOffered {
  const { data: user } = useUserData()
  const { data: accounts } = useAccounts()
  const account = answers?.account ?? null
  const rules = account?.kind === 'new' || account?.kind === 'existing'
  const ai = rules && isAiEnabled() && user !== undefined && userAiActive(user) && userAiSuggestFill(user)
  let create = account?.kind === 'new'
  if (account?.kind === 'existing' && user !== undefined) {
    const target = accounts?.find((a) => a.id === account.accountId)
    create =
      target !== undefined &&
      (target.owner.id === user.id || target.sharedAccess.some((g) => g.user.id === user.id && g.isAccepted === 1 && g.role === 'admin'))
  }
  return useMemo(() => ({ rules, ai, create }), [rules, ai, create])
}

export interface ClassifyState {
  status: 'idle' | 'loading' | 'done' | 'failed'
  data?: Classification
  /** asks again, as a new run */
  retry: () => void
  offered: ClassifyOffered
  /** what `prepareRows` and the upload apply; undefined when the import offers no classification */
  overlay?: ClassifyOverlay
}

// `file`: a file picked again is a new read, asked anew even with the same rows (the rules may have changed meanwhile)
type Settled = { file: ParsedFile; key: string; attempt: number; status: 'done' | 'failed'; data?: Classification }

/** The rules' and the AI's answers for the file's rows, asked again only when what the server
    reads changes. One run sends its chunks one after another under one runId; a run whose inputs
    changed is stopped and its answers never land. `paused` asks nothing new but keeps an answer
    that still matches the inputs, and lets a run already sent for them finish. */
export function useClassify(
  file: ParsedFile | null,
  answers: WizardAnswers | null,
  fixes: ReadonlyMap<number, RowFix>,
  pausedByCaller = false,
): ClassifyState {
  const offered = useOfferedOnline(answers)
  // offline nothing is asked; the answer already there stays
  const online = useOnline()
  const paused = pausedByCaller || !online
  // what is offered is known once the user and the accounts are read: asking before that would
  // ask once without the AI and again with it
  const userPending = useUserData().isPending
  const accountsPending = useAccounts().isPending
  const waiting = userPending || accountsPending
  const chunks = useMemo(
    () => (file && answers && !waiting ? classifyChunks(file, answers, fixes, offered) : []),
    [file, answers, fixes, offered, waiting],
  )
  const key = useMemo(
    () => (chunks.length === 0 ? '' : JSON.stringify([chunks[0].accountId, chunks[0].options, chunks.flatMap((chunk) => chunk.rows)])),
    [chunks],
  )
  const [attempt, setAttempt] = useState(0)
  const [settled, setSettled] = useState<Settled | null>(null)
  const chunksRef = useRef(chunks)
  chunksRef.current = chunks
  const settledRef = useRef(settled)
  settledRef.current = settled
  const running = useRef<{ file: ParsedFile; key: string; attempt: number; controller: AbortController } | null>(null)

  useEffect(
    () => () => {
      running.current?.controller.abort()
      running.current = null
    },
    [],
  )

  useEffect(() => {
    const matches = (run: { file: ParsedFile; key: string; attempt: number } | null) => run !== null && run.file === file && run.key === key && run.attempt === attempt
    if (running.current && !matches(running.current)) {
      running.current.controller.abort()
      running.current = null
    }
    if (key === '' || file === null || paused) return
    // inputs that went away and came back unchanged (Check left and opened again) keep their answer
    if (matches(settledRef.current) || running.current) return
    const controller = new AbortController()
    const runId = uuidv7()
    running.current = { file, key, attempt, controller }
    const run = async () => {
      const results: ClassifyRowsResultDto[] = []
      try {
        for (const chunk of chunksRef.current) {
          results.push(await classifyRows({ ...chunk, runId }, { signal: controller.signal }))
          if (controller.signal.aborted) return
        }
      } catch {
        if (!controller.signal.aborted) setSettled({ file, key, attempt, status: 'failed' })
        return
      } finally {
        if (running.current?.controller === controller) running.current = null
      }
      setSettled({ file, key, attempt, status: 'done', data: mergeClassifications(results) })
    }
    void run()
  }, [file, key, attempt, paused])

  const retry = useMemo(() => () => setAttempt((n) => n + 1), [])
  const current = settled !== null && settled.file === file && settled.key === key && settled.attempt === attempt ? settled : null
  const status: ClassifyState['status'] =
    waiting && offered.rules && !paused ? 'loading' : key === '' ? 'idle' : (current?.status ?? (paused ? 'idle' : 'loading'))
  const data = key === '' ? undefined : current?.data
  const overlay = useMemo(
    () => (answers && offered.rules ? { ai: effectiveAi(answers, offered), result: data } : undefined),
    [answers, offered, data],
  )
  return { status, data, retry, offered, overlay }
}
