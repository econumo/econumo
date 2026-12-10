import type { TFunction } from 'i18next'
import type { ImportRunDto } from '@/api/dto/imports'
import { pageSyncToast, sidebarSyncToast } from './syncMessage'

const t = ((key: string, vars?: Record<string, unknown>) => key + JSON.stringify(vars ?? {})) as unknown as TFunction

function run(status: ImportRunDto['status'], imported: number, matched: number): ImportRunDto {
  return { status, importedCount: imported, matchedCount: matched } as ImportRunDto
}

describe('pageSyncToast', () => {
  it('a completed sync without holds keeps the existing message', () => {
    expect(pageSyncToast(t, run('completed', 2, 1), 0)).toEqual({
      tone: 'success', text: 'imports.simplefin.sync.done_toast{"imported":2,"matched":1}',
    })
  })

  it('a completed sync with holds names them', () => {
    expect(pageSyncToast(t, run('completed', 2, 1), 3)).toEqual({
      tone: 'success', text: 'imports.simplefin.sync.done_pending_toast{"imported":2,"matched":1,"pending":3}',
    })
  })

  it('a completed sync that found only holds says nothing new was imported', () => {
    expect(pageSyncToast(t, run('completed', 0, 0), 2)).toEqual({
      tone: 'success', text: 'imports.simplefin.sync.pending_only_toast{"pending":2}',
    })
  })

  it('a completed empty sync still reports zero imported and matched', () => {
    expect(pageSyncToast(t, run('completed', 0, 0), 0)).toEqual({
      tone: 'success', text: 'imports.simplefin.sync.done_toast{"imported":0,"matched":0}',
    })
  })

  it('a sync with warnings that committed holds is a warning naming them', () => {
    expect(pageSyncToast(t, run('partial', 0, 0), 2)).toEqual({
      tone: 'warning', text: 'imports.simplefin.sync.partial_pending_toast{"imported":0,"matched":0,"pending":2}',
    })
  })

  it('a sync with warnings and no holds, and a failed sync, show nothing', () => {
    expect(pageSyncToast(t, run('partial', 1, 0), 0)).toBeNull()
    expect(pageSyncToast(t, run('failed', 0, 0), 0)).toBeNull()
  })
})

describe('sidebarSyncToast', () => {
  const totals = (imported: number, matched: number, failed: number, pending: number) => ({ imported, matched, failed, pending })

  it('rows imported and nothing pending keep the existing message', () => {
    expect(sidebarSyncToast(t, totals(1, 0, 0, 0))).toEqual({
      tone: 'success', text: 'imports.data_page.sync_all_done{"imported":1,"matched":0,"failed":0}',
    })
  })

  it('rows imported with holds and a failure is a warning naming both', () => {
    expect(sidebarSyncToast(t, totals(1, 0, 1, 2))).toEqual({
      tone: 'warning', text: 'imports.data_page.sync_all_done_pending{"imported":1,"matched":0,"failed":1,"pending":2}',
    })
  })

  it('only holds found', () => {
    expect(sidebarSyncToast(t, totals(0, 0, 0, 2))).toEqual({
      tone: 'success', text: 'imports.data_page.sync_all_pending_only{"pending":2}',
    })
  })

  it('one source failed while another found holds', () => {
    expect(sidebarSyncToast(t, totals(0, 0, 1, 2))).toEqual({
      tone: 'warning', text: 'imports.data_page.sync_all_pending_failed{"pending":2,"failed":1}',
    })
  })

  it('a failure alone stays quiet: the Inbox lists it', () => {
    expect(sidebarSyncToast(t, totals(0, 0, 1, 0))).toBeNull()
  })
})
