import { useEffect, useId, useMemo, useState, type ReactNode } from 'react'
import { isAxiosError } from 'axios'
import { useTranslation } from 'react-i18next'
import { Link, useLocation, useSearchParams } from 'react-router'
import { authorizationRequestFromSearch } from '@/api/authserver'
import { orderedPermissions } from '@/api/dto/apps'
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
import { permissionText } from '@/features/apps/appFields'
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

// Everything the user decides on: an answer that changes any of it under the
// cursor disarms Allow until it could be read.
function consentIdentity(r: AuthorizationRequestResultDto, language: string): string {
  const app = r.appId ? [r.appId, r.appName, r.appHost, r.appApproval, orderedPermissions(r.appPermissions)] : []
  return JSON.stringify([r.clientName, r.isGlobal, r.isLoopback, r.redirectHost, r.scope, language, ...app])
}

interface AllowButtonProps {
  identity: string
  disabled: boolean
  onClick: () => void
  children: ReactNode
}

function AllowButton({ identity, disabled, onClick, children }: AllowButtonProps) {
  const armed = useInteractionArmed(identity)
  return (
    <Button className={primaryButton} disabled={disabled || !armed} onClick={onClick}>
      {children}
    </Button>
  )
}

function returnLabel(t: (key: string, opts?: Record<string, string>) => string, r: AuthorizationRequestResultDto) {
  return r.isLoopback ? t('authserver.consent.returnToApp') : t('authserver.consent.returnToHost', { host: r.redirectHost })
}

function SignedInAs({ email }: { email: string | undefined }) {
  const { t } = useTranslation()
  if (email === undefined) {
    return null
  }
  return (
    <div className="flex flex-col gap-1 text-sm text-muted-foreground">
      <p className="break-words">{t('authserver.consent.signedInAs', { email })}</p>
      <Link to={RouterPage.LOGOUT} className="w-fit underline hover:text-foreground">
        {t('authserver.consent.switchAccount')}
      </Link>
    </div>
  )
}

// An app installed by address chose its own name, which may be an official app's.
function AppSource({ host }: { host: string | undefined }) {
  const { t } = useTranslation()
  if (!host) {
    return null
  }
  return <p className="text-xs text-muted-foreground [overflow-wrap:anywhere]">{t('apps.approval.from', { host })}</p>
}

function unverifiedKey(forApp: boolean, isLoopback: boolean): string {
  if (forApp) {
    return isLoopback ? 'authserver.consent.unverifiedAssistantLoopback' : 'authserver.consent.unverifiedAssistant'
  }
  return isLoopback ? 'authserver.consent.unverifiedLoopback' : 'authserver.consent.unverified'
}

// What an assistant connected to an app's own MCP server gets: the app, and
// through it what the app may use from Econumo.
function AppAccess({ request }: { request: AuthorizationRequestResultDto }) {
  const { t } = useTranslation()
  const labelId = useId()
  return (
    <>
      <p>{t('authserver.consent.appAccess', { app: request.appName })}</p>
      <p id={labelId}>{t('authserver.consent.appData', { app: request.appName })}</p>
      <ul aria-labelledby={labelId} className="flex list-disc flex-col gap-1 pl-5 text-foreground">
        {orderedPermissions(request.appPermissions).map((permission) => (
          <li key={permission}>{permissionText(t, permission).title}</li>
        ))}
      </ul>
    </>
  )
}

export function ConsentPage() {
  const { t, i18n } = useTranslation()
  const location = useLocation()
  const [search] = useSearchParams()
  const req = useMemo(() => authorizationRequestFromSearch(search), [search])
  const request = useAuthorizationRequest(req)
  const approve = useApproveAuthorization()
  const decline = useDeclineAuthorization()
  const [appChanged, setAppChanged] = useState(false)
  const online = useOnline()
  const { data: user } = useUserData()
  const unavailable = useUnavailableOffline(request)

  const errorStatus = isAxiosError(request.error) ? request.error.response?.status : undefined
  // A 401 means the stored session is stale: the api client is already sending the user to
  // /login, and the remembered URL is what brings them back here afterwards.
  // A refresh that never got an answer says nothing about the request already on screen.
  const lostRefresh = request.isError && !!request.data && (errorStatus === undefined || errorStatus >= 500)
  const unusable = !!request.data?.errorRedirectUrl || (request.isError && !lostRefresh && errorStatus !== 401)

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

  if (!request.data || (request.isError && !lostRefresh)) {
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

  // An older server's answer has none of the app fields.
  const forApp = !!result.appId
  if (forApp && !result.appReady) {
    return (
      <Shell>
        <div className="flex flex-col gap-1">
          <h1 className="text-lg font-semibold [overflow-wrap:anywhere]">{t('authserver.consent.titleApp', { app: result.appName })}</h1>
          <AppSource host={result.appHost} />
        </div>
        <p className="text-sm text-muted-foreground">{t('authserver.consent.appNotReady', { app: result.appName })}</p>
        <Button asChild className={primaryButton}>
          <Link to={RouterPage.APP(result.appId)}>
            <span className="truncate">{t('authserver.consent.openApp', { app: result.appName })}</span>
          </Link>
        </Button>
        <SignedInAs email={user?.email} />
      </Shell>
    )
  }

  const refreshAfterRefusal = async () => {
    const { data, isSuccess } = await request.refetch()
    if (isSuccess && data.appReady) {
      approve.reset()
      setAppChanged(true)
    }
  }
  const allow = () => {
    setAppChanged(false)
    approve.mutate({ ...req, appApproval: result.appApproval }, {
      onError: (error) => {
        // The app or its approval may have changed since the page was shown.
        if (forApp && isAxiosError(error) && error.response?.status === 400) {
          void refreshAfterRefusal()
        }
      },
    })
  }

  const readScope = result.scope === 'read'
  const busy = approve.isPending || approve.isSuccess || decline.isPending || decline.isSuccess || !online
  const failure = approve.error ?? decline.error
  const unverified = !result.isGlobal && (
    <p className="text-xs text-muted-foreground">{t(unverifiedKey(forApp, result.isLoopback))}</p>
  )

  return (
    <Shell>
      <OfflineNotice />
      <div className="flex flex-col gap-1">
        <div className={result.appHost ? 'mb-3' : undefined}>
          <h1 className="text-sm text-muted-foreground [overflow-wrap:anywhere]">
            {forApp ? t('authserver.consent.titleApp', { app: result.appName }) : t('authserver.consent.title')}
          </h1>
          <AppSource host={result.appHost} />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <p className="min-w-0 text-xl font-bold [overflow-wrap:anywhere]">{result.clientName}</p>
          {result.isGlobal && <Badge variant="secondary">{t('authserver.consent.official')}</Badge>}
        </div>
        <p className="[overflow-wrap:anywhere]">
          {forApp
            ? t('authserver.consent.wantsApp', { app: result.appName })
            : t(readScope ? 'authserver.consent.wantsRead' : 'authserver.consent.wantsAccess')}
        </p>
        {forApp && unverified}
      </div>
      <div className="flex flex-col gap-2 text-sm text-muted-foreground">
        {forApp
          ? <AppAccess request={result} />
          : <p>{t(readScope ? 'authserver.consent.readAccess' : 'authserver.consent.fullAccess')}</p>}
        {!forApp && unverified}
        <p>
          {result.isLoopback
            ? t('authserver.consent.loopback')
            : t('authserver.consent.redirect', { host: result.redirectHost })}
        </p>
      </div>
      {appChanged && (
        <p role="status" className="rounded-md bg-amber-500/15 px-3 py-2 text-sm text-amber-700 [overflow-wrap:anywhere] dark:text-amber-300">
          {t('authserver.consent.appChanged', { app: result.appName })}
        </p>
      )}
      {failure && <p className="text-sm text-destructive">{apiErrorMessage(failure)}</p>}
      <div className="flex flex-col gap-3">
        <AllowButton identity={consentIdentity(result, i18n.language)} disabled={busy || request.isFetching} onClick={allow}>
          {t('authserver.consent.allow')}
        </AllowButton>
        <Button variant="secondary" className={secondaryButton} disabled={busy} onClick={() => decline.mutate(req)}>
          {t('authserver.consent.deny')}
        </Button>
      </div>
      <SignedInAs email={user?.email} />
    </Shell>
  )
}
