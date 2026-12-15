import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { changesNothing, isOptionalPermission, orderedPermissions, type AppPermission } from '@/api/dto/apps'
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
      return { title: t('apps.permission.notifications'), hint: '' }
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
  switchesDisabled?: boolean
}

// What an app may do: what it asks for in its consent, what it asks for and was
// granted in its settings.
export function AppAccessList({ permissions, granted = [], onToggle, switchesDisabled }: AppAccessListProps) {
  const { t } = useTranslation()
  const labelId = useId()
  const rowId = useId()
  const rows = orderedPermissions(permissions)

  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3 id={labelId}>{t('apps.app.access')}</h3>
      </Label>
      <ul aria-labelledby={labelId} className="flex flex-col gap-2">
        {rows.map((permission) => {
          const { title, hint } = permissionText(t, permission)
          const switchable = onToggle !== undefined && isOptionalPermission(permission)
          const id = `${rowId}-${permission}`
          return (
            <li
              key={permission}
              data-testid={`app-permission-${permission}`}
              className={`flex items-center justify-between gap-4 ${settingsRowClass}`}
            >
              <div className="flex min-w-0 flex-col gap-0.5">
                {switchable ? <label htmlFor={id} className="text-sm">{title}</label> : <span className="text-sm">{title}</span>}
                {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
                {switchable && <span id={`${id}-hint`} className="text-xs text-muted-foreground">{t('apps.permission.optional')}</span>}
              </div>
              {switchable && (
                <Switch
                  id={id}
                  aria-describedby={`${id}-hint`}
                  checked={granted.includes(permission)}
                  disabled={switchesDisabled}
                  onCheckedChange={(on) => onToggle(permission, on)}
                />
              )}
            </li>
          )
        })}
      </ul>
      {changesNothing(rows) && <p className="px-1 text-xs text-muted-foreground">{t('apps.permission.readOnly')}</p>}
    </div>
  )
}
