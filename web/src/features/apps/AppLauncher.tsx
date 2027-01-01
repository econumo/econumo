import { useContext, useId } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { AppDto } from '@/api/dto/apps'
import { AppLogo } from './AppLogo'
import { AppsLiveContext } from './appsLive'
import { launcherTextHeld } from './authority'
import { useLauncherText, useStopId } from './launcherStore'
import { applicableEntry, lastAppliedAnswer, useAnswerSerial } from './listAnswer'
import { isShellOrigin, shellOrigins } from './protocol'
import { appHasNotifications } from './queries'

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
        className={`relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl p-3 pb-2 text-left ${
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

const VARIANTS = { rail: RailLauncher, tile: TileLauncher, row: RowLauncher }

/** One app of the sidebar. Its dot and call to action need the AppsLiveContext that SidebarTree gives; without it neither shows. */
export function AppLauncher({ app, variant, selected, onOpen }: { app: AppDto; variant: keyof typeof VARIANTS; selected: boolean; onOpen: () => void }) {
  const live = useContext(AppsLiveContext)
  const Launcher = VARIANTS[variant]
  return <Launcher app={app} selected={selected} dot={live && appHasNotifications(app)} action={live && needsAction(app)} onOpen={onOpen} />
}
