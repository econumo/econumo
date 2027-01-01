import { useEffect, useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import { onlineManager } from '@tanstack/react-query'
import type { AppDto } from '@/api/dto/apps'
import { METRICS, trackEvent } from '@/lib/metrics'
import { analyticsAppId } from './appFields'
import { isResetOwed, oweReset, resetBeforeOpen, runOwedReset, type ResetResult } from './codeReset'
import type { FrameController } from './frameController'
import { appOffline, resetAppAndRows, resetAppReported, type AppResetOutcome } from './queries'
import { onDrop } from './listState'
import { appFrameSrc } from './protocol'

// 'failed' and 'timeout' are the app's own breaks; 'refused' is a frame Econumo
// would not start or keep (a refused code, an invalid address, no live binding). 'offline' is an
// offline view of saved data that ended: only the list coming back opens the app again.
export type HostState = 'starting' | 'ready' | 'timeout' | 'failed' | 'refused' | 'resetting' | 'reset_failed'
  | 'session_changed' | 'reloading' | 'gone' | 'offline'
export type ResetReason = 'owed' | 'auto' | 'retry' | 'settings'

export interface FrameAttempt {
  key: number
  src: string
  // The one reopen after an automatic reset: it gets no saved data and never saves.
  autoReopen: boolean
}

interface FrameAttemptsInput {
  app: AppDto
  path: string
  // The frame's own connectivity: the browser, and the list since the latest drop.
  online: boolean
  // The list reads offline for this app (also while the browser is online): a reset that would
  // erase the only readable copy waits.
  listOffline: boolean
  holdFrame: boolean
  onAppRoute?: (path: string, replace: boolean) => void
  controllerRef: { current: FrameController | null }
  // The routes the running frame reported that the address has not caught up with.
  appRoutesRef: { current: string[] }
}

export interface FrameAttempts {
  frame: FrameAttempt | null
  state: HostState
  // The path the frame was opened at, then wherever the address moves it.
  framePath(): string
  openFrame(anyway?: boolean): void
  startReset(reason: ResetReason): Promise<ResetResult>
  onBroken(kind: 'timeout' | 'failed'): void
  // Try again of the notice the host shows.
  retry(): void
  show(state: 'ready' | 'refused'): void
  // Ends the current attempt: a result still running for it changes nothing.
  endAttempt(state: 'session_changed' | 'reloading' | 'gone' | 'reset_failed' | 'offline'): void
}

/** The host's frame, one attempt at a time: each reset and each end starts a new one. */
export function useFrameAttempts(input: FrameAttemptsInput): FrameAttempts {
  const { app, path, holdFrame, controllerRef, appRoutesRef } = input
  const [origin] = useState(app.origin)
  const [start] = useState((): 'owed' | 'held' | 'open' => {
    if (appOffline(app) && input.online && !input.listOffline && resetBeforeOpen(app.origin)) {
      return 'owed'
    }
    return holdFrame ? 'held' : 'open'
  })
  const [frame, setFrame] = useState<FrameAttempt | null>(() => {
    const src = start === 'open' ? appFrameSrc(app.origin, path) : null
    return src === null ? null : { key: 0, src, autoReopen: false }
  })
  const [state, setState] = useState<HostState>(() => {
    if (start === 'owed') {
      return 'resetting'
    }
    return start === 'open' && frame === null ? 'refused' : 'starting'
  })

  const now = { ...input, frame, state, startReset }
  const latest = useRef(now)
  latest.current = now

  const attemptRef = useRef(0)
  // The attempt whose reset is running, read by the connection listener
  // before the state it set has rendered.
  const resettingRef = useRef<number | null>(null)
  const aliveRef = useRef(false)
  const frameKeyRef = useRef(0)
  const framePathRef = useRef(path)
  const heldRef = useRef<{ anyway: boolean; autoReopen: boolean } | null>(start === 'held' ? { anyway: false, autoReopen: false } : null)
  // Only online breaks of an app with offline: true count: a break offline
  // says nothing about the cached code.
  const breaksRef = useRef(0)
  const openedAnywayRef = useRef(false)
  const retryResetsRef = useRef(false)

  function openFrame(anyway = false, autoReopen = false): void {
    const current = latest.current.app
    if (!anyway && appOffline(current) && latest.current.online && !latest.current.listOffline && resetBeforeOpen(current.origin)) {
      void startReset('owed')
      return
    }
    openedAnywayRef.current = anyway
    setState('starting')
    if (latest.current.holdFrame) {
      heldRef.current = { anyway, autoReopen }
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
    const src = appFrameSrc(origin, framePath)
    if (src === null) {
      setFrame(null)
      setState('refused')
      return
    }
    frameKeyRef.current += 1
    setFrame({ key: frameKeyRef.current, src, autoReopen })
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
    resettingRef.current = attempt
    if (latest.current.holdFrame && appRoutesRef.current.length > 0) {
      // The routes the old frame reported under the popup would outlive it:
      // reporting the address's own path as the app's makes the page drop them.
      latest.current.onAppRoute?.(latest.current.path, true)
    }
    appRoutesRef.current = []
    if (reason === 'settings') {
      // Reset app reopens at the address's path; a break after it is broken again.
      breaksRef.current = Math.min(breaksRef.current, 1)
    }
    if (reason === 'auto') {
      trackEvent(METRICS.APP_RESET, { app: analyticsAppId(origin), source: 'auto' })
    }
    // A new id for every Try again would start the count of failed runs over. Reset app owes
    // its own, with the rows it deletes.
    if (reason !== 'owed' && reason !== 'settings' && !(reason === 'retry' && isResetOwed(origin))) {
      oweReset(origin)
    }
    const run: Promise<AppResetOutcome> = reason === 'settings'
      ? resetAppAndRows({ id: latest.current.app.id, origin })
      : runOwedReset(origin).then((code) => ({ code, rows: true }))
    void run.then(({ code }) => {
      if (!aliveRef.current || attemptRef.current !== attempt) {
        return
      }
      resettingRef.current = null
      if (code === 'done') {
        openFrame(false, reason === 'auto')
      } else if (!appOffline(latest.current.app)) {
        openFrame()
      } else {
        setState('reset_failed')
      }
    })
    return run.then(resetAppReported)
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

  function retry(): void {
    const current = latest.current.state
    const resets = current === 'reset_failed' || (current !== 'refused' && retryResetsRef.current)
    // An app whose offline turned false meanwhile has no reset to run.
    if (resets && appOffline(latest.current.app)) {
      void startReset('retry')
    } else {
      openFrame()
    }
  }

  function endAttempt(next: 'session_changed' | 'reloading' | 'gone' | 'reset_failed' | 'offline'): void {
    attemptRef.current += 1
    setState(next)
  }

  useEffect(() => {
    aliveRef.current = true
    // StrictMode's second run joins the same run in runOwedReset, and only
    // its own, newer attempt applies the result.
    if (start === 'owed') {
      void latest.current.startReset('owed')
    }
    return () => {
      aliveRef.current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (!holdFrame && heldRef.current !== null) {
      openFrame(heldRef.current.anyway, heldRef.current.autoReopen)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [holdFrame])

  const followedPathRef = useRef(path)
  useEffect(() => {
    if (followedPathRef.current !== path) {
      followedPathRef.current = path
      framePathRef.current = path
    }
  }, [path])

  useEffect(() => {
    // An app whose offline turned false meanwhile is left to its run: the
    // failure then opens the frame. A list attempt without a response is a drop
    // too, with the browser still online.
    const dropped = () => {
      if (resettingRef.current !== null && resettingRef.current === attemptRef.current && appOffline(latest.current.app)) {
        endAttempt('reset_failed')
      }
    }
    const offOnline = onlineManager.subscribe((isOnline) => {
      if (!isOnline) {
        dropped()
      }
    })
    const offDrop = onDrop(dropped)
    return () => {
      offOnline()
      offDrop()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return {
    frame,
    state,
    framePath: () => framePathRef.current,
    openFrame,
    startReset,
    onBroken,
    retry,
    show: setState,
    endAttempt,
  }
}
