import { useMutation, useQuery, useQueryClient, type QueryClient, type UseMutationResult, type UseQueryResult } from '@tanstack/react-query'
import * as appsApi from '@/api/apps'
import type { AppAccess, AppDto, AppPreviewDto, ApproveAppDto, InstallAppDto } from '@/api/dto/apps'
import type { Id } from '@/api/types'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { connectedAppsKey } from '@/features/authserver/queries'
import { isOnboardingCompleted, useUserData } from '@/features/user/queries'
import { toastWriteError } from '@/lib/apiError'
import { appsAvailable } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getToken, hasToken } from '@/lib/storage'
import { SessionChangedError } from './errors'
import { clearLauncherOverride } from './launcherStore'

export { endAppsSession } from './session'

export const APPS_REFETCH_MS = 60_000

export async function fetchAppsForSession(): Promise<AppDto[]> {
  const token = getToken()
  try {
    const apps = await appsApi.getAppList()
    if (getToken() !== token) {
      throw new SessionChangedError()
    }
    return apps
  } catch (err) {
    if (getToken() !== token) {
      throw err instanceof SessionChangedError ? err : new SessionChangedError()
    }
    throw err
  }
}

function appListOptions() {
  return {
    queryKey: queryKeys.apps,
    queryFn: fetchAppsForSession,
    enabled: appsAvailable() && hasToken(),
    refetchInterval: APPS_REFETCH_MS,
    // The app-wide policy retries network errors forever; the list's Retry must be reachable.
    retry: (failureCount: number, err: Error) => !(err instanceof SessionChangedError) && failureCount < 2,
  }
}

export function useAppList(): UseQueryResult<AppDto[]> {
  return useQuery(appListOptions())
}

export function useApp(appId: Id | undefined, opts?: { fresh?: boolean }): { query: UseQueryResult<AppDto[]>; app: AppDto | undefined } {
  const query = useQuery({ ...appListOptions(), refetchOnMount: opts?.fresh ? 'always' : true })
  const app = appId === undefined ? undefined : query.data?.find((a) => a.id === appId)
  return { query, app }
}

// On a phone the launcher list is `/`, except while getting started takes its
// place there; then it is `/?menu=1`, as in ApplicationLayout.
export function useLauncherListPath(): string {
  const { data: user } = useUserData()
  return user !== undefined && !isOnboardingCompleted(user) ? `${RouterPage.HOME}?menu=1` : RouterPage.HOME
}

export function usePreviewApp(): UseMutationResult<AppPreviewDto, unknown, string> {
  return useMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    mutationFn: (url: string) => appsApi.previewApp(url),
  })
}

function appProps(app: AppDto): { access: AppAccess; global: boolean } {
  return { access: app.access, global: app.isGlobal }
}

function sessionContext(): { token: string | null } {
  return { token: getToken() }
}

// A write answer is the app as it now stands: the cache takes it at once, so
// the page goes on with it even if the list refetch after it fails. Skipped
// when the session changed while the request was out.
function updateCachedApps(
  queryClient: QueryClient,
  context: { token: string | null } | undefined,
  update: (apps: AppDto[]) => AppDto[],
): void {
  if (context?.token !== getToken()) {
    return
  }
  queryClient.setQueryData<AppDto[]>(queryKeys.apps, (apps) => apps && update(apps))
}

function withApp(apps: AppDto[], app: AppDto): AppDto[] {
  return apps.some((a) => a.id === app.id) ? apps.map((a) => (a.id === app.id ? app : a)) : [...apps, app]
}

function withoutInstalled(apps: AppDto[], target: UninstallTarget): AppDto[] {
  if (!target.isGlobal) {
    return apps.filter((a) => a.id !== target.id)
  }
  return apps.map((a) => (a.id === target.id ? { ...a, isInstalled: false, isApproved: false } : a))
}

export function useAppInstall(): UseMutationResult<AppDto, unknown, InstallAppDto> {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    onMutate: sessionContext,
    mutationFn: (req: InstallAppDto) => appsApi.installApp(req),
    onSuccess: (app, _req, context) => {
      trackEvent(METRICS.APP_INSTALL, appProps(app))
      updateCachedApps(queryClient, context, (apps) => withApp(apps, app))
      return queryClient.invalidateQueries({ queryKey: queryKeys.apps })
    },
  })
}

export function useAppApprove(): UseMutationResult<AppDto, unknown, ApproveAppDto> {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { handlesOwnErrors: true, skipInvalidate: true },
    onMutate: sessionContext,
    mutationFn: (req: ApproveAppDto) => appsApi.approveApp(req),
    onSuccess: (app, _req, context) => {
      trackEvent(METRICS.APP_APPROVE, appProps(app))
      updateCachedApps(queryClient, context, (apps) => withApp(apps, app))
      return queryClient.invalidateQueries({ queryKey: queryKeys.apps })
    },
  })
}

export interface UninstallTarget {
  id: Id
  isGlobal: boolean
  access?: AppAccess
}

export function useAppUninstall(): UseMutationResult<void, unknown, UninstallTarget> {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { skipInvalidate: true },
    onMutate: sessionContext,
    mutationFn: (target: UninstallTarget) => appsApi.uninstallApp(target.id),
    onSuccess: (_data, target, context) => {
      trackEvent(METRICS.APP_UNINSTALL, target.access ? { global: target.isGlobal, access: target.access } : { global: target.isGlobal })
      clearLauncherOverride(target.id)
      updateCachedApps(queryClient, context, (apps) => withoutInstalled(apps, target))
      return Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.apps }),
        queryClient.invalidateQueries({ queryKey: connectedAppsKey }),
      ])
    },
    onError: toastWriteError,
  })
}

export function useAppUpdate(): UseMutationResult<AppDto, unknown, Id> {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { skipInvalidate: true },
    onMutate: sessionContext,
    mutationFn: (id: Id) => appsApi.updateApp(id),
    onSuccess: (app, _id, context) => {
      trackEvent(METRICS.APP_UPDATE, { access: app.access, global: false })
      updateCachedApps(queryClient, context, (apps) => withApp(apps, app))
      return queryClient.invalidateQueries({ queryKey: queryKeys.apps })
    },
    onError: toastWriteError,
  })
}

export function useAppOrder(): UseMutationResult<void, unknown, Id[]> {
  const queryClient = useQueryClient()
  return useMutation({
    meta: { skipInvalidate: true },
    mutationFn: (ids: Id[]) => appsApi.setAppOrder(ids),
    onSuccess: () => {
      trackEvent(METRICS.APP_REORDER, {})
      return queryClient.invalidateQueries({ queryKey: queryKeys.apps })
    },
    onError: toastWriteError,
  })
}
