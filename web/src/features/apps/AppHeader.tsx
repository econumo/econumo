import type { JSX } from 'react'
import { ChevronLeft, Settings } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { useIsCompact } from '@/hooks/useIsCompact'
import { AppLogo } from './AppLogo'
import { useLauncherListPath } from './queries'

export function AppHeader({ app, onSettings }: { app: Pick<AppDto, 'id' | 'name' | 'logo' | 'icon'> | null; onSettings?: () => void }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const launcherList = useLauncherListPath()

  return (
    <header className="flex min-h-12 shrink-0 items-center gap-2 border-b px-2 py-1.5 lg:px-4">
      {isCompact && (
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label="back"
          title={t('common.button.back.label')}
          onClick={() => void navigate(launcherList)}
        >
          <ChevronLeft className="size-5" />
        </Button>
      )}
      {app && (
        <>
          <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" />
          <h1 className="min-w-0 flex-1 truncate text-base">{app.name}</h1>
          {onSettings && (
            <Button type="button" variant="ghost" size="icon" title={t('apps.page.settings')} aria-label={t('apps.page.settings')} onClick={onSettings}>
              <Settings className="size-5" />
            </Button>
          )}
        </>
      )}
    </header>
  )
}
