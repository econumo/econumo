import { useState, type JSX } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import coins from '@/assets/econumo-coins.svg?inline'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { useFolders } from '@/features/accounts/queries'
import { orderedApps } from '@/features/sidebar/sidebarTree'
import { METRICS, trackEvent } from '@/lib/metrics'
import { AppLogo } from './AppLogo'
import { useLauncherListPath } from './queries'
import { useLauncherApps } from './useOfflineRecord'

const ITEM = 'min-h-11 gap-3 px-3 text-base'

// The way out of an app where no sidebar shows. `app` is null while the page has no app to name
// (loading, an unknown app): the menu still leads home.
export function AppSwitcher({ appId, app, atStart }: { appId: string; app: Pick<AppDto, 'name' | 'logo' | 'icon'> | null; atStart: boolean }): JSX.Element {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      {/* On an iPhone a touch over the app goes into its frame and never reaches the menu's own
          outside-press handling: this layer over the frame takes it. */}
      {open ? createPortal(<div aria-hidden="true" data-testid="app-switcher-backdrop" className="pointer-events-auto fixed inset-0 z-40 bg-black/10" />, document.body) : null}
      <h1 className="min-w-0 text-base">
        <DropdownMenuTrigger className="flex min-h-10 max-w-full items-center gap-2 rounded-lg px-1 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
          {app ? <AppLogo app={app} className="size-8 rounded-md" iconClassName="text-2xl text-muted-foreground" /> : null}
          <span className="min-w-0 truncate">{app ? app.name : t('apps.sidebar.group')}</span>
          <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
        </DropdownMenuTrigger>
      </h1>
      <DropdownMenuContent className="w-64 max-w-[calc(100vw-1rem)]">
        <Places appId={appId} atStart={atStart} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// Mounted only with the open menu: the launcher's list reads every saved app record.
function Places({ appId, atStart }: { appId: string; atStart: boolean }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const launcherList = useLauncherListPath()
  const launchers = useLauncherApps()
  const { data: folders } = useFolders()
  const apps = folders ? orderedApps(launchers, folders, { hidden: 'drop', keepId: appId }) : launchers

  const go = (target: 'home' | 'current' | 'other', to: string) => () => {
    trackEvent(METRICS.APP_SWITCHER_SELECT, { target })
    // On the start page already, one more history entry would make the next Back do nothing.
    void navigate(to, { replace: target === 'current' && atStart })
  }

  return (
    <>
      <DropdownMenuItem className={ITEM} onSelect={go('home', launcherList)}>
        <img src={coins} alt="" className="size-6 shrink-0 object-contain" />
        {t('apps.switcher.home')}
      </DropdownMenuItem>
      {apps.map((a) => (
        // The app itself too: from an inner page it leads to the app's start page.
        <DropdownMenuItem
          key={a.id}
          className={a.id === appId ? `${ITEM} bg-muted` : ITEM}
          aria-current={a.id === appId ? 'page' : undefined}
          onSelect={go(a.id === appId ? 'current' : 'other', RouterPage.APP(a.id))}
        >
          <AppLogo app={a} className="size-6" iconClassName="text-lg text-entity-icon" />
          <span className="min-w-0 truncate">{a.name}</span>
        </DropdownMenuItem>
      ))}
    </>
  )
}
