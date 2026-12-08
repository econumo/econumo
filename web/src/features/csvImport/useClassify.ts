import { useEffect, useMemo, useRef, useState } from 'react'
import { v7 as uuidv7 } from 'uuid'
import { classifyRows } from '@/api/imports'
import type { ClassifyRowsResultDto } from '@/api/dto/imports'
import { useAccounts } from '@/features/accounts/queries'
import { useUserData, userAiActive, userAiSuggestFill } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { isAiDecisionsEnabled, isAiEnabled } from '@/lib/config'
import { classifyChunks, effectiveAi, mergeClassifications, splitChunks, type Classification, type ClassifyOffered } from './classify'
import type { ParsedFile } from './parse'
import type { AiChoices, ClassifyOverlay, RowFix, WizardAnswers } from './prepare'

// An unknown user (the read still pending, or failed) gets no AI: they may have switched
// Auto-categorize off. New names need the right to add to the account owner's lists.
export function useClassifyOffered(answers: WizardAnswers | null): ClassifyOffered {
  const online = useOnline()
  const offered = useOfferedOnline(answers)
  return useMemo(() => (online ? offered : { ...offered, ai: false, payees: false }), [online, offered])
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
  // payees are matched by the decision model: without it the AI is not offered for them
  const payees = ai && isAiDecisionsEnabled()
  return useMemo(() => ({ rules, ai, payees, create }), [rules, ai, payees, create])
}

export interface ClassifyState {
  status: 'idle' | 'loading' | 'done' | 'failed'
  /** the answers for the rows as they are now; while rows added or changed are pending, the others' */
  data?: Classification
  /** the run the answers come from: one per file, account and options, until Retry */
  runId?: string
  /** a request sent in several chunks: how many came back of how many */
  progress?: { done: number; total: number }
  /** asks again, as a new run */
  retry: () => void
  offered: ClassifyOffered
  /** what the AI is asked for, as the import offers it; `overlay.ai` is what the answer lets apply */
  asked?: AiChoices
  /** what `prepareRows` and the upload apply; undefined when the import offers no classification */
  overlay?: ClassifyOverlay
}

// `file`: a file picked again is a new read, asked anew even with the same rows (the rules may have changed meanwhile)
type Base = { file: ParsedFile; key: string; attempt: number }
const NO_AI: AiChoices = { categories: false, newCategories: false, payees: false, newPayees: false }
const sameBase = (a: Base | null, b: Base | null): boolean => a !== null && b !== null && a.file === b.file && a.key === b.key && a.attempt === b.attempt
// `inputs`: each answered row's input as sent, by key
type Answered = Base & { runId: string; inputs: ReadonlyMap<string, string>; data: Classification }
type InFlight = Base & { controller: AbortController; sent: ReadonlyMap<string, string>; done: number; total: number }

/** The rules' and the AI's answers for the file's rows, asked only for rows without an answer.
    A run (one runId) lasts while the file, the account and the options stay, until Retry; a row
    added or changed later (a fixed row) is asked alone under the same run and its answer merged,
    the other rows keeping theirs. Chunks go one after another; a request whose rows changed or
    whose run ended is stopped and its answers never land. `paused` asks nothing new but keeps
    the answers that still match the rows, and lets a request already sent finish. */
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
  const baseKey = chunks.length === 0 ? '' : JSON.stringify([chunks[0].accountId, chunks[0].options])
  const rows = useMemo(() => chunks.flatMap((chunk) => chunk.rows), [chunks])
  const inputs = useMemo(() => new Map(rows.map((row) => [row.key, JSON.stringify(row)])), [rows])
  const [attempt, setAttempt] = useState(0)
  const base = useMemo<Base | null>(() => (file && baseKey !== '' ? { file, key: baseKey, attempt } : null), [file, baseKey, attempt])
  const [answered, setAnswered] = useState<Answered | null>(null)
  const [failure, setFailure] = useState<(Base & { delta: string }) | null>(null)
  const [inFlight, setInFlight] = useState<InFlight | null>(null)
  const ans = sameBase(answered, base) ? answered : null
  const pending = useMemo(() => rows.filter((row) => ans?.inputs.get(row.key) !== inputs.get(row.key)), [rows, inputs, ans])
  const delta = useMemo(() => JSON.stringify(pending), [pending])
  const latest = useRef({ base, pending, inputs, chunks, delta, failure, paused })
  latest.current = { base, pending, inputs, chunks, delta, failure, paused }
  const running = useRef<InFlight | null>(null)
  const runIdOf = useRef<(Base & { runId: string }) | null>(null)

  useEffect(
    () => () => {
      running.current?.controller.abort()
      running.current = null
    },
    [],
  )

  useEffect(() => {
    const now = latest.current
    const run = running.current
    // a request for another run, or for rows that changed since, is stale
    if (run && (!sameBase(run, now.base) || [...run.sent].some(([key, input]) => now.inputs.get(key) !== input))) {
      run.controller.abort()
      running.current = null
      setInFlight(null)
    }
    const target = now.base
    if (target === null || paused || now.pending.length === 0 || running.current) return
    if (sameBase(now.failure, target) && now.failure?.delta === now.delta) return
    const runId = sameBase(runIdOf.current, target) && runIdOf.current ? runIdOf.current.runId : uuidv7()
    runIdOf.current = { ...target, runId }
    const sent = new Map(now.pending.map((row) => [row.key, now.inputs.get(row.key) ?? '']))
    const requests = splitChunks({ accountId: now.chunks[0].accountId, runId, options: now.chunks[0].options }, now.pending)
    const controller = new AbortController()
    const flight: InFlight = { ...target, controller, sent, done: 0, total: requests.length }
    running.current = flight
    setInFlight(flight)
    const go = async () => {
      const results: ClassifyRowsResultDto[] = []
      // the rows of the requests that came back, as sent
      const landed = new Map<string, string>()
      try {
        for (const request of requests) {
          // Check left or the connection lost: the chunks still queued wait for the next run; what came back stays
          if (latest.current.paused) break
          const result = await classifyRows(request, { signal: controller.signal })
          if (controller.signal.aborted) return
          results.push(result)
          for (const row of request.rows) landed.set(row.key, sent.get(row.key) ?? '')
          setInFlight((cur) => (cur?.controller === controller ? { ...cur, done: results.length } : cur))
        }
      } catch {
        if (controller.signal.aborted) return
        // a request lost to going offline is no failure: it is asked again once back online. Otherwise
        // the run is failed for the rows still unanswered, as they are now (a row fixed meanwhile must
        // not leave Check waiting for a run that ended); the chunks that came back keep their answers
        if (!latest.current.paused) {
          const now = latest.current
          const rest = now.pending.filter((row) => landed.get(row.key) !== now.inputs.get(row.key))
          setFailure({ ...target, delta: JSON.stringify(rest) })
        }
      } finally {
        if (running.current?.controller === controller) running.current = null
        setInFlight((cur) => (cur?.controller === controller ? null : cur))
      }
      if (results.length === 0) return
      setAnswered((prev) => {
        const earlier = sameBase(prev, target) ? prev : null
        // every row asked again: the notices are this answer's alone, not added to the earlier ones
        const fresh = earlier !== null && [...earlier.inputs.keys()].every((key) => landed.has(key))
        return { ...target, runId, inputs: new Map([...(earlier?.inputs ?? []), ...landed]), data: mergeClassifications(results, earlier?.data, fresh) }
      })
    }
    void go()
  }, [base, delta, paused, failure])

  // a run failed partway asks again only for its unanswered rows, under the same run; otherwise Retry is a new run
  const partial = failure !== null && sameBase(failure, base) && failure.delta === delta && ans !== null
  const retry = useMemo(() => (partial ? () => setFailure(null) : () => setAttempt((n) => n + 1)), [partial])
  const data = useMemo(() => {
    if (!ans) return undefined
    const byKey = new Map([...ans.data.byKey].filter(([key]) => inputs.has(key) && ans.inputs.get(key) === inputs.get(key)))
    if (byKey.size === 0) return undefined
    return byKey.size === ans.data.byKey.size ? ans.data : { ...ans.data, byKey }
  }, [ans, inputs])
  const flying = inFlight !== null && sameBase(inFlight, base) ? inFlight : null
  let status: ClassifyState['status']
  if (waiting && offered.rules && !paused) status = 'loading'
  else if (base === null) status = 'idle'
  else if (pending.length === 0) status = 'done'
  else if (sameBase(failure, base) && failure?.delta === delta) status = 'failed'
  else if (flying) status = 'loading'
  else status = paused ? 'idle' : 'loading'
  const progress = flying && flying.total > 1 ? { done: flying.done, total: flying.total } : undefined
  // offline with no answer nothing is asked: the AI is not in play
  const askable = useMemo(() => (online || data ? offered : { ...offered, ai: false, payees: false }), [online, data, offered])
  const asked = useMemo(() => (answers && offered.rules ? effectiveAi(answers, askable) : undefined), [answers, offered.rules, askable])
  // the server not using the AI for the account (aiSkipped "off"): rules only, and a payee column is read as names again
  const off = data?.aiSkipped === 'off'
  const overlay = useMemo(() => (asked ? { ai: off ? NO_AI : asked, result: data } : undefined), [asked, off, data])
  return { status, data, runId: ans?.runId, progress, retry, offered, asked, overlay }
}
