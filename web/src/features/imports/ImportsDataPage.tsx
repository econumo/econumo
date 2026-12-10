import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { RouterPage } from '@/app/router-pages'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { ExportCsvDialog } from '@/features/transactions/ExportCsvDialog'
import { ImportWizard, type RetryFailedChunks } from '@/features/csvImport/ImportWizard'
import type { ImportResult } from '@/features/csvImport/upload'
import { ImportResultDialog } from '@/features/transactions/ImportResultDialog'
import { useOnline } from '@/hooks/useOnline'

function ActionRow({ label, onClick, disabled }: { label: string; onClick: () => void; disabled?: boolean }) {
  return (
    <button type="button" onClick={onClick} disabled={disabled} className="flex w-full items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover disabled:opacity-60">
      <span>{label}</span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" />
    </button>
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
