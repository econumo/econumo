import { CloudOff } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import { useMinute } from './useOfflineRecord'

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ['year', 365 * 86_400_000],
  ['month', 30 * 86_400_000],
  ['day', 86_400_000],
  ['hour', 3_600_000],
  ['minute', 60_000],
]

function ago(savedAt: number, now: number, language: string): string {
  const elapsed = Math.max(0, now - savedAt)
  const [unit, size] = UNITS.find(([, ms]) => elapsed >= ms) ?? ['second', 1000]
  return new Intl.RelativeTimeFormat(language, { numeric: 'always' }).format(-Math.floor(elapsed / size), unit)
}

// The line Econumo draws above an app opened offline from its saved data.
export function OfflineSavedLine({ savedAt, className }: { savedAt: number; className?: string }) {
  const { t, i18n } = useTranslation()
  useMinute()
  return (
    <p
      data-testid="offline-saved-line"
      className={cn('flex items-start gap-2 border-b px-3 py-2 text-sm text-muted-foreground', className)}
    >
      <CloudOff className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <span>{t('apps.frame.offlineSaved', { ago: ago(savedAt, Date.now(), i18n.language) })}</span>
    </p>
  )
}
