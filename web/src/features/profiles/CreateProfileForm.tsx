import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { dialogActionsClass } from '@/components/ResponsiveDialog'
import { apiErrorMessage, apiFieldErrors } from '@/lib/apiError'
import { isNotEmpty, isValidEmail, isValidName, isValidPassword } from '@/lib/validation'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { useCreateProfile } from './queries'

interface CreateProfileFields {
  name: string
  email: string
  password: string
}

const FIELDS = ['name', 'email', 'password'] as const

// onCancel is given when the form sits in the Add user dialog, which carries
// the title; on first run the form stands alone in the card.
export function CreateProfileForm({ onCancel }: { onCancel?: () => void }) {
  const { t } = useTranslation()
  const createProfile = useCreateProfile()
  const [formError, setFormError] = useState<string | null>(null)
  const { register, handleSubmit, setError, formState: { errors } } = useForm<CreateProfileFields>({
    mode: 'onTouched',
    defaultValues: { name: '', email: '', password: '' },
  })

  const onSubmit = handleSubmit(async ({ name, email, password }) => {
    setFormError(null)
    try {
      await createProfile.mutateAsync(password === '' ? { name, email } : { name, email, password })
      window.location.assign(takePostLoginRedirect())
    } catch (err) {
      let fieldErrors = false
      for (const field of FIELDS) {
        const messages = apiFieldErrors(err, field)
        if (messages?.length) {
          setError(field, { message: messages[0] }, { shouldFocus: !fieldErrors })
          fieldErrors = true
        }
      }
      if (!fieldErrors) {
        // A refusal the server explains (a taken email) is shown as it says.
        setFormError(isAxiosError(err) && err.response ? apiErrorMessage(err) : t('profiles.create.failed'))
      }
    }
  })

  const titleId = 'create-profile-title'
  const fieldProps = (field: keyof CreateProfileFields, helpId?: string) => {
    const describedBy = [helpId, errors[field] ? `create-profile-${field}-error` : undefined].filter(Boolean).join(' ')
    return {
      id: `create-profile-${field}`,
      'aria-invalid': errors[field] ? true : undefined,
      'aria-describedby': describedBy || undefined,
    }
  }
  const fieldError = (field: keyof CreateProfileFields) =>
    errors[field] ? (
      <p id={`create-profile-${field}-error`} role="alert" className="text-sm text-destructive">
        {errors[field].message}
      </p>
    ) : null

  const submit = (
    <Button
      type="submit"
      className={`h-11 bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85 ${onCancel ? '' : 'w-full'}`}
      disabled={createProfile.isPending}
    >
      {createProfile.isPending ? t('profiles.create.pending') : t('profiles.create.action')}
    </Button>
  )

  return (
    <form onSubmit={onSubmit} aria-labelledby={onCancel ? undefined : titleId} className="flex flex-col gap-4" noValidate>
      {onCancel ? null : (
        <h1 id={titleId} className="text-center text-xl font-normal">
          {t('profiles.create.first_title')}
        </h1>
      )}
      {formError ? (
        <Alert variant="destructive">
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-col gap-2">
        <Label htmlFor="create-profile-name">{t('user.form.name.label')}</Label>
        <Input
          className="h-11"
          autoFocus
          autoComplete="name"
          aria-required="true"
          placeholder={t('user.form.name.placeholder')}
          {...fieldProps('name')}
          {...register('name', {
            validate: {
              required: (v) => isNotEmpty(v) || t('user.form.name.validation.required_field'),
              name: (v) => isValidName(v) || t('user.form.name.validation.invalid_name'),
            },
          })}
        />
        {fieldError('name')}
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="create-profile-email">{t('user.form.email.label')}</Label>
        <Input
          className="h-11"
          type="email"
          autoComplete="email"
          aria-required="true"
          placeholder={t('user.form.email.placeholder')}
          {...fieldProps('email', 'create-profile-email-help')}
          {...register('email', {
            validate: {
              required: (v) => isNotEmpty(v) || t('user.form.email.validation.required_field'),
              email: (v) => isValidEmail(v) || t('user.form.email.validation.invalid_email'),
            },
          })}
        />
        <p id="create-profile-email-help" className="text-sm text-muted-foreground">
          {t('profiles.create.email_help')}
        </p>
        {fieldError('email')}
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="create-profile-password">{t('profiles.create.password_label')}</Label>
        <PasswordInput
          className="h-11"
          autoComplete="new-password"
          {...fieldProps('password', 'create-profile-password-help')}
          {...register('password', {
            validate: (v) => v === '' || isValidPassword(v) || t('user.form.password.validation.invalid_password'),
          })}
        />
        <p id="create-profile-password-help" className="text-sm text-muted-foreground">
          {t('profiles.create.password_help')}
        </p>
        {fieldError('password')}
      </div>
      {onCancel ? (
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onCancel}>
            {t('common.button.cancel.label')}
          </Button>
          {submit}
        </div>
      ) : (
        submit
      )}
    </form>
  )
}
