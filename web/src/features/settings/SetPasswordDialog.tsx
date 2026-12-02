import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { isValidPassword } from '@/lib/validation'
import { useSetPassword } from '@/features/profiles/queries'

interface SetPasswordDialogProps {
  open: boolean
  onClose: () => void
}

interface Fields {
  password: string
  confirm: string
}

export function SetPasswordDialog({ open, onClose }: SetPasswordDialogProps) {
  const { t } = useTranslation()
  return (
    <ResponsiveDialog open={open} onOpenChange={(o) => !o && onClose()} title={t('profiles.set_password.title')}>
      {open ? <SetPasswordForm onClose={onClose} /> : null}
    </ResponsiveDialog>
  )
}

function SetPasswordForm({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const online = useOnline()
  const setPassword = useSetPassword()
  const [formError, setFormError] = useState<string | null>(null)
  const { register, handleSubmit, getValues, formState: { errors } } = useForm<Fields>({
    defaultValues: { password: '', confirm: '' },
  })

  const onSubmit = handleSubmit(async ({ password }) => {
    setFormError(null)
    try {
      await setPassword.mutateAsync(password)
    } catch {
      setFormError(t('profiles.set_password.failed'))
      return
    }
    toast.success(t('profiles.set_password.done'))
    onClose()
  })

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
      {formError ? (
        <Alert variant="destructive">
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-col gap-2">
        <Label htmlFor="set-password-new">{t('user.change_password.form.new_password.label')}</Label>
        <PasswordInput
          id="set-password-new"
          className="h-11"
          autoFocus
          autoComplete="new-password"
          aria-invalid={errors.password ? true : undefined}
          aria-describedby={errors.password ? 'set-password-new-error set-password-help' : 'set-password-help'}
          {...register('password', {
            validate: (v) =>
              v === '' ? t('profiles.password_form.new_required') : isValidPassword(v) || t('user.form.password.validation.invalid_password'),
          })}
        />
        {errors.password ? (
          <p id="set-password-new-error" role="alert" className="text-sm text-destructive">
            {errors.password.message}
          </p>
        ) : null}
        <p id="set-password-help" className="text-sm text-muted-foreground">
          {t('profiles.create.password_help')}
        </p>
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="set-password-confirm">{t('user.change_password.form.new_password_retry.label')}</Label>
        <PasswordInput
          id="set-password-confirm"
          className="h-11"
          autoComplete="new-password"
          aria-invalid={errors.confirm ? true : undefined}
          aria-describedby={errors.confirm ? 'set-password-confirm-error' : undefined}
          {...register('confirm', {
            validate: (v) =>
              v === '' ? t('profiles.password_form.confirm_required') : v === getValues('password') || t('profiles.password_form.mismatch'),
          })}
        />
        {errors.confirm ? (
          <p id="set-password-confirm-error" role="alert" className="text-sm text-destructive">
            {errors.confirm.message}
          </p>
        ) : null}
      </div>
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" onClick={onClose}>
          {t('common.button.cancel.label')}
        </Button>
        <Button type="submit" disabled={setPassword.isPending || !online}>
          {setPassword.isPending ? t('profiles.set_password.pending') : t('profiles.set_password.action')}
        </Button>
      </div>
    </form>
  )
}
