import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { RouterPage } from '@/app/router-pages'

interface SignOutDialogProps {
  open: boolean
  onClose: () => void
}

export function SignOutDialog({ open, onClose }: SignOutDialogProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  return (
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
