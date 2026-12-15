import { useState } from 'react'
import type { ReactNode } from 'react'
import { useForm } from 'react-hook-form'
import { Trans, useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useIsPhone } from '@/hooks/useIsPhone'
import { apiErrorMessage, apiFieldErrors } from '@/lib/apiError'
import { isProductAnalyticsBuild, isStoreBuild } from '@/lib/config'
import { isNotEmpty, isValidEmail, isValidName, isValidPassword } from '@/lib/validation'
import { useCreateProfile } from './queries'

interface CreateProfileFields {
  name: string
  email: string
  password: string
}

const FIELDS = ['name', 'email', 'password'] as const

type CreateProfile = ReturnType<typeof useCreateProfile>

const ADD_FORM_ID = 'add-profile-form'
const PRIVACY_POLICY_URL = 'https://econumo.com/docs/legal/privacy-policy/'
const submitClass = 'h-11 bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85'

// First run: the form stands alone in the card with its own heading and action.
export function CreateProfileForm() {
  const { t } = useTranslation()
  const createProfile = useCreateProfile()
  const titleId = 'create-profile-title'
  return (
    <ProfileFieldsForm
      createProfile={createProfile}
      labelledBy={titleId}
      autoFocusName
      header={
        <h1 id={titleId} className="text-center text-xl leading-7 font-normal">
          {t('profiles.create.first_title')}
        </h1>
      }
      footer={
        <Button type="submit" className={`${submitClass} w-full`} disabled={createProfile.isPending}>
          {createProfile.isPending ? t('profiles.create.pending') : t('profiles.create.action')}
        </Button>
      }
    />
  )
}

interface AddProfileDialogProps {
  open: boolean
  onClose: () => void
  onCloseAutoFocus: (e: Event) => void
}

// The actions sit in the dialog's footer (pinned to a phone sheet's bottom)
// and submit the form through its id. A phone sheet takes the initial focus
// itself rather than raising the keyboard over the fields it just showed.
export function AddProfileDialog({ open, onClose, onCloseAutoFocus }: AddProfileDialogProps) {
  const { t } = useTranslation()
  const createProfile = useCreateProfile()
  const isPhone = useIsPhone()
  return (
    <ResponsiveDialog
      open={open}
      onOpenChange={(o) => !o && !createProfile.isPending && onClose()}
      dismissible={!createProfile.isPending}
      title={t('profiles.create.add_title')}
      onCloseAutoFocus={onCloseAutoFocus}
      footer={
        <div className={dialogActionsClass}>
          <Button type="button" variant="secondary" onClick={onClose} disabled={createProfile.isPending}>
            {t('common.button.cancel.label')}
          </Button>
          <Button type="submit" form={ADD_FORM_ID} className={submitClass} disabled={createProfile.isPending}>
            {createProfile.isPending ? t('profiles.create.pending') : t('profiles.create.action')}
          </Button>
        </div>
      }
    >
      {open ? <ProfileFieldsForm id={ADD_FORM_ID} createProfile={createProfile} autoFocusName={!isPhone} /> : null}
    </ResponsiveDialog>
  )
}

interface ProfileFieldsFormProps {
  createProfile: CreateProfile
  id?: string
  labelledBy?: string
  autoFocusName: boolean
  header?: ReactNode
  footer?: ReactNode
}

function ProfileFieldsForm({ createProfile, id, labelledBy, autoFocusName, header, footer }: ProfileFieldsFormProps) {
  const { t } = useTranslation()
  const [formError, setFormError] = useState<string | null>(null)
  const { register, handleSubmit, setError, formState: { errors } } = useForm<CreateProfileFields>({
    mode: 'onTouched',
    defaultValues: { name: '', email: '', password: '' },
  })

  const onSubmit = handleSubmit(async ({ name, email, password }) => {
    setFormError(null)
    try {
      await createProfile.mutateAsync(password === '' ? { name, email } : { name, email, password })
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

  return (
    <form id={id} onSubmit={onSubmit} aria-labelledby={labelledBy} className="flex flex-col gap-4" noValidate>
      {header}
      {formError ? (
        <Alert variant="destructive">
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="create-profile-name">{t('user.form.name.label')}</Label>
        <Input
          className="h-11"
          autoFocus={autoFocusName}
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
      <div className="flex flex-col gap-1.5">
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
        <p id="create-profile-email-help" className="text-[13px] leading-[18px] text-muted-foreground">
          {t('profiles.create.email_help')}
        </p>
        {fieldError('email')}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor="create-profile-password">{t('profiles.create.password_label')}</Label>
        <PasswordInput
          className="h-11"
          autoComplete="new-password"
          {...fieldProps('password', 'create-profile-password-help')}
          {...register('password', {
            validate: (v) => v === '' || isValidPassword(v) || t('user.form.password.validation.invalid_password'),
          })}
        />
        <p id="create-profile-password-help" className="text-[13px] leading-[18px] text-muted-foreground">
          {t('profiles.create.password_help')}
        </p>
        {fieldError('password')}
      </div>
      {footer}
      {isStoreBuild() && isProductAnalyticsBuild() ? (
        <p className="text-[13px] leading-[18px] text-muted-foreground">
          <Trans
            i18nKey="profiles.create.analytics_notice"
            components={{ a: <a href={PRIVACY_POLICY_URL} target="_blank" rel="noopener noreferrer" className="text-econumo-link underline-offset-2 hover:underline" /> }}
          />
        </p>
      ) : null}
    </form>
  )
}
