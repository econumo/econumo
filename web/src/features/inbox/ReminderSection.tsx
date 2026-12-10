import { useTranslation } from 'react-i18next'
import type { NotificationReminderCardDto } from '@/api/dto/notification'
import { useUiStore } from '@/app/uiStore'
import { Button } from '@/components/ui/button'
import { useDismissNotification } from '@/features/notifications/queries'
import { useOnline } from '@/hooks/useOnline'
import { METRICS, trackEvent } from '@/lib/metrics'

export function ReminderSection({ reminder }: { reminder: NotificationReminderCardDto }) {
  const { t } = useTranslation()
  const online = useOnline()
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const dismiss = useDismissNotification()

  return (
    <div data-testid="reminder-card" className="flex flex-col gap-3 rounded-lg bg-econumo-card px-3 py-3">
      <div className="flex flex-col gap-0.5">
        <p>{t('inbox.reminder.title')}</p>
        <p className="text-sm text-muted-foreground">{t('inbox.reminder.text')}</p>
      </div>
      <div className="flex flex-wrap gap-2">
        {/* a queued add works offline, so this stays enabled */}
        <Button
          type="button"
          onClick={() => {
            trackEvent(METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'inbox' })
            openTransactionModal({})
          }}
        >
          {t('inbox.reminder.add')}
        </Button>
        <Button type="button" variant="ghost" disabled={!online || dismiss.isPending} onClick={() => dismiss.mutate(reminder.id)}>
          {t('inbox.reminder.dismiss')}
        </Button>
      </div>
    </div>
  )
}
