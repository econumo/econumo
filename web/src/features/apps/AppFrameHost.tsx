import { useEffect, useLayoutEffect, useRef, useState, type JSX } from 'react'
import { flushSync } from 'react-dom'
import { useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { useTheme } from 'next-themes'
import { onlineManager, useQueryClient } from '@tanstack/react-query'
import { v7 as uuidv7 } from 'uuid'
import { issueAppCode } from '@/api/apps'
import type { AppDto } from '@/api/dto/apps'
import type { CurrentUserDto } from '@/api/dto/user'
import { CoinLoader } from '@/components/CoinLoader'
import { Button } from '@/components/ui/button'
import { onBeforeAppLockReload, useLockStore } from '@/features/appLock/lockStore'
import { userAiActive, useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { appsIssuer, backendHost, isAiDecisionsEnabled, isAiEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId, getToken } from '@/lib/storage'
import { cn } from '@/lib/utils'
import type { ResetResult } from './codeReset'
import type { AppRefusal } from './errors'
import { createFrameController, type FrameController, type FrameControllerDeps, type TransportBinding } from './frameController'
import { readStop } from './appKeys'
import { setLauncherOverride } from './launcherStore'
import { appGranted, appOffline, appPermissions } from './queries'
import { useFrameAttempts } from './useFrameAttempts'
import { FRAME_SANDBOX, isShellOrigin, shellOrigins, USER_WAIT_MS, type AppTheme, type InitPayload } from './protocol'
import { endAppsSession } from './session'
import { useSessionSnapshot } from '@/lib/sessionSnapshot'

type PageRefusal = 'not_approved' | 'manifest_changed' | 'not_found' | 'not_installed' | 'not_for_server'

export interface AppFrameHostProps {
  app: AppDto
  path: string
  onAppRoute?: (path: string, replace: boolean) => void
  // Moves when the page drops a reported route as equal to `path`: the
  // routes reported up to it are no longer pending.
  routeSync?: number
  onRefusal: (refusal: PageRefusal) => void
  className?: string
  // While the host is mounted and may reset the app: replaces the running
  // frame through a reset and resolves with the reset's own result.
  resetRef?: { current: (() => Promise<ResetResult>) | null }
  // No new frame is created while true; a frame that exists stays.
  holdFrame?: boolean
}


const PAGE_REFUSALS: readonly AppRefusal[] = ['not_approved', 'manifest_changed', 'not_found', 'not_installed', 'not_for_server']
const APP_ROUTES_KEPT = 20

type SessionBinding = Pick<TransportBinding, 'appId' | 'origin' | 'token' | 'userId' | 'backend'>

interface FrameInstanceProps {
  src: string
  title: string
  visible: boolean
  deps: Omit<FrameControllerDeps, 'post' | 'frameWindow' | 'transportBinding'>
  mountBinding: () => SessionBinding | null
  sessionHolds: (binding: TransportBinding) => boolean
  onUnbound: () => void
  controllerRef: { current: FrameController | null }
}

function FrameInstance({ src, title, visible, deps, mountBinding, sessionHolds, onUnbound, controllerRef }: FrameInstanceProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const depsRef = useRef(deps)
  depsRef.current = deps

  useEffect(() => {
    const session = mountBinding()
    const source = iframeRef.current?.contentWindow ?? null
    if (session === null || source === null) {
      onUnbound()
      return
    }
    const binding: TransportBinding = Object.freeze({ ...session, frameId: uuidv7(), source })
    const d = () => depsRef.current
    const controller = createFrameController(binding, {
      post: (message) => iframeRef.current?.contentWindow?.postMessage(message, binding.origin),
      frameWindow: () => iframeRef.current?.contentWindow ?? null,
      transportBinding: () => (sessionHolds(binding) ? binding : null),
      issueCode: (req) => d().issueCode(req),
      initPayload: () => d().initPayload(),
      onInitPosted: (candidate) => d().onInitPosted(candidate),
      onInitAborted: () => {
        controller.dispose()
        d().onInitAborted()
      },
      initStillValid: () => d().initStillValid(),
      offlineMode: () => d().offlineMode(),
      isOnline: () => d().isOnline(),
      onCode: (approval, attempt) => d().onCode(approval, attempt),
      codeStillValid: (approval) => d().codeStillValid(approval),
      onCodePosted: (approval, receivedAt) => d().onCodePosted(approval, receivedAt),
      grantHolds: () => d().grantHolds(),
      onSave: (data) => d().onSave(data),
      onWithdraw: () => d().onWithdraw(),
      onDrop: () => d().onDrop(),
      onRoute: (path, replace) => d().onRoute(path, replace),
      onNavigate: (to) => d().onNavigate(to),
      onLauncher: (text) => d().onLauncher(text),
      onFirstReady: () => d().onFirstReady(),
      onRefusal: (refusal) => {
        controller.dispose()
        d().onRefusal(refusal)
      },
      onTimeout: () => {
        controller.dispose()
        d().onTimeout()
      },
      onFailed: () => {
        controller.dispose()
        d().onFailed()
      },
    })
    controllerRef.current = controller
    const onMessage = (event: MessageEvent) => controller.handleMessage(event)
    window.addEventListener('message', onMessage)
    return () => {
      window.removeEventListener('message', onMessage)
      controller.dispose()
      if (controllerRef.current === controller) {
        controllerRef.current = null
      }
    }
    // One controller per mount: later values reach it through refs and live reads.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // A layout cleanup runs while the iframe is still in the document. Removing
  // it with a field inside focused leaves iOS without a blur, so the keyboard's
  // pan of the shell can stay after the keyboard is gone.
  useLayoutEffect(() => {
    const iframe = iframeRef.current
    return () => {
      if (iframe !== null && document.activeElement === iframe) {
        iframe.blur()
        window.focus()
      }
    }
  }, [])

  return (
    <iframe
      ref={iframeRef}
      src={src}
      title={title}
      sandbox={FRAME_SANDBOX}
      referrerPolicy="no-referrer"
      onLoad={() => controllerRef.current?.frameLoaded()}
      className={cn('h-full w-full border-0', !visible && 'invisible')}
    />
  )
}

function aiMayBeOffered(app: AppDto): boolean {
  return appGranted(app).includes('ai') && (isAiEnabled() || isAiDecisionsEnabled())
}

// userAiActive reads an absent user as on: without a loaded user, AI stays off.
function initAi(app: AppDto, user: CurrentUserDto | undefined): InitPayload['ai'] {
  const allowed = appGranted(app).includes('ai') && user !== undefined && userAiActive(user)
  return { ask: allowed && isAiEnabled(), decisions: allowed && isAiDecisionsEnabled() }
}

export function AppFrameHost({ app, path, onAppRoute, routeSync = 0, onRefusal, className, resetRef, holdFrame = false }: AppFrameHostProps): JSX.Element {
  const { t, i18n } = useTranslation()
  const { resolvedTheme } = useTheme()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const online = useOnline()
  const user = useUserData()
  const session = useSessionSnapshot()

  const [mount] = useState(() => ({
    app,
    token: getToken(),
    sameOrigin: isShellOrigin(app.origin, shellOrigins()),
  }))
  const userCandidate = getSessionUserId() ?? user.data?.id ?? null
  const [mountUserId, setMountUserId] = useState<string | null>(userCandidate)
  if (mountUserId === null && userCandidate !== null) {
    setMountUserId(userCandidate)
  }
  // init.ai is sent once per frame: after a cold start the user may load after
  // the frame would start, so an app that may get AI waits for it. A failed or
  // paused (offline) load, or one still retrying after USER_WAIT_MS, starts the
  // frame with AI off, and once over the wait never returns: a refetch puts an
  // errored query without data back to pending.
  const [userWaitOver, setUserWaitOver] = useState(false)
  const waitsForUser = !userWaitOver && aiMayBeOffered(app) && user.data === undefined && !user.isError && user.fetchStatus !== 'paused'
  if (!userWaitOver && !waitsForUser) {
    setUserWaitOver(true)
  }
  useEffect(() => {
    if (!waitsForUser) return
    const timer = setTimeout(() => setUserWaitOver(true), USER_WAIT_MS)
    return () => clearTimeout(timer)
  }, [waitsForUser])

  const theme: AppTheme = resolvedTheme === 'dark' ? 'dark' : 'light'
  const controllerRef = useRef<FrameController | null>(null)
  const appRoutesRef = useRef<string[]>([])
  const openTrackedRef = useRef(false)
  const attempts = useFrameAttempts({ app, path, online, holdFrame, onAppRoute, controllerRef, appRoutesRef })
  const { frame, state } = attempts
  const latest = useRef({ app, path, theme, language: i18n.language, mountUserId, onAppRoute, onRefusal, user: user.data, attempts })
  latest.current = { app, path, theme, language: i18n.language, mountUserId, onAppRoute, onRefusal, user: user.data, attempts }

  const resetOffered = appOffline(app) && online && !mount.sameOrigin
    && state !== 'gone' && state !== 'session_changed' && state !== 'reloading'
  useEffect(() => {
    if (!resetRef || !resetOffered) {
      return
    }
    const reset = () => latest.current.attempts.startReset('settings')
    resetRef.current = reset
    return () => {
      if (resetRef.current === reset) {
        resetRef.current = null
      }
    }
  }, [resetRef, resetOffered])

  function effectiveUserId(): string | null {
    return getSessionUserId() ?? latest.current.mountUserId
  }

  function sessionChangedSinceMount(): boolean {
    const userId = getSessionUserId()
    const mountUserId = latest.current.mountUserId
    return getToken() !== mount.token || (userId !== null && mountUserId !== null && userId !== mountUserId)
  }

  function grantHolds(): boolean {
    const current = latest.current.app
    const was = mount.app
    return current.isInstalled && current.isApproved && current.id === was.id && current.origin === was.origin
      && samePermissions(appPermissions(current), appPermissions(was)) && samePermissions(appGranted(current), appGranted(was))
      && current.page === was.page
  }

  function mountBinding(): SessionBinding | null {
    const token = getToken()
    const userId = effectiveUserId()
    if (token === null || userId === null || useLockStore.getState().locked || !grantHolds()) {
      return null
    }
    return { token, userId, backend: backendHost(), appId: mount.app.id, origin: mount.app.origin }
  }

  function sessionHolds(binding: TransportBinding): boolean {
    return !useLockStore.getState().locked && getToken() === binding.token && effectiveUserId() === binding.userId
      && backendHost() === binding.backend
  }

  const reloadingRef = useRef(false)
  useEffect(() => {
    const onStorage = (event: StorageEvent) => {
      if (event.storageArea !== null && event.storageArea !== localStorage) {
        return
      }
      if (event.key !== null && event.key !== 'token' && event.key !== 'sessionUserId') {
        return
      }
      if (!sessionChangedSinceMount()) {
        return
      }
      endAppsSession(queryClient)
      controllerRef.current?.dispose()
      latest.current.attempts.endAttempt(reloadingRef.current ? 'reloading' : 'session_changed')
    }
    const removeReloadListener = onBeforeAppLockReload(() => {
      if (sessionChangedSinceMount()) {
        endAppsSession(queryClient)
      }
      controllerRef.current?.dispose()
      reloadingRef.current = true
      flushSync(() => latest.current.attempts.endAttempt('reloading'))
    })
    const unsubscribeLock = useLockStore.subscribe((s) => {
      if (s.locked) {
        controllerRef.current?.dispose()
      }
    })
    window.addEventListener('storage', onStorage)
    return () => {
      window.removeEventListener('storage', onStorage)
      removeReloadListener()
      unsubscribeLock()
    }
    // Registered for the host's lifetime; reads go through refs and storage.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    controllerRef.current?.sendTheme(theme)
  }, [theme])

  useEffect(() => {
    controllerRef.current?.sendLanguage(i18n.language)
  }, [i18n.language])

  const renderedPathRef = useRef(path)
  useEffect(() => {
    // The app may report several routes before the shell renders them; each
    // is its own, and what it reported before the one rendered is stale.
    const moved = renderedPathRef.current !== path
    renderedPathRef.current = path
    const reported = appRoutesRef.current.lastIndexOf(path)
    if (reported >= 0) {
      appRoutesRef.current = appRoutesRef.current.slice(reported + 1)
      return
    }
    appRoutesRef.current = []
    if (moved) {
      controllerRef.current?.sendRoute(path)
    }
  }, [path, routeSync])

  const deps: FrameInstanceProps['deps'] = {
    issueCode: issueAppCode,
    initPayload: () => {
      const payload: Omit<InitPayload, 'online'> = {
        issuer: appsIssuer(),
        clientId: latest.current.app.id,
        userId: effectiveUserId() ?? '',
        path: latest.current.attempts.framePath(),
        language: latest.current.language,
        theme: latest.current.theme,
        timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
        permissions: [...appGranted(latest.current.app)],
        ai: initAi(latest.current.app, latest.current.user),
        saved: null,
      }
      return Promise.resolve({ payload, candidate: null })
    },
    onInitPosted: () => {},
    onInitAborted: () => latest.current.attempts.show('refused'),
    initStillValid: () => 'ok',
    offlineMode: () => !onlineManager.isOnline(),
    isOnline: () => onlineManager.isOnline(),
    onCode: () => Promise.resolve('post'),
    codeStillValid: grantHolds,
    grantHolds,
    onCodePosted: () => {},
    onSave: () => {},
    onWithdraw: () => {},
    onDrop: () => {},
    onRoute: (appPath, replace) => {
      // A report of where the app already is would only add a history entry.
      const routes = appRoutesRef.current
      if (appPath === (routes.length > 0 ? routes[routes.length - 1] : latest.current.path)) {
        return
      }
      appRoutesRef.current = [...routes, appPath].slice(-APP_ROUTES_KEPT)
      latest.current.onAppRoute?.(appPath, replace)
    },
    onNavigate: (to) => {
      void navigate(to)
    },
    onLauncher: (text) => setLauncherOverride(latest.current.app.id, text, readStop(latest.current.app.id)?.id ?? null),
    onFirstReady: () => {
      if (!openTrackedRef.current) {
        openTrackedRef.current = true
        trackEvent(METRICS.APP_OPEN, { permissions: appPermissions(latest.current.app).join(' '), global: latest.current.app.isGlobal })
      }
      latest.current.attempts.show('ready')
    },
    onRefusal: (refusal) => {
      if ((PAGE_REFUSALS as readonly string[]).includes(refusal)) {
        latest.current.attempts.endAttempt('gone')
        latest.current.onRefusal(refusal as PageRefusal)
        return
      }
      latest.current.attempts.show('refused')
    },
    onTimeout: () => latest.current.attempts.onBroken('timeout'),
    onFailed: () => latest.current.attempts.onBroken('failed'),
  }

  if (mount.sameOrigin) {
    return <Notice className={className} text={t('apps.frame.sameOrigin')} />
  }
  if (state === 'reloading') {
    return <div className={className} />
  }
  const sessionChanged = state === 'session_changed' || session.token !== mount.token
    || (session.userId !== null && mountUserId !== null && session.userId !== mountUserId)
  if (sessionChanged) {
    return (
      <Notice className={className} text={t('apps.frame.sessionChanged')}>
        <Button variant="outline" onClick={() => window.location.reload()}>{t('apps.frame.reload')}</Button>
      </Notice>
    )
  }
  if (state === 'gone') {
    return <div className={className} />
  }
  if (state === 'reset_failed') {
    return (
      <Notice className={className} text={t('apps.frame.resetFailed')}>
        <div className="flex flex-wrap justify-center gap-2">
          <Button variant="outline" disabled={!online} onClick={attempts.retry}>{t('apps.frame.retry')}</Button>
          <Button variant="outline" disabled={!online} onClick={() => attempts.openFrame(true)}>{t('apps.frame.openAnyway')}</Button>
        </div>
      </Notice>
    )
  }
  if (state === 'failed' || state === 'timeout' || state === 'refused') {
    return (
      <Notice className={className} text={t(state === 'timeout' ? 'apps.frame.timeout' : 'apps.frame.failed')}>
        <Button variant="outline" disabled={!online} onClick={attempts.retry}>{t('apps.frame.retry')}</Button>
      </Notice>
    )
  }
  if (frame === null || state === 'resetting' || mountUserId === null || mount.token === null || waitsForUser) {
    return (
      <div className={cn('flex h-full w-full items-center justify-center', className)}>
        <CoinLoader />
      </div>
    )
  }
  return (
    <div className={cn('relative h-full w-full', className)}>
      <FrameInstance
        key={frame.key}
        src={frame.src}
        title={app.name}
        visible={state === 'ready'}
        deps={deps}
        mountBinding={mountBinding}
        sessionHolds={sessionHolds}
        onUnbound={() => attempts.show('refused')}
        controllerRef={controllerRef}
      />
      {state === 'starting' && (
        <div className="absolute inset-0 flex items-center justify-center">
          <CoinLoader />
        </div>
      )}
    </div>
  )
}

function samePermissions(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((p, i) => p === b[i])
}

function Notice({ text, className, children }: { text: string; className?: string; children?: JSX.Element }) {
  return (
    <div className={cn('flex h-full w-full flex-col items-center justify-center gap-3 p-6 text-center', className)}>
      <p className="text-sm text-muted-foreground">{text}</p>
      {children}
    </div>
  )
}
