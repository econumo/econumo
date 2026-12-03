import { useState } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { ArrowRight, Eye, EyeOff, Loader2 } from 'lucide-react'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from '@/components/ui/input-group'
import { Label } from '@/components/ui/label'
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
  const [visible, setVisible] = useState(false)
  const visibilityLabel = visible ? t('common.password.hide') : t('common.password.show')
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
      <Label htmlFor={fieldId} className="sr-only">
        {t('user.form.password.label')}
      </Label>
      {/* The arrow fills the field's right end inside its border; clipping the
          group keeps it within the rounded corner, so the outline (red when
          invalid) runs unbroken around field and arrow alike. */}
      <InputGroup className="h-11 overflow-hidden bg-background has-disabled:bg-background has-disabled:opacity-100 dark:has-disabled:bg-background">
        <InputGroupInput
          className="h-full pl-3"
          id={fieldId}
          type={visible ? 'text' : 'password'}
          placeholder={t('user.form.password.label')}
          autoFocus
          autoComplete="current-password"
          aria-required="true"
          aria-invalid={errors.password ? true : undefined}
          aria-describedby={describedBy || undefined}
          {...register('password', { validate: (v) => v.length > 0 || t('profiles.password.required') })}
        />
        <InputGroupAddon align="inline-end" className="pr-1">
          <InputGroupButton
            size="icon-sm"
            aria-label={visibilityLabel}
            title={visibilityLabel}
            onClick={() => setVisible((v) => !v)}
            className="rounded-md text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
          >
            {visible ? <EyeOff /> : <Eye />}
          </InputGroupButton>
        </InputGroupAddon>
        <button
          type="submit"
          aria-label={t('profiles.password.action')}
          title={t('profiles.password.action')}
          disabled={openProfile.isPending}
          className="order-last flex h-full w-11 shrink-0 items-center justify-center bg-econumo-yellow text-econumo-yellow-text transition-colors outline-none hover:bg-econumo-yellow/85 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset disabled:pointer-events-none disabled:opacity-70"
        >
          {openProfile.isPending ? <Loader2 aria-hidden="true" className="size-4 animate-spin" /> : <ArrowRight aria-hidden="true" className="size-4" />}
        </button>
      </InputGroup>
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
