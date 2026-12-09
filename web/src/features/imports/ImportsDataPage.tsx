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
import { decryptCredential } from '@/lib/importCrypto'
import type { ImportSourceDto } from '@/api/dto/imports'
import { descriptorFor, isPullProvider, sourceDisplayName, type PullProviderDescriptor } from './providers'
import { syncStartDate } from './syncWindow'
import { useBridges } from './useBridges'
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

interface PullRow {
  source: ImportSourceDto
  descriptor: PullProviderDescriptor
}

// One row per connected pull source whose provider is available. Import rules sit in the
// Settings menu and each provider's history on its own page.
function TransactionImportRows() {
  const { data: sources = [] } = useImportSources()
  const { bridges } = useBridges()
  // on a plain-http page the browser cannot decrypt the stored access URL
  const rows: PullRow[] = window.isSecureContext
    ? sources.flatMap((source) => {
      const descriptor = isPullProvider(source.provider) ? descriptorFor(source.provider, bridges) : null
      return descriptor ? [{ source, descriptor }] : []
    })
    : []
  // the key is read only with something to sync: a server with no pull provider does not mount its route
  return rows.length > 0 ? <PullSyncRows rows={rows} /> : null
}

function PullSyncRows({ rows }: { rows: PullRow[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const { state: keyState } = useImportKey()
  const sync = useSyncImportSource()
  // one sync at a time: each holds the server's single SQLite writer for a moment
  const [syncingId, setSyncingId] = useState<string | null>(null)

  // A key this device cannot use, or a credential it cannot decrypt, is settled on the
  // source's own page, which says why and offers the way out.
  const syncOne = async ({ source, descriptor }: PullRow) => {
    if (syncingId) {
      return
    }
    if (keyState.status !== 'unlocked') {
      navigate(descriptor.page)
      return
    }
    setSyncingId(source.id)
    try {
      let accessUrl: string
      try {
        accessUrl = await decryptCredential(source.credentialCiphertext)
      } catch {
        navigate(descriptor.page)
        return
      }
      try {
        const result = await sync.mutateAsync({ sourceId: source.id, accessUrl, binding: credentialBinding(source, keyState.wrapped.wrappedDataKey), startDate: syncStartDate(source) })
        const failed = result.run.status !== 'completed' ? 1 : 0
        toast[failed ? 'error' : 'success'](t('imports.data_page.sync_all_done', { imported: result.run.importedCount, matched: result.run.matchedCount, failed }))
      } catch (err) {
        // the server's coded messages already name the source
        const name = sourceDisplayName(source, descriptor)
        const message = apiErrorMessage(err)
        toast.error(message.includes(name) ? message : `${name}: ${message}`)
      }
    } finally {
      setSyncingId(null)
    }
  }

  return (
    <>
      {rows.map((row) => (
        <ActionRow
          key={row.source.id}
          label={syncingId === row.source.id ? t('imports.simplefin.sync.running') : t('imports.data_page.sync_all', { name: row.descriptor.name })}
          onClick={() => void syncOne(row)}
          disabled={syncingId !== null || !online}
        />
      ))}
    </>
  )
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
