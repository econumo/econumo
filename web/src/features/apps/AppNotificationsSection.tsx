import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import type { AppNotificationSettingsDto } from '@/api/dto/apps'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

const ALL_ON: AppNotificationSettingsDto = { send: true, dot: true, status: true }
const ALL_OFF: AppNotificationSettingsDto = { send: false, dot: false, status: false }

interface AppNotificationsSectionProps {
  // The app holds the notifications permission.
  allowed: boolean
  notify: AppNotificationSettingsDto
  // The switches as they should be stored; all off withdraws the permission.
  onChange: (next: AppNotificationSettingsDto) => void
  disabled: boolean
}

// The notifications permission as iOS shows it: Allow notifications, and the
// ways it reaches the user under it while it is on.
export function AppNotificationsSection({ allowed, notify, onChange, disabled }: AppNotificationsSectionProps) {
  const { t } = useTranslation()
  const labelId = useId()
  const rowId = useId()
  const rows: { key: keyof AppNotificationSettingsDto; title: string; hint: string }[] = [
    { key: 'send', title: t('apps.notify.alerts'), hint: t('apps.notify.alertsHint') },
    { key: 'dot', title: t('apps.notify.badge'), hint: t('apps.notify.badgeHint') },
    { key: 'status', title: t('apps.notify.status'), hint: t('apps.notify.statusHint') },
  ]
  const allowId = `${rowId}-allow`
  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3 id={labelId}>{t('apps.notify.title')}</h3>
      </Label>
      <ul aria-labelledby={labelId} className="flex flex-col divide-y divide-border rounded-lg bg-econumo-card">
        <li data-testid="app-notifications-allow" className="flex items-center justify-between gap-4 px-4 py-3.5">
          <label htmlFor={allowId} className="text-sm">{t('apps.notify.allow')}</label>
          <Switch id={allowId} checked={allowed} disabled={disabled} onCheckedChange={(on) => onChange(on ? ALL_ON : ALL_OFF)} />
        </li>
        {allowed && rows.map((row) => {
          const id = `${rowId}-${row.key}`
          return (
            <li key={row.key} data-testid={`app-notifications-${row.key}`} className="flex items-center justify-between gap-4 px-4 py-3.5">
              <div className="flex min-w-0 flex-col gap-0.5">
                <label htmlFor={id} className="text-sm">{row.title}</label>
                <span id={`${id}-hint`} className="text-xs text-muted-foreground">{row.hint}</span>
              </div>
              <Switch
                id={id}
                aria-describedby={`${id}-hint`}
                checked={notify[row.key]}
                disabled={disabled}
                onCheckedChange={(on) => onChange({ ...notify, [row.key]: on })}
              />
            </li>
          )
        })}
      </ul>
    </div>
  )
}
