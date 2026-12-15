import { useState } from 'react'
import type { MouseEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { Switch } from '@/components/ui/switch'
import { OptionSelect } from '@/components/OptionSelect'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useOnline } from '@/hooks/useOnline'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { RouterPage } from '@/app/router-pages'
import type { NotificationSettingsDto, UpdateNotificationSettingsDto } from '@/api/dto/notification'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { AppLogo } from '@/features/apps/AppLogo'
import { appGranted, useAppList } from '@/features/apps/queries'
import { appsAvailable } from '@/lib/config'
import {
  NOTIFY_FROM_MAX,
  NOTIFY_FROM_MIN,
  NOTIFY_TO_MAX,
  latestSettings,
  rangeValid,
  useNotificationSettings,
  useUpdateNotificationSettings,
  useUpdateReminder,
  channelOf,
  isInboxChannel,
} from './queries'
import { ChannelsSection } from './ChannelsSection'
import { RowText, rowLabelClass, footClass, groupClass, listClass, rowClass } from './SettingsList'
import { PushPromptCard } from './PushPromptCard'
import { formatHour } from './formatHour'
import { usePushHealth } from './push/usePushHealth'

function hourOptions(from: number, to: number) {
  return Array.from({ length: to - from + 1 }, (_, i) => {
    const hour = from + i
    return { value: String(hour), label: formatHour(hour) }
  })
}

// the picker's trigger reads as the row's value, the way a settings list shows one
const hourTriggerClass = 'w-auto gap-1 border-0 bg-transparent px-0 py-0 text-sm text-muted-foreground max-md:text-sm max-md:data-[size=default]:h-8 shadow-none dark:bg-transparent dark:hover:bg-transparent'

const fromOptions = hourOptions(NOTIFY_FROM_MIN, NOTIFY_FROM_MAX)

// an open page notices a bot change (Reconnect needed) or a newly configured bot;
// the Telegram row polls faster while a link, pairing or bot check is under way
const SETTLED_POLL_MS = 30_000
const settledPoll = () => SETTLED_POLL_MS

// whether any channel would carry a reminder: the Inbox switch, a linked Telegram chat or an active push device
function hasChannelOn(data: NotificationSettingsDto): boolean {
  if (data.channels.find(isInboxChannel)?.enabled ?? true) return true
  if (channelOf(data, 'telegram')?.connected) return true
  return channelOf(data, 'webpush')?.devices.some((d) => d.state === 'active') ?? false
}

export function NotificationsPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const queryClient = useQueryClient()
  const settingsQuery = useNotificationSettings(settledPoll)
  const offline = useUnavailableOffline(settingsQuery)
  const update = useUpdateNotificationSettings()
  const updateReminder = useUpdateReminder()
  const data = settingsQuery.data
  const [picker, setPicker] = useState<'from' | 'to' | 'reminder' | null>(null)
  // the desktop Select opens on pointerdown, which a label's forwarded click never sends
  const openPicker = (which: 'from' | 'to' | 'reminder') => (e: MouseEvent) => {
    e.preventDefault()
    if (online) setPicker(which)
  }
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

  const reminder = data?.reminder
  // the server clamps too; this keeps an older answer inside a range edited since
  const reminderHour = data && reminder ? Math.min(Math.max(reminder.hour, data.range.from), data.range.to - 1) : 0
  const pausedKey = reminder?.paused === 'readonly'
    ? 'notifications.settings.reminder_paused_readonly'
    : reminder?.paused === 'noAccount' ? 'notifications.settings.reminder_paused_no_account' : null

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
            <p className={groupClass}>{t('notifications.settings.range')}</p>
            <div className={listClass}>
              <div className={rowClass}>
                <label htmlFor="notify-from" className={rowLabelClass} onClick={openPicker('from')}>{t('notifications.settings.range_from')}</label>
                <OptionSelect
                  id="notify-from"
                  aria-label={t('notifications.settings.range_from')}
                  title={t('notifications.settings.range_from')}
                  value={String(data.range.from)}
                  onValueChange={(value) => save({ from: Number(value) })}
                  options={fromOptions}
                  open={picker === 'from'}
                  onOpenChange={(next) => setPicker(next ? 'from' : null)}
                  className={hourTriggerClass}
                  disabled={!online}
                />
              </div>
              <div className={rowClass}>
                <label htmlFor="notify-to" className={rowLabelClass} onClick={openPicker('to')}>{t('notifications.settings.range_to')}</label>
                <OptionSelect
                  id="notify-to"
                  aria-label={t('notifications.settings.range_to')}
                  title={t('notifications.settings.range_to')}
                  value={String(data.range.to)}
                  onValueChange={(value) => save({ to: Number(value) })}
                  options={hourOptions(data.range.from + 1, NOTIFY_TO_MAX)}
                  open={picker === 'to'}
                  onOpenChange={(next) => setPicker(next ? 'to' : null)}
                  className={hourTriggerClass}
                  disabled={!online}
                />
              </div>
            </div>
            <p className={footClass}>{t('notifications.settings.range_hint')}</p>
          </div>

          <div>
            <p className={groupClass}>{t('notifications.settings.what_to_notify')}</p>
            <div className={listClass}>
              <div className={rowClass}>
                <label htmlFor="notify-low-balance" className={rowLabelClass}>
                  <RowText label={t('notifications.settings.low_balance')} hint={t('notifications.settings.low_balance_hint')} hintId="notify-low-balance-hint" />
                </label>
                <Switch
                  id="notify-low-balance"
                  aria-label={t('notifications.settings.low_balance')}
                  aria-describedby="notify-low-balance-hint"
                  checked={data.lowBalance.enabled}
                  disabled={!online}
                  onCheckedChange={(lowBalance) => save({ lowBalance })}
                />
              </div>
              {reminder ? (
                <div className={rowClass}>
                  <label htmlFor="notify-reminder" className={rowLabelClass}>
                    <RowText
                      label={t('notifications.settings.reminder')}
                      hint={
                        <>
                          {t('notifications.settings.reminder_hint')}
                          {/* right under the switch, so an "on" that sends nothing is read with it */}
                          {reminder.enabled && pausedKey ? <span className="mt-1 block">{t(pausedKey)}</span> : null}
                        </>
                      }
                      hintId="notify-reminder-hint"
                    />
                  </label>
                  <Switch
                    id="notify-reminder"
                    aria-label={t('notifications.settings.reminder')}
                    aria-describedby="notify-reminder-hint"
                    checked={reminder.enabled}
                    disabled={!online}
                    onCheckedChange={(enabled) => updateReminder.mutate({ reminder: enabled, source: 'settings' })}
                  />
                </div>
              ) : null}
              {reminder?.enabled ? (
                <div className={rowClass}>
                  <label htmlFor="notify-reminder-hour" className={rowLabelClass} onClick={openPicker('reminder')}>{t('notifications.settings.reminder_hour')}</label>
                  <OptionSelect
                    id="notify-reminder-hour"
                    aria-label={t('notifications.settings.reminder_hour')}
                    title={t('notifications.settings.reminder_hour')}
                    value={String(reminderHour)}
                    onValueChange={(value) => updateReminder.mutate({ reminderHour: Number(value) })}
                    options={hourOptions(data.range.from, data.range.to - 1)}
                    open={picker === 'reminder'}
                    onOpenChange={(next) => setPicker(next ? 'reminder' : null)}
                    className={hourTriggerClass}
                    disabled={!online}
                  />
                </div>
              ) : null}
            </div>
            {reminder?.enabled && !hasChannelOn(data) ? <p className={footClass}>{t('notifications.settings.reminder_no_channel')}</p> : null}
          </div>

          <div>
            <p className={groupClass}>{t('notifications.settings.channels')}</p>
            <div className={listClass}>
              <ChannelsSection channels={data.channels} save={save} />
            </div>
          </div>
          <NotifyingApps />
        </div>
      ) : null}
    </SettingsShell>
  )
}

function NotifyingApps() {
  const { t } = useTranslation()
  const { data } = useAppList()
  const apps = appsAvailable() ? (data ?? []).filter((app) => app.isApproved && appGranted(app).includes('notifications')) : []
  if (apps.length === 0) return null

  return (
    <div>
      <p className={groupClass}>{t('notifications.settings.apps')}</p>
      <div className={listClass}>
        {apps.map((app) => (
          <Link
            key={app.id}
            to={RouterPage.SETTINGS_APP(app.id)}
            className={`${rowClass} hover:bg-accent/40 active:bg-accent/40`}
          >
            <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
            <bdi className="min-w-0 flex-1 truncate text-sm">{app.name}</bdi>
            <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          </Link>
        ))}
      </div>
      <p className={footClass}>{t('notifications.settings.apps_hint')}</p>
    </div>
  )
}
