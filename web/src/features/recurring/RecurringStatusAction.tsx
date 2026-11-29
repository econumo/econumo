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
}: {
  recurring: RecurringDto
  canChange: boolean
  onDone?: () => void
}) {
  const { t } = useTranslation()
  const online = useOnline()
  const completeRecurring = useCompleteRecurring()
  const uncompleteRecurring = useUncompleteRecurring()
  const [confirmOpen, setConfirmOpen] = useState(false)
  const completed = isCompletedRecurring(recurring)
  const pending = completeRecurring.isPending || uncompleteRecurring.isPending

  return (
    <>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        data-testid="recurring-status-action"
        className="self-center text-muted-foreground"
        disabled={!canChange || !online || pending}
        onClick={() =>
          completed ? uncompleteRecurring.mutate(recurring.id, { onSuccess: () => onDone?.() }) : setConfirmOpen(true)
        }
      >
        {completed ? t('recurring.uncomplete') : t('recurring.complete')}
      </Button>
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
