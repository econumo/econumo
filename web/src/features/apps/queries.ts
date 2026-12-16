import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient, type MutateOptions, type QueryClient, type UseMutationResult } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as appsApi from '@/api/apps'
import * as notificationApi from '@/api/notification'
import type { AppDto, AppNotificationSettingsDto, AppPermission, AppPreviewDto, ApproveAppDto, InstallAppDto, SetAppPermissionsDto } from '@/api/dto/apps'
import type { AppNotificationDto, AppNotificationListDto } from '@/api/dto/notification'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { connectedAppsKey } from '@/features/authserver/queries'
import { isOnboardingCompleted, useUserData } from '@/features/user/queries'
import { toastWriteError } from '@/lib/apiError'
import { appsAvailable } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getToken, hasToken } from '@/lib/storage'
import { useAnsweredQuery, type AnsweredQueryResult } from './answers'
import { oweReset, runOwedReset, type ResetResult } from './codeReset'
import { SessionChangedError } from './errors'
import { clearLauncherOverride } from './launcherStore'
import { isShellOrigin, shellOrigins } from './protocol'
import { currentSession, isSameSession, type AppSession } from './session'

export { currentSession, endAppsSession, isSameSession, type AppSession } from './session'

export const APPS_REFETCH_MS = 60_000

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

export function fetchAppsForSession(): Promise<AppDto[]> {
  return fetchForSession(appsApi.getAppList)
}

// The app-wide policy retries network errors forever; the list's Retry must be reachable.
function appsRetry(failureCount: number, err: Error): boolean {
  return !(err instanceof SessionChangedError) && failureCount < 2
}

function appListOptions() {
  return {
    queryKey: queryKeys.apps,
    queryFn: fetchAppsForSession,
    enabled: appsAvailable() && hasToken(),
    refetchInterval: APPS_REFETCH_MS,
    retry: appsRetry,
  }
}

export function useAppList(): AnsweredQueryResult<AppDto[]> {
  return useAnsweredQuery(useQuery(appListOptions()), queryKeys.apps)
}

export function useApp(appId: Id | undefined, opts?: { fresh?: boolean }): { query: AnsweredQueryResult<AppDto[]>; app: AppDto | undefined } {
  const query = useAnsweredQuery(useQuery({ ...appListOptions(), refetchOnMount: opts?.fresh ? 'always' : true }), queryKeys.apps)
  const app = appId === undefined ? undefined : query.data?.find((a) => a.id === appId)
  return { query, app }
}

// On a phone the launcher list is `/`, except while getting started takes its
// place there; then it is `/?menu=1`, as in ApplicationLayout.
export function useLauncherListPath(): string {
  const { data: user } = useUserData()
  return user !== undefined && !isOnboardingCompleted(user) ? `${RouterPage.HOME}?menu=1` : RouterPage.HOME
}

// A list restored from a snapshot an earlier build wrote lacks both fields.
// The switches it feeds stay disabled until a live answer replaces it.
export function appNotificationSettings(app: AppDto): AppNotificationSettingsDto {
  return (app as Partial<AppDto>).notificationSettings ?? { send: true, dot: true }
}

// Read through these too: what such a list grants is unknown, so nothing.
export function appPermissions(app: AppDto): AppPermission[] {
  return (app as Partial<AppDto>).permissions ?? []
}

export function appGranted(app: AppDto): AppPermission[] {
  return (app as Partial<AppDto>).granted ?? []
}

export function appHasNotifications(app: AppDto): boolean {
  return (app as Partial<AppDto>).hasNotifications === true
}

export function appOffline(app: AppDto): boolean {
  return (app as Partial<AppDto>).offline === true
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
    let result: Promise<ResetResult>
    try {
      result = (run ? run() : resetAppCode(app.origin)).catch((): ResetResult => 'failed')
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
        trackEvent(METRICS.APP_RESET, { source: 'settings' })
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

// Every app write goes through here. Its answer can land after a sign-out and
// another sign-in, and the callbacks (the hook's and the page's alike) must not
// act for the session that took over: no cache write, launcher change,
// analytics event, toast or navigation then.
function useAppMutation<TData, TVariables>(options: {
  meta: { handlesOwnErrors?: boolean; skipInvalidate: true }
  mutationFn: (variables: TVariables) => Promise<TData>
  onSuccess?: (data: TData, variables: TVariables) => unknown
  onError?: (error: unknown) => void
}): AppMutationResult<TData, TVariables> {
  const { onSuccess, onError } = options
  const result = useMutation<TData, unknown, TVariables, AppSession>({
    meta: options.meta,
    mutationFn: options.mutationFn,
    onMutate: currentSession,
    onSuccess: (data, variables, started) => (isSameSession(started) ? onSuccess?.(data, variables) : undefined),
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
    mutationFn: (url: string) => appsApi.previewApp(url),
  })
}

function permissionsProp(permissions: readonly AppPermission[]): string {
  return permissions.join(' ')
}

function appProps(app: AppDto): { permissions: string; global: boolean } {
  return { permissions: permissionsProp(appPermissions(app)), global: app.isGlobal }
}

// Only the user's own switch counts: AI granted in the answer alone may be another device's doing.
function trackAiAllowed(app: AppDto, requested: boolean): void {
  if (requested && appGranted(app).includes('ai')) {
    trackEvent(METRICS.APP_AI_ALLOWED, { global: app.isGlobal })
  }
}

// A write answer is the app as it now stands: the cache takes it at once, so
// the page goes on with it even if the list refetch after it fails.
function updateCachedApps(queryClient: QueryClient, update: (apps: AppDto[]) => AppDto[]): void {
  queryClient.setQueryData<AppDto[]>(queryKeys.apps, (apps) => apps && update(apps))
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

// An approval change decides which notices the app may show.
function invalidateAppsAndNotices(queryClient: QueryClient): Promise<unknown> {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: queryKeys.apps }),
    queryClient.invalidateQueries({ queryKey: queryKeys.appNotifications }),
  ])
}

// The consent's two notification switches, when it asks to notify. An approval
// turns both on, so one left off is a second call after it.
export type WithNotify<T> = T & { notify?: AppNotificationSettingsDto }

// The approval stands whatever the second call answers: a failure leaves both
// switches on, which the list then shows.
async function applyConsentNotify(app: AppDto, notify: AppNotificationSettingsDto | undefined): Promise<AppDto> {
  const now = appNotificationSettings(app)
  if (notify === undefined || !appGranted(app).includes('notifications') || (now.send === notify.send && now.dot === notify.dot)) {
    return app
  }
  try {
    const next = await appsApi.setAppNotifications({ id: app.id, send: notify.send, dot: notify.dot })
    trackNotifyChange(now, appNotificationSettings(next))
    return next
  } catch {
    return app
  }
}

function trackNotifyChange(before: AppNotificationSettingsDto, after: AppNotificationSettingsDto) {
  if (before.send !== after.send) {
    trackEvent(METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled: after.send })
  }
  if (before.dot !== after.dot) {
    trackEvent(METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled: after.dot })
  }
}

export function useAppInstall(): AppMutationResult<AppDto, WithNotify<InstallAppDto>> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    mutationFn: async ({ notify, ...req }: WithNotify<InstallAppDto>) => applyConsentNotify(await appsApi.installApp(req), notify),
    onSuccess: (app, req) => {
      trackEvent(METRICS.APP_INSTALL, appProps(app))
      trackAiAllowed(app, 'grant' in req && req.grant.includes('ai'))
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAppsAndNotices(queryClient)
    },
  })
}

export function useAppApprove(): AppMutationResult<AppDto, WithNotify<ApproveAppDto>> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    mutationFn: async ({ notify, ...req }: WithNotify<ApproveAppDto>) => applyConsentNotify(await appsApi.approveApp(req), notify),
    onSuccess: (app, req) => {
      trackEvent(METRICS.APP_APPROVE, appProps(app))
      trackAiAllowed(app, req.grant.includes('ai'))
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAppsAndNotices(queryClient)
    },
  })
}

export interface UninstallTarget {
  id: Id
  isGlobal: boolean
  permissions?: AppPermission[]
}

// The cached list may lose the app (a poll, another device) before the answer lands.
const codeCachedOrigin = new WeakMap<UninstallTarget, string | null>()

export function useAppUninstall(): AppMutationResult<void, UninstallTarget> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    mutationFn: (target: UninstallTarget) => {
      if (!codeCachedOrigin.has(target)) {
        const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === target.id)
        codeCachedOrigin.set(target, cached !== undefined && appCodeResettable(cached) ? cached.origin : null)
      }
      return appsApi.uninstallApp(target.id)
    },
    onSuccess: (_data, target) => {
      trackEvent(METRICS.APP_UNINSTALL, target.permissions ? { global: target.isGlobal, permissions: permissionsProp(target.permissions) } : { global: target.isGlobal })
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
        queryClient.invalidateQueries({ queryKey: connectedAppsKey }),
      ])
    },
    onError: toastWriteError,
  })
}

export function useAppUpdate(): AppMutationResult<AppDto, Id> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    mutationFn: (id: Id) => appsApi.updateApp(id),
    onSuccess: (app) => {
      trackEvent(METRICS.APP_UPDATE, { permissions: permissionsProp(appPermissions(app)), global: false })
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      return invalidateAppsAndNotices(queryClient)
    },
    onError: toastWriteError,
  })
}

export function useAppOrder(): AppMutationResult<void, Id[]> {
  const queryClient = useQueryClient()
  return useAppMutation({
    meta: { skipInvalidate: true },
    mutationFn: (ids: Id[]) => appsApi.setAppOrder(ids),
    onSuccess: () => {
      trackEvent(METRICS.APP_REORDER, {})
      return queryClient.invalidateQueries({ queryKey: queryKeys.apps })
    },
    onError: toastWriteError,
  })
}

// The notifications permission as two switches: granted while either is on.
// Granting turns both on, so a single switch on is a grant then a second call.
export interface SetAppNotifyDto {
  id: Id
  // As for set-app-permissions: the list the screen showed.
  permissions: AppPermission[]
  send: boolean
  dot: boolean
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
    mutationFn: async (req: SetAppNotifyDto) => {
      const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === req.id)
      if (cached === undefined) {
        throw new Error('app not in the list')
      }
      const before = notifyBefore.get(req) ?? notifyState(cached)
      notifyBefore.set(req, before)
      const permission = (on: boolean) => appsApi.setAppPermissions({ id: req.id, permissions: req.permissions, permission: 'notifications', on })
      if (!req.send && !req.dot) {
        return before.granted ? permission(false) : cached
      }
      let app = before.granted ? cached : await permission(true)
      const now = appNotificationSettings(app)
      if (now.send !== req.send || now.dot !== req.dot) {
        app = await appsApi.setAppNotifications({ id: req.id, send: req.send, dot: req.dot })
      }
      return app
    },
    onSuccess: (app, req) => {
      const before = notifyBefore.get(req)
      const after = notifyState(app)
      if (before !== undefined && before.granted !== after.granted) {
        trackEvent(METRICS.APP_PERMISSIONS_SET, { permission: 'notifications', on: after.granted, global: app.isGlobal })
      }
      if (before !== undefined && before.granted && after.granted) {
        trackNotifyChange(before.switches, after.switches)
      }
      updateCachedApps(queryClient, (apps) => withApp(apps, app))
      // Withdrawing the permission or turning both switches off deletes the app's notices.
      void invalidateAppsAndNotices(queryClient)
    },
    // A lost answer, or a grant whose second call failed, may hide a committed change.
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
    mutationFn: (req: SetAppPermissionsDto) => {
      const cached = queryClient.getQueryData<AppDto[]>(queryKeys.apps)?.find((a) => a.id === req.id)
      if (cached !== undefined && !grantedBefore.has(req)) {
        grantedBefore.set(req, appGranted(cached).includes(req.permission))
      }
      return appsApi.setAppPermissions(req)
    },
    onSuccess: (app, req) => {
      const before = grantedBefore.get(req)
      const on = appGranted(app).includes(req.permission)
      if (before !== undefined && before !== on) {
        trackEvent(METRICS.APP_PERMISSIONS_SET, { permission: req.permission, on, global: app.isGlobal })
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
    mutationFn: (item: AppNotificationDto) => notificationApi.dismissNotification(item.id),
    onSuccess: (_data, item) => {
      trackEvent(METRICS.APP_NOTIFICATION_DISMISS)
      queryClient.setQueryData<AppNotificationListDto>(queryKeys.appNotifications, (list) => list && { ...list, items: list.items.filter((n) => n.id !== item.id) })
      return Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.appNotifications }),
        queryClient.invalidateQueries({ queryKey: queryKeys.apps }),
      ])
    },
    // A refusal is most often a notice the app already withdrew.
    onError: (err) => {
      toastWriteError(err)
      void invalidateAppsAndNotices(queryClient)
    },
  })
}
