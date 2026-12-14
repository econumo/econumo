import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { MoreHorizontal } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { removeChannelDevice } from '@/api/notification'
import type { PushDeviceDto } from '@/api/dto/notification'
import { useOnline } from '@/hooks/useOnline'
import { parseDateTime } from '@/lib/datetime'
import { pluralPick } from '@/lib/plural'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useSendTestNotification, useTestInFlight } from './queries'
import { repairPush } from './push/operations'
import { forgetPushState } from './push/store'
import { useThisDevice } from './push/useThisDevice'
import { usePushChannel } from './push/usePushChannel'
import { InstallInstructionsDialog } from '@/features/install/InstallInstructionsDialog'
import { useInstallApp } from '@/features/install/useInstallApp'
import { inDesktopShell } from '@/lib/desktopShell'
import { NavRow, RowText, actionRowClass, rowLabelClass, footClass, groupClass, listClass, rowClass } from './SettingsList'

const PENDING_RETRY_MS = 60_000

// Neither desktop web view delivers Web Push, so the desktop window offers no row at all.
export function PushRow() {
  return inDesktopShell() ? null : <PushChannelRow />
}

function PushChannelRow() {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const { held, refresh } = usePushChannel()
  const channel = held?.channel
  const device = useThisDevice(channel, refresh)
  const { ctx, settle, setBusy } = device
  const [removing, setRemoving] = useState<string | null>(null)
  const [open, setOpen] = useState(false)
  const install = useInstallApp()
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
    if (!device.workerOk) line = t('notifications.settings.push_not_ready')
  }

  // without the push APIs a switch could not turn anything off, and while an enrolment is
  // checking it must not be undone halfway
  const switchable = native && !device.pending && (action !== null || device.on)
  // rows of this browser (one needing repair, or one this browser can no longer turn off) sit
  // under "This device"; only the rest are "Other devices"
  const isMine = (d: PushDeviceDto) => d.thisSession || d.id === device.remembered?.deviceId
  const mine = listed.filter(isMine)
  const others = listed.filter((d) => !isMine(d))
  const reachable = others.filter((d) => d.state === 'active').length
  const deviceRow = (d: PushDeviceDto) => {
    const own = d.id === device.remembered?.deviceId
    const testOk = d.state === 'active' && !own && d.id !== device.pendingRemoval
    const turnOffOwn = own && native
    return (
      <div key={d.id} data-testid={`push-device-${d.id}`} className={rowClass}>
        <RowText label={<span className="block truncate">{d.label}</span>} hint={stateText(d)} />
        {turnOffOwn && device.pending ? null : (
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button type="button" size="icon" variant="ghost" className="-my-1.5 -mr-1.5 size-11 shrink-0 text-muted-foreground" aria-label={t('notifications.settings.push_device_actions', { name: d.label })}>
                <MoreHorizontal className="size-4" aria-hidden="true" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              {testOk ? (
                <DropdownMenuItem className="min-h-11 px-3" disabled={!testable || removing === d.id} onSelect={() => test(d.id)}>
                  {t('notifications.settings.send_test')}
                </DropdownMenuItem>
              ) : null}
              {turnOffOwn ? (
                <DropdownMenuItem className="min-h-11 px-3" disabled={!usable} onSelect={device.turnOff}>
                  {t('notifications.settings.push_turn_off')}
                </DropdownMenuItem>
              ) : (
                <DropdownMenuItem className="min-h-11 px-3" variant="destructive" disabled={!usable || removing === d.id} onSelect={() => { void remove(d, own) }}>
                  {t('notifications.settings.push_remove')}
                </DropdownMenuItem>
              )}
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    )
  }
  // the server's word wins over this browser's memory: an active row of this sign-in receives
  // pushes even when the local state was cleared
  const onHere = device.on || mine.some((d) => d.state === 'active' && d.thisSession)
  let hereText: string
  if (device.support === 'ios-install') hereText = t('notifications.settings.push_install_short')
  else if (device.support === 'unsupported') hereText = t('notifications.settings.push_unavailable_short')
  else if (!held || device.pending || device.workerOk === null) hereText = t('notifications.settings.push_checking')
  else if (onHere) hereText = t('notifications.settings.push_on_here')
  else if (!canEnrol) hereText = t('notifications.settings.push_unavailable_short')
  else if (device.workerOk === false) hereText = t('notifications.settings.push_not_ready_short')
  else hereText = t('notifications.settings.push_off_here')
  const summary = [
    hereText,
    reachable > 0 ? pluralPick(t('notifications.settings.push_other_devices'), reachable, i18n.language) : null,
  ].filter(Boolean).join(' · ')

  return (
    <>
      <NavRow testId="push-row" label={t('notifications.settings.push')} hint={summary} onClick={() => setOpen(true)} />
      <ResponsiveDialog open={open} onOpenChange={setOpen} title={t('notifications.settings.push')} scrollBody>
        <div className="flex flex-col gap-2 pb-2">
          <div className={listClass}>
            <div className={rowClass}>
              <label htmlFor="push-this-device" className={rowLabelClass}>
                <RowText label={t('notifications.settings.push_this_device')} hint={switchable && device.on ? null : line} />
              </label>
              {switchable ? (
                <Switch
                  id="push-this-device"
                  checked={device.on || !!device.pending}
                  disabled={device.on ? !usable : !action || action.disabled}
                  onCheckedChange={(checked) => (checked ? action?.run() : device.turnOff())}
                />
              ) : null}
            </div>
            {testThisDevice ? (
              <button type="button" className={`${actionRowClass} text-econumo-link`} disabled={!testable} onClick={() => test(testThisDevice)}>
                {t('notifications.settings.send_test')}
              </button>
            ) : null}
            {mine.map(deviceRow)}
          </div>
          {device.support === 'ios-install' && install.mode && install.mode !== 'prompt' ? (
            <Button type="button" className="h-11" onClick={() => {
              setOpen(false)
              void install.start('notifications')
            }}>
              {t('install.menu_item')}
            </Button>
          ) : null}
          {native && (device.denied || device.permission === 'denied') ? (
            <p className={footClass}>{t('notifications.settings.push_denied')}</p>
          ) : null}
          {native && device.serviceRefused ? (
            <p role="alert" className={footClass}>
              {t(device.serviceRefused === 'brave' ? 'notifications.settings.push_service_brave' : 'notifications.settings.push_service_failed')}
            </p>
          ) : null}
          {others.length > 0 ? (
            <section>
              <p className={groupClass}>{t('notifications.settings.push_other_devices_title')}</p>
              <div className={listClass}>
                {others.map(deviceRow)}
              </div>
            </section>
          ) : null}
        </div>
      </ResponsiveDialog>
      {install.instructions ? <InstallInstructionsDialog mode={install.instructions} open onClose={install.closeInstructions} /> : null}
    </>
  )
}
