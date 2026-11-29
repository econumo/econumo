import { ChevronDown } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { RecurringDto } from '@/api/dto/recurring'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { EntityIcon } from '@/components/EntityIcon'
import { ViewTransactionDialog } from '@/features/transactions/ViewTransactionDialog'
import { useAccounts } from '@/features/accounts/queries'
import { useCategories, useLabels, usePayees, useTags } from '@/features/classifications/queries'
import { recurringAsTransaction } from './asTransaction'
import { isCompletedRecurring } from './queries'
import { RecurringStatusAction } from './RecurringStatusAction'

export interface ViewRecurringDialogProps {
  recurring: RecurringDto
  onClose: () => void
  onPost?: () => void
  onSkip: () => void
  onEdit: () => void
  canChange: boolean
  dismissible?: boolean
  skipPending?: boolean
  postPending?: boolean
}

/**
 * A recurring template previewed with the transaction preview's own body: the
 * two used to be separate implementations of the same hero + card layout and
 * had visibly drifted (uncoloured amount, a redundant "Repeats" card, a
 * "Next payment" card duplicating the date already under the amount). The
 * template is shaped into a ViewTransaction — the same mapping the account
 * list already does for its unposted virtual rows — so only the action row
 * differs: hide | post | skip.
 */
export function ViewRecurringDialog({
  recurring,
  onClose,
  onPost,
  onSkip,
  onEdit,
  canChange,
  dismissible = true,
  skipPending = false,
  postPending = false,
}: ViewRecurringDialogProps) {
  const { t } = useTranslation()
  const online = useOnline()
  const canAct = canChange && online
  const { data: accounts } = useAccounts()
  const { data: categories } = useCategories()
  const { data: payees } = usePayees()
  const { data: tags } = useTags()
  const { data: labels } = useLabels()

  const asTransaction = recurringAsTransaction(recurring, { accounts, categories, payees, tags, labels })
  // a completed series expects no payment, so there is nothing to post or skip
  const completed = isCompletedRecurring(recurring)

  return (
    <ViewTransactionDialog
      transaction={asTransaction}
      onClose={onClose}
      // never reached: the recurring footer replaces the row that would call these
      onEdit={onEdit}
      onDelete={() => {}}
      canChange={canChange}
      isShared={false}
      dismissible={dismissible}
      recurringSchedule={recurring.schedule}
      onOpenRecurring={onEdit}
      recurringEndedAt={recurring.completedAt ?? undefined}
      recurringEndsAt={recurring.endsAt ?? undefined}
      footer={
        /* hide | post | skip — small, wide, small. Post leads because a due
           template is here to be acted on, and on this sheet it posts outright
           rather than opening a prefilled form: a due template is already the
           transaction the user meant. Editing is the schedule row in the body,
           and deleting lives on the settings list, not here. Complete sits
           under the row so a series can end without a trip to Settings. */
        <div className="flex flex-col gap-1">
          <div className="flex gap-3 [&_button]:h-11">
            <Button
              type="button"
              variant="secondary"
              size="icon"
              className="size-11"
              aria-label={t('common.button.cancel.label')}
              title={t('common.button.cancel.label')}
              onClick={onClose}
            >
              <ChevronDown className="size-4" />
            </Button>
            {completed ? null : onPost ? (
              <>
                <Button type="button" className="flex-1" disabled={!canAct || postPending || skipPending} onClick={onPost}>
                  {t('recurring.preview.post')}
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  size="icon"
                  className="size-11"
                  disabled={!canAct || skipPending || postPending}
                  aria-label={t('recurring.preview.skip')}
                  title={t('recurring.preview.skip')}
                  onClick={onSkip}
                >
                  <EntityIcon name="step_over" className="text-xl" />
                </Button>
              </>
            ) : (
              /* no Post (the settings list, where a template need not be due):
                 skip carries the row as a labelled button instead */
              <Button
                type="button"
                variant="secondary"
                className="flex-1"
                disabled={!canAct || skipPending}
                onClick={onSkip}
              >
                {t('recurring.preview.skip')}
              </Button>
            )}
          </div>
          <RecurringStatusAction recurring={recurring} canChange={canChange} />
        </div>
      }
    />
  )
}
