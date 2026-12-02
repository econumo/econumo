import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useOnline } from '@/hooks/useOnline'
import { activeConfig } from '@/features/appLock/config'
import { useRemovePassword } from '@/features/profiles/queries'

interface RemovePasswordDialogProps {
  open: boolean
  onClose: () => void
  onRemoved: () => void
  onCloseAutoFocus?: (e: Event) => void
}

export function RemovePasswordDialog({ open, onClose, onRemoved, onCloseAutoFocus }: RemovePasswordDialogProps) {
  const { t } = useTranslation()
  return (
    <ResponsiveDialog
      open={open}
      onOpenChange={(o) => !o && onClose()}
      title={t('profiles.remove_password.title')}
      onCloseAutoFocus={onCloseAutoFocus}
    >
      {open ? <RemovePasswordForm onClose={onClose} onRemoved={onRemoved} /> : null}
    </ResponsiveDialog>
  )
}

function RemovePasswordForm({ onClose, onRemoved }: Pick<RemovePasswordDialogProps, 'onClose' | 'onRemoved'>) {
  const { t } = useTranslation()
  const online = useOnline()
  const removePassword = useRemovePassword()
  const [lockSet] = useState(() => activeConfig() !== null)
  const [formError, setFormError] = useState<string | null>(null)
  const { register, handleSubmit, setError, resetField, formState: { errors } } = useForm<{ password: string }>({
    defaultValues: { password: '' },
  })

  const onSubmit = handleSubmit(async ({ password }) => {
    setFormError(null)
    let result: { lockCleared: boolean }
    try {
      result = await removePassword.mutateAsync(password)
    } catch (err) {
      // A 401 is a lost session and is handled globally; a refused password is a 400.
      if (isAxiosError(err) && err.response?.status === 400) {
        resetField('password')
        setError('password', { message: t('profiles.remove_password.wrong') }, { shouldFocus: true })
        return
      }
      setFormError(t('profiles.remove_password.failed'))
      return
    }
    toast.success(result.lockCleared ? t('profiles.remove_password.done_lock_off') : t('profiles.remove_password.done'))
    onRemoved()
  })

  return (
    <form onSubmit={onSubmit} className="flex flex-col gap-4" noValidate>
      <p className="text-sm text-muted-foreground">{t('profiles.remove_password.body')}</p>
      {lockSet ? <p className="text-sm text-muted-foreground">{t('profiles.remove_password.lock_warning')}</p> : null}
      {formError ? (
        <Alert variant="destructive">
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-col gap-2">
        <Label htmlFor="remove-password-current">{t('user.change_password.form.password.label')}</Label>
        <PasswordInput
          id="remove-password-current"
          className="h-11"
          autoFocus
          autoComplete="current-password"
          aria-required="true"
          aria-invalid={errors.password ? true : undefined}
          aria-describedby={errors.password ? 'remove-password-current-error' : undefined}
          {...register('password', { validate: (v) => v.length > 0 || t('profiles.password_form.current_required') })}
        />
        {errors.password ? (
          <p id="remove-password-current-error" role="alert" className="text-sm text-destructive">
            {errors.password.message}
          </p>
        ) : null}
      </div>
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" onClick={onClose}>
          {t('common.button.cancel.label')}
        </Button>
        <Button type="submit" variant="destructive" disabled={removePassword.isPending || !online}>
          {removePassword.isPending ? t('profiles.remove_password.pending') : t('profiles.remove_password.action')}
        </Button>
      </div>
    </form>
  )
}
