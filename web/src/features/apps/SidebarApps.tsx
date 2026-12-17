import { useId } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useMatch, useNavigate } from 'react-router'
import type { AppDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { useSidebarStore } from '@/app/uiStore'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { appsAvailable } from '@/lib/config'
import { AppLogo } from './AppLogo'
import { launcherTextHeld } from './authority'
import { useLauncherText, useStopId } from './launcherStore'
import { applicableEntry, lastAppliedAnswer, useAnswerSerial } from './listAnswer'
import { isShellOrigin, shellOrigins } from './protocol'
import { appHasNotifications, isUsableNow, useAppList } from './queries'
import { useOfflineLaunchers } from './useOfflineRecord'

const SELECTED = 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark'

function launcherTitle(name: string, text: string): string {
  return text ? `${name} — ${text}` : name
}

interface LauncherProps {
  app: AppDto
  selected: boolean
  // The dot of waiting notifications; an app waiting for the user's consent
  // shows the dot too, with its call to action as the visible text.
  dot: boolean
  action: boolean
  onOpen: () => void
}

// An app on Econumo's own address, or one that leaves this server out, can
// never be allowed here, so it asks for nothing.
function needsAction(app: AppDto): boolean {
  return app.isInstalled && !app.isApproved && app.notForServer !== true && !isShellOrigin(app.origin, shellOrigins())
}

// The list's own text only from an answer that still holds for the app: a restored list, an edit
// or a stop moved since may describe an app the user can no longer rely on.
function useListedText(appId: string): string {
  const client = useQueryClient()
  useAnswerSerial(client)
  useStopId(appId)
  if (launcherTextHeld(appId)) {
    return ''
  }
  return applicableEntry(lastAppliedAnswer(client), appId)?.launcherText ?? ''
}

function useShownText(app: AppDto, action: boolean): string {
  const { t } = useTranslation()
  const text = useLauncherText({ ...app, launcherText: useListedText(app.id) })
  return action ? t('apps.sidebar.actionRequired') : text
}

// The ring takes the colour of the surface behind the logo, so the dot reads on
// either theme; on the selected gradient the dot is white like the icon.
const DOT = 'absolute -top-0.5 -right-0.5 size-2 rounded-full ring-2'

function LauncherLogo({ app, dot, selected, iconClassName }: { app: AppDto; dot: boolean; selected: boolean; iconClassName: string }) {
  return (
    <span className="relative inline-flex">
      <AppLogo app={app} className="size-6" iconClassName={iconClassName} />
      {dot ? (
        <span
          aria-hidden="true"
          className={`${DOT} ${selected ? 'bg-white ring-econumo-magenta' : 'bg-primary ring-econumo-card'}`}
          data-testid="app-dot"
        />
      ) : null}
    </span>
  )
}

// Outside the button, so it describes the launcher without becoming part of its name.
function DotDescription({ id, app }: { id: string; app: AppDto }) {
  const { t } = useTranslation()
  // The app chose its name: isolated so its direction cannot reorder the sentence.
  return (
    <span id={id} className="sr-only">
      {t('apps.sidebar.hasNotifications', { name: `\u2068${app.name}\u2069` })}
    </span>
  )
}

function RailLauncher({ app, selected, dot, action, onOpen }: LauncherProps) {
  const text = useShownText(app, action)
  const dotId = useId()
  const textId = useId()
  // aria-describedby replaces the title as the description, and on the rail the
  // title is the only place the launcher text shows, so the text joins the dot's.
  const describedBy = text ? `${textId} ${dotId}` : dotId
  return (
    <>
      <button
        type="button"
        aria-label={app.name}
        aria-describedby={dot ? describedBy : undefined}
        aria-current={selected ? 'page' : undefined}
        title={launcherTitle(app.name, text)}
        className={`grid size-10 shrink-0 place-items-center rounded-lg ${selected ? SELECTED : 'bg-econumo-card hover:bg-econumo-hover'}`}
        onClick={onOpen}
      >
        <LauncherLogo app={app} dot={dot || action} selected={selected} iconClassName={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
      </button>
      {dot && text ? (
        <span id={textId} className="sr-only">
          {text}
        </span>
      ) : null}
      {dot ? <DotDescription id={dotId} app={app} /> : null}
    </>
  )
}

function TileLauncher({ app, selected, dot, action, onOpen }: LauncherProps) {
  const text = useShownText(app, action)
  const dotId = useId()
  return (
    <>
      <button
        type="button"
        aria-describedby={dot ? dotId : undefined}
        aria-current={selected ? 'page' : undefined}
        className={`relative flex w-full flex-col items-start overflow-hidden rounded-2xl p-3 pb-2 text-left ${
          selected ? `${SELECTED} text-white` : 'bg-econumo-card'
        }`}
        onClick={onOpen}
      >
        <LauncherLogo app={app} dot={dot || action} selected={selected} iconClassName={`text-2xl ${selected ? 'text-white' : 'text-entity-icon'}`} />
        <span className="mb-1 mt-2 min-h-8 w-full truncate text-sm" title={app.name}>
          {app.name}
        </span>
        <span className={`min-h-5 w-full truncate text-sm font-medium ${selected ? 'text-white/85' : 'text-muted-foreground'}`}>
          {text}
        </span>
      </button>
      {dot ? <DotDescription id={dotId} app={app} /> : null}
    </>
  )
}

function RowLauncher({ app, selected, dot, action, onOpen }: LauncherProps) {
  const text = useShownText(app, action)
  const dotId = useId()
  return (
    <>
      <button
        type="button"
        aria-describedby={dot ? dotId : undefined}
        aria-current={selected ? 'page' : undefined}
        title={launcherTitle(app.name, text)}
        className={`flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left ${selected ? `${SELECTED} text-white` : 'hover:bg-accent'}`}
        onClick={onOpen}
      >
        <span className={`grid size-9 shrink-0 place-items-center rounded-lg ${selected ? 'bg-white/20' : 'bg-econumo-card'}`}>
          <LauncherLogo app={app} dot={dot || action} selected={selected} iconClassName={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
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
      {dot ? <DotDescription id={dotId} app={app} /> : null}
    </>
  )
}

export function SidebarApps({ collapsed }: { collapsed: boolean }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const openAppId = useMatch(RouterPage.APP(':appId'))?.params.appId
  const query = useAppList()
  const online = useOnline()
  const { appsOpen, toggleApps } = useSidebarStore()

  // Beside the list it has, every app a saved record can open offline that the list lacks.
  const fromRecords = useOfflineLaunchers()
  const apps = [...(query.data?.filter((app) => app.isInstalled) ?? []), ...fromRecords]
  const live = isUsableNow(query, online)
  if (!appsAvailable() || apps.length === 0) {
    return null
  }

  const open = (app: AppDto) => () => navigate(RouterPage.APP(app.id))
  const dot = (app: AppDto) => live && appHasNotifications(app)
  // Like the dot, only from a list this session fetched: a cached one may predate an approval.
  const action = (app: AppDto) => live && needsAction(app)

  if (collapsed) {
    return (
      // No top padding: the accounts above already end with theirs, so the
      // separator sits as far from the last account as from the first app.
      <nav className="flex flex-col items-center gap-1 px-2 pb-1">
        <div className="mx-auto my-1 h-px w-8 bg-border" />
        {apps.map((app) => (
          <RailLauncher key={app.id} app={app} selected={app.id === openAppId} dot={dot(app)} action={action(app)} onOpen={open(app)} />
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
                  <TileLauncher app={app} selected={app.id === openAppId} dot={dot(app)} action={action(app)} onOpen={open(app)} />
                ) : (
                  <RowLauncher app={app} selected={app.id === openAppId} dot={dot(app)} action={action(app)} onOpen={open(app)} />
                )}
              </li>
            ))}
          </ul>
        </CollapsibleContent>
      </Collapsible>
    </nav>
  )
}
