import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Switch } from '@/components/ui/switch'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { OptionSelect } from '@/components/OptionSelect'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { RouterPage } from '@/app/router-pages'
import type { UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { SettingsShell } from '@/features/settings/SettingsShell'
import {
  NOTIFY_FROM_MAX,
  NOTIFY_FROM_MIN,
  NOTIFY_TO_MAX,
  latestSettings,
  rangeValid,
  useNotificationSettings,
  useUpdateNotificationSettings,
} from './queries'
import { ChannelsSection } from './ChannelsSection'
import { NavRow, RowText, footClass, groupClass, listClass, rowClass } from './SettingsList'
import { PushPromptCard } from './PushPromptCard'
import { usePushHealth } from './push/usePushHealth'

// The browser's own clock style: "5 PM" where 12-hour time is the norm, "17" elsewhere.
const hourFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric' })

export function formatHour(hour: number): string {
  return hourFormat.format(new Date(2000, 0, 1, hour))
}

function hourOptions(from: number, to: number) {
  return Array.from({ length: to - from + 1 }, (_, i) => {
    const hour = from + i
    return { value: String(hour), label: formatHour(hour) }
  })
}

const fromOptions = hourOptions(NOTIFY_FROM_MIN, NOTIFY_FROM_MAX)

// an open page notices a bot change (Reconnect needed) or a newly configured bot;
// the Telegram row polls faster while a link, pairing or bot check is under way
const SETTLED_POLL_MS = 30_000
const settledPoll = () => SETTLED_POLL_MS

export function NotificationsPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const queryClient = useQueryClient()
  const settingsQuery = useNotificationSettings(settledPoll)
  const offline = useUnavailableOffline(settingsQuery)
  const update = useUpdateNotificationSettings()
  const data = settingsQuery.data
  const [rangeOpen, setRangeOpen] = useState(false)
  usePushHealth()

  // built from the newest values, not this render's: a quick second change must not undo the first
  const save = (change: Partial<UpdateNotificationSettingsDto>) => {
    const latest = latestSettings(queryClient)
    if (!latest) return
    const body = { ...latest, ...change }
    // a start at or after the end moves the end to the next hour
    if (change.from !== undefined && change.to === undefined && body.from >= body.to) body.to = body.from + 1
    if (!rangeValid(body)) return
    update.mutate(body)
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
      {offline ? <OfflineUnavailable /> : null}

      {data ? (
        <div className="flex max-w-md flex-col gap-2">
          <PushPromptCard />
          <div>
            <div className={listClass}>
              <NavRow
                testId="notify-range"
                label={t('notifications.settings.range')}
                value={`${formatHour(data.range.from)} – ${formatHour(data.range.to)}`}
                onClick={() => setRangeOpen(true)}
              />
            </div>
            <p className={footClass}>{t('notifications.settings.range_hint')}</p>
          </div>

          <div>
            <p className={groupClass}>{t('notifications.settings.what_to_notify')}</p>
            <div className={listClass}>
              <div className={rowClass}>
                <label htmlFor="notify-low-balance" className="min-w-0 cursor-pointer">
                  <RowText label={t('notifications.settings.low_balance')} hint={t('notifications.settings.low_balance_hint')} hintId="notify-low-balance-hint" />
                </label>
                <Switch
                  id="notify-low-balance"
                  aria-describedby="notify-low-balance-hint"
                  checked={data.lowBalance.enabled}
                  disabled={!online}
                  onCheckedChange={(lowBalance) => save({ lowBalance })}
                />
              </div>
            </div>
          </div>

          <div>
            <p className={groupClass}>{t('notifications.settings.channels')}</p>
            <div className={listClass}>
              <ChannelsSection channels={data.channels} save={save} />
            </div>
          </div>

          <ResponsiveDialog open={rangeOpen} onOpenChange={setRangeOpen} title={t('notifications.settings.range')} description={t('notifications.settings.range_hint')}>
            <div className="flex items-center gap-2 pb-2">
              <OptionSelect
                id="notify-from"
                aria-label={t('notifications.settings.range_from')}
                title={t('notifications.settings.range_from')}
                value={String(data.range.from)}
                onValueChange={(value) => save({ from: Number(value) })}
                options={fromOptions}
                className="flex-1"
                disabled={!online}
              />
              <span className="text-sm text-muted-foreground">{t('notifications.settings.range_and')}</span>
              <OptionSelect
                id="notify-to"
                aria-label={t('notifications.settings.range_to')}
                title={t('notifications.settings.range_to')}
                value={String(data.range.to)}
                onValueChange={(value) => save({ to: Number(value) })}
                options={hourOptions(data.range.from + 1, NOTIFY_TO_MAX)}
                className="flex-1"
                disabled={!online}
              />
            </div>
          </ResponsiveDialog>
        </div>
      ) : null}
    </SettingsShell>
  )
}
