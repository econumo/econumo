import { useTranslation } from 'react-i18next'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'
import { useOnline } from '@/hooks/useOnline'
import { BridgeQuestion } from './BridgeQuestion'
import type { BridgeView } from './useBridgeSession'

/** Everything a sign-in shows, in one dialog. Only its own buttons close it: a click beside it
 *  would throw away a sign-in the bank already sent a code for. */
export function BridgeDialog({ view, onClose }: { view: BridgeView | null; onClose: () => void }) {
  return (
    <ResponsiveDialog open={view !== null} onOpenChange={(open) => !open && onClose()} title={view?.name ?? ''} dismissible={false} scrollBody>
      {view ? <Body view={view} onClose={onClose} /> : null}
    </ResponsiveDialog>
  )
}

function Body({ view, onClose }: { view: BridgeView; onClose: () => void }) {
  const { t } = useTranslation()
  const online = useOnline()
  switch (view.kind) {
    case 'ask':
      return <BridgeQuestion key={view.question.id} question={view.question} onAnswer={view.answer} onCancel={onClose} />
    case 'wait':
      return <BridgeQuestion key={view.question.id} question={view.question} onAnswer={() => {}} onCancel={onClose} />
    case 'working':
      return (
        <div className="flex flex-col gap-3">
          <p role="status" className="flex items-center justify-center gap-2 py-6 text-sm text-muted-foreground">
            <Spinner className="size-4" />
            {t('imports.institutions.connecting')}
          </p>
          <Button type="button" variant="secondary" className="h-11" onClick={onClose}>{t('common.button.cancel.label')}</Button>
        </div>
      )
    case 'error':
    case 'failed':
      return (
        <div className="flex flex-col gap-3">
          <p role="alert" className="text-sm">{view.kind === 'failed' ? view.message : t(`imports.institutions.errors.${view.error}`, { name: view.name })}</p>
          <div className={view.retry ? dialogActionsClass : 'grid [&_button]:h-11'}>
            <Button type="button" variant="secondary" onClick={onClose}>{t('common.button.close.label')}</Button>
            {view.retry ? (
              <Button type="button" disabled={!online} onClick={view.retry}>
                {t(view.kind === 'error' && view.error === 'sign_in_again' ? 'imports.institutions.sign_in' : 'imports.institutions.retry')}
              </Button>
            ) : null}
          </div>
        </div>
      )
  }
}
