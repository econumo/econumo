import { useEffect, useRef, useState } from 'react'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { useTranslation } from 'react-i18next'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InfoBox } from '@/components/InfoBox'
import { RouterPage } from '@/app/router-pages'
import type { OAuthProviderId, ProviderDto } from '@/api/dto/oauth'
import { useUserData } from '@/features/user/queries'
import { desktopStartErrorKey, oauthFlowCanReturnHere, PROVIDERS_QUERY_KEY, providerDisplayName, takeOAuthFlow, usePasswordLoginAvailable, useProviders, useStartOAuth } from '@/features/auth/oauthQueries'
import { ProviderMark } from '@/features/auth/providerIcons'
import { apiErrorMessage } from '@/lib/apiError'
import { inDesktopShell } from '@/lib/desktopShell'
import { SettingsShell } from './SettingsShell'
import { useCompleteLink, useIdentities, useUnlinkIdentity } from './security'
import { parseUtcDateTime } from './securityFormat'

export function LinkedAccountsPage() {
  const { t, i18n } = useTranslation()
  const online = useOnline()
  const [searchParams, setSearchParams] = useSearchParams()
  const { hash, state, pathname } = useLocation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const providers = useProviders()
  const identities = useIdentities()
  const offline = useUnavailableOffline(identities)
  const user = useUserData()
  const start = useStartOAuth()
  const unlink = useUnlinkIdentity()
  const complete = useCompleteLink()
  const [confirm, setConfirm] = useState<OAuthProviderId | null>(null)
  // Keyed on the code, not a one-shot flag, so a second link attempt is not
  // swallowed by the first one's latch.
  const completedCode = useRef('')
  // Held in state because the parameter is cleared from the URL immediately —
  // a reload must not resurrect the message.
  const [linkError, setLinkError] = useState('')

  const oauthError = searchParams.get('oauthError')
  // The callback deliberately did NOT write the identity: it parked it behind a
  // one-shot code, because only this client — signed in, and holding the flow
  // secret it stored when the link started — may prove the link was its own.
  useEffect(() => {
    const code = new URLSearchParams(hash.replace(/^#/, '')).get('linkHandoff')
    if (!code || completedCode.current === code) {
      return
    }
    completedCode.current = code
    setLinkError('')
    const flow = takeOAuthFlow()
    if (window.location.hash) {
      window.history.replaceState(null, '', window.location.pathname)
    }
    if (!flow) {
      setLinkError(t('auth.oauth.errors.invalid_state'))
      return
    }
    complete.mutate(
      { code, flow },
      {
        onSuccess: ({ provider }) => {
          // The providers query can still be pending here (both fire on mount), so
          // read the cache directly at toast time instead of the possibly-stale
          // `providers.data` this closure captured over.
          const name = providerDisplayName(provider, queryClient.getQueryData<ProviderDto[]>(PROVIDERS_QUERY_KEY) ?? providers.data, t)
          if (provider === 'oidc' && name === t('auth.oauth.provider_name.oidc')) {
            void providers.refetch().then((r) => {
              toast.success(t('user.page.settings.profile.linked_accounts.linked_toast', { provider: providerDisplayName(provider, r.data, t) }))
            })
            return
          }
          toast.success(t('user.page.settings.profile.linked_accounts.linked_toast', { provider: name }))
        },
        onError: (err: unknown) => setLinkError(apiErrorMessage(err)),
      },
    )
  }, [complete, hash, queryClient, t])

  // The desktop window completes a link at the app root, possibly behind App lock, and hands
  // a refusal here in the navigation state; dropped from history so a reload doesn't repeat it.
  const desktopLinkError = (state as { desktopLinkError?: string } | null)?.desktopLinkError
  useEffect(() => {
    if (!desktopLinkError) {
      return
    }
    setLinkError(desktopLinkError)
    void navigate(pathname, { replace: true, state: null })
  }, [desktopLinkError, navigate, pathname])

  useEffect(() => {
    if (!oauthError) {
      return
    }
    setLinkError(t(`auth.oauth.errors.${oauthError}`, { defaultValue: t('auth.oauth.errors.provider_error') }))
    setSearchParams({}, { replace: true })
  }, [oauthError, setSearchParams, t])

  const hasPassword = user.data?.hasPassword ?? true
  // With password sign-in off a stored password is no way back in.
  const passwordLogin = usePasswordLoginAvailable()
  const lastIdentityLocked = (!hasPassword || !passwordLogin) && (identities.data?.length ?? 0) <= 1
  const linkedIds = new Set(identities.data?.map((i) => i.provider))
  // A custom backend on a different origin than this page can never complete
  // the link callback (it returns to the backend's origin), so the "add a
  // provider" list must not offer a dead end; the linked list and unlink stay,
  // since neither needs a return trip.
  // In the desktop window a start fails without a response when the shell will not open the browser.
  const shownError = linkError || (start.isError && inDesktopShell() ? t(desktopStartErrorKey(start.error)) : '')
  const unlinked = oauthFlowCanReturnHere() ? (providers.data ?? []).filter((p) => !linkedIds.has(p.id)) : []

  return (
    <SettingsShell
      title={t('user.page.settings.profile.linked_accounts.header')}
      backTo={RouterPage.SETTINGS_PROFILE}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE },
      ]}
    >
      <InfoBox>{t('user.page.settings.profile.linked_accounts.description')}</InfoBox>
      {shownError ? (
        <Alert variant="destructive" className="mb-2">
          <AlertDescription>{shownError}</AlertDescription>
        </Alert>
      ) : null}
      {offline ? <OfflineUnavailable /> : null}
      {identities.data?.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t('user.page.settings.profile.linked_accounts.empty')}</p>
      ) : null}
      <ul className="flex flex-col gap-2">
        {identities.data?.map((i) => (
          <li key={i.provider} className="flex items-center gap-3 rounded-md bg-econumo-card px-3 py-2.5">
            <ProviderMark id={i.provider} />
            <div className="min-w-0 flex-1">
              <div className="truncate text-sm">{i.email}</div>
              <div className="text-xs text-muted-foreground">
                {t('user.page.settings.profile.linked_accounts.linked_on')} {parseUtcDateTime(i.createdAt).toLocaleDateString(i18n.language)}
              </div>
            </div>
            <Button
              type="button"
              variant="secondary"
              size="sm"
              disabled={lastIdentityLocked || !online}
              aria-describedby={lastIdentityLocked ? 'linked-accounts-last-identity-hint' : undefined}
              onClick={() => setConfirm(i.provider)}
            >
              {t('user.page.settings.profile.linked_accounts.unlink')}
            </Button>
          </li>
        ))}
      </ul>
      {lastIdentityLocked && (identities.data?.length ?? 0) > 0 ? (
        <p id="linked-accounts-last-identity-hint" className="mt-2 text-xs text-muted-foreground">
          {passwordLogin
            ? t('user.page.settings.profile.linked_accounts.last_identity_hint')
            : t('user.page.settings.profile.linked_accounts.last_sign_in_method_hint')}
        </p>
      ) : null}
      {unlinked.length > 0 ? (
        <ul className="mt-4 flex flex-col gap-2">
          {unlinked.map((p) => (
            <li key={p.id} className="flex items-center gap-3 rounded-md px-3 py-2.5">
              <ProviderMark id={p.id} />
              <div className="flex-1 text-sm">{p.name}</div>
              <Button type="button" size="sm" disabled={start.isPending || !online} onClick={() => start.mutate({ provider: p.id, intent: 'link' })}>
                {t('user.page.settings.profile.linked_accounts.link')}
              </Button>
            </li>
          ))}
        </ul>
      ) : null}
      <ConfirmDialog
        open={confirm !== null}
        onClose={() => setConfirm(null)}
        onConfirm={() => {
          if (confirm) {
            unlink.mutate(confirm)
          }
          setConfirm(null)
        }}
        question={t('user.page.settings.profile.linked_accounts.confirm_unlink')}
        confirmLabel={t('user.page.settings.profile.linked_accounts.unlink')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />
    </SettingsShell>
  )
}
