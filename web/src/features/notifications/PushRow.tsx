import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { removeChannelDevice } from '@/api/notification'
import type { PushDeviceDto } from '@/api/dto/notification'
import { useOnline } from '@/hooks/useOnline'
import { parseDateTime } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useSendTestNotification, useTestInFlight } from './queries'
import { repairPush } from './push/operations'
import { forgetPushState } from './push/store'
import { useThisDevice } from './push/useThisDevice'
import { usePushChannel } from './push/usePushChannel'

const PENDING_RETRY_MS = 60_000
const rowClass = 'flex flex-col gap-3 rounded-lg bg-econumo-card px-4 py-3.5'
const buttonClass = 'shrink-0 text-econumo-link'

export function PushRow() {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const { held, refresh } = usePushChannel()
  const channel = held?.channel
  const device = useThisDevice(channel, refresh)
  const { ctx, settle, setBusy } = device
  const [removing, setRemoving] = useState<string | null>(null)
  const sendTest = useSendTestNotification(() => { void settle() })
  const testing = useTestInFlight()
  const pendingId = device.pending?.opId

  useEffect(() => {
    if (!ctx || !pendingId || !online || device.support !== 'supported') {
      return
    }
    const replay = () => void repairPush(ctx).finally(() => { void settle() })
    replay()
    // a transient failure of the replay would otherwise leave the row on "Checking…" until a remount
    const timer = setInterval(replay, PENDING_RETRY_MS)
    return () => clearInterval(timer)
    // a pending enrolment is settled once per attempt, not on every render
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pendingId, ctx?.userId, ctx?.token, online])

  const usable = !!ctx && !!channel && online && !device.busy
  // Turn off needs the push APIs; without them this device's own row is removed like any other,
  // and the browser can hold no subscription to drop.
  const native = device.support === 'supported'
  const canEnrol = !!channel && channel.available && channel.publicKey !== ''

  const remove = async (d: PushDeviceDto, own: boolean) => {
    if (!ctx || !usable) {
      return
    }
    setRemoving(d.id)
    setBusy(true)
    try {
      await removeChannelDevice({ token: ctx.token }, { provider: 'webpush', deviceId: d.id })
      if (own) {
        forgetPushState(ctx.userId)
      }
      trackEvent(METRICS.NOTIFICATION_CHANNEL_DISCONNECT, { provider: 'webpush' })
    } catch {
      toast.error(t('common.app.error'))
    } finally {
      setRemoving(null)
      setBusy(false)
      void settle()
    }
  }

  const testable = usable && !testing
  const test = (deviceId: string) => {
    if (!held || !testable) {
      return
    }
    sendTest.mutate({ body: { provider: 'webpush', deviceId }, token: held.token })
  }
  const testThisDevice = native && device.on && !device.pending && !device.pendingRemoval && device.permission === 'granted'
    ? device.remembered?.deviceId
    : undefined

  const date = (value: string) => new Intl.DateTimeFormat(i18n.language, { day: 'numeric', month: 'short', year: 'numeric' }).format(parseDateTime(value))
  const stateText = (d: PushDeviceDto): string => {
    switch (d.state) {
      case 'signedOut': return t('notifications.settings.push_state_signed_out')
      case 'expired': return t('notifications.settings.push_state_expired')
      case 'repair': return t('notifications.settings.push_state_repair')
      default: return t('notifications.settings.push_connected_on', { date: date(d.connectedAt) })
    }
  }
  // This session's rows stay listed unless the top line already shows the device as on, so one
  // that is signed out, expired or needs repair can still be removed, even with push off on the server.
  const listed = channel?.devices.filter((d) => !(native && device.on && d.id === device.remembered?.deviceId)) ?? []

  let line: string | null = null
  let action: { label: string; run: () => void; disabled: boolean } | null = null
  if (device.support === 'ios-install') {
    line = t('notifications.settings.push_ios_install')
  } else if (device.support === 'unsupported') {
    line = t('notifications.settings.push_unsupported')
  } else if (device.pending) {
    line = t('notifications.settings.push_checking')
  } else if (device.on) {
    line = t('notifications.settings.push_on')
    action = { label: t('notifications.settings.push_turn_off'), run: device.turnOff, disabled: !usable }
  } else if (device.workerOk === null) {
    line = t('notifications.settings.push_checking')
    action = canEnrol ? { label: t('notifications.settings.push_turn_on'), run: device.turnOn, disabled: true } : null
  } else if (canEnrol) {
    action = {
      label: device.remembered ? t('notifications.settings.push_turn_on_again') : t('notifications.settings.push_turn_on'),
      run: device.turnOn,
      disabled: !usable || !device.workerOk,
    }
    if (!device.workerOk) line = t('notifications.settings.push_unsupported')
  }

  return (
    <div className={rowClass}>
      <span className="text-sm">{t('notifications.settings.push')}</span>
      <div className="flex items-center justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-sm">{t('notifications.settings.push_this_device')}</span>
          {line ? <span className="text-xs text-muted-foreground">{line}</span> : null}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {testThisDevice ? (
            <Button type="button" size="sm" variant="ghost" className={buttonClass} disabled={!testable} onClick={() => test(testThisDevice)}>
              {t('notifications.settings.send_test')}
            </Button>
          ) : null}
          {action ? (
            <Button type="button" size="sm" variant={device.on ? 'ghost' : 'default'} className={device.on ? buttonClass : 'shrink-0'} disabled={action.disabled} onClick={action.run}>
              {action.label}
            </Button>
          ) : null}
        </div>
      </div>
      {device.denied || device.permission === 'denied' ? (
        <p className="text-xs text-muted-foreground">{t('notifications.settings.push_denied')}</p>
      ) : null}
      {listed.map((d) => {
        const own = d.id === device.remembered?.deviceId
        return (
          <div key={d.id} data-testid={`push-device-${d.id}`} className="flex items-center justify-between gap-4">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="truncate text-sm">{d.label}</span>
              <span className="text-xs text-muted-foreground">
                {stateText(d)}
              </span>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {d.state === 'active' && d.id !== device.pendingRemoval && !(own && device.pending) ? (
                <Button type="button" size="sm" variant="ghost" className={buttonClass} disabled={!testable || removing === d.id} onClick={() => test(d.id)}>
                  {t('notifications.settings.send_test')}
                </Button>
              ) : null}
              {own && native ? (
                device.pending ? null : (
                  <Button type="button" size="sm" variant="ghost" className={buttonClass} disabled={!usable} onClick={device.turnOff}>
                    {t('notifications.settings.push_turn_off')}
                  </Button>
                )
              ) : (
                <Button type="button" size="sm" variant="ghost" className={buttonClass} disabled={!usable || removing === d.id} onClick={() => { void remove(d, own) }}>
                  {t('notifications.settings.push_remove')}
                </Button>
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}
