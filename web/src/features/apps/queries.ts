import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient, type MutateOptions, type QueryClient, type UseMutationResult } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as appsApi from '@/api/apps'
import * as notificationApi from '@/api/notification'
import type { AppDto, AppNotificationSettingsDto, AppRemovalDto, AppPermission, AppPreviewDto, ApproveAppDto, InstallAppDto, SetAppPermissionsDto } from '@/api/dto/apps'
import type { AppNotificationDto, AppNotificationListDto } from '@/api/dto/notification'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { connectedAppsKey } from '@/features/authserver/queries'
import { isOnboardingCompleted, useUserData } from '@/features/user/queries'
import { toastWriteError } from '@/lib/apiError'
import { useOnline } from '@/hooks/useOnline'
import { appsAvailable } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getToken, hasToken } from '@/lib/storage'
import { useAnsweredQuery, type AnsweredQueryResult } from './answers'
import { analyticsAppId, appGranted, appOffline, appPermissions } from './appFields'
import { appListOptions, appsRetry, APPS_REFETCH_MS } from './appListQuery'
import { bounded, boundedInvalidate, OFFLINE_LIST_WAIT_MS, recordCacheEdit, refetchAppsAndAccounts, requestAppsRefetch, requestFreshAnswer } from './connectivity'
import { applyMutationAnswer, applyRemoval, mutationContext, rememberAppContext, takeAppContext } from './authority'
import { authorityTick, moveAllRepairKeys, moveRepair } from './appKeys'
import { deleteAppRows } from './savedStore'
import { carryStamp } from './listAnswer'
import { oweReset, runOwedReset, type ResetResult } from './codeReset'
import { SessionChangedError } from './errors'
import { clearLauncherOverride } from './launcherStore'
import { isShellOrigin, shellOrigins } from './protocol'
import { currentSession, isSameSession, type AppSession } from './session'

export { currentSession, endAppsSession, isSameSession, type AppSession } from './session'
export { appApproval, appGranted, appOffline, appPermissions } from './appFields'
export { appListOptions, appsRetry, APPS_REFETCH_MS, fetchAppsForSession } from './appListQuery'

async function fetchForSession<T>(fetch: () => Promise<T>): Promise<T> {
  const token = getToken()
  try {
    const data = await fetch()
    if (getToken() !== token) {
      throw new SessionChangedError()
    }
    return data
  } catch (err) {
    if (getToken() !== token) {
      throw err instanceof SessionChangedError ? err : new SessionChangedError()
    }
    throw err
  }
}

export function useAppList(enabled = true): AnsweredQueryResult<AppDto[]> {
  const client = useQueryClient()
  const options = appListOptions(client)
  return useAnsweredQuery(useQuery({ ...options, enabled: options.enabled && enabled }), queryKeys.apps)
}

/**
 * Whether a default that depends on the app list (which folder holds only apps) may be used: once
 * the list answered or failed for the first time, or the wait for it ran out. Nothing is waited
 * for offline or where no list is asked for.
 */
export function useAppListReady(query: Pick<AnsweredQueryResult<AppDto[]>, 'data' | 'failureCount' | 'errorUpdateCount'>, wanted = true): boolean {
  const online = useOnline()
  // failureCount starts again with each poll; errorUpdateCount keeps that a whole request failed before
  const failed = query.failureCount > 0 || query.errorUpdateCount > 0
  const waiting = wanted && online && appsAvailable() && hasToken() && query.data === undefined && !failed
  const [gaveUp, setGaveUp] = useState(false)
  useEffect(() => {
    if (!waiting) {
      return
    }
    const timer = setTimeout(() => setGaveUp(true), OFFLINE_LIST_WAIT_MS)
    return () => {
      clearTimeout(timer)
      setGaveUp(false)
    }
  }, [waiting])
  return !waiting || gaveUp
}

// The server translates app names by the request's Accept-Language, which follows the device's
// language at once, so this need not wait for the language to reach the account. A request
// already on the wire asked in the old language: requestFreshAnswer sends one more after it.
export function useRefreshAppLanguage(): () => void {
  const client = useQueryClient()
  return () => {
    if (appsAvailable() && hasToken()) {
      // Binds the list's probe: on a phone no list is mounted next to Settings.
      appListOptions(client)
      requestFreshAnswer(client, authorityTick())
    }
  }
}

// `freshAfter`: the mount tick of a view that needs a list requested after it; joining a
// request started earlier (the sidebar's poll) asks for one trailing fetch.
export function useApp(appId: Id | undefined, opts?: { freshAfter?: number }): { query: AnsweredQueryResult<AppDto[]>; app: AppDto | undefined } {
  const client = useQueryClient()
  const freshAfter = opts?.freshAfter
  const query = useAnsweredQuery(useQuery({ ...appListOptions(client), refetchOnMount: freshAfter === undefined }), queryKeys.apps)
  const enabled = appsAvailable() && hasToken()
  useEffect(() => {
    if (freshAfter !== undefined && enabled) {
      requestFreshAnswer(client, freshAfter)
    }
  }, [client, freshAfter, enabled])
  const app = appId === undefined ? undefined : query.data?.find((a) => a.id === appId)
  return { query, app }
}

// On a phone the launcher list is `/`, except while getting started takes its
// place there; then it is `/?menu=1`, as in ApplicationLayout.
export function useLauncherListPath(): string {
  const { data: user } = useUserData()
  return user !== undefined && !isOnboardingCompleted(user) ? `${RouterPage.HOME}?menu=1` : RouterPage.HOME
}

// A list restored from a snapshot an earlier build wrote lacks these fields.
// The switches it feeds stay disabled until a live answer replaces it.
export function appNotificationSettings(app: AppDto): AppNotificationSettingsDto {
  const settings: Partial<AppNotificationSettingsDto> | undefined = (app as Partial<AppDto>).notificationSettings
  return { send: settings?.send ?? true, dot: settings?.dot ?? true, status: settings?.status ?? true }
}

export function appHasNotifications(app: AppDto): boolean {
  return (app as Partial<AppDto>).hasNotifications === true
}

// An app at Econumo's own origin has no code of its own to reset, and the
// reset would be refused there: nothing is offered or owed for it.
export function appCodeResettable(app: AppDto): boolean {
  return appOffline(app) && !isShellOrigin(app.origin, shellOrigins())
}

/** Owes a reset of the origin's cached code and runs it at once. */
export function resetAppCode(origin: string): Promise<ResetResult> {
  oweReset(origin)
  return runOwedReset(origin)
}

/** Owes a reset for each listed app that keeps its code in the browser; each runs on that app's next open. */
export function oweResetOfListedApps(queryClient: QueryClient): void {
  for (const app of queryClient.getQueryData<AppDto[]>(queryKeys.apps) ?? []) {
    if (appCodeResettable(app)) {
      oweReset(app.origin)
    }
  }
}

export interface AppResetOutcome {
  code: ResetResult
  rows: boolean
}

// A deletion that did not commit leaves the rows in place: moving the repair key makes them
// unusable instead, and ends saving in every tab, but only for the session that asked.
function rowsGoneOrRepaired(appId: string | null, token: string | null): Promise<boolean> {
  return deleteAppRows(appId, token).catch(() => false).then((deleted) => {
    if (!deleted && token !== null && getToken() === token) {
      if (appId === null) {
        moveAllRepairKeys()
      } else {
        moveRepair(appId)
      }
    }
    return deleted
  })
}

/**
 * Reset app (level 3): owes one code reset of the origin and deletes the app's saved rows
 * alongside; settles once both did. The keys stay, so frames in other tabs keep working.
 */
export async function resetAppAndRows(app: Pick<AppDto, 'id' | 'origin'>): Promise<AppResetOutcome> {
  const token = getToken()
  oweReset(app.origin)
  const [code, rows] = await Promise.all([runOwedReset(app.origin), rowsGoneOrRepaired(app.id, token)])
  return { code, rows }
}

/** What the settings popup reports: done only when the rows went too. */
export function resetAppReported(outcome: AppResetOutcome): ResetResult {
  return outcome.rows ? outcome.code : 'failed'
}

/** Clear the cache and reload (level 4): every app's saved rows, listed or not. */
export function deleteAllSavedRows(): Promise<boolean> {
  return rowsGoneOrRepaired(null, getToken())
}

export interface ResetApp {
  reset(app: AppDto): void
  pending: boolean
  failed: boolean
}

// Reset app in the settings popup. `run` is the app page's reset, which takes
// the running frame away first; without it (Settings > Apps) the reset runs
// here. The result is reported once per accepted click, also after the popup
// closed. A failure then is toasted only here: over the app the host's notice
// shows it, or the reset stays owed for the app's next open.
export function useResetApp(run?: () => Promise<ResetResult>): ResetApp {
  const { t } = useTranslation()
  const [pending, setPending] = useState(false)
  const [failed, setFailed] = useState(false)
  const running = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  const reset = (app: AppDto) => {
    if (running.current) {
      return
    }
    running.current = true
    setPending(true)
    setFailed(false)
    const started = currentSession()
    trackEvent(METRICS.APP_RESET, { app: analyticsAppId(app.origin), source: 'settings' })
    let result: Promise<ResetResult>
    try {
      result = (run ? run() : resetAppAndRows(app).then(resetAppReported)).catch((): ResetResult => 'failed')
    } catch {
      result = Promise.resolve('failed')
    }
    void result.then((outcome) => {
      running.current = false
      if (mounted.current) {
        setPending(false)
        setFailed(outcome === 'failed')
      }
      if (!isSameSession(started)) {
        return
      }
      if (outcome === 'done') {
        toast.success(t('apps.app.resetDone'))
      } else if (!mounted.current && !run) {
        toast.error(t('apps.frame.resetFailed'))
      }
    })
  }

  return { reset, pending, failed }
}

export const NO_APP_NOTIFICATIONS: AppNotificationListDto = { items: [], apps: {} }

// A 404 is a server without the route: it has no notices to list.
async function getAppNotificationListOrEmpty(): Promise<AppNotificationListDto> {
  try {
    return await notificationApi.getAppNotificationList()
  } catch (err) {
    if (isAxiosError(err) && err.response?.status === 404) {
      return NO_APP_NOTIFICATIONS
    }
    throw err
  }
}

export function useAppNotificationList(): AnsweredQueryResult<AppNotificationListDto> {
  const result = useQuery({
    queryKey: queryKeys.appNotifications,
    queryFn: () => fetchForSession(getAppNotificationListOrEmpty),
    enabled: appsAvailable() && hasToken(),
    refetchInterval: APPS_REFETCH_MS,
    refetchOnMount: 'always',
    refetchOnWindowFocus: true,
    refetchOnReconnect: true,
    retry: appsRetry,
  })
  return useAnsweredQuery(result, queryKeys.appNotifications)
}

// Data shown from memory (a list fetched before the phone went offline, kept
// after its refetch failed, or edited in the cache since) may name notices
// since withdrawn.
export function isUsableNow(query: Pick<AnsweredQueryResult<unknown>, 'status' | 'isAnsweredAfterMount'>, online: boolean): boolean {
  return online && query.isAnsweredAfterMount && query.status === 'success'
}

export type AppMutationResult<TData, TVariables> = UseMutationResult<TData, unknown, TVariables, AppSession>

function forSession<TData, TVariables>(
  opts: MutateOptions<TData, unknown, TVariables, AppSession> | undefined,
): MutateOptions<TData, unknown, TVariables, AppSession> | undefined {
  if (opts === undefined) {
    return undefined
  }
  const { onSuccess, onError, onSettled } = opts
  return {
    onSuccess: onSuccess && ((data, variables, started, context) => {
      if (isSameSession(started)) {
        onSuccess(data, variables, started, context)
      }
    }),
    onError: onError && ((error, variables, started, context) => {
      if (isSameSession(started)) {
        onError(error, variables, started, context)
      }
    }),
    onSettled: onSettled && ((data, error, variables, started, context) => {
      if (isSameSession(started)) {
        onSettled(data, error, variables, started, context)
      }
    }),
  }
}

function guardedArgs<TArgs>(args: TArgs): TArgs {
  const [variables, opts] = args as [unknown, MutateOptions<unknown, unknown, unknown, AppSession> | undefined]
  return [variables, forSession(opts)] as TArgs
}

// The context is taken right before the request, so the answer is compared with what this tab
// held when it was asked, and kept on the very object the request returned.
async function withEntryContext(appIds: string[] | 'all', request: () => Promise<AppDto>): Promise<AppDto> {
  const ctx = mutationContext(appIds)
  const entry = await request()
  rememberAppContext(entry, ctx)
  return entry
}

// Every app write goes through here. Its answer can land after a sign-out and
// another sign-in, and the callbacks (the hook's and the page's alike) must not
// act for the session that took over: no cache write, launcher change,
// analytics event, toast or navigation then.
// `authority`: 'entry' answers an AppDto whose grant this tab applies before the callbacks
// (each such onSuccess refetches the list after it); 'removal' applies its evidence inside the
// request wrapper; 'none' says nothing about authority.
function useAppMutation<TData, TVariables>(options: {
  meta: { handlesOwnErrors?: boolean; skipInvalidate: true }
  authority: 'entry' | 'removal' | 'none'
  mutationFn: (variables: TVariables) => Promise<TData>
  onSuccess?: (data: TData, variables: TVariables) => unknown
  onError?: (error: unknown) => void
}): AppMutationResult<TData, TVariables> {
  const { onSuccess, onError, authority } = options
  const queryClient = useQueryClient()
  const result = useMutation<TData, unknown, TVariables, AppSession>({
    meta: options.meta,
    mutationFn: options.mutationFn,
    onMutate: currentSession,
    onSuccess: async (data, variables, started) => {
      if (!isSameSession(started)) {
        return undefined
      }
      const ctx = authority === 'entry' ? takeAppContext(data as AppDto) : null
      if (ctx !== null) {
        await applyMutationAnswer(queryClient, data as AppDto, ctx, { refetch: false })
        // The lock may be waited on for a while, and the session can change meanwhile.
        if (!isSameSession(started)) {
          return undefined
        }
      }
      return onSuccess?.(data, variables)
    },
    // Always set, so the shared no-response toast never fires for another session either.
    onError: (error, _variables, started) => {
      if (isSameSession(started)) {
        onError?.(error)
      }
    },
  })
  const { mutate: rawMutate, mutateAsync: rawMutateAsync } = result
  const mutate = useCallback((...args: Parameters<typeof rawMutate>) => {
    rawMutate(...guardedArgs(args))
  }, [rawMutate])
  const mutateAsync = useCallback(async (...args: Parameters<typeof rawMutateAsync>) => {
    const started = currentSession()
    const data = await rawMutateAsync(...guardedArgs(args))
    if (!isSameSession(started)) {
      throw new SessionChangedError()
    }
    return data
  }, [rawMutateAsync])
  return { ...result, mutate, mutateAsync }
}

export function usePreviewApp(): AppMutationResult<AppPreviewDto, string> {
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    authority: 'none',
    mutationFn: (url: string) => appsApi.previewApp(url),
  })
}

function permissionsProp(permissions: readonly AppPermission[]): string {
  return permissions.join(' ')
}

function appProps(app: AppDto): { app: string; permissions: string; global: boolean } {
  return { app: analyticsAppId(app.origin), permissions: permissionsProp(appPermissions(app)), global: app.isGlobal }
}

// Only the user's own switch counts: AI granted in the answer alone may be another device's doing.
function trackAiAllowed(app: AppDto, requested: boolean): void {
  if (requested && appGranted(app).includes('ai')) {
    trackEvent(METRICS.APP_AI_ALLOWED, { app: analyticsAppId(app.origin), global: app.isGlobal })
  }
}

// A write answer is the app as it now stands: the cache takes it at once, so
// the page goes on with it even if the list refetch after it fails.
function updateCachedApps(queryClient: QueryClient, update: (apps: AppDto[]) => AppDto[]): void {
  recordCacheEdit(queryClient, update)
  queryClient.setQueryData<AppDto[]>(queryKeys.apps, (apps) => {
    if (apps === undefined) {
      return apps
    }
    const next = update(apps)
    carryStamp(apps, next)
    return next
  })
}

function withApp(apps: AppDto[], app: AppDto): AppDto[] {
  return apps.some((a) => a.id === app.id) ? apps.map((a) => (a.id === app.id ? app : a)) : [...apps, app]
}

function withoutInstalled(apps: AppDto[], target: UninstallTarget): AppDto[] {
  if (!target.isGlobal) {
    return apps.filter((a) => a.id !== target.id)
  }
  return apps.map((a) => (a.id === target.id ? { ...a, isInstalled: false, isApproved: false, approvedByOperator: false, granted: [] } : a))
}

// An approval change decides which notices the app may show. Bounded: a hanging server
// must not leave the mutation pending.
function invalidateAppsAndNotices(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    bounded(requestAppsRefetch(queryClient)),
    boundedInvalidate(queryClient, { queryKey: queryKeys.appNotifications }),
  ])
}

// A newly installed app may have got a folder made for it.
function invalidateAfterInstall(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    invalidateAppsAndNotices(queryClient),
    boundedInvalidate(queryClient, { queryKey: queryKeys.folders }),
  ])
}

// The app a notice belongs to, for its events: a notice carries only the app's id, so an app
// missing from the cached list is left out rather than guessed.
export function noticeAppProps(queryClient: QueryClient, appId: Id): { app?: string } {
  const app = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === appId)
  return app === undefined ? {} : { app: analyticsAppId(app.origin) }
}

function trackNotifyChange(origin: string, before: AppNotificationSettingsDto, after: AppNotificationSettingsDto) {
  const app = analyticsAppId(origin)
  if (before.send !== after.send) {
    trackEvent(METRICS.APP_NOTIFICATION_SEND_CHANGE, { app, enabled: after.send })
  }
  if (before.dot !== after.dot) {
    trackEvent(METRICS.APP_NOTIFICATION_DOT_CHANGE, { app, enabled: after.dot })
  }
  if (before.status !== after.status) {
    trackEvent(METRICS.APP_NOTIFICATION_STATUS_CHANGE, { app, enabled: after.status })
  }
}

export function useAppInstall(): AppMutationResult<AppDto, InstallAppDto> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    authority: 'entry',
    mutationFn: (req: InstallAppDto) => withEntryContext('id' in req ? [req.id] : 'all', () => appsApi.installApp(req)),
    onSuccess: (app, req) => {
      trackEvent(METRICS.APP_INSTALL, appProps(app))
      trackAiAllowed(app, 'grant' in req && req.grant.includes('ai'))
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAfterInstall(queryClient)
    },
  })
}

export function useAppApprove(): AppMutationResult<AppDto, ApproveAppDto> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    authority: 'entry',
    mutationFn: (req: ApproveAppDto) => withEntryContext([req.id], () => appsApi.approveApp(req)),
    onSuccess: (app, req) => {
      trackEvent(METRICS.APP_APPROVE, appProps(app))
      trackAiAllowed(app, req.grant.includes('ai'))
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAfterInstall(queryClient)
    },
  })
}

export interface UninstallTarget {
  id: Id
  isGlobal: boolean
  // Both unknown for an app missing from the apps list.
  origin?: string
  permissions?: AppPermission[]
}

// The cached list may lose the app (a poll, another device) before the answer lands.
const codeCachedOrigin = new WeakMap<UninstallTarget, string | null>()

export function useAppUninstall(): AppMutationResult<AppRemovalDto, UninstallTarget> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    authority: 'removal',
    mutationFn: async (target: UninstallTarget) => {
      const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === target.id)
      if (!codeCachedOrigin.has(target)) {
        codeCachedOrigin.set(target, cached !== undefined && appCodeResettable(cached) ? cached.origin : null)
      }
      const ctx = mutationContext([target.id])
      const removed = await appsApi.uninstallApp(target.id)
      if (ctx !== null) {
        applyRemoval(queryClient, removed, cached?.origin ?? null, ctx)
      }
      return removed
    },
    onSuccess: (_data, target) => {
      trackEvent(METRICS.APP_UNINSTALL, {
        global: target.isGlobal,
        ...(target.origin !== undefined ? { app: analyticsAppId(target.origin) } : {}),
        ...(target.permissions ? { permissions: permissionsProp(target.permissions) } : {}),
      })
      clearLauncherOverride(target.id)
      updateCachedApps(queryClient, (apps) => withoutInstalled(apps, target))
      // Best effort and not awaited: a reset that does not finish stays owed
      // and runs if the app is opened again.
      const origin = codeCachedOrigin.get(target)
      if (origin) {
        void resetAppCode(origin)
      }
      return Promise.all([
        invalidateAppsAndNotices(queryClient),
        boundedInvalidate(queryClient, { queryKey: connectedAppsKey }),
      ])
    },
    onError: toastWriteError,
  })
}

export function useAppUpdate(): AppMutationResult<AppDto, Id> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    authority: 'entry',
    mutationFn: (id: Id) => withEntryContext([id], () => appsApi.updateApp(id)),
    onSuccess: (app) => {
      trackEvent(METRICS.APP_UPDATE, appProps(app))
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAppsAndNotices(queryClient)
    },
    onError: toastWriteError,
  })
}

export function useMoveApp(): AppMutationResult<AppDto, { id: Id; afterId: Id | null; folderId: Id }> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    authority: 'entry',
    mutationFn: ({ id, afterId, folderId }: { id: Id; afterId: Id | null; folderId: Id }) =>
      withEntryContext([id], () => appsApi.moveApp(id, afterId, folderId)),
    onSuccess: (app) => {
      trackEvent(METRICS.APP_REORDER, {})
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return refetchAppsAndAccounts(queryClient)
    },
    onError: toastWriteError,
  })
}

export function useAppOrder(): AppMutationResult<void, Id[]> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    authority: 'none',
    mutationFn: (ids: Id[]) => appsApi.setAppOrder(ids),
    onSuccess: () => {
      trackEvent(METRICS.APP_REORDER, {})
      return requestAppsRefetch(queryClient)
    },
    onError: toastWriteError,
  })
}

// The switches under Allow notifications: the permission is granted while
// any is on. Each change is one set-app-permissions call: on carries the
// switches, all off withdraws.
export interface SetAppNotifyDto extends AppNotificationSettingsDto {
  id: Id
  // As for set-app-permissions: the list the screen showed.
  permissions: AppPermission[]
}

interface NotifyState {
  granted: boolean
  switches: AppNotificationSettingsDto
}

function notifyState(app: AppDto): NotifyState {
  return { granted: appGranted(app).includes('notifications'), switches: appNotificationSettings(app) }
}

const notifyBefore = new WeakMap<SetAppNotifyDto, NotifyState>()

// Its failure is shown inline under the access list.
export function useSetAppNotify(): AppMutationResult<AppDto, SetAppNotifyDto> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    authority: 'entry',
    mutationFn: async (req: SetAppNotifyDto) => {
      const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === req.id)
      if (cached === undefined) {
        throw new Error('app not in the list')
      }
      const before = notifyBefore.get(req) ?? notifyState(cached)
      notifyBefore.set(req, before)
      const on = req.send || req.dot || req.status
      // A switch on always goes as a grant with the choice: the server applies
      // it whether or not another device withdrew or granted meanwhile.
      if (!on && !before.granted) {
        return cached
      }
      return withEntryContext([req.id], () => appsApi.setAppPermissions({
        id: req.id, permissions: req.permissions, permission: 'notifications', on,
        ...(on ? { notify: { send: req.send, dot: req.dot, status: req.status } } : {}),
      }))
    },
    onSuccess: (app, req) => {
      const before = notifyBefore.get(req)
      const after = notifyState(app)
      if (before !== undefined && before.granted !== after.granted) {
        trackEvent(METRICS.APP_PERMISSIONS_SET, { app: analyticsAppId(app.origin), permission: 'notifications', on: after.granted, global: app.isGlobal })
      }
      if (before !== undefined && before.granted && after.granted) {
        trackNotifyChange(app.origin, before.switches, after.switches)
      }
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      // Withdrawing the permission deletes the app's notices.
      void invalidateAppsAndNotices(queryClient)
    },
    // A lost answer may hide a committed change.
    onError: () => {
      void invalidateAppsAndNotices(queryClient)
    },
  })
}

// Whether the requested permission was granted in the cache when the call started.
const grantedBefore = new WeakMap<SetAppPermissionsDto, boolean>()

// Its failure is shown inline on the permission's row.
export function useSetAppPermissions(): AppMutationResult<AppDto, SetAppPermissionsDto> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    authority: 'entry',
    mutationFn: (req: SetAppPermissionsDto) => {
      const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === req.id)
      if (cached !== undefined && !grantedBefore.has(req)) {
        grantedBefore.set(req, appGranted(cached).includes(req.permission))
      }
      return withEntryContext([req.id], () => appsApi.setAppPermissions(req))
    },
    onSuccess: (app, req) => {
      const before = grantedBefore.get(req)
      const on = appGranted(app).includes(req.permission)
      if (before !== undefined && before !== on) {
        trackEvent(METRICS.APP_PERMISSIONS_SET, { app: analyticsAppId(app.origin), permission: req.permission, on, global: app.isGlobal })
        if (req.permission === 'ai') {
          trackAiAllowed(app, on)
        }
      }
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      // Withdrawing notifications deletes the app's notices.
      void invalidateAppsAndNotices(queryClient)
    },
    // A lost answer may hide a committed change.
    onError: () => {
      void invalidateAppsAndNotices(queryClient)
    },
  })
}

export function useDismissAppNotification(): AppMutationResult<void, AppNotificationDto> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    authority: 'none',
    mutationFn: (item: AppNotificationDto) => notificationApi.dismissNotification(item.id),
    onSuccess: (_data, item) => {
      trackEvent(METRICS.APP_NOTIFICATION_DISMISS, noticeAppProps(queryClient, item.appId))
      queryClient.setQueryData<AppNotificationListDto>(queryKeys.appNotifications, (list) => list && { ...list, items: list.items.filter((n) => n.id !== item.id) })
      return Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.appNotifications }),
        requestAppsRefetch(queryClient),
      ])
    },
    // A refusal is most often a notice the app already withdrew.
    onError: (err) => {
      toastWriteError(err)
      void invalidateAppsAndNotices(queryClient)
    },
  })
}
