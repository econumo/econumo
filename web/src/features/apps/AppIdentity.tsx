import type { JSX } from 'react'
import { useTranslation } from 'react-i18next'
import type { AppDto } from '@/api/dto/apps'
import { AppLogo } from './AppLogo'

export function AppIdentity({ app }: { app: Pick<AppDto, 'name' | 'logo' | 'icon' | 'isGlobal'> }): JSX.Element {
  const { t } = useTranslation()
  return (
    <div className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-2.5">
      <AppLogo app={app} className="size-8 shrink-0 rounded-md" iconClassName="text-2xl text-muted-foreground" />
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate text-sm">{app.name}</span>
        {app.isGlobal && <span className="truncate text-[11px] text-muted-foreground">{t('apps.settings.official')}</span>}
      </div>
    </div>
  )
}

// An app's origin is its identity and part of what was approved: another
// address is another app, so it is shown, never edited.
export function AppAddress({ origin }: { origin: string }): JSX.Element {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-0.5 rounded-lg bg-econumo-card px-4 py-2.5">
      <span className="text-[11px] text-muted-foreground">{t('apps.settings.address.label')}</span>
      <span className="select-text text-sm [overflow-wrap:anywhere]">{origin}</span>
    </div>
  )
}
