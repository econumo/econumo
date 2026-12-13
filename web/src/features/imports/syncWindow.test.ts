import { describe, expect, it } from 'vitest'
import type { ImportSourceDto } from '@/api/dto/imports'
import { syncStartDate } from './syncWindow'

const NOW = new Date(2026, 11, 13, 15, 0, 0)
const src = (lastSyncedAt: string) => ({ lastSyncedAt }) as ImportSourceDto

describe('syncStartDate', () => {
  it('looks back 30 days before the first sync', () => {
    expect(syncStartDate(src(''), NOW)).toBe('2026-11-13')
  })

  it('still looks back 30 days after a recent sync', () => {
    expect(syncStartDate(src('2026-12-13 09:00:00'), NOW)).toBe('2026-11-13')
    expect(syncStartDate(src('2026-11-20 09:00:00'), NOW)).toBe('2026-11-13')
  })

  it('reaches back to 3 days before a sync older than the 30-day window', () => {
    expect(syncStartDate(src('2026-11-10 09:00:00'), NOW)).toBe('2026-11-07')
    expect(syncStartDate(src('2026-09-05 08:00:00'), NOW)).toBe('2026-09-02')
  })

  it('stays a day inside the server cap of 400 days', () => {
    expect(syncStartDate(src('2024-01-01 00:00:00'), NOW)).toBe('2025-11-09')
  })

  it('stays inside 400*24h across a DST change', () => {
    const now = new Date(2026, 10, 2, 12, 0, 0)
    const start = new Date(`${syncStartDate(src('2024-01-01 00:00:00'), now)}T00:00:00`)
    const end = new Date(2026, 10, 2)
    expect(end.getTime() - start.getTime()).toBeLessThanOrEqual(400 * 24 * 3600 * 1000)
  })
})
