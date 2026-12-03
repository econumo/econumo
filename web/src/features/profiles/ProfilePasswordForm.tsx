import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { retryAfterSeconds } from '@/lib/apiError'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import type { DesktopProfileDto } from '@/api/dto/desktop'
import { useOpenProfile } from './queries'

interface ProfilePasswordFormProps {
  profile: DesktopProfileDto
  blockedUntil: number | null
  onBlocked: (until: number) => void
  onOpening: (opening: boolean) => void
}

export function ProfilePasswordForm({ profile, blockedUntil, onBlocked, onOpening }: ProfilePasswordFormProps) {
  const { t } = useTranslation()
  const openProfile = useOpenProfile()
  const [formError, setFormError] = useState<string | null>(null)
  const { register, handleSubmit, setError, setFocus, resetField, formState: { errors } } = useForm<{ password: string }>({
    defaultValues: { password: '' },
  })

  const tooMany = (seconds: number) =>
    seconds > 0 ? t('profiles.too_many_in', { minutes: Math.ceil(seconds / 60) }) : t('profiles.too_many')

  // An empty password never reaches the server: every attempt on a password
  // profile, even an empty one, counts against its rate limit.
  const onSubmit = handleSubmit(async ({ password }) => {
    setFormError(null)
    const now = Date.now()
    if (blockedUntil !== null && now < blockedUntil) {
      setFormError(tooMany(Math.ceil((blockedUntil - now) / 1000)))
      return
    }
    onOpening(true)
    try {
      await openProfile.mutateAsync({ id: profile.id, password })
      window.location.assign(takePostLoginRedirect())
    } catch (err) {
      onOpening(false)
      const status = isAxiosError(err) ? err.response?.status : undefined
      if (status === 401) {
        resetField('password')
        setError('password', { message: t('profiles.password.wrong') }, { shouldFocus: true })
        return
      }
      if (status === 429) {
        const seconds = retryAfterSeconds(err)
        if (seconds > 0) {
          onBlocked(Date.now() + seconds * 1000)
        }
        setFormError(tooMany(seconds))
        setFocus('password')
        return
      }
      setFormError(t('profiles.open_failed', { name: profile.name }))
    }
  })

  const fieldId = `profile-password-${profile.id}`
  const errorId = `${fieldId}-error`
  const formErrorId = `${fieldId}-form-error`
  const describedBy = [errors.password ? errorId : undefined, formError ? formErrorId : undefined].filter(Boolean).join(' ')
  return (
    <form onSubmit={onSubmit} aria-label={t('profiles.password.title', { name: profile.name })} className="flex flex-col gap-2" noValidate>
      <Label htmlFor={fieldId}>{t('user.form.password.label')}</Label>
      <div className="flex gap-2">
        <div className="min-w-0 flex-1">
          <PasswordInput
            className="h-11"
            id={fieldId}
            autoFocus
            autoComplete="current-password"
            aria-required="true"
            aria-invalid={errors.password ? true : undefined}
            aria-describedby={describedBy || undefined}
            {...register('password', { validate: (v) => v.length > 0 || t('profiles.password.required') })}
          />
        </div>
        <Button
          type="submit"
          className="h-11 shrink-0 bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85"
          disabled={openProfile.isPending}
        >
          {openProfile.isPending ? t('profiles.password.pending') : t('profiles.password.action')}
        </Button>
      </div>
      {errors.password ? (
        <p id={errorId} role="alert" className="text-sm text-destructive">
          {errors.password.message}
        </p>
      ) : null}
      {formError ? (
        <p id={formErrorId} role="alert" className="text-sm text-destructive">
          {formError}
        </p>
      ) : null}
    </form>
  )
}
