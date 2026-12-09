import { useTranslation } from 'react-i18next'
import { Navigate } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { Button } from '@/components/ui/button'
import { apiErrorMessage } from '@/lib/apiError'
import type { BridgeGate } from './bridgeGate'

export function BridgeListError({ error, retry }: { error: unknown; retry: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3 text-sm">
      <p role="alert" className="text-destructive">{apiErrorMessage(error)}</p>
      <Button type="button" size="sm" variant="secondary" onClick={retry}>{t('imports.queue.retry')}</Button>
    </div>
  )
}

export function BridgeListStatus({ gate, error, retry }: { gate: Exclude<BridgeGate, { kind: 'ready' }>; error: unknown; retry: () => void }) {
  const { t } = useTranslation()
  switch (gate.kind) {
    case 'gone':
      return <Navigate to={RouterPage.SETTINGS} replace />
    case 'offline':
      return <OfflineUnavailable />
    case 'failed':
      return <BridgeListError error={error} retry={retry} />
    case 'loading':
      return <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p>
  }
}
