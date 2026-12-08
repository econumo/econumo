import { useQueryClient } from '@tanstack/react-query'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Switch } from '@/components/ui/switch'
import { InfoBox } from '@/components/InfoBox'
import { OptionSelect } from '@/components/OptionSelect'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { RouterPage } from '@/app/router-pages'
import type { UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { AppLogo } from '@/features/apps/AppLogo'
import { useAppList } from '@/features/apps/queries'
import { appsAvailable } from '@/lib/config'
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
import { PushPromptCard } from './PushPromptCard'
import { usePushHealth } from './push/usePushHealth'

const rowClass = 'flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5'
const groupClass = 'px-1 pb-1 pt-4 text-xs font-medium uppercase text-muted-foreground'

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
      <InfoBox>{t('notifications.settings.about')}</InfoBox>
      {offline ? <OfflineUnavailable /> : null}

      {data ? (
        <div className="flex max-w-md flex-col gap-2">
          <PushPromptCard />
          <div className="flex flex-col gap-1">
            <div className={`${rowClass} flex-wrap`}>
              <span className="text-sm">{t('notifications.settings.range')}</span>
              <div className="flex items-center gap-2">
                <OptionSelect
                  id="notify-from"
                  aria-label={t('notifications.settings.range_from')}
                  title={t('notifications.settings.range_from')}
                  value={String(data.range.from)}
                  onValueChange={(value) => save({ from: Number(value) })}
                  options={fromOptions}
                  className="w-24 shrink-0"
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
                  className="w-24 shrink-0"
                  disabled={!online}
                />
              </div>
            </div>
            <p className="px-1 text-xs text-muted-foreground">{t('notifications.settings.range_hint')}</p>
          </div>

          <p className={groupClass}>{t('notifications.settings.what_to_notify')}</p>
          <div className={rowClass}>
            <div className="flex min-w-0 flex-col gap-0.5">
              <label htmlFor="notify-low-balance" className="text-sm">
                {t('notifications.settings.low_balance')}
              </label>
              <span id="notify-low-balance-hint" className="text-xs text-muted-foreground">
                {t('notifications.settings.low_balance_hint')}
              </span>
            </div>
            <Switch
              id="notify-low-balance"
              aria-describedby="notify-low-balance-hint"
              checked={data.lowBalance.enabled}
              disabled={!online}
              onCheckedChange={(lowBalance) => save({ lowBalance })}
            />
          </div>

          <p className={groupClass}>{t('notifications.settings.channels')}</p>
          <ChannelsSection channels={data.channels} save={save} />
          <NotifyingApps />
        </div>
      ) : null}
    </SettingsShell>
  )
}

function NotifyingApps() {
  const { t } = useTranslation()
  const { data } = useAppList()
  const apps = appsAvailable() ? (data ?? []).filter((app) => app.isApproved && app.notifications) : []
  if (apps.length === 0) return null

  return (
    <>
      <p className={groupClass}>{t('notifications.settings.apps')}</p>
      <div className="flex flex-col gap-1">
        {apps.map((app) => (
          <Link
            key={app.id}
            to={RouterPage.SETTINGS_APP(app.id)}
            className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-2.5 hover:bg-econumo-hover"
          >
            <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
            <bdi className="min-w-0 flex-1 truncate text-sm">{app.name}</bdi>
            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          </Link>
        ))}
      </div>
      <p className="px-1 text-xs text-muted-foreground">{t('notifications.settings.apps_hint')}</p>
    </>
  )
}
