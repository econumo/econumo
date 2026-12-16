import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { isOptionalPermission, orderedPermissions, type AppNotificationSettingsDto, type AppPermission } from '@/api/dto/apps'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

const settingsRowClass = 'rounded-lg bg-econumo-card px-4 py-3.5'

// Literal keys, so the catalogue guard sees each one.
function permissionText(t: TFunction, permission: AppPermission): { title: string; hint: string } {
  switch (permission) {
    case 'read':
      return { title: t('apps.permission.read'), hint: t('apps.permission.readHint') }
    case 'users':
      return { title: t('apps.permission.users'), hint: t('apps.permission.usersHint') }
    case 'write':
      return { title: t('apps.permission.write'), hint: t('apps.permission.writeHint') }
    case 'import':
      return { title: t('apps.permission.import'), hint: t('apps.permission.importHint') }
    case 'notifications':
      return { title: t('apps.permission.notifications'), hint: t('apps.permission.notificationsHint') }
    case 'ai':
      return { title: t('apps.permission.ai'), hint: t('apps.permission.aiHint') }
  }
}

interface AppAccessListProps {
  // What the app asks for.
  permissions: readonly AppPermission[]
  // Which optional permissions are on.
  granted?: readonly AppPermission[]
  // Given, an optional permission's row carries a switch.
  onToggle?: (permission: AppPermission, on: boolean) => void
  // The notifications permission shows as two switches, Send and Dot: it is
  // granted while either is on.
  notify?: AppNotificationSettingsDto
  onNotifyToggle?: (change: Partial<AppNotificationSettingsDto>) => void
  switchesDisabled?: boolean
}

interface AccessRow {
  key: string
  title: string
  hint: string
  // Absent: a row without a switch.
  checked?: boolean
  onChange?: (on: boolean) => void
}

// What an app may do: what it asks for in its consent, what it asks for and was
// granted in its settings.
export function AppAccessList({ permissions, granted = [], onToggle, notify, onNotifyToggle, switchesDisabled }: AppAccessListProps) {
  const { t } = useTranslation()
  const labelId = useId()
  const rowId = useId()
  const rows = orderedPermissions(permissions).flatMap((permission): AccessRow[] => {
    const { title, hint } = permissionText(t, permission)
    if (permission === 'notifications') {
      const switchable = onNotifyToggle !== undefined && notify !== undefined
      return [
        { key: 'notifications', title, hint, checked: switchable ? notify.send : undefined, onChange: switchable ? (on) => onNotifyToggle({ send: on }) : undefined },
        {
          key: 'notifications-dot', title: t('apps.permission.dot'), hint: t('apps.permission.dotHint'),
          checked: switchable ? notify.dot : undefined, onChange: switchable ? (on) => onNotifyToggle({ dot: on }) : undefined,
        },
      ]
    }
    const switchable = onToggle !== undefined && isOptionalPermission(permission)
    return [{
      key: permission, title, hint,
      checked: switchable ? granted.includes(permission) : undefined,
      onChange: switchable ? (on) => onToggle(permission, on) : undefined,
    }]
  })

  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3 id={labelId}>{t('apps.app.access')}</h3>
      </Label>
      <ul aria-labelledby={labelId} className="flex flex-col gap-2">
        {rows.map((row) => {
          const id = `${rowId}-${row.key}`
          const switchable = row.onChange !== undefined
          return (
            <li
              key={row.key}
              data-testid={`app-permission-${row.key}`}
              className={`flex items-center justify-between gap-4 ${settingsRowClass}`}
            >
              <div className="flex min-w-0 flex-col gap-0.5">
                {switchable ? <label htmlFor={id} className="text-sm">{row.title}</label> : <span className="text-sm">{row.title}</span>}
                {row.hint && <span className="text-xs text-muted-foreground">{row.hint}</span>}
                {switchable && <span id={`${id}-hint`} className="text-xs text-muted-foreground">{t('apps.permission.optional')}</span>}
              </div>
              {row.onChange && (
                <Switch
                  id={id}
                  aria-describedby={`${id}-hint`}
                  checked={row.checked === true}
                  disabled={switchesDisabled}
                  onCheckedChange={row.onChange}
                />
              )}
            </li>
          )
        })}
      </ul>
    </div>
  )
}
