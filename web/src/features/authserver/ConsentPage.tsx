import { useEffect, useMemo, type ReactNode } from 'react'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { Link, useLocation, useSearchParams } from 'react-router'
import { authorizationRequestFromSearch } from '@/api/authserver'
import type { AuthorizationRequestResultDto } from '@/api/dto/authserver'
import { CoinLoader } from '@/components/CoinLoader'
import { OfflineNotice } from '@/components/OfflineNotice'
import { OfflineUnavailable } from '@/components/OfflineUnavailable'
import { useUnavailableOffline } from '@/lib/offlineQuery'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { apiErrorMessage } from '@/lib/apiError'
import { useOnline } from '@/hooks/useOnline'
import { RouterPage } from '@/app/router-pages'
import { useUserData } from '@/features/user/queries'
import { AuthFrame } from '@/app/layouts/AuthFrame'
import { clearPostLoginRedirect, rememberPostLoginRedirect } from './postLoginRedirect'
import {
  InvalidRedirectError,
  isSafeRedirectUrl,
  useApproveAuthorization,
  useAuthorizationRequest,
  useDeclineAuthorization,
} from './queries'
import { useInteractionArmed } from './useInteractionArmed'

function Shell({ children }: { children: ReactNode }) {
  return (
    <AuthFrame>
      <div className="flex flex-col gap-5">{children}</div>
    </AuthFrame>
  )
}

// Same weights as the sign-in form: the brand yellow for the action, gray for
// the way out, both full width and tall enough to hit on a phone.
const primaryButton = 'h-11 w-full bg-econumo-yellow text-econumo-yellow-text hover:bg-econumo-yellow/85'
const secondaryButton = 'h-11 w-full'

function AllowButton({ disabled, onClick, children }: { disabled: boolean; onClick: () => void; children: ReactNode }) {
  const armed = useInteractionArmed()
  return (
    <Button className={primaryButton} disabled={disabled || !armed} onClick={onClick}>
      {children}
    </Button>
  )
}

function returnLabel(t: (key: string, opts?: Record<string, string>) => string, r: AuthorizationRequestResultDto) {
  return r.isLoopback ? t('authserver.consent.returnToApp') : t('authserver.consent.returnToHost', { host: r.redirectHost })
}

export function ConsentPage() {
  const { t } = useTranslation()
  const location = useLocation()
  const [search] = useSearchParams()
  const req = useMemo(() => authorizationRequestFromSearch(search), [search])
  const request = useAuthorizationRequest(req)
  const approve = useApproveAuthorization()
  const decline = useDeclineAuthorization()
  const online = useOnline()
  const { data: user } = useUserData()
  const unavailable = useUnavailableOffline(request)

  const errorStatus = isAxiosError(request.error) ? request.error.response?.status : undefined
  // A 401 means the stored session is stale: the api client is already sending the user to
  // /login, and the remembered URL is what brings them back here afterwards.
  const unusable = !!request.data?.errorRedirectUrl || (request.isError && errorStatus !== 401)

  // Remembered on mount so even a request that dies on a stale session survives the sign-in;
  // dropped once the request is known to be dead, so a later sign-in does not land on it.
  useEffect(() => {
    if (unusable) {
      clearPostLoginRedirect()
    } else {
      rememberPostLoginRedirect(location.pathname + location.search)
    }
  }, [unusable, location.pathname, location.search])

  if (unavailable) {
    return (
      <Shell>
        <OfflineUnavailable />
      </Shell>
    )
  }

  if (request.isPending) {
    return (
      <Shell>
        <div className="flex justify-center py-6">
          <CoinLoader />
        </div>
      </Shell>
    )
  }

  if (request.isError) {
    return (
      <Shell>
        <h1 className="text-lg font-semibold">{t('authserver.consent.invalidTitle')}</h1>
        <p className="text-sm text-muted-foreground">{apiErrorMessage(request.error)}</p>
      </Shell>
    )
  }

  const result = request.data

  // The server's error redirect is attacker-controlled (any client may register any https
  // redirect), so it is only ever followed on an explicit click, never on render.
  const badDecision = approve.error instanceof InvalidRedirectError || decline.error instanceof InvalidRedirectError
  if (result.errorRedirectUrl || badDecision) {
    const target = result.errorRedirectUrl
    return (
      <Shell>
        <h1 className="text-lg font-semibold">{t('authserver.consent.invalidTitle')}</h1>
        <p className="text-sm text-muted-foreground">{t('authserver.consent.invalidBody')}</p>
        {target && isSafeRedirectUrl(target) && (
          <Button className={primaryButton} onClick={() => window.location.assign(target)}>
            {returnLabel(t, result)}
          </Button>
        )}
      </Shell>
    )
  }

  const readonly = isAxiosError(approve.error) && approve.error.response?.status === 402
  if (readonly) {
    return (
      <Shell>
        <h1 className="text-lg font-semibold">{result.clientName}</h1>
        <p className="text-sm text-muted-foreground">{t('authserver.consent.readonly')}</p>
        {decline.error && <p className="text-sm text-destructive">{apiErrorMessage(decline.error)}</p>}
        <Button className={primaryButton} disabled={decline.isPending || !online} onClick={() => decline.mutate(req)}>
          {t('authserver.consent.returnToApp')}
        </Button>
      </Shell>
    )
  }

  const readScope = result.scope === 'read'
  const busy = approve.isPending || approve.isSuccess || decline.isPending || decline.isSuccess || !online
  const failure = approve.error ?? decline.error

  return (
    <Shell>
      <OfflineNotice />
      <div className="flex flex-col gap-1">
        <h1 className="text-sm text-muted-foreground">{t('authserver.consent.title')}</h1>
        <div className="flex flex-wrap items-center gap-2">
          <p className="min-w-0 text-xl font-bold [overflow-wrap:anywhere]">{result.clientName}</p>
          {result.isGlobal && <Badge variant="secondary">{t('authserver.consent.official')}</Badge>}
        </div>
        <p>{t(readScope ? 'authserver.consent.wantsRead' : 'authserver.consent.wantsAccess')}</p>
      </div>
      <div className="flex flex-col gap-2 text-sm text-muted-foreground">
        <p>{t(readScope ? 'authserver.consent.readAccess' : 'authserver.consent.fullAccess')}</p>
        {!result.isGlobal && (
          <p className="text-xs text-muted-foreground">
            {result.isLoopback ? t('authserver.consent.unverifiedLoopback') : t('authserver.consent.unverified')}
          </p>
        )}
        <p>
          {result.isLoopback
            ? t('authserver.consent.loopback')
            : t('authserver.consent.redirect', { host: result.redirectHost })}
        </p>
      </div>
      {failure && <p className="text-sm text-destructive">{apiErrorMessage(failure)}</p>}
      <div className="flex flex-col gap-3">
        <AllowButton disabled={busy} onClick={() => approve.mutate(req)}>
          {t('authserver.consent.allow')}
        </AllowButton>
        <Button variant="secondary" className={secondaryButton} disabled={busy} onClick={() => decline.mutate(req)}>
          {t('authserver.consent.deny')}
        </Button>
      </div>
      {user && (
        <div className="flex flex-col gap-1 text-sm text-muted-foreground">
          <p className="break-words">{t('authserver.consent.signedInAs', { email: user.email })}</p>
          <Link to={RouterPage.LOGOUT} className="w-fit underline hover:text-foreground">
            {t('authserver.consent.switchAccount')}
          </Link>
        </div>
      )}
    </Shell>
  )
}
