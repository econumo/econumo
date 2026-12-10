import { Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'

export function PendingMark({ className }: { className?: string }) {
  const { t } = useTranslation()
  return <Clock role="img" aria-label={t('accounts.pending.mark')} className={cn('size-3.5 shrink-0', className)} />
}
