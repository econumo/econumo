import type { JSX } from 'react'
import { Settings } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { AppDto } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { useIsCompact } from '@/hooks/useIsCompact'
import { AppLogo } from './AppLogo'
import { AppSwitcher } from './AppSwitcher'

export function AppHeader({ appId, app, atStart, onSettings }: { appId: string; app: Pick<AppDto, 'id' | 'name' | 'logo' | 'icon'> | null; atStart: boolean; onSettings?: () => void }): JSX.Element {
  const { t } = useTranslation()
  const isCompact = useIsCompact()

  return (
    <header className="flex min-h-12 shrink-0 items-center gap-2 border-b px-2 py-1.5 lg:px-4">
      {isCompact ? (
        <AppSwitcher appId={appId} app={app} atStart={atStart} />
      ) : app ? (
        <>
          <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
          <h1 className="min-w-0 truncate text-base">{app.name}</h1>
        </>
      ) : null}
      {app && onSettings ? (
        <Button type="button" variant="ghost" size="icon" className="ml-auto" title={t('apps.page.settings')} aria-label={t('apps.page.settings')} onClick={onSettings}>
          <Settings className="size-5" />
        </Button>
      ) : null}
    </header>
  )
}
