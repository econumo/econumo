import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { RouterPage } from '@/app/router-pages'
import * as oauthApi from '@/api/oauth'
import type { ProviderDto } from '@/api/dto/oauth'
import { apiErrorMessage } from '@/lib/apiError'
import { onSignInEvent, type SignInEvent } from '@/lib/desktopBridge'
import { inDesktopShell } from '@/lib/desktopShell'
import { METRICS, trackEvent } from '@/lib/metrics'
import {
  cancelAbandonedDesktopSignIn,
  cancelDesktopSignIn,
  PROVIDERS_QUERY_KEY,
  providerDisplayName,
  settleDesktopSignIn,
  storedDesktopNonce,
  takeOAuthFlow,
  useDesktopSignIn,
} from './oauthQueries'

const ERROR_CODES = new Set([
  'denied',
  'account_exists_password',
  'email_unverified',
  'email_required',
  'account_inactive',
  'identity_taken',
  'provider_already_linked',
  'provider_error',
  'registration_disabled',
])

export function DesktopSignInDialog({ open, onCancel }: { open: boolean; onCancel: () => void }) {
  const { t } = useTranslation()
  return (
    <ResponsiveDialog open={open} onOpenChange={(o) => !o && onCancel()} title={t('auth.oauth.desktop.waiting')}>
      <div className={dialogActionsClass}>
        <Button type="button" variant="secondary" onClick={onCancel}>
          {t('common.button.cancel.label')}
        </Button>
      </div>
    </ResponsiveDialog>
  )
}

// Mounted once at the root, above RequireAuth, so a result is acted on whatever page or App
// lock the window shows when the browser returns.
export function DesktopSignInListener() {
  if (!inDesktopShell()) {
    return null
  }
  return <ShellSignInListener />
}

function ShellSignInListener() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const waiting = useDesktopSignIn((s) => s.waiting)

  useEffect(() => {
    cancelAbandonedDesktopSignIn()
    return onSignInEvent((event: SignInEvent) => {
      const active = useDesktopSignIn.getState().active
      if (!active || event.nonce !== active.nonce || event.nonce !== storedDesktopNonce()) {
        return
      }
      if (event.event === 'signin.expired') {
        settleDesktopSignIn()
        takeOAuthFlow()
        return
      }
      if (event.kind === 'login' && event.code && active.intent === 'login') {
        settleDesktopSignIn()
        window.location.assign(`${RouterPage.OAUTH_CALLBACK}#handoff=${encodeURIComponent(event.code)}`)
        return
      }
      if (event.kind === 'link' && event.code && active.intent === 'link') {
        settleDesktopSignIn()
        const flow = takeOAuthFlow()
        oauthApi
          .completeLink(event.code, flow)
          .then(({ provider }) => {
            trackEvent(METRICS.IDENTITY_LINKED, { provider })
            trackEvent(METRICS.DESKTOP_BROWSER_SIGN_IN)
            void queryClient.invalidateQueries({ queryKey: ['oauth', 'identities'] })
            const name = providerDisplayName(provider, queryClient.getQueryData<ProviderDto[]>(PROVIDERS_QUERY_KEY), t)
            toast.success(t('user.page.settings.profile.linked_accounts.linked_toast', { provider: name }))
            void navigate(RouterPage.SETTINGS_LINKED_ACCOUNTS)
          })
          .catch((err: unknown) => {
            void navigate(RouterPage.SETTINGS_LINKED_ACCOUNTS, { state: { desktopLinkError: apiErrorMessage(err) } })
          })
        return
      }
      settleDesktopSignIn()
      takeOAuthFlow()
      const code = event.kind === 'error' && event.error && ERROR_CODES.has(event.error) ? event.error : 'provider_error'
      const page = active.intent === 'link' ? RouterPage.SETTINGS_LINKED_ACCOUNTS : RouterPage.LOGIN
      void navigate(`${page}?oauthError=${encodeURIComponent(code)}`)
    })
  }, [navigate, queryClient, t])

  return <DesktopSignInDialog open={waiting} onCancel={cancelDesktopSignIn} />
}
