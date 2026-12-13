import { useCallback, useEffect, useState } from 'react'
import { toast } from 'sonner'
import i18n from '@/app/i18n'
import type { WebPushChannelDto } from '@/api/dto/notification'
import { METRICS, trackEvent } from '@/lib/metrics'
import { turnOffPush, turnOnPush, type TurnOnResult } from './operations'
import { readPushState, type PushState } from './store'
import { isBrave, pushSupport, upcomingWorker, workerSupportsPush } from './support'
import { usePushContext } from './usePushContext'
import { isRegistrationSettled, whenRegistered } from '@/lib/serviceWorker'

export function isPushOnHere(state: PushState, channel: WebPushChannelDto | null | undefined): boolean {
  const remembered = state.remembered
  return !!remembered && !!channel?.devices.some((d) => d.id === remembered.deviceId && d.state === 'active' && d.thisSession)
}

export function useThisDevice(channel: WebPushChannelDto | null | undefined, refresh: () => Promise<void>) {
  const ctx = usePushContext()
  const [workerOk, setWorkerOk] = useState<boolean | null>(null)
  const [busy, setBusy] = useState(false)
  const [denied, setDenied] = useState(false)
  const [serviceRefused, setServiceRefused] = useState<'brave' | 'other' | null>(null)
  const [, rerender] = useState(0)
  const support = pushSupport()

  useEffect(() => {
    if (support !== 'supported') {
      return
    }
    let live = true
    let latest = 0
    const watched = new Set<ServiceWorker>()
    const check = () => {
      const run = ++latest
      void workerSupportsPush().then(async (ok) => {
        // a first visit's worker is still installing: it is checked again once it moves on
        const next = ok ? null : await upcomingWorker()
        if (!live || run !== latest) return
        if (next) {
          setWorkerOk(null)
          if (!watched.has(next)) {
            watched.add(next)
            next.addEventListener('statechange', check)
          }
          return
        }
        // before the page has registered its worker there is nothing to answer yet
        setWorkerOk(ok || isRegistrationSettled() ? ok : null)
      })
    }
    const container = navigator.serviceWorker as ServiceWorkerContainer | undefined
    // the page registers its worker only on load, which can come after this first check
    void whenRegistered().then(() => {
      if (live) check()
    })
    check()
    // the first visit after a deploy is still controlled by the old worker, which never answers;
    // the new one takes over seconds later
    container?.addEventListener('controllerchange', check)
    return () => {
      live = false
      container?.removeEventListener('controllerchange', check)
      for (const worker of watched) worker.removeEventListener('statechange', check)
    }
  }, [support])

  const state = ctx ? readPushState(ctx.userId) : {}
  const remembered = state.remembered
  const on = isPushOnHere(state, channel)
  const permission: NotificationPermission | 'none' = typeof Notification === 'undefined' ? 'none' : Notification.permission

  const settle = useCallback(async () => {
    await refresh()
    rerender((n) => n + 1)
  }, [refresh])

  // requestPermission must run inside the click itself: a prompt after an await is refused as not user-initiated.
  // Resolves once this device's enrolment settled and the channel was read again; null when nothing started.
  const turnOn = (): Promise<TurnOnResult | null> => {
    if (!ctx || busy) {
      return Promise.resolve(null)
    }
    const asked = Notification.requestPermission()
    setBusy(true)
    setDenied(false)
    return turnOnPush(ctx, asked)
      .then(async (result) => {
        if (result === 'denied') setDenied(true)
        // kept until the answer arrives: the push prompt stays on screen through a retry
        setServiceRefused(result === 'service' ? ((await isBrave()) ? 'brave' : 'other') : null)
        if (result === 'failed') toast.error(i18n.t('common.app.error'))
        if (result === 'on') trackEvent(METRICS.NOTIFICATION_CHANNEL_CONNECT, { provider: 'webpush' })
        return result
      })
      .catch((): TurnOnResult => {
        toast.error(i18n.t('common.app.error'))
        return 'failed'
      })
      .then(async (result) => {
        setBusy(false)
        await settle().catch(() => undefined)
        return result
      })
  }

  const turnOff = () => {
    if (!ctx || busy) {
      return
    }
    setBusy(true)
    void turnOffPush(ctx)
      .then(() => trackEvent(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'webpush' }))
      .catch(() => toast.error(i18n.t('common.app.error')))
      .finally(() => {
        setBusy(false)
        void settle()
      })
  }

  // a refusal says nothing once permission was taken back or push came on (a repair, another tab)
  const refusal = permission === 'granted' && !on ? serviceRefused : null
  return { ctx, support, workerOk, on, remembered, pending: state.pending, pendingRemoval: state.pendingRemoval, permission, busy, denied, serviceRefused: refusal, turnOn, turnOff, settle, setBusy }
}
