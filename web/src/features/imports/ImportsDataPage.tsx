import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import { RouterPage } from '@/app/router-pages'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { ExportCsvDialog } from '@/features/transactions/ExportCsvDialog'
import { ImportWizard, type RetryFailedChunks } from '@/features/csvImport/ImportWizard'
import type { ImportResult } from '@/features/csvImport/upload'
import { ImportResultDialog } from '@/features/transactions/ImportResultDialog'
import { apiErrorMessage } from '@/lib/apiError'
import { isSimpleFINImportEnabled } from '@/lib/config'
import { decryptCredential } from '@/lib/importCrypto'
import type { ImportSourceDto } from '@/api/dto/imports'
import { syncStartDate } from './syncWindow'
import { credentialBinding } from './usePullCredential'
import { useImportKey } from './useImportKey'
import { useImportSources, useSyncImportSource } from './queries'
import { useOnline } from '@/hooks/useOnline'

function ActionRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button type="button" onClick={onClick} disabled={disabled} className="flex w-full items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover disabled:opacity-60">
      <span>{label}</span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
    </button>
  )
}

// Pull sync: only with transaction import on. Import rules sit in the
// Settings menu and each provider's history on its own page.
function TransactionImportRows() {
  const { data: sources = [] } = useImportSources()
  // on a plain-http page the browser cannot decrypt the stored access URL
  const pullSources = window.isSecureContext && isSimpleFINImportEnabled() ? sources.filter((s) => s.provider === 'simplefin') : []
  // the key is read only with something to sync: a server with no pull provider does not mount its route
  return pullSources.length > 0 ? <PullSyncRow pullSources={pullSources} /> : null
}

function PullSyncRow({ pullSources }: { pullSources: ImportSourceDto[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const { state: keyState } = useImportKey()
  const sync = useSyncImportSource()
  const [syncing, setSyncing] = useState(false)

  // One source at a time: each sync holds the server's single SQLite writer
  // for a moment, and the summary toast wants the totals.
  const syncAll = async () => {
    if (syncing) {
      return
    }
    if (keyState.status !== 'unlocked') {
      navigate(RouterPage.SETTINGS_SIMPLEFIN)
      return
    }
    const keyTag = keyState.wrapped.wrappedDataKey
    setSyncing(true)
    let imported = 0
    let matched = 0
    let failed = 0
    try {
      for (const source of pullSources) {
        try {
          const accessUrl = await decryptCredential(source.credentialCiphertext)
          const result = await sync.mutateAsync({ sourceId: source.id, accessUrl, binding: credentialBinding(source, keyTag), startDate: syncStartDate(source) })
          imported += result.run.importedCount
          matched += result.run.matchedCount
          if (result.run.status !== 'completed') {
            failed += 1
          }
        } catch (err) {
          failed += 1
          toast.error(`${source.name}: ${apiErrorMessage(err)}`)
        }
      }
      toast[failed ? 'error' : 'success'](t('imports.data_page.sync_all_done', { imported, matched, failed }))
    } finally {
      setSyncing(false)
    }
  }

  return <ActionRow label={syncing ? t('imports.simplefin.sync.running') : t('imports.data_page.sync_all')} onClick={() => void syncAll()} disabled={syncing || !online} />
}

export function ImportsDataPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const [exportOpen, setExportOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [importResult, setImportResult] = useState<ImportResult | null>(null)
  const [retryImport, setRetryImport] = useState<RetryFailedChunks | null>(null)

  return (
    <SettingsShell
      title={t('imports.data_page.header')}
      backTo={RouterPage.SETTINGS}
    >
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        <ActionRow label={t('settings.import_file.menu_item')} onClick={() => setImportOpen(true)} disabled={!online} />
        <ActionRow label={t('settings.export_csv.menu_item')} onClick={() => setExportOpen(true)} disabled={!online} />
        <TransactionImportRows />
      </div>

      <ExportCsvDialog open={exportOpen} onClose={() => setExportOpen(false)} />
      <ImportWizard
        open={importOpen}
        onClose={() => setImportOpen(false)}
        onComplete={(result, retry) => {
          setImportResult(result)
          setRetryImport(() => retry ?? null)
        }}
      />
      <ImportResultDialog
        open={importResult !== null}
        result={importResult}
        onClose={() => {
          setImportResult(null)
          setRetryImport(null)
        }}
        onRetry={retryImport ? async () => setImportResult(await retryImport()) : undefined}
      />
    </SettingsShell>
  )
}
