import { useId } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import type { AppNotificationAppDto, AppNotificationDto, AppNotificationListDto } from '@/api/dto/notification'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { AppLogo } from '@/features/apps/AppLogo'
import { appSearchParams, isValidAppPath } from '@/features/apps/protocol'
import { noticeAppProps, useDismissAppNotification } from '@/features/apps/queries'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'
import { InboxSection } from './InboxSection'
import { hasAppFacts } from './useInbox'

// The path is the app's own; only Econumo's app route is ever opened.
function appTarget(item: AppNotificationDto): string {
  const page = RouterPage.APP(item.appId)
  return item.path !== '' && isValidAppPath(item.path) ? `${page}?${appSearchParams(item.path).toString()}` : page
}

// The name and the text are the app's words: plain text, bidi-isolated, and
// kept apart from each other so the text never reads as Econumo's.
function AppNotificationRow({ item, app }: { item: AppNotificationDto; app: AppNotificationAppDto }) {
  const { t } = useTranslation()
  // One mutation per row: a shared one tracks only the latest call, so a second
  // row's dismissal would re-enable the first while its own is still in flight.
  const dismiss = useDismissAppNotification()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const online = useOnline()
  const textId = useId()
  return (
    <div data-testid={`app-notification-${item.id}`} className="flex items-stretch rounded-lg bg-econumo-card">
      <button
        type="button"
        aria-label={t('inbox.apps.open', { name: `\u2068${app.name}\u2069` })}
        aria-describedby={textId}
        className="flex min-w-0 flex-1 flex-col gap-1 rounded-lg px-3 py-2 text-left hover:bg-econumo-hover"
        onClick={() => {
          trackEvent(METRICS.APP_NOTIFICATION_OPEN, noticeAppProps(queryClient, item.appId))
          navigate(appTarget(item))
        }}
      >
        <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
          <AppLogo app={app} className="size-4 rounded-sm" iconClassName="size-4" />
          <bdi className="min-w-0 truncate">{app.name}</bdi>
        </span>
        <bdi id={textId} className="break-words">{item.text}</bdi>
      </button>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="self-center"
        aria-label={t('inbox.apps.dismiss')}
        title={t('inbox.apps.dismiss')}
        disabled={!online || dismiss.isPending}
        onClick={() => dismiss.mutate(item)}
      >
        <X className="size-4" />
      </Button>
    </div>
  )
}

export function AppNotificationsSection({ list }: { list: AppNotificationListDto }) {
  const { t } = useTranslation()
  const items = list.items.filter((item) => hasAppFacts(list, item))
  if (items.length === 0) {
    return null
  }
  return (
    <InboxSection title={t('inbox.sections.apps')}>
      <div className="flex flex-col gap-2">
        {items.map((item) => (
          <AppNotificationRow key={item.id} item={item} app={list.apps[item.appId]} />
        ))}
      </div>
    </InboxSection>
  )
}
