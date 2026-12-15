import { useEffect, useRef, useState, type ChangeEvent } from 'react'
import { useForm } from 'react-hook-form'
import { Trans, useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { FailDialog } from '@/components/FailDialog'
import { apiErrorMessage } from '@/lib/apiError'
import { PasswordInput } from '@/components/PasswordInput'
import * as config from '@/lib/config'
import { inDesktopShell } from '@/lib/desktopShell'
import { takePostLoginRedirect } from '@/features/authserver/postLoginRedirect'
import { getToken } from '@/lib/storage'
import { isNotEmpty, isValidEmail, isValidHttpUrl, isValidName, isValidPassword } from '@/lib/validation'
import { RouterPage } from '@/app/router-pages'
import { CustomServerSection } from './CustomServerSection'
import { passwordLoginAvailable } from './oauthQueries'
import { ProviderButtons } from './ProviderButtons'
import { useRegister } from './queries'
import { websiteLink } from '@/lib/websiteLink'

// The note is translated HTML with the links' addresses as placeholders.
function htmlAttr(value: string): string {
  return value.replace(/&/g, '&amp;').replace(/"/g, '&quot;')
}

const PRIVACY_POLICY_URL = 'https://econumo.com/docs/legal/privacy-policy/'

interface RegistrationForm {
  name: string
  email: string
  password: string
  passwordRetry: string
  selfHosted: boolean
  host: string
}

export function RegistrationPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const registerMutation = useRegister()
  const [failMessage, setFailMessage] = useState<string | null>(null)
  const customApiAllowed = config.isCustomApiAllowed()

  const { register, handleSubmit, setValue, getValues, watch, formState: { errors } } = useForm<RegistrationForm>({
    mode: 'onTouched',
    defaultValues: {
      name: '',
      email: '',
      password: '',
      passwordRetry: '',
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
    if (getToken()) {
      if (!signedInRedirect.current) {
        signedInRedirect.current = true
        window.location.assign(takePostLoginRedirect())
      }
      return
    }
    // the Sign-up tab is already disabled, but the URL still resolves —
    // don't render a form whose submit the server will refuse
    if (!config.isRegistrationAllowed()) {
      navigate(RouterPage.LOGIN, { replace: true })
    }
  }, [navigate])

  const onSubmit = handleSubmit(async ({ name, email, password }) => {
    try {
      await registerMutation.mutateAsync({ email, password, name })
      // Pre-fill the login form with the address just registered, replacing any
      // previously remembered email — the next screen is login, and this is the
      // account the user will sign in with.
      config.rememberedEmail(email)
      navigate(RouterPage.LOGIN)
    } catch (err) {
      // The backend localizes the reason (e.g. a taken email) — show it
      // instead of a generic apology.
      setFailMessage(apiErrorMessage(err))
    }
  })

  return (
    <>
      <div className="flex w-full flex-col gap-4">
        <form onSubmit={passwordForm ? onSubmit : (e) => e.preventDefault()} className="flex flex-col gap-4" noValidate>
          {passwordForm ? (
            <>
              <div className="flex flex-col gap-2">
                <Label htmlFor="reg-name">{t('user.form.name.label')}</Label>
                <Input
                  className="h-11"
                  id="reg-name"
                  placeholder={t('user.form.name.placeholder')}
                  {...register('name', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.name.validation.required_field'),
                      name: (v) => isValidName(v) || t('user.form.name.validation.invalid_name'),
                    },
                  })}
                />
                {errors.name ? <p className="text-sm text-destructive">{errors.name.message}</p> : null}
              </div>

              <div className="flex flex-col gap-2">
                <Label htmlFor="reg-email">{t('user.form.email.label')}</Label>
                <Input
                  className="h-11"
                  id="reg-email"
                  type="email"
                  placeholder={t('user.form.email.placeholder')}
                  {...register('email', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.email.validation.required_field'),
                      email: (v) => isValidEmail(v) || t('user.form.email.validation.invalid_email'),
                    },
                  })}
                />
                {errors.email ? <p className="text-sm text-destructive">{errors.email.message}</p> : null}
              </div>

              <div className="flex flex-col gap-2">
                <Label htmlFor="reg-password">{t('user.form.password.label')}</Label>
                <PasswordInput
                  className="h-11"
                  id="reg-password"
                  placeholder={t('user.form.password.placeholder')}
                  {...register('password', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.password.validation.required_field'),
                      password: (v) => isValidPassword(v) || t('user.form.password.validation.invalid_password'),
                    },
                  })}
                />
                {errors.password ? <p className="text-sm text-destructive">{errors.password.message}</p> : null}
              </div>

              <div className="flex flex-col gap-2">
                <Label htmlFor="reg-password-retry">{t('user.form.password_retry.label')}</Label>
                <PasswordInput
                  className="h-11"
                  id="reg-password-retry"
                  placeholder={t('user.form.password_retry.placeholder')}
                  {...register('passwordRetry', {
                    validate: {
                      required: (v) => isNotEmpty(v) || t('user.form.password_retry.validation.invalid_password'),
                      equals: (v, values) => v === values.password || t('user.form.password_retry.validation.not_equals'),
                    },
                  })}
                />
                {errors.passwordRetry ? <p className="text-sm text-destructive">{errors.passwordRetry.message}</p> : null}
              </div>

              <Button type="submit" className="w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85 h-11" disabled={registerMutation.isPending}>
                {t('auth.form.sign_up.action.sign_up')}
              </Button>
            </>
          ) : null}

          {config.isRegistrationAllowed() ? <ProviderButtons intent="login" divider={passwordForm} /> : null}

          {customApiAllowed ? (
            <CustomServerSection open={selfHostedChecked} onToggle={toggleCustomServer}>
              <Label htmlFor="reg-host">{t('user.form.server_host.label')}</Label>
              <Input
                className="h-11"
                id="reg-host"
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

          <div className="text-xs text-muted-foreground" dangerouslySetInnerHTML={{ __html: t('auth.page.sign_up.privacy.text', {
            privacyUrl: htmlAttr(websiteLink(PRIVACY_POLICY_URL, 'sign-up-legal')),
            termsUrl: htmlAttr(websiteLink('https://econumo.com/docs/legal/terms-of-service/', 'sign-up-legal')),
          }) }} />
          {/* store builds send analytics on by default, so a new account hears about it first, as on the local profile form */}
          {inDesktopShell() && config.isStoreBuild() && config.isProductAnalyticsBuild() ? (
            <p className="text-xs text-muted-foreground">
              <Trans
                i18nKey="auth.page.sign_up.analytics_notice"
                components={{ a: <a href={websiteLink(PRIVACY_POLICY_URL, 'sign-up-analytics')} target="_blank" rel="noopener noreferrer" className="text-econumo-link underline-offset-2 hover:underline" /> }}
              />
            </p>
          ) : null}
        </form>

        <FailDialog
          open={failMessage !== null}
          onClose={() => setFailMessage(null)}
          title={t('auth.sign_up_failed.header')}
          description={failMessage ?? t('auth.sign_up_failed.information')}
        />
      </div>
    </>
  )
}
