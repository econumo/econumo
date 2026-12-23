import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { BridgeProvider, ImportRunDto, ImportRunLinkDto } from '@/api/dto/imports'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { Link, Navigate, useParams } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { apiErrorMessage } from '@/lib/apiError'
import { isAppleWalletImportEnabled } from '@/lib/config'
import { dayKey, formatDayHeading } from '@/lib/datetime'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { codeCurrency } from '@/lib/money'
import { useBridgeGate } from './bridgeGate'
import { BridgeListStatus } from './BridgeListStatus'
import { ImportedTapDialog } from './ImportedTapDialog'
import { ImportRunSummary } from './ImportRunSummary'
import { isRunGone, useImportRun, useImportSources } from './queries'
import { isBridgeProvider, sourceDescriptor, type SourceDescriptor } from './providers'
import { rowStatus } from './runRows'

export function ImportRunPage({ descriptor, notice }: { descriptor: SourceDescriptor; notice?: ReactNode }) {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const { id = '' } = useParams()
  const detail = useImportRun(id)
  const offline = useUnavailableOffline(detail)
  // a summary cached before must not pass for a run that is gone
  const gone = detail.isError && isRunGone(detail.error)
  const { data: sources = [] } = useImportSources()
  const source = sources.find((s) => s.id === detail.data?.item.sourceId)
  const [deleted, setDeleted] = useState<ImportRunLinkDto | null>(null)
  // a failed run's summary already says why it stopped; "touched no transactions" would read as
  // if it had finished
  const failedWithoutRows = detail.data?.item.status === 'failed' && detail.data.links.length === 0
  // A bridge account id ("ACT-…") means nothing to the user; the source's
  // cards carry the bank's own name for it.
  const accountName = (externalAccountId: string) =>
    source?.cards.find((c) => c.externalAccountId === externalAccountId)?.externalName || externalAccountId
  return (
    <SettingsShell
      title={t('imports.runs.detail_header')}
      subtitle={t('imports.simplefin.title', { name: descriptor.name })}
      backTo={descriptor.history}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('imports.simplefin.title', { name: descriptor.name }), to: descriptor.page },
        { label: t('imports.runs.header'), to: descriptor.history },
      ]}
    >
      {gone ? (
        <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
          <p className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.runs.not_found')}</p>
          <Link to={descriptor.page} className="px-1 text-sm text-econumo-link underline-offset-2 hover:underline">
            {t('imports.runs.back_to_source', { name: descriptor.name })}
          </Link>
        </div>
      ) : (
        <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
          {/* a run of another provider leaves for its own page, or shows that list's state itself */}
          {detail.data && detail.data.item.provider !== descriptor.provider ? null : notice}
          {offline ? <OfflineUnavailable /> : null}
          {detail.isPending && !offline ? <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p> : null}
          {detail.isError && !offline ? <p role="alert" className="text-sm text-destructive">{apiErrorMessage(detail.error)}</p> : null}
          {detail.data && detail.data.item.provider !== descriptor.provider ? <RunElsewhere run={detail.data.item} /> : null}
          {detail.data && detail.data.item.provider === descriptor.provider ? (
            <>
              <ImportRunSummary run={detail.data.item} sourceName={descriptor.name} accountName={accountName} past />
              {failedWithoutRows ? null : <p className="px-1 pt-2 text-xs uppercase text-muted-foreground">{t('imports.runs.rows_header')}</p>}
              {failedWithoutRows ? null : detail.data.links.length === 0 ? (
                <p className="rounded-lg bg-econumo-card px-4 py-3.5 text-sm text-muted-foreground">{t('imports.runs.rows_empty')}</p>
              ) : detail.data.links.map((link) => {
                const status = rowStatus(link)
                return (
                  <RunRow key={link.id} onOpen={status === 'deleted' ? () => setDeleted(link) : undefined}>
                    <div className="min-w-0">
                      <div className={status === 'deleted' ? 'truncate line-through text-muted-foreground' : 'truncate'}>{link.externalPayee || link.externalTransactionId}</div>
                      <div className="text-xs text-muted-foreground">
                        {accountName(link.externalAccountId)} · {formatDayHeading(dayKey(link.externalPostedAt), i18n.language)} · {t(`imports.runs.row_status.${status}`)}
                      </div>
                    </div>
                    <div className="shrink-0 tabular-nums">{money.exact(link.externalAmount, codeCurrency(link.externalCurrency), { extraDigits: true })}</div>
                  </RunRow>
                )
              })}
            </>
          ) : null}
        </div>
      )}
      <ImportedTapDialog
        row={deleted}
        cardName={deleted ? accountName(deleted.externalAccountId) : ''}
        cardLabel={t('imports.history.account')}
        onClose={() => setDeleted(null)}
      />
    </SettingsShell>
  )
}

// A run link can be opened under another provider's address (an old link, a hand-typed
// one); it moves to its own provider's page, or to Settings when that provider is gone.
function RunElsewhere({ run }: { run: ImportRunDto }) {
  if (isBridgeProvider(run.provider)) {
    return <BridgeRunElsewhere provider={run.provider} id={run.id} />
  }
  if (run.provider === 'apple-wallet') {
    return <Navigate replace to={isAppleWalletImportEnabled() ? RouterPage.SETTINGS_APPLE_WALLET : RouterPage.SETTINGS} />
  }
  const own = sourceDescriptor({ provider: run.provider, name: '' }, [])
  return <Navigate replace to={own ? own.run(run.id) : RouterPage.SETTINGS} />
}

function BridgeRunElsewhere({ provider, id }: { provider: BridgeProvider; id: string }) {
  const { gate, retry } = useBridgeGate(provider)
  if (gate.kind === 'ready') {
    return <Navigate replace to={gate.descriptor.run(id)} />
  }
  return <BridgeListStatus gate={gate} retry={retry} />
}

// A deleted row opens a dialog that can import it again; the others have
// nothing to open.
function RunRow({ onOpen, children }: { onOpen?: () => void; children: ReactNode }) {
  const className = 'flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-sm'
  if (!onOpen) {
    return <div className={className}>{children}</div>
  }
  return (
    <button type="button" onClick={onOpen} className={`${className} w-full text-left hover:bg-econumo-hover`}>
      {children}
    </button>
  )
}
