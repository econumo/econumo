import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isPushOffered, markPushOffered } from './push/store'
import { pushSupport } from './push/support'
import { useThisDevice } from './push/useThisDevice'
import { usePushChannel } from './push/usePushChannel'

function Card() {
  const { t } = useTranslation()
  const online = useOnline()
  const { held, refresh } = usePushChannel()
  const channel = held?.channel
  const device = useThisDevice(channel, refresh)
  const [dismissed, setDismissed] = useState(false)

  // a refusal by the push service comes after the permission was granted: the card stays to explain it
  const visible = !dismissed
    && !!channel
    && channel.available
    && channel.publicKey !== ''
    && device.support === 'supported'
    && device.workerOk === true
    && (device.permission === 'default' || !!device.serviceRefused)
    && !device.on

  useEffect(() => {
    if (visible) markPushOffered()
  }, [visible])

  if (!visible) return null

  return (
    <div className="rounded-lg bg-econumo-card px-4 py-3.5">
      <div className="flex items-center justify-between gap-4">
        <span className="min-w-0 text-sm">{t('notifications.prompt.title')}</span>
        <div className="flex shrink-0 gap-2">
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => {
              trackEvent(METRICS.NOTIFICATION_PUSH_PROMPT_DISMISS)
              setDismissed(true)
            }}
          >
            {t('notifications.prompt.not_now')}
          </Button>
          <Button type="button" size="sm" disabled={!online || device.busy || !device.ctx} onClick={device.turnOn}>
            {t('notifications.prompt.turn_on')}
          </Button>
        </div>
      </div>
      {device.serviceRefused ? (
        <p role="alert" className="mt-2 text-sm text-muted-foreground">
          {t(device.serviceRefused === 'brave' ? 'notifications.settings.push_service_brave' : 'notifications.settings.push_service_failed')}
        </p>
      ) : null}
    </div>
  )
}

export function PushPromptCard() {
  // read once: the flag is set by this very card's first render and must not hide it again
  const [offeredBefore] = useState(isPushOffered)
  // the card reads the push channel from the server: skip it where it could never show
  const [possible] = useState(() => pushSupport() === 'supported' && typeof Notification !== 'undefined' && Notification.permission === 'default')
  return offeredBefore || !possible ? null : <Card />
}
