import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useMatch, useNavigate } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { useSidebarStore } from '@/app/uiStore'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { useIsCompact } from '@/hooks/useIsCompact'
import { appsAvailable } from '@/lib/config'
import { AppLogo } from './AppLogo'
import { useLauncherText } from './launcherStore'
import { useAppList } from './queries'

const SELECTED = 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark'

function launcherTitle(name: string, text: string): string {
  return text ? `${name} — ${text}` : name
}

function RailLauncher({ app, selected, onOpen }: { app: AppDto; selected: boolean; onOpen: () => void }) {
  const text = useLauncherText(app)
  return (
    <button
      type="button"
      aria-label={app.name}
      aria-current={selected ? 'page' : undefined}
      title={launcherTitle(app.name, text)}
      className={`grid size-10 shrink-0 place-items-center rounded-lg ${selected ? SELECTED : 'bg-econumo-card hover:bg-econumo-hover'}`}
      onClick={onOpen}
    >
      <AppLogo app={app} className="size-6" iconClassName={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
    </button>
  )
}

function TileLauncher({ app, selected, onOpen }: { app: AppDto; selected: boolean; onOpen: () => void }) {
  const text = useLauncherText(app)
  return (
    <button
      type="button"
      aria-current={selected ? 'page' : undefined}
      className={`relative flex w-full flex-col items-start overflow-hidden rounded-2xl p-3 pb-2 text-left ${
        selected ? `${SELECTED} text-white` : 'bg-econumo-card'
      }`}
      onClick={onOpen}
    >
      <AppLogo app={app} className="size-6" iconClassName={`text-2xl ${selected ? 'text-white' : 'text-entity-icon'}`} />
      <span className="mb-1 mt-2 min-h-8 w-full truncate text-sm" title={app.name}>
        {app.name}
      </span>
      <span className={`min-h-5 w-full truncate text-sm font-medium ${selected ? 'text-white/85' : 'text-muted-foreground'}`}>
        {text}
      </span>
    </button>
  )
}

function RowLauncher({ app, selected, onOpen }: { app: AppDto; selected: boolean; onOpen: () => void }) {
  const text = useLauncherText(app)
  return (
    <button
      type="button"
      aria-current={selected ? 'page' : undefined}
      title={launcherTitle(app.name, text)}
      className={`flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left ${selected ? `${SELECTED} text-white` : 'hover:bg-accent'}`}
      onClick={onOpen}
    >
      <span className={`grid size-9 shrink-0 place-items-center rounded-lg ${selected ? 'bg-white/20' : 'bg-econumo-card'}`}>
        <AppLogo app={app} className="size-6" iconClassName={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm leading-tight" title={app.name}>
          {app.name}
        </span>
        {text ? (
          <span className={`truncate text-[13px] leading-tight ${selected ? 'text-white/85' : 'text-muted-foreground'}`}>{text}</span>
        ) : null}
      </span>
    </button>
  )
}

export function SidebarApps({ collapsed }: { collapsed: boolean }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const openAppId = useMatch(RouterPage.APP(':appId'))?.params.appId
  const { data } = useAppList()
  const { appsOpen, toggleApps } = useSidebarStore()

  const apps = data?.filter((app) => app.isInstalled) ?? []
  if (!appsAvailable() || apps.length === 0) {
    return null
  }

  const open = (app: AppDto) => () => navigate(RouterPage.APP(app.id))

  if (collapsed) {
    return (
      // No top padding: the accounts above already end with theirs, so the
      // separator sits as far from the last account as from the first app.
      <nav className="flex flex-col items-center gap-1 px-2 pb-1">
        <div className="mx-auto my-1 h-px w-8 bg-border" />
        {apps.map((app) => (
          <RailLauncher key={app.id} app={app} selected={app.id === openAppId} onOpen={open(app)} />
        ))}
      </nav>
    )
  }

  const group = t('apps.sidebar.group')
  return (
    // The group continues the account folders' list: it sits one folder gap
    // below the last folder, whose list already ends with its bottom padding.
    <nav className={isCompact ? 'flex flex-col gap-3 px-4 pb-3' : '-mt-1 flex flex-col gap-1 px-3 pb-2'}>
      <Collapsible open={appsOpen} onOpenChange={toggleApps}>
        {isCompact ? (
          <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-2xl py-1.5 pl-2">
            <span className="flex min-w-0 flex-1 flex-col text-left">
              <span className="truncate text-lg">{group}</span>
            </span>
            <span className="grid size-12 shrink-0 place-items-center rounded-lg bg-econumo-card">
              {appsOpen ? <ChevronDown className="size-5 text-muted-foreground" /> : <ChevronRight className="size-5 text-muted-foreground" />}
            </span>
          </CollapsibleTrigger>
        ) : (
          <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-md px-2 py-2.5 text-[15px] hover:bg-accent">
            <span className="flex-1 truncate text-left">{group}</span>
            {appsOpen ? <ChevronDown className="size-4 text-muted-foreground" /> : <ChevronRight className="size-4 text-muted-foreground" />}
          </CollapsibleTrigger>
        )}
        <CollapsibleContent>
          <ul className={isCompact ? 'grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3' : 'flex flex-col gap-0.5'}>
            {apps.map((app) => (
              <li key={app.id}>
                {isCompact ? (
                  <TileLauncher app={app} selected={app.id === openAppId} onOpen={open(app)} />
                ) : (
                  <RowLauncher app={app} selected={app.id === openAppId} onOpen={open(app)} />
                )}
              </li>
            ))}
          </ul>
        </CollapsibleContent>
      </Collapsible>
    </nav>
  )
}
