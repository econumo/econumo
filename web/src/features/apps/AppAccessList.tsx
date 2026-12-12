import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import type { AppAccess } from '@/api/dto/apps'
import { Label } from '@/components/ui/label'

const settingsRowClass = 'rounded-lg bg-econumo-card px-4 py-3.5'

// What an app may do: the approved snapshot in its settings, the facts being
// allowed in its consent.
export function AppAccessList({ access, notifications }: { access: AppAccess; notifications: boolean }) {
  const { t } = useTranslation()
  const labelId = useId()
  const rows = [
    {
      key: 'data',
      title: t(access === 'write' ? 'apps.app.writeAccess' : 'apps.app.readAccess'),
      hint: t(access === 'write' ? 'apps.approval.writeAccess' : 'apps.approval.readAccess'),
    },
    ...(notifications ? [{ key: 'notifications', title: t('apps.app.notifyAccess'), hint: '' }] : []),
  ]

  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3 id={labelId}>{t('apps.app.access')}</h3>
      </Label>
      <ul aria-labelledby={labelId} className="flex flex-col gap-2">
        {rows.map((row) => (
          <li
            key={row.key}
            data-testid={row.key === 'notifications' ? 'app-approval-notifications' : undefined}
            className={`flex flex-col gap-0.5 ${settingsRowClass}`}
          >
            <span className="text-sm">{row.title}</span>
            {row.hint && <span className="text-xs text-muted-foreground">{row.hint}</span>}
          </li>
        ))}
      </ul>
    </div>
  )
}
