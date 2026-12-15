import { useEffect, useRef, useState, type ChangeEvent } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { useSearchParams } from 'react-router'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { FailDialog } from '@/components/FailDialog'
import { PasswordInput } from '@/components/PasswordInput'
import * as config from '@/lib/config'
import { isForbidden, retryAfterSeconds } from '@/lib/apiError'
import { pluralPick } from '@/lib/plural'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { getToken } from '@/lib/storage'
import { isNotEmpty, isValidEmail, isValidHttpUrl } from '@/lib/validation'
import { CustomServerSection } from './CustomServerSection'
import { inDesktopShell } from '@/lib/desktopShell'
import { forgetDesktopLogoutUrl, passwordLoginAvailable, peekDesktopLogoutUrl } from './oauthQueries'
import { ProviderButtons } from './ProviderButtons'
import { RecoveryDialog } from './RecoveryDialog'
import { VerifyEmailDialog } from './VerifyEmailDialog'
import { useLogin } from './queries'

interface LoginForm {
  username: string
  password: string
  rememberEmail: boolean
  selfHosted: boolean
  host: string
}

export function LoginPage() {
  const { t, i18n } = useTranslation()
  const [searchParams] = useSearchParams()
  const login = useLogin()
  const [failOpen, setFailOpen] = useState(false)
  const [recoveryOpen, setRecoveryOpen] = useState(false)
  const [verifyOpen, setVerifyOpen] = useState(false)
  const [verifyCooldown, setVerifyCooldown] = useState(0)
  const sessionExpired = searchParams.get('reason') === 'expired'
  const reason = searchParams.get('reason')
  // data-deleted follows an immediate deletion; on desktop the interceptor's
  // clean-up after a lost response still lands on deletion-scheduled
  const dataDeleted = reason === 'data-deleted' || (reason === 'deletion-scheduled' && config.isDesktop())
  const deletionScheduled = reason === 'deletion-scheduled' && !dataDeleted
  const deletionDays = config.getUserDeletionDays()
  const oauthError = searchParams.get('oauthError')
  const customApiAllowed = config.isCustomApiAllowed()
  const [desktopLogoutUrl] = useState(() => (inDesktopShell() ? peekDesktopLogoutUrl() : ''))
  useEffect(() => {
    if (desktopLogoutUrl) {
      forgetDesktopLogoutUrl()
    }
  }, [desktopLogoutUrl])

  const { register, handleSubmit, setValue, getValues, watch, control, formState: { errors } } = useForm<LoginForm>({
    mode: 'onTouched',
    defaultValues: {
      username: config.rememberedEmail(),
      password: '',
      rememberEmail: config.rememberedEmail() !== '',
      selfHosted: config.selfHosted(),
      host: config.selfHosted() ? config.backendHost() : '',
    },
  })
  const selfHostedChecked = watch('selfHosted')
  // Watched so a custom server address typed below re-evaluates whether the
  // password form is available (see passwordLoginAvailable).
  watch('host')
  const passwordForm = passwordLoginAvailable()

  // The disclosure state persists immediately (not on submit), and collapsing
  // forgets the previously configured server address.
  const toggleCustomServer = () => {
    const next = !selfHostedChecked
    config.selfHosted(next)
    if (next) {
      // Seed the page's own origin.
      if (!getValues('host')) {
        setValue('host', window.location.origin)
      }
    } else {
      config.clearBackendHost()
      setValue('host', '')
    }
    setValue('selfHosted', next)
  }

  // StrictMode runs the effect twice, and the second take would find the entry consumed.
  const signedInRedirect = useRef(false)
  useEffect(() => {
    if (getToken() && !signedInRedirect.current) {
      signedInRedirect.current = true
      window.location.assign(takePostLoginRedirect())
    }
  }, [])

  const onSubmit = handleSubmit(async ({ username, password }) => {
    try {
      const result = await login.mutateAsync({ username, password })
      if (!result.token) {
        setFailOpen(true)
        return
      }
      window.location.assign(takePostLoginRedirect())
    } catch (err) {
      // 403 = correct credentials, unverified email: the server just sent (or
      // reused) a code — collect it instead of showing the generic failure.
      if (isForbidden(err)) {
        setVerifyCooldown(retryAfterSeconds(err))
        setVerifyOpen(true)
        return
      }
      setFailOpen(true)
    }
  })

  return (
    <>
      <div className="flex w-full flex-col gap-4">
        {sessionExpired ? (
          <Alert variant="destructive">
            <AlertDescription>{t('auth.page.sign_in.session_expired')}</AlertDescription>
          </Alert>
        ) : null}

        {dataDeleted ? (
          <Alert>
            <AlertDescription>{t('profiles.notice.data_deleted')}</AlertDescription>
          </Alert>
        ) : null}

        {deletionScheduled ? (
          <Alert>
            <AlertDescription>
              {deletionDays === null
                ? t('auth.login.deletion_scheduled_unknown')
                : deletionDays > 0
                  ? pluralPick(t('auth.login.deletion_scheduled'), deletionDays, i18n.language)
                  : t('auth.login.deletion_scheduled_manual')}
            </AlertDescription>
          </Alert>
        ) : null}

        {desktopLogoutUrl ? (
          <Alert>
            <AlertDescription>
              {t('auth.page.sign_in.desktop_logout_link')}{' '}
              <a href={desktopLogoutUrl} className="break-all underline">
                {desktopLogoutUrl}
              </a>
            </AlertDescription>
          </Alert>
        ) : null}

        {oauthError ? (
          <Alert variant="destructive">
            <AlertDescription>
              {/* "Sign in with your password" is no remedy while passwords are off */}
              {oauthError === 'account_exists_password' && !passwordForm
                ? t('auth.oauth.errors.account_exists_contact_admin')
                : t(`auth.oauth.errors.${oauthError}`, { defaultValue: t('auth.oauth.errors.provider_error') })}
            </AlertDescription>
          </Alert>
        ) : null}

        <form onSubmit={passwordForm ? onSubmit : (e) => e.preventDefault()} className="flex flex-col gap-4" aria-label="Login form" noValidate>
          {passwordForm ? (
            <>
              <div className="flex flex-col gap-2">
                <Label htmlFor="login-email">{t('user.form.email.label')}</Label>
                <Input
                  className="h-11"
                  id="login-email"
                  type="email"
                  placeholder={t('user.form.email.placeholder')}
                  aria-required="true"
                  {...register('username', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.email.validation.required_field'),
                      email: (v) => isValidEmail(v) || t('user.form.email.validation.invalid_email'),
                    },
                    onChange: (e: ChangeEvent<HTMLInputElement>) => {
                      if (getValues('rememberEmail')) {
                        config.rememberedEmail(e.target.value)
                      }
                    },
                  })}
                />
                {errors.username ? <p className="text-sm text-destructive">{errors.username.message}</p> : null}
              </div>

              <div className="flex flex-col gap-2">
                <Label htmlFor="login-password">{t('user.form.password.label')}</Label>
                <PasswordInput
                  className="h-11"
                  id="login-password"
                  placeholder={t('user.form.password.placeholder')}
                  aria-required="true"
                  {...register('password', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.password.validation.required_field'),
                    },
                  })}
                />
                {errors.password ? <p className="text-sm text-destructive">{errors.password.message}</p> : null}
              </div>

              <div className="flex items-center gap-2">
                <Controller
                  control={control}
                  name="rememberEmail"
                  render={({ field }) => (
                    <Checkbox
                      id="login-remember-email"
                      checked={field.value}
                      onCheckedChange={(checked) => {
                        field.onChange(checked)
                        if (checked) {
                          config.rememberedEmail(getValues('username'))
                        } else {
                          config.clearRememberedEmail()
                        }
                      }}
                    />
                  )}
                />
                <Label htmlFor="login-remember-email">{t('auth.form.sign_in.remember_me')}</Label>
              </div>

              <Button type="submit" className="w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85 h-11" disabled={login.isPending}>
                {t('auth.form.sign_in.action.sign_in')}
              </Button>
              {config.isDesktop() ? null : (
                <Button type="button" variant="secondary" className="w-full h-11" onClick={() => setRecoveryOpen(true)}>
                  {t('auth.form.sign_in.action.forget_password')}
                </Button>
              )}
            </>
          ) : null}

          <ProviderButtons intent="login" divider={passwordForm} />

          {customApiAllowed ? (
            <CustomServerSection open={selfHostedChecked} onToggle={toggleCustomServer}>
              <Label htmlFor="login-host">{t('user.form.server_host.label')}</Label>
              <Input
                className="h-11"
                id="login-host"
                type="url"
                placeholder={t('user.form.server_host.placeholder')}
                {...register('host', {
                  // register() runs on every render even while the section is
                  // collapsed (react-hook-form keeps the field registered), so
                  // the rules must pass when selfHosted is off — otherwise the
                  // invisible empty field blocks every submit.
                  validate: {
                    required: (v, values) => !values.selfHosted || isNotEmpty(v) || t('user.form.server_host.validation.required_field'),
                    url: (v, values) => !values.selfHosted || isValidHttpUrl(v) || t('user.form.server_host.validation.invalid_url'),
                  },
                  onChange: (e: ChangeEvent<HTMLInputElement>) => config.backendHost(e.target.value),
                })}
              />
              {errors.host ? <p className="text-sm text-destructive">{errors.host.message}</p> : null}
            </CustomServerSection>
          ) : null}
        </form>

        <FailDialog
          open={failOpen}
          onClose={() => setFailOpen(false)}
          title={t('auth.sign_in_failed.header')}
          description={t('auth.sign_in_failed.information')}
        />
        {recoveryOpen ? <RecoveryDialog open onClose={() => setRecoveryOpen(false)} /> : null}
        {verifyOpen ? (
          <VerifyEmailDialog
            open
            onClose={() => setVerifyOpen(false)}
            username={getValues('username')}
            password={getValues('password')}
            cooldownSeconds={verifyCooldown}
          />
        ) : null}
      </div>
    </>
  )
}
