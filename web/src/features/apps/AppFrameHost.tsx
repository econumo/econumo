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
import { OfflineNotice } from '@/components/OfflineNotice'
import { Button } from '@/components/ui/button'
import { onBeforeAppLockReload, useLockStore } from '@/features/appLock/lockStore'
import { userAiActive, useUserData } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { appsIssuer, backendHost, isAiDecisionsEnabled, isAiEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { getSessionUserId, getToken } from '@/lib/storage'
import { cn } from '@/lib/utils'
import { AppLoader } from './AppLoader'
import { oweReset, type ResetResult } from './codeReset'
import { appRefusalOf, type AppRefusal } from './errors'
import { createFrameController, type FrameController, type FrameControllerDeps, type TransportBinding } from './frameController'
import { accessOf, authorityEpoch, authorityOf, authorityTick, exemptFrame, grantOf, onAppKeysChanged, onEpochMove, readRepair, readStop } from './appKeys'
import { applyRefusal, AUTHORITATIVE_REFUSALS } from './authority'
import { requestAppsRefetch, requestFreshAnswer, useListOffline } from './connectivity'
import { setLauncherOverride } from './launcherStore'
import { answerState, applicableEntry, lastAppliedAnswer, subscribeAnswers, whenSettled } from './listAnswer'
import { onDrop } from './listState'
import { codeAnswerRetires, createSavedFrame, initCheck, pinFrame, type FramePin, type RemoveReason, type SavedFrame } from './savedFrame'
import { entryOf } from './savedEligibility'
import { markSuspect, type SavedLauncher, type SavedRecord } from './savedStore'
import type { DeliveryCandidate } from './savedTypes'
import { sessionHashNow } from './sessionHash'
import { appGranted, appOffline, appPermissions } from './queries'
import { useFrameAttempts } from './useFrameAttempts'
import { FRAME_READY_TIMEOUT_MS, FRAME_SANDBOX, isShellOrigin, shellOrigins, USER_WAIT_MS, type AppTheme, type InitPayload } from './protocol'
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
  // The unfrozen entry of the applied list answer: every saved-data and authority check reads it,
  // never the settings popup's frozen copy. Null while no applicable answer stands.
  liveApp?: AppDto | null
  // A frame opened under approval '' got its first code: the approval it named stands in for ''.
  onMaterialized?: (approval: string) => void
  // 'offline': opened from `record` while the list is unreachable; the same host turns 'online'
  // when an answer after the latest drop shows the identity it was opened with.
  mode: 'online' | 'offline'
  record: SavedRecord | null
  // Whether the app itself is shown (starting or running), not a notice in its place.
  onFrameShown?: (shown: boolean) => void
  // Whether the user sees the app: false under the loader too, and once the host is gone.
  frameShownRef?: { current: boolean }
  // When the page opened: the loader's one deadline. Defaults to the host's own mount.
  loaderSince?: number
  // Opened from the record while the view's own list answer was pending: the open counts once the
  // list decides, online at the hand-over or offline once the list is unreachable.
  early?: boolean
}

// One per iframe element: its transport binding and the saved-data state pinned at its mount.
interface FrameSlot {
  binding: TransportBinding
  saved: SavedFrame | null
  ready: Promise<SavedFrame | null>
  candidate: DeliveryCandidate | null
  // What the last posted init carried; undefined before the first one.
  posted: DeliveryCandidate | null | undefined
  // The controller stopped (a refusal, a timeout, a failure) or the host retired the frame.
  ended: boolean
  // This frame's own code answer is being applied: its controller answers the app first.
  answering: boolean
  closed: boolean
  // Opened from the record while offline; false again once the host is back online and re-pinned.
  offline: boolean
  // Opened offline: its first ready counts as an offline open.
  openedOffline: boolean
  // The reopen after an automatic reset.
  autoReopen: boolean
  // Moved by the reconnect: a pin started under an older one installs nothing, and an init that
  // waited across it starts over from the current saved frame.
  pinGen: number
  // Said ready as an early open: counted only while it is still the host's frame.
  earlyReady: boolean
}


const PAGE_REFUSALS: readonly AppRefusal[] = ['not_approved', 'manifest_changed', 'not_found', 'not_installed', 'not_for_server']
const APP_ROUTES_KEPT = 20

type SessionBinding = Pick<TransportBinding, 'appId' | 'origin' | 'token' | 'userId' | 'backend'>

type HostDeps = Omit<FrameControllerDeps, 'post' | 'frameWindow' | 'transportBinding'>

interface FrameInstanceProps {
  src: string
  title: string
  visible: boolean
  autoReopen: boolean
  // Ready, but held transparent while the app draws its init: an invisible cross-origin frame
  // gets one animation frame a second in Firefox, so it would draw late.
  drawing: boolean
  deps: (slot: FrameSlot) => HostDeps
  openSlot: (binding: TransportBinding, autoReopen: boolean) => FrameSlot
  closeSlot: (slot: FrameSlot) => void
  mountBinding: () => SessionBinding | null
  sessionHolds: (binding: TransportBinding) => boolean
  onUnbound: () => void
  controllerRef: { current: FrameController | null }
}

function FrameInstance({ src, title, visible, autoReopen, drawing, deps, openSlot, closeSlot, mountBinding, sessionHolds, onUnbound, controllerRef }: FrameInstanceProps) {
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const depsRef = useRef(deps)
  depsRef.current = deps
  const slotFns = useRef({ openSlot, closeSlot })
  slotFns.current = { openSlot, closeSlot }

  useEffect(() => {
    const session = mountBinding()
    const source = iframeRef.current?.contentWindow ?? null
    if (session === null || source === null) {
      onUnbound()
      return
    }
    const binding: TransportBinding = Object.freeze({ ...session, frameId: uuidv7(), source })
    const slot = slotFns.current.openSlot(binding, autoReopen)
    const d = () => depsRef.current(slot)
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
      onReveal: () => d().onReveal(),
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
      slotFns.current.closeSlot(slot)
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
      inert={drawing}
      className={cn('h-full w-full border-0', drawing ? 'opacity-0' : !visible && 'invisible')}
    />
  )
}

// Resolves on the next answer, epoch move or key change, or after `withinMs`.
function nextAuthorityChange(withinMs: number): Promise<void> {
  return new Promise((resolve) => {
    const offs: Array<() => void> = []
    const done = () => {
      clearTimeout(timer)
      for (const off of offs) {
        off()
      }
      resolve()
    }
    const timer = setTimeout(done, withinMs)
    offs.push(subscribeAnswers(done), onEpochMove(done), onAppKeysChanged(done))
  })
}

function aiMayBeOffered(app: AppDto): boolean {
  return appGranted(app).includes('ai') && (isAiEnabled() || isAiDecisionsEnabled())
}

// userAiActive reads an absent user as on: without a loaded user, AI stays off.
function initAi(app: AppDto, user: CurrentUserDto | undefined): InitPayload['ai'] {
  const allowed = appGranted(app).includes('ai') && user !== undefined && userAiActive(user)
  return { ask: allowed && isAiEnabled(), decisions: allowed && isAiDecisionsEnabled() }
}

export function AppFrameHost({ app, path, onAppRoute, routeSync = 0, onRefusal, className, resetRef, holdFrame = false, liveApp, onMaterialized, mode, record, onFrameShown, frameShownRef, loaderSince, early = false }: AppFrameHostProps): JSX.Element {
  const { t, i18n } = useTranslation()
  const { resolvedTheme } = useTheme()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const browserOnline = useOnline()
  const user = useUserData()
  const session = useSessionSnapshot()
  const [mountedAt] = useState(() => Date.now())
  const since = loaderSince ?? mountedAt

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
  // One open event per host, whatever frames it opens later.
  const openCountedRef = useRef(false)
  // A drop takes the frame offline until an answer after it shows the app as the frame holds it;
  // the 4 s opening fallback alone does not.
  const [dropped, setDropped] = useState(false)
  const online = mode === 'online' && browserOnline && !dropped
  const onlineRef = useRef(online)
  onlineRef.current = online
  const [deliveries, setDeliveries] = useState(0)
  const listOffline = useListOffline(queryClient, app.id)
  const attempts = useFrameAttempts({ app, path, online, listOffline, holdFrame, onAppRoute, controllerRef, appRoutesRef })
  const { frame, state } = attempts
  const latest = useRef({ app, liveApp, path, theme, language: i18n.language, mountUserId, onAppRoute, onRefusal, onMaterialized, user: user.data, attempts, mode, record, early, listOffline })
  latest.current = { app, liveApp, path, theme, language: i18n.language, mountUserId, onAppRoute, onRefusal, onMaterialized, user: user.data, attempts, mode, record, early, listOffline }
  const slotRef = useRef<FrameSlot | null>(null)
  const [hidden, setHidden] = useState(false)
  // The key of the frame whose controller said it may be shown.
  const [revealedKey, setRevealedKey] = useState<number | null>(null)
  // Keyed by the frame it ended: a later attempt that ends otherwise must not keep this text.
  const [deletionPending, setDeletionPending] = useState<number | null>(null)

  // Buttons and Reset app follow the browser, as a user's own retry should.
  const retryable = mode === 'online' && browserOnline
  const resetOffered = appOffline(app) && retryable && !mount.sameOrigin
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

  // The live entry: the prop, or the applied answer when the parent passes none.
  // Read from the applied answer itself outside render: the prop is a render-time snapshot.
  function liveEntry(): AppDto | null {
    return applicableEntry(lastAppliedAnswer(queryClient), mount.app.id) ?? latest.current.liveApp ?? null
  }

  function grantHolds(slot?: FrameSlot): boolean {
    const current = latest.current.app
    const was = mount.app
    // Not the page: a page change applies on the next open.
    const frozenHolds = current.isInstalled && current.isApproved && current.id === was.id && current.origin === was.origin
      && samePermissions(appPermissions(current), appPermissions(was)) && samePermissions(appGranted(current), appGranted(was))
    const pin = slot?.saved?.pin ?? null
    const live = liveEntry()
    if (slot !== undefined && live !== null && live.origin !== slot.binding.origin) {
      return false
    }
    if (!frozenHolds || pin === null || live === null) {
      return frozenHolds
    }
    if (pin.fields.origin !== slot!.binding.origin) {
      return false
    }
    const own = { ...pin.fields, approval: slot!.saved!.approval }
    const fields = authorityOf(entryOf(live))
    const seen = pin.emptyApproval && fields.approval === '' ? { ...fields, approval: own.approval } : fields
    return grantOf(seen) === grantOf(own)
  }

  function mountBinding(): SessionBinding | null {
    const token = getToken()
    const userId = effectiveUserId()
    // Offline the binding comes from the record the view checked, not from a list entry.
    const holds = latest.current.mode === 'offline' ? latest.current.record !== null : grantHolds()
    if (token === null || userId === null || useLockStore.getState().locked || !holds) {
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
    controllerRef.current?.setOnline(online)
  }, [online])

  useEffect(() => {
    const offDrop = onDrop(() => {
      setDropped(true)
      controllerRef.current?.noteDrop()
    })
    // Each answer once its results are published: before that its states are only 'pending'.
    let seen = lastAppliedAnswer(queryClient)?.results ?? null
    const offAnswers = subscribeAnswers(() => {
      const answer = lastAppliedAnswer(queryClient)
      if (answer !== null && answer.results !== null && answer.results !== seen) {
        seen = answer.results
        slotRef.current?.saved?.noteAnswer(answer)
      }
      // Applicable means after the latest drop; an identity that differs is the view's to replace.
      const slot = slotRef.current
      if (applicableEntry(answer, mount.app.id) !== null && (slot === null || grantHolds(slot))) {
        setDropped(false)
      }
    })
    return () => {
      offDrop()
      offAnswers()
    }
    // grantHolds reads refs and the applied answer; the mounted app never changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [queryClient])

  // Back online after an offline view ended: the app opens again, through a reset it owes.
  useEffect(() => {
    if (online && state === 'offline') {
      latest.current.attempts.openFrame()
    }
  }, [online, state])

  // Back online with the frame opened offline still running: the same iframe signs in again,
  // pinned now from the live entry so that a code after this reconnect may save.
  useEffect(() => {
    const slot = slotRef.current
    if (mode !== 'online' || slot === null || !slot.offline || slot.ended || slot.closed) {
      return
    }
    slot.offline = false
    const gen = ++slot.pinGen
    const before = slot.saved
    slot.ready = pinSlot(slot).then((pin) => {
      if (slot.pinGen !== gen) {
        return slot.ready
      }
      if (pin === null || slot.closed) {
        return before
      }
      const next = openSaved(slot, pin, 'online')
      if (slot.posted !== undefined) {
        next.commitDelivery(slot.posted)
      }
      before?.dispose()
      return next
    }, () => (slot.pinGen === gen ? before : slot.ready))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode])

  useEffect(() => {
    const slot = slotRef.current
    if (slot !== null) {
      settleEarlyOpen(slot)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [mode, listOffline])

  // An offline view of saved data ends at the earlier of 7 days from its confirmation and 30 days
  // from the save; a frame that received nothing keeps running as it does online.
  useEffect(() => {
    if (online) {
      return
    }
    let timer: ReturnType<typeof setTimeout> | undefined
    const arm = () => {
      const slot = slotRef.current
      const saved = slot?.saved ?? null
      if (slot === null || saved === null || saved.delivered === null || slot.ended) {
        return
      }
      const left = saved.confirmDeadline() - Date.now()
      if (left > 0) {
        timer = setTimeout(arm, left)
        return
      }
      endOffline(slot)
    }
    arm()
    return () => clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [online, deliveries, frame?.key])

  const shown = frame !== null && (state === 'starting' || state === 'ready')
  useEffect(() => {
    onFrameShown?.(shown)
  }, [shown, onFrameShown])
  const seen = frame !== null && state === 'ready' && revealedKey === frame.key
  useEffect(() => {
    if (!frameShownRef) {
      return
    }
    frameShownRef.current = seen
    return () => {
      frameShownRef.current = false
    }
  }, [seen, frameShownRef])

  // A page restored from the back-forward cache, or shown again, may have missed a sign-out, a
  // lock or a withdrawal: the frame stays hidden until those still hold.
  useEffect(() => {
    let wasHidden = false
    const onHide = () => {
      wasHidden = true
      setHidden(true)
    }
    const onShow = () => {
      const slot = slotRef.current
      if (slot !== null && !resumable(slot)) {
        retire(slot, 'stop')
      }
      if (wasHidden) {
        wasHidden = false
        setHidden(false)
      }
    }
    const onPageShow = (e: PageTransitionEvent) => {
      if (e.persisted) {
        onShow()
      }
    }
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        onShow()
      }
    }
    window.addEventListener('pagehide', onHide)
    window.addEventListener('pageshow', onPageShow)
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      window.removeEventListener('pagehide', onHide)
      window.removeEventListener('pageshow', onPageShow)
      document.removeEventListener('visibilitychange', onVisibility)
    }
    // Registered for the host's lifetime; reads go through refs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function resumable(slot: FrameSlot): boolean {
    if (!sessionHolds(slot.binding)) {
      return false
    }
    const saved = slot.saved
    const pin = saved?.pin ?? null
    if (saved === null || pin === null) {
      return true
    }
    const stop = readStop(pin.appId)
    // As with the key listener: only a frame that holds data of the old stop value must go.
    if (pin.keys !== null && stop?.id !== pin.keys.stop.id && (saved.receivedSaved || saved.savedString) && exemptFrame(pin.appId) !== pin.frameId) {
      return false
    }
    if (stop !== null && saved.approval !== '' && accessOf(stop) !== accessOf({ ...pin.fields, approval: saved.approval })) {
      return false
    }
    return onlineRef.current || saved.delivered === null || Date.now() < saved.confirmDeadline()
  }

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

  function launcherOf(entry: AppDto): SavedLauncher {
    return { name: entry.name, icon: entry.icon, origin: entry.origin, page: entry.page, isGlobal: entry.isGlobal, notForServer: entry.notForServer, logo: entry.logo }
  }

  // Pinned from the applicable entry; a pin that raced an authority change, or found no
  // applicable answer, waits for the next change (asking for a fresh answer) within the frame's
  // own ready limit. Opened while the connection is down, the frame runs keyless: it saves
  // nothing and writes no authority from a copy no answer confirmed.
  async function pinSlot(slot: FrameSlot): Promise<FramePin | null> {
    const until = Date.now() + FRAME_READY_TIMEOUT_MS
    const stillValid = () => !slot.closed && !slot.ended && sessionHolds(slot.binding)
    if (slot.offline) {
      const r = latest.current.record
      if (r === null || r.appId !== slot.binding.appId || r.origin !== slot.binding.origin) {
        return null
      }
      const pin = await pinFrame(r, {
        frameId: slot.binding.frameId, token: slot.binding.token, userId: slot.binding.userId, issuer: appsIssuer(), client: queryClient,
      }, { epoch: authorityEpoch(r.appId), stillValid })
      return pin !== 'stale' && stillValid() && pin.fields.origin === slot.binding.origin ? pin : null
    }
    let asked = false
    while (stillValid() && Date.now() < until) {
      const appId = slot.binding.appId
      const entry = applicableEntry(lastAppliedAnswer(queryClient), appId)
      if (entry === null && onlineManager.isOnline()) {
        const state = answerState(lastAppliedAnswer(queryClient), appId).state
        if (state === 'pending') {
          await whenSettled(queryClient, appId, Math.max(0, until - Date.now()))
        } else {
          if (!asked) {
            asked = true
            requestFreshAnswer(queryClient, authorityTick())
          }
          await nextAuthorityChange(Math.max(0, until - Date.now()))
        }
        continue
      }
      if (entry === null) {
        const fields = authorityOf(entryOf(latest.current.app))
        if (fields.origin !== slot.binding.origin) {
          return null
        }
        return {
          frameId: slot.binding.frameId, appId: slot.binding.appId, userId: slot.binding.userId, issuer: appsIssuer(), token: slot.binding.token,
          sessionHash: sessionHashNow(), fields, keys: null, emptyApproval: fields.approval === '',
        }
      }
      // An answer that moved the app elsewhere is not this frame's: the document came from the binding's origin.
      const pin = entry.origin !== slot.binding.origin ? 'stale' : await pinFrame(entry, {
        frameId: slot.binding.frameId, token: slot.binding.token, userId: slot.binding.userId, issuer: appsIssuer(), client: queryClient,
      }, { epoch: authorityEpoch(entry.id), stillValid })
      if (pin !== 'stale') {
        return stillValid() && pin.fields.origin === slot.binding.origin ? pin : null
      }
      await nextAuthorityChange(Math.max(0, until - Date.now()))
    }
    return null
  }

  function openSaved(slot: FrameSlot, pin: FramePin, savedMode: 'online' | 'offline'): SavedFrame {
    const r = latest.current.record
    const launcher = savedMode === 'offline' && r !== null ? r.launcher : launcherOf(liveEntry() ?? latest.current.app)
    const saved = createSavedFrame(pin, {
      mode: savedMode,
      autoReopen: slot.autoReopen,
      launcher,
      client: queryClient,
      onRemove: (why) => retire(slot, why),
      onMaterialized: (approval) => latest.current.onMaterialized?.(approval),
    })
    slot.saved = saved
    if (slot.closed) {
      saved.dispose()
    }
    return saved
  }

  function openSlot(binding: TransportBinding, autoReopen: boolean): FrameSlot {
    const offline = latest.current.mode === 'offline'
    const slot: FrameSlot = {
      binding, saved: null, ready: Promise.resolve(null), candidate: null, posted: undefined, ended: false, answering: false, closed: false, offline, openedOffline: offline, autoReopen, pinGen: 0, earlyReady: false,
    }
    slot.ready = pinSlot(slot).then((pin) => {
      if (slot.pinGen !== 0) {
        return slot.ready
      }
      if (pin === null || slot.closed) {
        return null
      }
      return openSaved(slot, pin, offline ? 'offline' : 'online')
    }, () => (slot.pinGen === 0 ? null : slot.ready))
    slotRef.current = slot
    return slot
  }

  function countOpen(offline: boolean): void {
    if (openCountedRef.current) {
      return
    }
    openCountedRef.current = true
    if (offline) {
      trackEvent(METRICS.APP_OPEN_OFFLINE)
    } else {
      trackEvent(METRICS.APP_OPEN, { permissions: appPermissions(latest.current.app).join(' '), global: latest.current.app.isGlobal })
    }
  }

  function settleEarlyOpen(slot: FrameSlot): void {
    if (!slot.earlyReady || slot.ended || slot.closed || slotRef.current !== slot) {
      return
    }
    if (latest.current.mode === 'online') {
      countOpen(false)
    } else if (latest.current.listOffline) {
      countOpen(true)
    }
  }

  // Level 2 and an offline `failed`: the row the frame observed (also one its mount read finds only
  // later) is marked suspect, only while the frame's session and keys are still current. Never
  // awaited: the reopen does not wait for it, and the mark gives up at 1.5 s.
  function markObservedSuspect(slot: FrameSlot): void {
    void (async () => {
      const saved = await slot.ready
      const pin = saved?.pin ?? null
      const keys = pin?.keys ?? null
      if (saved === null || pin === null || keys === null) {
        return
      }
      const observed = await saved.readSettled()
      if (observed === null) {
        return
      }
      const current = () => getToken() === pin.token && sessionHashNow() === pin.sessionHash
        && readStop(pin.appId)?.id === keys.stop.id && readRepair(pin.appId) === keys.repair
      await markSuspect({ userId: pin.userId, issuer: pin.issuer, appId: pin.appId }, observed.savedAt, current)
    })().catch(() => undefined)
  }

  // The frame goes and the offline notice takes its place; the saved data stays.
  function endOffline(slot: FrameSlot): void {
    if (slot.closed || slotRef.current !== slot) {
      return
    }
    slot.ended = true
    controllerRef.current?.dispose()
    latest.current.attempts.endAttempt('offline')
  }

  function viewedOffline(slot: FrameSlot): boolean {
    return slot.offline || !onlineRef.current
  }

  function closeSlot(slot: FrameSlot): void {
    slot.closed = true
    slot.saved?.dispose()
    if (slotRef.current === slot) {
      slotRef.current = null
    }
  }

  // Takes the exact frame away (if it is still the one shown) and asks for the list again.
  function retire(slot: FrameSlot, why: RemoveReason | AppRefusal): void {
    if (slot.closed || slot.ended || slotRef.current !== slot) {
      return
    }
    if (slot.answering) {
      retireAfterController(slot, why)
      return
    }
    if (why === 'stop' && viewedOffline(slot)) {
      endOffline(slot)
      return
    }
    slot.ended = true
    controllerRef.current?.dispose()
    // A refusal is the page's to map; an absent app or a moved key is for the list to decide.
    if ((PAGE_REFUSALS as readonly string[]).includes(why)) {
      latest.current.attempts.endAttempt('gone')
      latest.current.onRefusal(why as PageRefusal)
      return
    }
    latest.current.attempts.show('refused')
    void requestAppsRefetch(queryClient)
  }

  // A controller handles a current attempt's refusal itself (reply, then dispose); only a refusal
  // the controller dropped as stale is left to retire here, once its handler had its turn.
  function retireAfterController(slot: FrameSlot, refusal: RemoveReason | AppRefusal): void {
    void Promise.resolve().then(() => undefined).then(() => undefined).then(() => {
      if (!slot.ended) {
        retire(slot, refusal)
      }
    })
  }

  const deps = (slot: FrameSlot): HostDeps => ({
    issueCode: async (req) => {
      const saved = slot.saved
      const token = slot.binding.token
      const fields = saved?.pin?.fields ?? authorityOf(entryOf(mount.app))
      const access = accessOf({ ...fields, approval: saved?.approval ?? fields.approval })
      try {
        const result = await issueAppCode(req)
        if (saved !== null && codeAnswerRetires(saved, queryClient, result.approval)) {
          retire(slot, 'stop')
        }
        return result
      } catch (err) {
        const refusal = appRefusalOf(err)
        slot.answering = true
        try {
          applyRefusal(queryClient, slot.binding.appId, refusal, { token, access })
        } finally {
          slot.answering = false
        }
        if (AUTHORITATIVE_REFUSALS.has(refusal)) {
          retireAfterController(slot, refusal)
        }
        throw err
      }
    },
    initPayload: async () => {
      let saved: SavedFrame | null
      let delivered: Awaited<ReturnType<SavedFrame['deliver']>>
      for (;;) {
        const gen = slot.pinGen
        saved = await slot.ready
        delivered = saved === null ? 'gone' : await saved.deliver(lastAppliedAnswer(queryClient))
        if (slot.pinGen === gen) {
          break
        }
      }
      if (saved === null || delivered === 'gone') {
        return 'abort'
      }
      const candidate = saved.pin?.fields.origin === slot.binding.origin ? delivered : null
      slot.candidate = candidate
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
        saved: candidate?.saved ?? null,
      }
      return { payload, candidate }
    },
    onInitPosted: (candidate) => {
      slot.posted = candidate
      slot.saved?.commitDelivery(candidate)
      setDeliveries((n) => n + 1)
    },
    onInitAborted: () => {
      if (slot.offline) {
        endOffline(slot)
        return
      }
      slot.ended = true
      latest.current.attempts.show('refused')
    },
    initStillValid: () => initCheck({ appId: slot.binding.appId, offline: slot.offline, delivering: slot.candidate !== null, keys: slot.saved?.pin?.keys ?? null }),
    // An early frame waits for an answer that usually hands it over online: its first ready gets the online limit.
    offlineMode: () => !onlineRef.current && !(latest.current.early && !latest.current.listOffline),
    isOnline: () => onlineRef.current,
    // After a reconnect the frame is pinned again: the code is noted on the frame that may save.
    onCode: async (approval, attempt) => {
      const saved = await slot.ready
      return saved === null ? 'refuse' : saved.noteCode(approval, attempt)
    },
    codeStillValid: (approval) => slot.saved?.codeStillValid(approval) ?? false,
    grantHolds: () => grantHolds(slot),
    onCodePosted: (approval, receivedAt) => slot.saved?.noteCodePosted(approval, receivedAt),
    onSave: (data) => slot.saved?.save(data),
    onWithdraw: () => void slot.saved?.withdraw(),
    onDrop: () => slot.saved?.noteDrop(),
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
    onLauncher: (text) => setLauncherOverride(latest.current.app.id, text, slot.saved?.launcherStopId() ?? null),
    onFirstReady: () => {
      if (latest.current.early) {
        slot.earlyReady = true
        settleEarlyOpen(slot)
      } else {
        countOpen(slot.openedOffline)
      }
      latest.current.attempts.show('ready')
    },
    onReveal: () => {
      if (slotRef.current === slot) {
        setRevealedKey(latest.current.attempts.frame?.key ?? null)
      }
    },
    onRefusal: (refusal) => {
      slot.ended = true
      if ((PAGE_REFUSALS as readonly string[]).includes(refusal)) {
        latest.current.attempts.endAttempt('gone')
        latest.current.onRefusal(refusal as PageRefusal)
        return
      }
      if (refusal === 'data_deletion_pending') {
        setDeletionPending(latest.current.attempts.frame?.key ?? null)
      }
      latest.current.attempts.show('refused')
    },
    onTimeout: () => {
      if (slot.offline) {
        endOffline(slot)
        return
      }
      slot.ended = true
      if (appOffline(latest.current.app) && onlineRef.current) {
        markObservedSuspect(slot)
      }
      latest.current.attempts.onBroken('timeout')
    },
    onFailed: () => {
      if (appOffline(latest.current.app)) {
        markObservedSuspect(slot)
      }
      if (slot.offline) {
        // A break offline says nothing about the code it ran: the next online open resets it.
        if (appOffline(latest.current.app)) {
          oweReset(latest.current.app.origin)
        }
        endOffline(slot)
        return
      }
      slot.ended = true
      latest.current.attempts.onBroken('failed')
    },
  })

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
  if (state === 'offline') {
    return (
      <div className={cn('flex h-full w-full flex-col', className)}>
        <OfflineNotice force className="m-4" />
      </div>
    )
  }
  if (state === 'reset_failed') {
    return (
      <Notice className={className} text={t('apps.frame.resetFailed')}>
        <div className="flex flex-wrap justify-center gap-2">
          <Button variant="outline" disabled={!retryable} onClick={attempts.retry}>{t('apps.frame.retry')}</Button>
          <Button variant="outline" disabled={!retryable} onClick={() => attempts.openFrame(true)}>{t('apps.frame.openAnyway')}</Button>
        </div>
      </Notice>
    )
  }
  if (state === 'refused' && frame !== null && deletionPending === frame.key) {
    return (
      <Notice className={className} text={t('errors.authserver.app_data_deletion_pending')}>
        <Button variant="outline" disabled={!retryable} onClick={attempts.retry}>{t('apps.frame.retry')}</Button>
      </Notice>
    )
  }
  if (state === 'failed' || state === 'timeout' || state === 'refused') {
    return (
      <Notice className={className} text={t(state === 'timeout' ? 'apps.frame.timeout' : 'apps.frame.failed')}>
        <Button variant="outline" disabled={!retryable} onClick={attempts.retry}>{t('apps.frame.retry')}</Button>
      </Notice>
    )
  }
  if (frame === null || state === 'resetting' || mountUserId === null || mount.token === null || waitsForUser) {
    return <AppLoader since={since} className={cn('flex h-full w-full items-center justify-center', className)} />
  }
  const drawing = state === 'ready' && !seen
  return (
    <div className={cn('relative h-full w-full', className)}>
      <FrameInstance
        key={frame.key}
        src={frame.src}
        title={app.name}
        visible={state === 'ready' && !drawing && !hidden}
        drawing={drawing && !hidden}
        autoReopen={frame.autoReopen}
        deps={deps}
        openSlot={openSlot}
        closeSlot={closeSlot}
        mountBinding={mountBinding}
        sessionHolds={sessionHolds}
        onUnbound={() => attempts.show('refused')}
        controllerRef={controllerRef}
      />
      {(state === 'starting' || drawing) && <AppLoader since={since} className="absolute inset-0 flex items-center justify-center" />}
    </div>
  )
}

function samePermissions(a: readonly string[], b: readonly string[]): boolean {
  const x = [...a].sort()
  const y = [...b].sort()
  return x.length === y.length && x.every((p, i) => p === y[i])
}

function Notice({ text, className, children }: { text: string; className?: string; children?: JSX.Element }) {
  return (
    <div className={cn('flex h-full w-full flex-col items-center justify-center gap-3 p-6 text-center', className)}>
      <p className="text-sm text-muted-foreground">{text}</p>
      {children}
    </div>
  )
}
