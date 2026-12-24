import { Fragment, useState } from 'react'
import type { ReactNode } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import { Button } from '@/components/ui/button'
import { useIsCompact } from '@/hooks/useIsCompact'
import { previousPathname } from '@/lib/navigation'
import { RouterPage } from '@/app/router-pages'
import { OfflineNotice } from '@/components/OfflineNotice'

interface Crumb {
  label: string
  to: string
}

interface SettingsShellProps {
  /** mobile toolbar title */
  title: string
  /** desktop heading (defaults to title) */
  heading?: string
  /** a second line under the mobile title, which has no breadcrumbs to say whose page it is */
  subtitle?: string
  /** the page's parent; one of the two pages the mobile back button may return to */
  backTo: string
  /** desktop breadcrumbs shown above the heading */
  crumbs?: Crumb[]
  /** extra toolbar actions (both modes) */
  actions?: ReactNode
  /** desktop-only control sitting on the heading's right edge */
  titleAction?: ReactNode
  /** something on the page can still be changed offline (queued), so it gets no offline notice */
  editableOffline?: boolean
  children: ReactNode
}

export function SettingsShell({ title, heading, subtitle, backTo, crumbs, actions, titleAction, editableOffline = false, children }: SettingsShellProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  // an empty list means the page lives outside Settings (the Inbox): no breadcrumb row
  const trail = crumbs ?? [{ label: t('settings.page.header_desktop'), to: '/settings' }]

  // Where the user arrived from, captured at mount (the in-app trail, not the
  // browser history — that can hold restored/redirect entries).
  const [cameFrom] = useState(() => previousPathname())

  // On compact viewports this chevron is the ONLY exit (no sidebar). It returns
  // to the origin only when that is this page's parent or the main screen; any
  // other or unknown origin falls back to the main screen, so a broken history
  // can never trap the user in settings.
  // Adding a connector ends on the new one's page, whose parent is the list, not the page it was added from.
  const goBack = () => {
    if (cameFrom === RouterPage.SETTINGS_INSTITUTIONS_ADD && backTo === RouterPage.SETTINGS_INSTITUTIONS) {
      void navigate(backTo)
      return
    }
    void navigate(cameFrom === backTo || cameFrom === RouterPage.HOME ? cameFrom : RouterPage.HOME)
  }

  return (
    <div className="flex h-full flex-col gap-3 p-4">
      {isCompact ? (
        <header className="flex items-center gap-2">
          <Button type="button" variant="ghost" size="icon" aria-label="back" title={t('common.button.back.label')} onClick={goBack}>
            <ChevronLeft className="size-5" />
          </Button>
          {subtitle ? (
            <div className="min-w-0 flex-1 text-center">
              <h1 className="truncate text-lg">{title}</h1>
              <p className="break-words text-xs text-muted-foreground">{subtitle}</p>
            </div>
          ) : (
            <h1 className="flex-1 truncate text-center text-lg">{title}</h1>
          )}
          <div className="flex min-w-9 justify-end">{actions}</div>
        </header>
      ) : (
        // Vue anatomy: breadcrumb chip, large light title, wide action button UNDER the title
        <header className="flex flex-col gap-1">
          {trail.length > 0 ? (
            <nav className="flex items-center gap-1">
              {trail.map((crumb, i) => (
                <Fragment key={crumb.to}>
                  {i > 0 ? <ChevronRight className="size-3 text-muted-foreground" aria-hidden="true" /> : null}
                  <Link
                    to={crumb.to}
                    className="rounded bg-econumo-card px-2 py-0.5 text-xs text-muted-foreground hover:bg-econumo-hover"
                  >
                    {crumb.label}
                  </Link>
                </Fragment>
              ))}
            </nav>
          ) : null}
          {titleAction ? (
            <div className="flex items-center gap-2 lg:max-w-xl">
              <h1 className="min-w-0 truncate text-[26px] font-normal leading-snug">{heading ?? title}</h1>
              {/* a long heading truncates; the control keeps its size */}
              <span className="shrink-0">{titleAction}</span>
            </div>
          ) : (
            <h1 className="truncate text-[26px] font-normal leading-snug">{heading ?? title}</h1>
          )}
          {actions ? (
            <div className="mt-2 flex items-center gap-2 lg:max-w-xl [&_button:not([data-slot=switch])]:min-w-44">{actions}</div>
          ) : null}
        </header>
      )}
      {editableOffline ? null : <OfflineNotice className="lg:max-w-xl" />}
      {/* -mx/px pair: 4px of in-scroller breathing room so focus rings at the
          content edge aren't clipped (overflow-y:auto also clips the x axis).
          On desktop the content column is capped like the settings hub, so
          row actions don't drift to the far right of the screen. */}
      {/* overflow-x-hidden: invisible tap-target halos (e.g. the Switch ::after)
          must not turn into a few px of horizontal scroll on mobile. */}
      <div className="-mx-1 min-h-0 flex-1 overflow-x-hidden overflow-y-auto px-1">
        <div className="lg:max-w-xl">{children}</div>
      </div>
    </div>
  )
}
