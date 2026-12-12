import { useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useTranslation } from 'react-i18next'
import { ChevronDown, ChevronRight } from 'lucide-react'
import type { ImportQueuedEventDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { FailedImportsSection, SkippedSection, ToReviewSection } from '@/features/imports/QueueSections'
import { SuggestionsSection } from '@/features/imports/SuggestionsSection'
import { AppNotificationsSection } from './AppNotificationsSection'
import { DeletionNoticeSection } from './DeletionNoticeSection'
import { DueRecurringSection } from './DueRecurringSection'
import { FailedWritesSection } from './FailedWritesSection'
import { InboxSection } from './InboxSection'
import { LowBalanceSection } from './LowBalanceSection'
import { ReminderSection } from './ReminderSection'
import { SharingSection } from './SharingSection'
import { SyncProblemsSection } from './SyncProblemsSection'
import { useInbox } from './useInbox'

export function SkippedInboxSection({ skipped }: { skipped: ImportQueuedEventDto[] }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  return (
    <section className="flex flex-col gap-2">
      <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)}
        className="flex items-center gap-1 px-1 text-left text-xs uppercase text-muted-foreground">
        {open ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        <span role="heading" aria-level={2}>{t('inbox.sections.skipped', { count: skipped.length })}</span>
      </button>
      {open ? <SkippedSection skipped={skipped} /> : null}
    </section>
  )
}

export function InboxPage() {
  const { t } = useTranslation()
  const inbox = useInbox()
  // React Query v5 keeps stale data on a failed background refetch, so an
  // empty cached queue + a failed refetch must not still read "All caught up",
  // nor may app notices still on their way.
  const empty = inbox.isLoaded && inbox.appsSettled && !inbox.importsError && inbox.count === 0 && inbox.skipped.length === 0 && inbox.markedConnections.length === 0

  return (
    <SettingsShell title={t('inbox.title')} backTo={RouterPage.HOME} crumbs={[]} editableOffline>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-6">
        {empty ? <p className="px-1 text-sm text-muted-foreground">{t('inbox.empty')}</p> : null}
        {inbox.reminder ? (
          <InboxSection title={t('inbox.sections.today')}><ReminderSection reminder={inbox.reminder} /></InboxSection>
        ) : null}
        {inbox.failedWrites.length > 0 ? (
          <InboxSection title={t('inbox.sections.failed_writes')}><FailedWritesSection items={inbox.failedWrites} /></InboxSection>
        ) : null}
        {inbox.lowBalance.items.length > 0 ? (
          <InboxSection title={t('inbox.sections.low_balance')}><LowBalanceSection list={inbox.lowBalance} /></InboxSection>
        ) : null}
        {inbox.dueRecurring.length > 0 ? (
          <InboxSection title={t('inbox.sections.due')}><DueRecurringSection items={inbox.dueRecurring} /></InboxSection>
        ) : null}
        {inbox.importsOffline ? <OfflineUnavailable compact /> : null}
        {inbox.importsError ? (
          <div className="flex flex-col items-center gap-3 p-6 text-center">
            <p className="max-w-md text-sm text-muted-foreground">{t('common.app.error')}</p>
            <Button type="button" onClick={inbox.retryImports}>{t('imports.queue.retry')}</Button>
          </div>
        ) : null}
        {inbox.queued.length > 0 ? (
          <InboxSection title={t('inbox.sections.to_review')}><ToReviewSection queued={inbox.queued} /></InboxSection>
        ) : null}
        {inbox.suggestions.length > 0 ? (
          <InboxSection title={t('inbox.sections.suggested_rules')}><SuggestionsSection suggestions={inbox.suggestions} /></InboxSection>
        ) : null}
        {inbox.syncProblems.length > 0 ? (
          <InboxSection title={t('inbox.sections.sync')}><SyncProblemsSection sources={inbox.syncProblems} /></InboxSection>
        ) : null}
        {inbox.failed.length > 0 ? (
          <InboxSection title={t('inbox.sections.failed')}><FailedImportsSection failed={inbox.failed} /></InboxSection>
        ) : null}
        {inbox.skipped.length > 0 ? <SkippedInboxSection skipped={inbox.skipped} /> : null}
        {inbox.invites.length > 0 || inbox.markedConnections.length > 0 ? (
          <InboxSection title={t('inbox.sections.sharing')}>
            <DeletionNoticeSection connections={inbox.markedConnections} />
            {inbox.invites.length > 0 ? <SharingSection invites={inbox.invites} /> : null}
          </InboxSection>
        ) : null}
        <AppNotificationsSection list={inbox.appNotifications} />
      </div>
    </SettingsShell>
  )
}
