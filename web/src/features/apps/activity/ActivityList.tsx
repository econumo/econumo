import type { JSX } from 'react'
import { ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import type { AppActivityItemDto, AppActivitySource } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { formatDayHeading } from '@/lib/datetime'
import { isActivityCursorInvalid } from '../errors'
import { activityItemText } from './activityText'
import type { useAppActivity } from './queries'

interface ActivityListProps {
  query: ReturnType<typeof useAppActivity>
}

// The wire time is already the viewer's wall clock: a Date would move a time
// that falls in the browser's own DST gap.
function clockTime(at: string): string {
  return at.slice(11, 16)
}

export function ActivityList({ query }: ActivityListProps): JSX.Element | null {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const { data, error } = query

  // Activity is never shown offline, not even a list cached before.
  if (!online) {
    return <OfflineUnavailable />
  }
  const loading = <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p>
  if (data === undefined) {
    if (query.isError) {
      return (
        <div className="flex flex-col items-start gap-3">
          <p className="text-sm text-muted-foreground">{t('apps.activity.loadFailed')}</p>
          <Button type="button" variant="outline" disabled={query.isFetching} onClick={() => void query.refetch()}>
            {t('apps.frame.retry')}
          </Button>
        </div>
      )
    }
    return query.isLoading ? loading : null
  }
  // A refused next page resets the query right after this render: the list is starting over.
  if (isActivityCursorInvalid(error)) {
    return loading
  }

  const items = data.pages.flatMap((page) => page.items)
  if (items.length === 0) {
    return <p className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('apps.activity.empty')}</p>
  }

  const days: { day: string; rows: { item: AppActivityItemDto; index: number }[] }[] = []
  items.forEach((item, index) => {
    const last = days.at(-1)
    if (last && last.day === item.day) {
      last.rows.push({ item, index })
    } else {
      days.push({ day: item.day, rows: [{ item, index }] })
    }
  })

  return (
    <div className="flex flex-col gap-2">
      {days.map(({ day, rows }) => (
        <section key={day} className="flex flex-col gap-2">
          <h2 className="px-1 pt-2 text-xs uppercase text-muted-foreground">{formatDayHeading(day, i18n.language)}</h2>
          <ul className="flex flex-col gap-2">
            {rows.map(({ item, index }) => (
              <li key={index}>
                <ActivityRow item={item} lang={i18n.language} />
              </li>
            ))}
          </ul>
        </section>
      ))}
      {query.isFetchNextPageError ? (
        <div className="flex flex-col items-start gap-3 pt-1">
          <p className="text-sm text-muted-foreground">{t('apps.activity.pageFailed')}</p>
          <Button type="button" variant="outline" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
            {t('apps.frame.retry')}
          </Button>
        </div>
      ) : null}
      {!query.isFetchNextPageError && query.hasNextPage ? (
        <Button type="button" variant="secondary" className="self-center" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>
          {t('apps.activity.loadMore')}
        </Button>
      ) : null}
    </div>
  )
}

function ActivityRow({ item, lang }: { item: AppActivityItemDto; lang: string }): JSX.Element {
  const { t } = useTranslation()
  const time = clockTime(item.at)
  const notes: string[] = []
  // "denied" already says refused, on an entry and on a summary whose every
  // request was; any other action keeps its refusal marker.
  const denied = item.verb === 'denied'
  if (item.type === 'reads') {
    const refused = item.counts?.refused ?? 0
    if (refused > 0 && !(denied && refused === item.count)) {
      notes.push(t('apps.activity.refusedCount', { count: refused }))
    }
    if ((item.counts?.failed ?? 0) > 0) {
      notes.push(t('apps.activity.failedCount', { count: item.counts.failed }))
    }
  } else if (item.outcome === 'refused' && !denied) {
    notes.push(t('apps.activity.refused'))
  } else if (item.outcome === 'failed') {
    notes.push(t('apps.activity.failed'))
  }

  const body = (
    <span className="flex min-w-0 flex-1 flex-col gap-0.5">
      <span className="text-sm [overflow-wrap:anywhere]">{activityItemText(t, item, lang)}</span>
      <span className="flex min-w-0 items-baseline gap-1 text-xs text-muted-foreground">
        <SourceName name={item.appName} source={item.source} />
        <span className="shrink-0">· {item.type === 'reads' ? t('apps.activity.lastAt', { time }) : time}</span>
      </span>
      {notes.length > 0 ? <span className="text-xs text-destructive">{notes.join(' · ')}</span> : null}
    </span>
  )

  const row = 'flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-3'

  // Only accounts have a page of their own; any other link type from a newer server stays text.
  const accountId = item.link?.type === 'account' ? item.link.id : undefined
  if (accountId !== undefined) {
    return (
      <Link to={RouterPage.ACCOUNT(accountId)} className={`${row} hover:bg-econumo-hover`}>
        {body}
        <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      </Link>
    )
  }
  return <div className={row}>{body}</div>
}

// A personal token is named by its label with a muted mark, as "Official" marks
// a global app; a token without a label shows the mark alone.
export function SourceName({ name, source }: { name: string; source: AppActivitySource }): JSX.Element {
  const { t } = useTranslation()
  if (source !== 'token') {
    return <span className="min-w-0 truncate">{name}</span>
  }
  return (
    <span className="flex min-w-0 items-baseline gap-1">
      {name !== '' ? <span className="min-w-0 truncate">{name}</span> : null}
      <span className="shrink-0 text-xs text-muted-foreground">{t('apps.activity.tokenMark')}</span>
    </span>
  )
}
