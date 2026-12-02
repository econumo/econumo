import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { RouterPage } from '@/app/router-pages'

interface SignOutDialogProps {
  open: boolean
  onClose: () => void
  // The desktop app's sign-out: it keeps the app lock and returns to the profile chooser.
  switchProfile: boolean
}

export function SignOutDialog({ open, onClose, switchProfile }: SignOutDialogProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  return switchProfile ? (
    <ConfirmDialog
      open={open}
      onClose={onClose}
      onConfirm={() => navigate(RouterPage.LOGOUT, { state: { switchProfile: true } })}
      title={t('profiles.switch.title')}
      question={t('profiles.switch.question')}
      confirmLabel={t('profiles.switch.action')}
      cancelLabel={t('common.button.cancel.label')}
      offlineOk
    />
  ) : (
    <ConfirmDialog
      open={open}
      onClose={onClose}
      onConfirm={() => navigate(RouterPage.LOGOUT)}
      title={t('auth.sign_out.title')}
      question={t('auth.sign_out.question')}
      confirmLabel={t('auth.sign_out.action.logout')}
      cancelLabel={t('auth.sign_out.action.cancel')}
      offlineOk
    />
  )
}
