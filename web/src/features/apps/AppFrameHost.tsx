import { useEffect, useRef, useState, type JSX } from 'react'
import { flushSync } from 'react-dom'
import { useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { useTheme } from 'next-themes'
import { onlineManager, useQueryClient } from '@tanstack/react-query'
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
import { isResetOwed, oweReset, runOwedReset, type ResetResult } from './codeReset'
import type { AppRefusal } from './errors'
import { createFrameController, type FrameBinding, type FrameController, type FrameControllerDeps } from './frameController'
import { setLauncherOverride } from './launcherStore'
import { appGranted, appOffline, appPermissions } from './queries'
import { appFrameSrc, FRAME_SANDBOX, isShellOrigin, shellOrigins, USER_WAIT_MS, type AppTheme, type InitPayload } from './protocol'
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

// 'failed' and 'timeout' are the app's own breaks; 'refused' is a frame Econumo
// would not start or keep (a refused code, an invalid address, no live binding).
type HostState = 'starting' | 'ready' | 'timeout' | 'failed' | 'refused' | 'resetting' | 'reset_failed'
  | 'session_changed' | 'reloading' | 'gone'
type ResetReason = 'owed' | 'auto' | 'retry' | 'settings'

const PAGE_REFUSALS: readonly AppRefusal[] = ['not_approved', 'manifest_changed', 'not_found', 'not_installed', 'not_for_server']
const APP_ROUTES_KEPT = 20

interface FrameInstanceProps {
  src: string
  title: string
  visible: boolean
  deps: Omit<FrameControllerDeps, 'post' | 'frameWindow' | 'liveBinding'>
  liveBinding: () => FrameBinding | null
  onUnbound: () => void
  controllerRef: { current: FrameController | null }
}

function FrameInstance({ src, title, visible, deps, liveBinding, onUnbound, controllerRef }: FrameInstanceProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const depsRef = useRef(deps)
  depsRef.current = deps

  useEffect(() => {
    const binding = liveBinding()
    if (binding === null) {
      onUnbound()
      return
    }
    const d = () => depsRef.current
    const controller = createFrameController(binding, {
      post: (message) => iframeRef.current?.contentWindow?.postMessage(message, binding.origin),
      frameWindow: () => iframeRef.current?.contentWindow ?? null,
      liveBinding,
      issueCode: (req) => d().issueCode(req),
      initPayload: () => d().initPayload(),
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
  const [start] = useState((): 'owed' | 'held' | 'open' => {
    if (appOffline(app) && onlineManager.isOnline() && isResetOwed(app.origin)) {
      return 'owed'
    }
    return holdFrame ? 'held' : 'open'
  })
  const [frame, setFrame] = useState<FrameAttempt | null>(() => {
    const src = start === 'open' ? appFrameSrc(app.origin, path) : null
    return src === null ? null : { key: 0, src }
  })
  const userCandidate = getSessionUserId() ?? user.data?.id ?? null
  const [mountUserId, setMountUserId] = useState<string | null>(userCandidate)
  if (mountUserId === null && userCandidate !== null) {
    setMountUserId(userCandidate)
  }
  const [state, setState] = useState<HostState>(() => {
    if (start === 'owed') {
      return 'resetting'
    }
    return start === 'open' && frame === null ? 'refused' : 'starting'
  })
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
  const now = { app, path, theme, language: i18n.language, mountUserId, onAppRoute, onRefusal, user: user.data, online, holdFrame, frame, state, startReset }
  const latest = useRef(now)
  latest.current = now

  // A result counts only while its attempt is the current one: every reset,
  // a session change and a page refusal start a new one.
  const attemptRef = useRef(0)
  const aliveRef = useRef(false)
  const frameKeyRef = useRef(0)
  // The path the frame was opened at, then wherever the address moves it.
  const framePathRef = useRef(path)
  const heldRef = useRef<{ anyway: boolean } | null>(start === 'held' ? { anyway: false } : null)
  // Only online breaks of an app with offline: true count: a break offline
  // says nothing about the cached code.
  const breaksRef = useRef(0)
  const openedAnywayRef = useRef(false)
  const retryResetsRef = useRef(false)

  function openFrame(anyway = false): void {
    const current = latest.current.app
    if (!anyway && appOffline(current) && latest.current.online && isResetOwed(current.origin)) {
      void startReset('owed')
      return
    }
    openedAnywayRef.current = anyway
    setState('starting')
    if (latest.current.holdFrame) {
      heldRef.current = { anyway }
      setFrame(null)
      return
    }
    heldRef.current = null
    let framePath = latest.current.path
    appRoutesRef.current = []
    if (appOffline(current) && breaksRef.current >= 2 && framePath !== current.page) {
      framePath = current.page
      appRoutesRef.current = [framePath]
      latest.current.onAppRoute?.(framePath, true)
    }
    framePathRef.current = framePath
    const src = appFrameSrc(mount.app.origin, framePath)
    if (src === null) {
      setFrame(null)
      setState('refused')
      return
    }
    frameKeyRef.current += 1
    setFrame({ key: frameKeyRef.current, src })
  }

  function startReset(reason: ResetReason): Promise<ResetResult> {
    controllerRef.current?.dispose()
    heldRef.current = null
    const takeAway = () => {
      setFrame(null)
      setState('resetting')
    }
    // The frame must be gone before the reset page clears its worker.
    if (latest.current.frame !== null) {
      flushSync(takeAway)
    } else {
      takeAway()
    }
    const attempt = ++attemptRef.current
    if (latest.current.holdFrame && appRoutesRef.current.length > 0) {
      // The routes the old frame reported under the popup would outlive it:
      // reporting the address's own path as the app's makes the page drop them.
      latest.current.onAppRoute?.(latest.current.path, true)
    }
    appRoutesRef.current = []
    const origin = mount.app.origin
    if (reason !== 'owed') {
      oweReset(origin)
    }
    const run = runOwedReset(origin)
    void run.then((result) => {
      if (!aliveRef.current || attemptRef.current !== attempt) {
        return
      }
      if (result === 'done') {
        if (reason === 'auto') {
          trackEvent(METRICS.APP_RESET, { source: 'auto' })
        }
        openFrame()
      } else if (!appOffline(latest.current.app)) {
        openFrame()
      } else {
        setState('reset_failed')
      }
    })
    return run
  }

  function onBroken(kind: 'timeout' | 'failed'): void {
    const current = latest.current.app
    const repairable = appOffline(current) && latest.current.online
    if (kind === 'failed' && appOffline(current) && !latest.current.online) {
      oweReset(current.origin)
    }
    if (repairable) {
      breaksRef.current += 1
      if (breaksRef.current === 1 && !openedAnywayRef.current) {
        void startReset('auto')
        return
      }
    }
    retryResetsRef.current = repairable && breaksRef.current >= 2
    setState(kind)
  }

  useEffect(() => {
    aliveRef.current = true
    if (start === 'owed' && attemptRef.current === 0) {
      void latest.current.startReset('owed')
    }
    return () => {
      aliveRef.current = false
    }
    // Mount only; StrictMode's second run finds the reset already started.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (!holdFrame && heldRef.current !== null) {
      openFrame(heldRef.current.anyway)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [holdFrame])

  useEffect(() => onlineManager.subscribe((isOnline) => {
    if (!isOnline && latest.current.state === 'resetting') {
      attemptRef.current += 1
      setState('reset_failed')
    }
  }), [])

  const resetOffered = appOffline(app) && online && !mount.sameOrigin
    && state !== 'gone' && state !== 'session_changed' && state !== 'reloading'
  useEffect(() => {
    if (!resetRef || !resetOffered) {
      return
    }
    const reset = () => latest.current.startReset('settings')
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

  function liveBinding(): FrameBinding | null {
    const current = latest.current.app
    const token = getToken()
    const userId = effectiveUserId()
    if (token === null || userId === null || useLockStore.getState().locked) {
      return null
    }
    const was = mount.app
    if (!current.isInstalled || !current.isApproved || current.id !== was.id || current.origin !== was.origin
      || !samePermissions(appPermissions(current), appPermissions(was)) || !samePermissions(appGranted(current), appGranted(was))
      || current.page !== was.page) {
      return null
    }
    return { token, userId, backend: backendHost(), appId: current.id, origin: current.origin }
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
      attemptRef.current += 1
      setState(reloadingRef.current ? 'reloading' : 'session_changed')
    }
    const removeReloadListener = onBeforeAppLockReload(() => {
      if (sessionChangedSinceMount()) {
        endAppsSession(queryClient)
      }
      controllerRef.current?.dispose()
      attemptRef.current += 1
      reloadingRef.current = true
      flushSync(() => setState('reloading'))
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
    if (moved) {
      framePathRef.current = path
    }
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
    initPayload: (): InitPayload => ({
      issuer: appsIssuer(),
      clientId: latest.current.app.id,
      userId: effectiveUserId() ?? '',
      path: framePathRef.current,
      language: latest.current.language,
      theme: latest.current.theme,
      timezone: Intl.DateTimeFormat().resolvedOptions().timeZone,
      permissions: [...appGranted(latest.current.app)],
      ai: initAi(latest.current.app, latest.current.user),
    }),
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
    onLauncher: (text) => setLauncherOverride(latest.current.app.id, text),
    onFirstReady: () => {
      if (!openTrackedRef.current) {
        openTrackedRef.current = true
        trackEvent(METRICS.APP_OPEN, { permissions: appPermissions(latest.current.app).join(' '), global: latest.current.app.isGlobal })
      }
      setState('ready')
    },
    onRefusal: (refusal) => {
      if ((PAGE_REFUSALS as readonly string[]).includes(refusal)) {
        attemptRef.current += 1
        setState('gone')
        latest.current.onRefusal(refusal as PageRefusal)
        return
      }
      setState('refused')
    },
    onTimeout: () => onBroken('timeout'),
    onFailed: () => onBroken('failed'),
  }

  const retry = () => {
    if (state !== 'refused' && retryResetsRef.current) {
      void startReset('retry')
    } else {
      openFrame()
    }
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
          <Button variant="outline" disabled={!online} onClick={() => void startReset('retry')}>{t('apps.frame.retry')}</Button>
          <Button variant="outline" disabled={!online} onClick={() => openFrame(true)}>{t('apps.frame.openAnyway')}</Button>
        </div>
      </Notice>
    )
  }
  if (state === 'failed' || state === 'timeout' || state === 'refused') {
    return (
      <Notice className={className} text={t(state === 'timeout' ? 'apps.frame.timeout' : 'apps.frame.failed')}>
        <Button variant="outline" disabled={!online} onClick={retry}>{t('apps.frame.retry')}</Button>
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
        liveBinding={liveBinding}
        onUnbound={() => setState('refused')}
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

interface FrameAttempt {
  key: number
  src: string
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
