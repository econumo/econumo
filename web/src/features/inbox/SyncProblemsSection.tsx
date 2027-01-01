import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import type { ImportSourceDto } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { sourceDescriptor, isBankProvider, sourceDisplayName } from '@/features/imports/providers'
import { runErrorMessage } from '@/features/imports/runErrors'
import { useBankAccountName } from '@/features/imports/useBankAccountName'
import { useBridges } from '@/features/imports/useBridges'
import { formatDateTime, parseUtcDateTime } from '@/lib/datetime'

function runErrorText(t: TFunction, s: ImportSourceDto, providerName: string, bankName: ReturnType<typeof useBankAccountName>): string {
  if (!s.lastRunError) return s.lastRunStatus === 'failed' ? t('imports.runs.failed_no_reason') : ''
  const message = runErrorMessage(t, { message: s.lastRunError, code: s.lastRunErrorCode }, providerName)
  if (!s.lastRunErrorAccountId) return message
  const card = s.cards.find((c) => c.externalAccountId.toLowerCase() === s.lastRunErrorAccountId.toLowerCase())
  const id = card?.externalAccountId ?? s.lastRunErrorAccountId
  return `${isBankProvider(s.provider) ? bankName(s, id) : card?.externalName || id}: ${message}`
}

export function SyncProblemsSection({ sources }: { sources: ImportSourceDto[] }) {
  const { t } = useTranslation()
  const { bridges } = useBridges()
  const bankName = useBankAccountName()
  return (
    <div className="flex flex-col gap-2">
      {sources.map((s) => {
        const descriptor = isBankProvider(s.provider) ? sourceDescriptor(s, bridges) : null
        return (
          <Link
            key={s.id}
            to={descriptor?.page ?? RouterPage.SETTINGS}
            className="flex flex-col gap-1 rounded-lg bg-econumo-card px-4 py-3 text-sm hover:bg-econumo-hover"
          >
            <span className="font-medium">{t(s.lastRunStatus === 'partial' ? 'inbox.sync.partial' : 'inbox.sync.failed', { source: sourceDisplayName(t, s, descriptor) })}</span>
            {s.lastRunAt ? <span className="text-xs text-muted-foreground">{t('inbox.sync.when', { date: formatDateTime(parseUtcDateTime(s.lastRunAt)) })}</span> : null}
            {s.lastRunError || s.lastRunStatus === 'failed' ? <span className="text-xs text-destructive">{runErrorText(t, s, descriptor?.name ?? s.name, bankName)}</span> : null}
          </Link>
        )
      })}
    </div>
  )
}
