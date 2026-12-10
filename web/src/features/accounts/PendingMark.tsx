import { Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'

// A title on the svg itself shows no tooltip, so the wrapper carries the name. On a
// selected (magenta) sidebar row the caller passes the brand yellow: the amber is too dark there.
export function PendingMark({ className }: { className?: string }) {
  const { t } = useTranslation()
  const label = t('accounts.pending.mark')
  return (
    <span role="img" aria-label={label} title={label} className={cn('inline-flex shrink-0 text-avatar-amber', className)}>
      <Clock className="size-3.5" aria-hidden />
    </span>
  )
}
