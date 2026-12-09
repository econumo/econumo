import { useTranslation } from 'react-i18next'
import { Navigate } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { Button } from '@/components/ui/button'
import type { BridgeGate } from './bridgeGate'

export function ErrorRow({ message, retry }: { message: string; retry: () => void }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3 text-sm">
      <p role="alert" className="text-destructive">{message}</p>
      <Button type="button" size="sm" variant="secondary" onClick={retry}>{t('imports.queue.retry')}</Button>
    </div>
  )
}

// The server's message for a failed list is generic; above a source page's own controls the row
// must say which request failed.
export function BridgeListError({ retry }: { retry: () => void }) {
  const { t } = useTranslation()
  return <ErrorRow message={t('imports.bridge_list_failed')} retry={retry} />
}

export function BridgeListStatus({ gate, retry }: { gate: Exclude<BridgeGate, { kind: 'ready' }>; retry: () => void }) {
  const { t } = useTranslation()
  switch (gate.kind) {
    case 'gone':
      return <Navigate to={RouterPage.SETTINGS} replace />
    case 'offline':
      return <OfflineUnavailable />
    case 'failed':
      return <BridgeListError retry={retry} />
    case 'loading':
      return <p className="text-sm text-muted-foreground">{t('common.app.modal.loading.data_loading')}</p>
  }
}
