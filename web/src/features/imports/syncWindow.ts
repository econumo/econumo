import type { ImportSourceDto } from '@/api/dto/imports'
import { formatDate, parseDateTime } from '@/lib/datetime'

export const DEFAULT_SYNC_INTERVAL_HOURS = 24

// Default sync window: always at least the last month, because banks post and
// revise rows days or weeks late; when the previous sync is older than that,
// reach back to a few days before it so nothing between the two is skipped.
// Kept a day inside the server's 400-day cap (maxSyncRangeDays): the server
// measures 400*24h, which a DST change or a midnight between here and there
// can push a 400-calendar-day range over.
const MIN_WINDOW_DAYS = 30
const OVERLAP_DAYS = 3
const MAX_WINDOW_DAYS = 399

function daysBefore(d: Date, days: number): Date {
  const out = new Date(d.getFullYear(), d.getMonth(), d.getDate())
  out.setDate(out.getDate() - days)
  return out
}

export function syncStartDate(source: ImportSourceDto, now: Date = new Date()): string {
  let from = daysBefore(now, MIN_WINDOW_DAYS)
  if (source.lastSyncedAt) {
    const sinceLast = daysBefore(parseDateTime(source.lastSyncedAt), OVERLAP_DAYS)
    if (sinceLast < from) from = sinceLast
  }
  const floor = daysBefore(now, MAX_WINDOW_DAYS)
  if (from < floor) from = floor
  return formatDate(from)
}
