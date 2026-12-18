import { isAxiosError } from 'axios'
import type { QueryClient } from '@tanstack/react-query'
import * as appsApi from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { appsAvailable } from '@/lib/config'
import { getToken, hasToken } from '@/lib/storage'
import { applyLosses } from './authority'
import { beginListAttempt, bindListProbe, endListAttempt, LIST_ATTEMPT_TIMEOUT_MS, listRecovery, recoveryActive, replayCacheEdits, waitForPermit } from './connectivity'
import { SessionChangedError } from './errors'
import { attachAnswer, installAnswerWatch, markErrorStart, startListRequest, type ListAnswer } from './listAnswer'
import { ensureSessionHash } from './sessionHash'

export const APPS_REFETCH_MS = 60_000

export class ListAttemptTimeoutError extends Error {
  constructor() {
    super('The app list did not answer in time')
  }
}

// The server's own answer carries authority evidence; a proxy in front of a stopped server (a
// gateway status) or anything that is not the app list (a captive portal's page) carries none,
// so the attempt ends as no response and may open the saved data.
const GATEWAY_STATUSES = new Set([502, 503, 504])

export class ListAnswerMalformedError extends Error {
  constructor() {
    super('The app list answer was not an app list')
  }
}

const isString = (v: unknown) => typeof v === 'string'
const isBoolean = (v: unknown) => typeof v === 'boolean'
const isStringList = (v: unknown) => Array.isArray(v) && v.every(isString)

// Every field the authority rule reads, so a partial entry can never read as a revocation.
const AUTHORITY_SHAPE: Record<string, (v: unknown) => boolean> = {
  id: isString,
  origin: isString,
  approval: isString,
  permissions: isStringList,
  granted: isStringList,
  offline: isBoolean,
  isInstalled: isBoolean,
  isApproved: isBoolean,
  isGlobal: isBoolean,
  notForServer: isBoolean,
}

function isAppEntry(app: unknown): boolean {
  if (typeof app !== 'object' || app === null) {
    return false
  }
  const fields = app as Record<string, unknown>
  return Object.entries(AUTHORITY_SHAPE).every(([name, ok]) => ok(fields[name]))
}

function isAppList(raw: unknown): raw is AppDto[] {
  return Array.isArray(raw) && raw.every(isAppEntry)
}

// The app-wide policy retries network errors forever; the list's Retry must be reachable.
export function appsRetry(failureCount: number, err: Error): boolean {
  return !(err instanceof SessionChangedError) && failureCount < 2
}

// The transport has its own abort for the 15 s limit, apart from the query's signal: a fetch
// the query cancels still receives its answer (an answer carries evidence even unapplied).
function sendWithLimit(): Promise<AppDto[]> {
  const controller = new AbortController()
  let timer: ReturnType<typeof setTimeout> | undefined
  const limit = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(() => {
      controller.abort()
      reject(new ListAttemptTimeoutError())
    }, LIST_ATTEMPT_TIMEOUT_MS)
  })
  return Promise.race([appsApi.getAppList({ timeout: LIST_ATTEMPT_TIMEOUT_MS, signal: controller.signal }), limit]).finally(() => clearTimeout(timer))
}

async function request(client: QueryClient): Promise<AppDto[]> {
  const start = startListRequest(client)
  const attempt = beginListAttempt(client, start.tick)
  const session = ensureSessionHash()
  let gotResponse = false
  try {
    const raw: unknown = await sendWithLimit()
    if (!isAppList(raw)) {
      throw new ListAnswerMalformedError()
    }
    gotResponse = true
    const entries = new Map(raw.map((app) => [app.id, Object.freeze({ ...app })]))
    const answer: ListAnswer = { session: null, token: start.token, receivedAt: Date.now(), start, entries, results: null, ownMoves: new Map() }
    // Before anything can cancel or drop this answer: its negative evidence counts even unapplied.
    applyLosses(client, raw, start, answer)
    answer.session = await session
    if (getToken() !== start.token) {
      throw new SessionChangedError()
    }
    // The query function owns the array it returns: its answer is keyed by it.
    const list = replayCacheEdits(client, start.tick, [...raw])
    attachAnswer(list, answer)
    return list
  } catch (err) {
    gotResponse ||= isAxiosError(err) && err.response !== undefined && !GATEWAY_STATUSES.has(err.response.status)
    const failure = getToken() !== start.token && !(err instanceof SessionChangedError) ? new SessionChangedError() : err
    markErrorStart(failure, start.tick)
    throw failure
  } finally {
    endListAttempt(client, attempt, gotResponse)
  }
}

export function fetchAppsForSession(client: QueryClient, ctx?: { readonly signal: AbortSignal }): Promise<AppDto[]> {
  const wait = waitForPermit(client, ctx)
  return wait === null ? request(client) : wait.then(() => request(client))
}

// For a holder with no observer mounted; outside recovery only.
export function probeAppList(client: QueryClient): Promise<void> {
  if (recoveryActive(client)) {
    return Promise.resolve()
  }
  return client.fetchQuery(appListOptions(client)).then(() => undefined, () => undefined)
}

export function appListOptions(client: QueryClient) {
  installAnswerWatch(client)
  listRecovery(client)
  bindListProbe(client, () => probeAppList(client))
  return {
    queryKey: queryKeys.apps,
    queryFn: (ctx: { readonly signal: AbortSignal }) => fetchAppsForSession(client, ctx),
    enabled: appsAvailable() && hasToken(),
    // Constant: TanStack recomputes a function interval only on a query update, so a gate could
    // leave polling off after recovery. A poll during recovery waits for a permit like any dispatch.
    refetchInterval: APPS_REFETCH_MS,
    retry: (failureCount: number, err: Error) => !recoveryActive(client) && appsRetry(failureCount, err),
    // The cache must hold the very array the query function returned, its answer attached.
    structuralSharing: false,
  }
}
