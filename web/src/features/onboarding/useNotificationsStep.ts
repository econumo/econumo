import { useCallback, useEffect, useState } from 'react'
import type { WebPushChannelDto } from '@/api/dto/notification'
import { isStandalone } from '@/features/install/installPrompt'
import { useNotificationSettings } from '@/features/notifications/queries'
import { readPushState } from '@/features/notifications/push/store'
import { pushSupport, workerSupportsPush } from '@/features/notifications/push/support'
import { usePushChannel } from '@/features/notifications/push/usePushChannel'
import { usePushContext } from '@/features/notifications/push/usePushContext'
import { isPushOnHere } from '@/features/notifications/push/useThisDevice'
import { useUserData } from '@/features/user/queries'
import { isDesktop } from '@/lib/config'
import { isPhone } from '@/lib/platform'
import { handoffPending, onboardingProgress } from './onboardingProgress'

export type NotificationsStepStatus = 'pending' | 'shown' | 'hidden' | 'error'
export type NotificationsStepScreen = 'install' | 'turnOn'

export interface NotificationsStepView {
  status: NotificationsStepStatus
  // install: a phone browser; turnOn: the installed app
  screen: NotificationsStepScreen
  handoffPending: boolean
  reminderOn: boolean
  reminderHour: number | null
  pushOnHere: boolean
  channel: WebPushChannelDto | null | undefined
  refreshChannel: () => Promise<void>
  // after an error: reads the channel and asks the worker again, under a fresh bound
  retry: () => void
}

// Onboarding waits on this step's status, so no read may hold it longer than this.
export const NOTIFICATIONS_CHECK_BOUND_MS = 5000

export function useNotificationsStep(): NotificationsStepView {
  const phone = isPhone() && !isDesktop()
  const { data: user } = useUserData()
  const progress = onboardingProgress(user)
  const active = phone && progress !== null
  const standalone = isStandalone()
  const { held, refresh } = usePushChannel(active)
  const settings = useNotificationSettings(undefined, active)
  const ctx = usePushContext()
  const [attempt, setAttempt] = useState(0)
  const [expiredAttempt, setExpiredAttempt] = useState<number | null>(null)
  const [worker, setWorker] = useState<{ attempt: number; ok: boolean } | null>(null)
  // the capability decision, kept for the attempt that made it: a read landing later never
  // swaps the step in or out mid-flow, only Try again (or a remount) decides afresh
  const [decided, setDecided] = useState<{ attempt: number; status: Exclude<NotificationsStepStatus, 'pending'> } | null>(null)

  useEffect(() => {
    if (!active) {
      return
    }
    const timer = setTimeout(() => setExpiredAttempt(attempt), NOTIFICATIONS_CHECK_BOUND_MS)
    return () => clearTimeout(timer)
  }, [active, attempt])

  useEffect(() => {
    if (!active || !standalone) {
      return
    }
    let live = true
    let latest = 0
    const check = () => {
      const run = ++latest
      void workerSupportsPush(NOTIFICATIONS_CHECK_BOUND_MS).then((ok) => {
        if (live && run === latest) setWorker({ attempt, ok })
      })
    }
    check()
    // the first visit after a deploy is still controlled by the old worker, which never answers
    const container = navigator.serviceWorker as ServiceWorkerContainer | undefined
    container?.addEventListener('controllerchange', check)
    return () => {
      live = false
      container?.removeEventListener('controllerchange', check)
    }
  }, [active, standalone, attempt])

  const { refetch } = settings
  const retry = useCallback(() => {
    setAttempt((n) => n + 1)
    void refresh()
    void refetch()
  }, [refresh, refetch])

  const channel = held?.channel
  const reminder = settings.data?.reminder
  const pushOnHere = ctx ? isPushOnHere(readPushState(ctx.userId), channel) : false
  const marker = handoffPending(progress)
  const capability = capabilityStatus()
  useEffect(() => {
    if (capability !== null && capability !== 'pending' && decided?.attempt !== attempt) {
      setDecided({ attempt, status: capability })
    }
  }, [capability, decided, attempt])

  const view = {
    screen: standalone ? ('turnOn' as const) : ('install' as const),
    handoffPending: marker,
    reminderOn: reminder?.enabled === true,
    reminderHour: reminder?.hour ?? null,
    pushOnHere,
    channel,
    refreshChannel: refresh,
    retry,
  }
  return { ...view, status: stepStatus() }

  function stepStatus(): NotificationsStepStatus {
    // the phone check comes first: a pending marker never lists the step on a desktop
    if (!phone) return 'hidden'
    if (user === undefined) return 'pending'
    if (progress === null) return 'hidden'
    // a pending hand-off stays reachable whatever the capability reads say until a confirmed write
    if (marker && !standalone) return 'shown'
    if (decided?.attempt === attempt) return decided.status
    return capability ?? 'pending'
  }

  // null: the checks in stepStatus decide before any capability read matters
  function capabilityStatus(): NotificationsStepStatus | null {
    if (!phone || user === undefined || progress === null || (marker && !standalone)) return null
    const expired = expiredAttempt === attempt
    const settingsKnown = settings.isSuccess || settings.isError
    // the turn-on screen shows the reminder time, so without the settings it can only fail
    const settingsFailed = settings.data === undefined && settings.isError && !settings.isFetching
    if (!marker) {
      // in a browser the step is optional; in the installed app the user came here for it
      if (held === undefined || !settingsKnown) return expired ? (standalone ? 'error' : 'hidden') : 'pending'
      const available = !!channel?.available && channel.publicKey !== ''
      if (!available || pushSupport() === 'unsupported') return 'hidden'
      if (reminder?.enabled === true && pushOnHere) return 'hidden'
      if (!standalone) return 'shown'
    }
    if (settingsFailed) return 'error'
    const workerReady = pushSupport() === 'supported' && worker?.attempt === attempt && worker.ok
    if (held !== undefined && settings.data !== undefined && workerReady) return 'shown'
    return expired ? 'error' : 'pending'
  }
}
