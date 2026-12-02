import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PasswordInput } from '@/components/PasswordInput'
import { UserAvatar } from '@/components/UserAvatar'
import { retryAfterSeconds } from '@/lib/apiError'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import type { DesktopProfileDto } from '@/api/dto/desktop'
import { useOpenProfile } from './queries'

interface ProfilePasswordFormProps {
  profile: DesktopProfileDto
  blockedUntil: number | null
  onBlocked: (until: number) => void
  onBack: () => void
}

export function ProfilePasswordForm({ profile, blockedUntil, onBlocked, onBack }: ProfilePasswordFormProps) {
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
    try {
      await openProfile.mutateAsync({ id: profile.id, password })
      window.location.assign(takePostLoginRedirect())
    } catch (err) {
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

  const headingId = `profile-password-title-${profile.id}`
  return (
    <form
      onSubmit={onSubmit}
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.preventDefault()
          onBack()
        }
      }}
      aria-labelledby={headingId}
      className="flex flex-col gap-4"
      noValidate
    >
      <div className="flex flex-col items-center gap-3">
        <UserAvatar avatar={profile.avatar} size="card" />
        <h1 id={headingId} className="text-center text-xl font-normal">
          {t('profiles.password.title', { name: profile.name })}
        </h1>
      </div>
      {formError ? (
        <Alert variant="destructive">
          <AlertDescription>{formError}</AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-col gap-2">
        <Label htmlFor="profile-password">{t('user.form.password.label')}</Label>
        <PasswordInput
          className="h-11"
          id="profile-password"
          autoFocus
          autoComplete="current-password"
          aria-required="true"
          aria-invalid={errors.password ? true : undefined}
          aria-describedby={errors.password ? 'profile-password-error' : undefined}
          {...register('password', { validate: (v) => v.length > 0 || t('profiles.password.required') })}
        />
        {errors.password ? (
          <p id="profile-password-error" role="alert" className="text-sm text-destructive">
            {errors.password.message}
          </p>
        ) : null}
      </div>
      <Button
        type="submit"
        className="h-11 w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85"
        disabled={openProfile.isPending}
      >
        {openProfile.isPending ? t('profiles.password.pending') : t('profiles.password.action')}
      </Button>
      <Button type="button" variant="secondary" className="h-11 w-full" onClick={onBack}>
        {t('profiles.back')}
      </Button>
    </form>
  )
}
