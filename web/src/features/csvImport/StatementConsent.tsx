import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'

interface StatementConsentProps {
  open: boolean
  fileName: string
  /** the server has AI on and the user has not opted out */
  eligible: boolean
  onCancel: () => void
  onConfirm: () => void
}

export function StatementConsent({ open, fileName, eligible, onCancel, onConfirm }: StatementConsentProps) {
  const { t } = useTranslation()
  const online = useOnline()
  return (
    <ResponsiveDialog
      open={open}
      onOpenChange={(o) => !o && onCancel()}
      title={t('transactions.import_wizard.statement.title')}
      description={t('transactions.import_wizard.statement.body')}
    >
      <p className="truncate text-sm font-medium">{fileName}</p>
      <div className="flex flex-col gap-2">
        <Button className="h-11 w-full" disabled={!online || !eligible} onClick={onConfirm}>
          {t('transactions.import_wizard.statement.confirm')}
        </Button>
        <Button variant="outline" className="h-11 w-full" onClick={onCancel}>
          {t('transactions.import_wizard.statement.cancel')}
        </Button>
      </div>
    </ResponsiveDialog>
  )
}
