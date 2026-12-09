import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { getToken } from '@/lib/storage'
import type { ChannelPendingLinkDto, TelegramChannelDto } from '@/api/dto/notification'
import { NavRow, actionRowClass, listClass } from './SettingsList'
import { channelOf, useCancelChannelLink, useConfirmChannelLink, useDisconnectChannel, useNotificationSettings, useSendTestNotification, useStartChannelLink, useTestInFlight } from './queries'

const PROVIDER = 'telegram'

const POLL_MS = 2_000
// a shown pairing can still be replaced (Start pressed again) or deleted (/stop)
const PENDING_POLL_MS = 5_000
// the server is still reaching the bot (restart, new token, 409): Connect and Reconnect needed are not settled
const CHECKING_POLL_MS = 10_000
const CODE_LENGTH = 6
// the server's lifetime of a link code and of a pairing
const CODE_LIFETIME_MS = 10 * 60_000

// The mutations belong to the row: closing the sheet mid-request must neither lose the answer
// nor allow a second submission.
function CodeEntry({ pending, code, setCode, error, onError, confirm, cancel }: {
  pending: ChannelPendingLinkDto
  code: string
  setCode: (code: string) => void
  error: string | null
  onError: (message: string | null) => void
  confirm: ReturnType<typeof useConfirmChannelLink>
  cancel: ReturnType<typeof useCancelChannelLink>
}) {
  const { t } = useTranslation()
  const online = useOnline()
  const busy = confirm.isPending || cancel.isPending

  const submit = () => {
    if (code.length !== CODE_LENGTH || !online || busy) return
    onError(null)
    confirm.mutate(
      { provider: PROVIDER, verificationId: pending.id, code },
      {
        onError: (err) => {
          const status = isAxiosError(err) ? err.response?.status : undefined
          if (status !== 401 && status !== 402) onError(apiErrorMessage(err))
        },
      },
    )
  }

  return (
    <form
      className="flex flex-col gap-3"
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      <label htmlFor="telegram-code" className="text-sm">
        {t('notifications.settings.telegram_code_prompt', { name: pending.displayName })}
      </label>
      <Input
        id="telegram-code"
        aria-label={t('notifications.settings.telegram_code_label')}
        className="h-11 text-lg tracking-[0.4em]"
        inputMode="numeric"
        autoComplete="one-time-code"
        maxLength={CODE_LENGTH}
        value={code}
        disabled={!online}
        aria-invalid={error ? true : undefined}
        onChange={(e) => {
          setCode(e.target.value.replace(/\D/g, '').slice(0, CODE_LENGTH))
          onError(null)
        }}
      />
      {error ? <p className="text-sm text-destructive">{error}</p> : null}
      <div className={dialogActionsClass}>
        <Button
          type="button"
          variant="secondary"
          disabled={!online || busy}
          onClick={() => {
            onError(null)
            cancel.mutate({ provider: PROVIDER, verificationId: pending.id })
          }}
        >
          {t('common.button.cancel.label')}
        </Button>
        <Button type="submit" disabled={!online || busy || code.length !== CODE_LENGTH}>
          {t('notifications.settings.telegram_confirm')}
        </Button>
      </div>
    </form>
  )
}

// the server keeps connected on a link of another bot and adds reconnectNeeded
function isActive(telegram: TelegramChannelDto): boolean {
  return telegram.connected && !telegram.reconnectNeeded
}

export function TelegramRow() {
  const { t } = useTranslation()
  const online = useOnline()
  const [link, setLink] = useState<{ url: string; until: number } | null>(null)
  const [expiredPairingId, setExpiredPairingId] = useState<string | null>(null)
  // kept here, not in CodeEntry: a failed confirm can delete the pairing, which unmounts the entry
  const [failure, setFailure] = useState<{ pairingId: string; message: string } | null>(null)
  // kept here too: closing the sheet unmounts the entry, and the digits typed so far must survive it
  const [typed, setTyped] = useState<{ pairingId: string; code: string } | null>(null)
  const { data } = useNotificationSettings((query) => {
    const telegram = channelOf(query.state.data, PROVIDER)
    // a link shown as active while checking may turn out to be another bot's
    // settled: the page's own slow poll is enough
    const idle = telegram?.checking ? CHECKING_POLL_MS : false
    if (telegram && isActive(telegram)) return idle
    // an expired pairing still cached must not stop the wait for a new one
    if (telegram?.pending && telegram.pending.id !== expiredPairingId) return PENDING_POLL_MS
    return link !== null && Date.now() < link.until ? POLL_MS : idle
  })
  const startLink = useStartChannelLink()
  const disconnect = useDisconnectChannel()
  const sendTest = useSendTestNotification()
  const testing = useTestInFlight()
  const [confirmDisconnect, setConfirmDisconnect] = useState(false)
  const [open, setOpen] = useState(false)
  const confirm = useConfirmChannelLink()
  const cancel = useCancelChannelLink()

  useEffect(() => {
    if (!link) return
    const timer = window.setTimeout(() => setLink(null), Math.max(0, link.until - Date.now()))
    return () => window.clearTimeout(timer)
  }, [link])

  const telegram = channelOf(data, PROVIDER)
  const active = telegram ? isActive(telegram) : false
  const pendingId = telegram?.pending?.id
  const livePendingId = pendingId && pendingId !== expiredPairingId ? pendingId : null
  // a pairing or a link replaces the wait: the deep link was used (or another device finished)
  useEffect(() => {
    if (livePendingId || active) setLink(null)
  }, [livePendingId, active])

  useEffect(() => {
    if (!pendingId) return
    const timer = window.setTimeout(() => {
      setExpiredPairingId(pendingId)
      setFailure({ pairingId: pendingId, message: t('errors.notification.pairing_not_found') })
    }, CODE_LIFETIME_MS)
    return () => window.clearTimeout(timer)
  }, [pendingId, t])

  const hidden = !telegram || (!telegram.available && !telegram.connected && !telegram.reconnectNeeded && !livePendingId && !failure)
  // a hidden row takes its sheet with it; otherwise the sheet would pop open when the row returns
  useEffect(() => {
    if (hidden) setOpen(false)
  }, [hidden])

  if (!telegram) return null
  const pending = telegram.pending && telegram.pending.id !== expiredPairingId ? telegram.pending : null
  const stored = telegram.connected || telegram.reconnectNeeded
  if (!telegram.available && !stored && !pending && !failure) return null
  const notice = failure && !pending && !active ? failure.message : null

  const connect = () => {
    setFailure(null)
    startLink.mutate(PROVIDER, {
      // measured on this device from the response: the server's expiry is UTC
      // and a skewed device clock would hide a valid link at once
      onSuccess: ({ url }) => {
        if (url) setLink({ url, until: Date.now() + CODE_LIFETIME_MS })
      },
    })
  }

  let status: string | null = null
  if (telegram.reconnectNeeded) status = t('notifications.settings.telegram_reconnect_needed')
  else if (telegram.connected) status = t('notifications.settings.telegram_connected')

  const canConnect = telegram.available && !active && !pending

  const linking = canConnect && link !== null
  let summary: string
  if (pending) summary = t('notifications.settings.telegram_enter_code')
  else if (status) summary = stored && telegram.displayName ? `${status} · ${telegram.displayName}` : status
  else if (linking) summary = t('notifications.settings.telegram_waiting_short')
  else summary = t('notifications.settings.telegram_not_connected')

  return (
    <>
      <NavRow testId="telegram-row" label={t('notifications.settings.telegram')} hint={summary} onClick={() => setOpen(true)} />
      <ResponsiveDialog open={open} onOpenChange={setOpen} title={t('notifications.settings.telegram')} description={status ? summary : undefined} scrollBody>
        <div className="flex flex-col gap-3 pb-2">
          {status ? (
            <div className={listClass}>
              {active ? (
                <button
                  type="button"
                  className={`${actionRowClass} text-econumo-link`}
                  disabled={!online || testing || disconnect.isPending}
                  onClick={() => sendTest.mutate({ body: { provider: PROVIDER }, token: getToken() })}
                >
                  {t('notifications.settings.send_test')}
                </button>
              ) : null}
              {stored ? (
                <button
                  type="button"
                  className={`${actionRowClass} text-destructive`}
                  disabled={!online || disconnect.isPending}
                  onClick={() => setConfirmDisconnect(true)}
                >
                  {t('notifications.settings.telegram_disconnect')}
                </button>
              ) : null}
            </div>
          ) : null}

          {telegram.reconnectNeeded && !pending ? (
            <p className="text-xs text-muted-foreground">{t('notifications.settings.telegram_reconnect_hint')}</p>
          ) : null}

          {pending ? (
            <CodeEntry
              key={pending.id}
              pending={pending}
              code={typed?.pairingId === pending.id ? typed.code : ''}
              setCode={(code) => setTyped({ pairingId: pending.id, code })}
              error={failure?.pairingId === pending.id ? failure.message : null}
              onError={(message) => setFailure(message === null ? null : { pairingId: pending.id, message })}
              confirm={confirm}
              cancel={cancel}
            />
          ) : null}

          {notice ? <p className="text-sm text-destructive">{notice}</p> : null}

          {linking && link ? (
            <div className="flex flex-col gap-2">
              <p className="text-sm text-muted-foreground">{t('notifications.settings.telegram_waiting')}</p>
              {/* A link the person taps, not window.open after the request: a scripted open after an
                  await is blocked as a popup, and in an iOS home-screen app only a real tap hands
                  t.me over to the Telegram app. */}
              <Button asChild className="h-11">
                <a href={link.url} target="_blank" rel="noopener noreferrer">
                  {t('notifications.settings.telegram_open')}
                </a>
              </Button>
            </div>
          ) : null}

          {canConnect && !link ? (
            <Button type="button" className="h-11" disabled={!online || startLink.isPending} onClick={connect}>
              {t('notifications.settings.telegram_connect')}
            </Button>
          ) : null}
        </div>
      </ResponsiveDialog>

      <ConfirmDialog
        open={confirmDisconnect}
        onClose={() => setConfirmDisconnect(false)}
        onConfirm={() => {
          setConfirmDisconnect(false)
          setLink(null)
          disconnect.mutate(PROVIDER)
        }}
        question={t('notifications.settings.telegram_disconnect_question')}
        confirmLabel={t('notifications.settings.telegram_disconnect')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </>
  )
}
