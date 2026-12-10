import type { TFunction } from 'i18next'
import type { ImportRunDto } from '@/api/dto/imports'
import type { SidebarSyncTotals } from './sidebarSync'

export interface SyncToast {
  tone: 'success' | 'warning'
  text: string
}

// A failed run, and one with warnings that stored no holds, show nothing here: the run page
// and the Inbox show them.
export function pageSyncToast(t: TFunction, run: ImportRunDto, pending: number): SyncToast | null {
  const imported = run.importedCount
  const matched = run.matchedCount
  if (run.status === 'partial' && pending > 0) {
    // a sync with warnings can still commit holds; the text says it had problems
    return { tone: 'warning', text: t('imports.simplefin.sync.partial_pending_toast', { imported, matched, pending }) }
  }
  if (run.status !== 'completed') {
    return null
  }
  if (pending > 0 && imported + matched === 0) {
    return { tone: 'success', text: t('imports.simplefin.sync.pending_only_toast', { pending }) }
  }
  if (pending > 0) {
    return { tone: 'success', text: t('imports.simplefin.sync.done_pending_toast', { imported, matched, pending }) }
  }
  return { tone: 'success', text: t('imports.simplefin.sync.done_toast', { imported, matched }) }
}

// A failure alone stays quiet: the Inbox lists a failing sync.
export function sidebarSyncToast(t: TFunction, totals: SidebarSyncTotals): SyncToast | null {
  const { imported, matched, failed, pending } = totals
  if (imported + matched > 0) {
    const tone = failed > 0 ? 'warning' : 'success'
    return pending > 0
      ? { tone, text: t('imports.data_page.sync_all_done_pending', { imported, matched, failed, pending }) }
      : { tone, text: t('imports.data_page.sync_all_done', { imported, matched, failed }) }
  }
  if (pending > 0) {
    return failed > 0
      ? { tone: 'warning', text: t('imports.data_page.sync_all_pending_failed', { pending, failed }) }
      : { tone: 'success', text: t('imports.data_page.sync_all_pending_only', { pending }) }
  }
  return null
}
