import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { RecurringDto } from '@/api/dto/recurring'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { isCompletedRecurring, useCompleteRecurring, useUncompleteRecurring } from './queries'

export function RecurringStatusAction({
  recurring,
  canChange,
  onDone,
  inline = false,
}: {
  recurring: RecurringDto
  canChange: boolean
  onDone?: () => void
  inline?: boolean
}) {
  const { t } = useTranslation()
  const online = useOnline()
  const completeRecurring = useCompleteRecurring()
  const uncompleteRecurring = useUncompleteRecurring()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const completed = isCompletedRecurring(recurring)
  const pending = completeRecurring.isPending || uncompleteRecurring.isPending
  const disabled = !canChange || !online || pending
  const label = completed ? t('recurring.uncomplete') : t('recurring.complete')
  const act = () =>
    completed ? uncompleteRecurring.mutate(recurring.id, { onSuccess: () => onDone?.() }) : setConfirmOpen(true)

  return (
    <>
      {inline ? (
        <button
          type="button"
          data-testid="recurring-status-action"
          className="shrink-0 text-xs text-muted-foreground hover:text-foreground disabled:opacity-50"
          disabled={disabled}
          onClick={act}
        >
          {label}
        </button>
      ) : (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          data-testid="recurring-status-action"
          className="self-center text-muted-foreground"
          disabled={disabled}
          onClick={act}
        >
          {label}
        </Button>
      )}
      <ConfirmDialog
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        onConfirm={() =>
          completeRecurring.mutate(recurring.id, {
            onSuccess: () => onDone?.(),
            onSettled: () => setConfirmOpen(false),
          })
        }
        title={t('recurring.complete_confirm.title')}
        question={t('recurring.complete_confirm.body')}
        confirmLabel={t('recurring.complete_confirm.confirm')}
        cancelLabel={t('common.button.cancel.label')}
      />
    </>
  )
}
