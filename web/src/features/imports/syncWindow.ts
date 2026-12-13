import type { ImportSourceDto } from '@/api/dto/imports'
import { formatDate, parseDateTime } from '@/lib/datetime'

// Default sync window: always at least the last month, because banks post and
// revise rows days or weeks late; when the previous sync is older than that,
// reach back to a few days before it so nothing between the two is skipped.
// Never longer than the server's cap (maxSyncRangeDays), which would refuse it.
const MIN_WINDOW_DAYS = 30
const OVERLAP_DAYS = 3
const MAX_WINDOW_DAYS = 400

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
