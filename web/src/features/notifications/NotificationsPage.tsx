import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { InfoBox } from '@/components/InfoBox'
import { OptionSelect } from '@/components/OptionSelect'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { RouterPage } from '@/app/router-pages'
import type { LowBalanceSettingsDto } from '@/api/dto/notification'
import { SettingsShell } from '@/features/settings/SettingsShell'
import {
  NOTIFY_DAYS_MAX,
  NOTIFY_DAYS_MIN,
  NOTIFY_HOUR_MAX,
  NOTIFY_HOUR_MIN,
  latestLowBalance,
  lowBalanceInRange,
  useNotificationSettings,
  useUpdateNotificationSettings,
} from './queries'
import { TelegramConnect } from './TelegramConnect'

const rowClass = 'flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5'
const groupClass = 'px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground'

const hourOptions = Array.from({ length: NOTIFY_HOUR_MAX - NOTIFY_HOUR_MIN + 1 }, (_, i) => {
  const hour = String(NOTIFY_HOUR_MIN + i)
  return { value: hour, label: `${hour.padStart(2, '0')}:00` }
})

export function NotificationsPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const queryClient = useQueryClient()
  const settingsQuery = useNotificationSettings()
  const offline = useUnavailableOffline(settingsQuery)
  const update = useUpdateNotificationSettings()
  const lowBalance = settingsQuery.data?.lowBalance

  const [daysText, setDaysText] = useState('')
  const [daysError, setDaysError] = useState<string | null>(null)
  const savedDays = lowBalance?.days
  useEffect(() => {
    if (savedDays !== undefined) setDaysText(String(savedDays))
  }, [savedDays])

  // built from the newest values, not this render's: a quick second change must not undo the first
  const save = (change: Partial<LowBalanceSettingsDto>) => {
    const latest = latestLowBalance(queryClient)
    if (!latest) return
    const body = { ...latest, ...change }
    if (!lowBalanceInRange(body)) return
    update.mutate(body)
  }

  const commitDays = () => {
    const latest = latestLowBalance(queryClient)
    if (!latest) return
    const days = /^\d+$/.test(daysText.trim()) ? Number(daysText.trim()) : NaN
    if (!lowBalanceInRange({ days, hour: latest.hour })) {
      setDaysError(t('notifications.settings.days_range', { min: NOTIFY_DAYS_MIN, max: NOTIFY_DAYS_MAX }))
      return
    }
    setDaysError(null)
    if (days !== latest.days) save({ days })
  }

  return (
    <SettingsShell
      title={t('notifications.settings.title')}
      backTo={RouterPage.SETTINGS_PROFILE}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE },
      ]}
    >
      <InfoBox>{t('notifications.settings.about')}</InfoBox>
      {offline ? <OfflineUnavailable /> : null}

      {settingsQuery.data && lowBalance ? (
        <div className="flex max-w-md flex-col gap-2">
          <p className={groupClass}>{t('notifications.settings.channels')}</p>
          <div className={rowClass}>
            <span className="text-sm">{t('notifications.settings.inbox')}</span>
            <span className="text-xs text-muted-foreground">{t('notifications.settings.always_on')}</span>
          </div>
          <TelegramConnect />

          <p className={groupClass}>{t('notifications.settings.low_balance')}</p>
          <div className={rowClass}>
            <label htmlFor="notify-low-balance" className="text-sm">
              {t('notifications.settings.low_balance_enabled')}
            </label>
            <Switch
              id="notify-low-balance"
              checked={lowBalance.enabled}
              disabled={!online}
              onCheckedChange={(enabled) => save({ enabled })}
            />
          </div>
          <div className="flex flex-col gap-1">
            <div className={rowClass}>
              <div className="flex min-w-0 flex-col gap-0.5">
                <label htmlFor="notify-days" className="text-sm">
                  {t('notifications.settings.look_ahead')}
                </label>
                <span className="text-xs text-muted-foreground">
                  {t('notifications.settings.look_ahead_hint', { min: NOTIFY_DAYS_MIN, max: NOTIFY_DAYS_MAX })}
                </span>
              </div>
              <Input
                id="notify-days"
                className="w-20 shrink-0 text-right"
                inputMode="numeric"
                value={daysText}
                disabled={!online}
                aria-invalid={daysError ? true : undefined}
                onChange={(e) => {
                  setDaysText(e.target.value)
                  setDaysError(null)
                }}
                onBlur={commitDays}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault()
                    commitDays()
                  }
                }}
              />
            </div>
            {daysError ? <p className="px-1 text-sm text-destructive">{daysError}</p> : null}
          </div>
          <div className={rowClass}>
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-sm">{t('notifications.settings.send_from')}</span>
              <span className="text-xs text-muted-foreground">{t('notifications.settings.send_from_hint')}</span>
            </div>
            <OptionSelect
              id="notify-hour"
              aria-label={t('notifications.settings.send_from')}
              title={t('notifications.settings.send_from')}
              value={String(lowBalance.hour)}
              onValueChange={(value) => save({ hour: Number(value) })}
              options={hourOptions}
              className="w-28 shrink-0"
              disabled={!online}
            />
          </div>
        </div>
      ) : null}
    </SettingsShell>
  )
}
