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

  it('never asks for more than the server accepts (400 days)', () => {
    expect(syncStartDate(src('2024-01-01 00:00:00'), NOW)).toBe('2025-11-08')
  })
})
