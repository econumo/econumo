import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Loader2 } from 'lucide-react'
import { isAxiosError } from 'axios'
import { Link } from 'react-router'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { LoadingDialog } from '@/components/LoadingDialog'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage, apiFieldErrors } from '@/lib/apiError'
import { downloadBlob, localDateStamp } from '@/lib/download'
import { METRICS, trackEvent } from '@/lib/metrics'
import { appsAvailable, isDesktop } from '@/lib/config'
import { pluralPick } from '@/lib/plural'
import { isNotEmpty, isValidRecoveryCode } from '@/lib/validation'
import {
  DELETION_CLEANUP_KEY, clearDeletionCleanupOwed, deletionConfirmPending, expireSession, finishDeletionCleanup,
  markDeletionCleanupOwed, readDeletionCleanup, replaceDeletionCleanupIf, setDeletionConfirmInFlight, signOutDevicePush,
  stampDeletionCleanup,
} from '@/api/client'
import { getAccountListWithin } from '@/api/account'
import { exportTransactionList } from '@/api/transaction'
import type { Id } from '@/api/types'
import { RouterPage } from '@/app/router-pages'
import i18n from '@/app/i18n'
import { signOutLocally } from '@/features/auth/localSignOut'
import { beginDeletionPending, removeAllStopKeys } from '@/features/apps/appKeys'
import { retireSession } from '@/lib/retiredSession'
import { getToken } from '@/lib/storage'
import { usePasswordLoginAvailable } from '@/features/auth/oauthQueries'
import { useConnections } from '@/features/connections/queries'
import { useStoredQueueSettled, useWaitingCount } from '@/features/pendingWrites/hooks'
import { useConfirmUserDeletion, useRequestUserDeletion, useScheduleUserDeletion, useUserData } from '@/features/user/queries'
import { InactivityDialog } from './InactivityDialog'
import { SettingsShell } from './SettingsShell'

type ExportState = 'idle' | 'running' | 'done' | 'failed' | 'none'

// generous: a large export is slow, but a stalled one must end as failed
// rather than keep the final button disabled
const EXPORT_TIMEOUT_MS = 5 * 60_000
// The export's account list is its own request, outside the app's retry policy
// (which retries an unreachable backend forever): any failure must end as a
// failed export the user can try again, never as a download that runs for good.
const ACCOUNT_LIST_TIMEOUT_MS = 30_000
// A hung schedule request would keep the in-flight marker set, muting every other 401.
const SCHEDULE_TIMEOUT_MS = 60_000
// An immediate final request runs the whole wipe, and an aborted one rolls it back.
const IMMEDIATE_SCHEDULE_TIMEOUT_MS = 5 * 60_000
// A check that never answers would keep Continue disabled; repeating it is safe.
const CONFIRM_TIMEOUT_MS = 30_000
// The in-flight stamp is a heartbeat: it stays live only while refreshed.
const IN_FLIGHT_HEARTBEAT_MS = 2_000

// Only the app's own 500 proves the server answered after its transaction
// rolled back: httpx's exception envelope is {success:false, message, code:0}
// (exceptionType only on the panic path) and, unlike every handled error, has
// no errors key. A proxy's 5xx or another body proves nothing.
function isAppServerError(err: unknown): boolean {
  if (!isAxiosError(err) || err.response?.status !== 500) {
    return false
  }
  const body: unknown = err.response.data
  if (typeof body !== 'object' || body === null || Array.isArray(body)) {
    return false
  }
  const envelope = body as { success?: unknown; code?: unknown }
  return envelope.success === false && envelope.code === 0 && !('errors' in body)
}

function clearCleanupFlag(): void {
  try {
    localStorage.removeItem(DELETION_CLEANUP_KEY)
  } catch {
    // nothing stored
  }
}

// a blank accountId means every accessible account to the server, so only owned ids go out
function ownedAccountIds(accounts: { id: Id; owner: { id: Id } }[] | undefined, userId: Id | undefined): Id[] {
  return (accounts ?? []).filter((a) => a.owner.id === userId).map((a) => a.id)
}

export function DeleteDataPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const { data: user } = useUserData()
  const passwordLogin = usePasswordLoginAvailable()
  // no email, no connections page and nothing waits: the final tap deletes at once
  const desktop = isDesktop()
  const askPassword = user?.hasPassword !== false && passwordLogin
  // 0 means nothing until the stored queue is in memory; a store that gave up
  // counts as settled so the final button cannot stay disabled for good
  const queueSettled = useStoredQueueSettled()
  const waiting = useWaitingCount()
  const requestDeletion = useRequestUserDeletion()
  const confirmDeletion = useConfirmUserDeletion()
  const scheduleDeletion = useScheduleUserDeletion()
  // Requesting the deletion keeps every connection until the wipe; while the list
  // is loading or failed, nothing is said.
  const hasConnections = (useConnections({ enabled: !desktop }).data?.length ?? 0) > 0 && !desktop
  // a period the server offers no choices for is not one it deletes by
  const showInactivity = !!user && user.inactivityMonths > 0 && (user.inactivityChoices?.length ?? 0) > 0

  const [phase, setPhase] = useState<'request' | 'code' | 'finish'>('request')
  const [password, setPassword] = useState('')
  const [passwordError, setPasswordError] = useState<string | undefined>()
  const [requestError, setRequestError] = useState('')
  const [code, setCode] = useState('')
  // the final request presents the code again
  const [confirmedCode, setConfirmedCode] = useState('')
  const [codeError, setCodeError] = useState<string | null>(null)
  const [codeRequestError, setCodeRequestError] = useState('')
  const [scheduleError, setScheduleError] = useState('')
  const [scheduling, setScheduling] = useState(false)
  const [exportState, setExportState] = useState<ExportState>('idle')
  // latched: a later failed download must not lock out someone who already has the file
  const [finishUnlocked, setFinishUnlocked] = useState(false)
  const [inactivityOpen, setInactivityOpen] = useState(false)
  const heartbeat = useRef<ReturnType<typeof setInterval> | null>(null)
  const codeInput = useRef<HTMLInputElement>(null)
  const downloadButton = useRef<HTMLButtonElement>(null)
  // The server answered the request with a code: the final request deletes at
  // once, whatever this page's own config says.
  const [immediateAnswer, setImmediateAnswer] = useState(false)
  const immediate = immediateAnswer || desktop

  const stopHeartbeat = useCallback(() => {
    if (heartbeat.current !== null) {
      clearInterval(heartbeat.current)
      heartbeat.current = null
    }
  }, [])

  const markInFlight = () => {
    stopHeartbeat()
    setDeletionConfirmInFlight(true)
    heartbeat.current = setInterval(() => setDeletionConfirmInFlight(true), IN_FLIGHT_HEARTBEAT_MS)
  }

  const clearInFlight = () => {
    stopHeartbeat()
    setDeletionConfirmInFlight(false)
  }

  // An unmounted page stops beating; the schedule request still settles and removes the stamp.
  useEffect(() => stopHeartbeat, [stopHeartbeat])

  const userId = user?.id
  // the CSV must hold every change, so it waits for the queue to be known and empty;
  // a download started while the deletion is being scheduled would be cut off by the sign-out
  const exportReady = queueSettled && waiting === 0 && !!userId && online && exportState !== 'running' && !scheduling

  const download = useCallback(async (ids: Id[]) => {
    if (ids.length === 0) {
      setExportState('none')
      setFinishUnlocked(true)
      return
    }
    setExportState('running')
    try {
      const blob = await exportTransactionList(ids, { timeout: EXPORT_TIMEOUT_MS })
      downloadBlob(blob, `transactions-${localDateStamp()}.csv`)
      trackEvent(METRICS.TRANSACTION_EXPORT)
      setExportState('done')
      setFinishUnlocked(true)
    } catch {
      setExportState('failed')
    }
  }, [])

  // The account list is fetched fresh: a cached one can miss an account made
  // on another device, so a failed fetch is a failed export, never a silent
  // fallback to the cache. It is read straight from the API, so the shared
  // accounts query is untouched.
  const runExport = useCallback(async () => {
    setExportState('running')
    let fresh: Awaited<ReturnType<typeof getAccountListWithin>>
    try {
      fresh = await getAccountListWithin(ACCOUNT_LIST_TIMEOUT_MS)
    } catch {
      setExportState('failed')
      return
    }
    await download(ownedAccountIds(fresh, userId))
  }, [download, userId])

  const submitRequest = () => {
    setRequestError('')
    if (askPassword && !isNotEmpty(password)) {
      setPasswordError(t('user.form.password.validation.required_field'))
      return
    }
    setPasswordError(undefined)
    requestDeletion.mutate(
      { password: askPassword ? password : '' },
      {
        onSuccess: (result) => {
          // nothing later needs it, and a restart must ask for it afresh
          setPassword('')
          setPasswordError(undefined)
          // the desktop app sends no email: the answer is the confirmed code
          if (result.code) {
            setImmediateAnswer(true)
            setConfirmedCode(result.code)
            setPhase('finish')
            return
          }
          setPhase('code')
        },
        onError: (err) => {
          const fieldError = apiFieldErrors(err, 'password')?.[0]
          setPasswordError(fieldError)
          setRequestError(fieldError ? '' : apiErrorMessage(err))
        },
      },
    )
  }

  const submitCode = () => {
    setCodeRequestError('')
    const trimmed = code.trim()
    if (!isNotEmpty(trimmed)) {
      setCodeError(t('user.form.code.validation.required_field'))
      return
    }
    if (!isValidRecoveryCode(trimmed)) {
      setCodeError(t('user.form.code.validation.invalid_code'))
      return
    }
    setCodeError(null)
    confirmDeletion.mutate(
      { code: trimmed, timeout: CONFIRM_TIMEOUT_MS },
      {
        onSuccess: () => {
          setConfirmedCode(trimmed)
          setPhase('finish')
        },
        onError: (err) => setCodeRequestError(apiErrorMessage(err)),
      },
    )
  }

  // A refused schedule (no confirmed code, or its 15 minutes passed) needs a new
  // code, so the later steps start over from the first one.
  const restartAfterRefusal = (message: string) => {
    setCode('')
    setConfirmedCode('')
    setCodeError(null)
    setCodeRequestError('')
    setScheduleError('')
    setExportState('idle')
    setFinishUnlocked(false)
    setRequestError(message)
    setPhase('request')
  }

  const skipExport = () => {
    setFinishUnlocked(true)
    trackEvent(METRICS.USER_DELETE_DATA_SKIP_EXPORT)
  }

  const submitSchedule = async () => {
    setScheduleError('')
    setScheduling(true)
    // Read from storage before this attempt writes it: a flag left by an earlier
    // attempt that got no response survives a reload, and means that attempt's
    // mark may have committed.
    const earlierAttemptPending = deletionConfirmPending()
    const earlierFlag = earlierAttemptPending ? readDeletionCleanup() : null
    // Set before sending: if this tab dies between the server's commit and the
    // response, the next 401 still clears what this browser holds.
    const ownStamp = stampDeletionCleanup()
    // The flag speaks for the deleted session only: left for a session signed in meanwhile, its
    // next ordinary 401 would sign that other user out as deleted.
    const dropOwnFlag = () => {
      if (ownStamp !== null) {
        replaceDeletionCleanupIf(ownStamp, null)
      }
    }
    markInFlight()
    // The answer acts only on the session that sent the request: a sign-in
    // meanwhile (another tab) is not the one being deleted.
    const sessionToken = getToken()
    const stillThisSession = () => sessionToken !== null && getToken() === sessionToken
    // No app keeps or saves data for a session whose deletion may commit any moment.
    removeAllStopKeys()
    const endPending = sessionToken !== null ? beginDeletionPending(sessionToken) : () => {}
    let scheduled = false
    try {
      await scheduleDeletion.mutateAsync({ code: confirmedCode, timeout: immediate ? IMMEDIATE_SCHEDULE_TIMEOUT_MS : SCHEDULE_TIMEOUT_MS })
      scheduled = true
    } catch (err) {
      if (isAxiosError(err) && err.response?.status === 401) {
        if (!stillThisSession()) {
          dropOwnFlag()
          setScheduling(false)
          return
        }
        if (earlierAttemptPending) {
          finishDeletionCleanup()
          return
        }
        // the session was revoked before this attempt reached the server: no mark was made
        clearCleanupFlag()
        expireSession()
        return
      }
      // Only a definite refusal of a first attempt clears the flag: without a
      // response, or with a 5xx (a proxy's 502/504 can arrive after the commit),
      // the mark may exist. After an attempt that got no response, a refusal
      // can be that attempt's own consumed request, so the flag goes back to
      // that attempt's time (its window ends 10 minutes after it) and the next
      // 401 within it finishes the clean-up.
      const status = isAxiosError(err) ? err.response?.status : undefined
      setScheduling(false)
      // An immediate deletion is one transaction, so the app's own 500 means it
      // rolled back: nothing happened, as with a refusal, but the confirmed
      // code is still usable, so the step stays.
      if (immediate && isAppServerError(err)) {
        if (ownStamp !== null) {
          replaceDeletionCleanupIf(ownStamp, earlierFlag)
        }
        setScheduleError(apiErrorMessage(err))
        return
      }
      if (status !== undefined && status >= 400 && status < 500) {
        // another tab may have removed or replaced this tap's stamp meanwhile
        if (ownStamp !== null) {
          replaceDeletionCleanupIf(ownStamp, earlierFlag)
        }
        // a limit refused the tap before the confirmation was read: it is still usable
        if (status === 429) {
          setScheduleError(apiErrorMessage(err))
          return
        }
        // the code expired or does not match (a 400): an immediate flow never showed one
        restartAfterRefusal(immediate && status === 400 ? t('user.delete_data.desktop_expired') : apiErrorMessage(err))
        return
      }
      setScheduleError(apiErrorMessage(err))
      return
    } finally {
      endPending(scheduled)
      // on success the marker stays until this page's own clean-up is done,
      // so a sibling 401 cannot start a second one meanwhile
      if (!scheduled) {
        clearInFlight()
      }
    }
    if (!stillThisSession()) {
      dropOwnFlag()
      clearInFlight()
      // this tab still holds the deleted user's lists in memory; the new session starts afresh
      window.location.assign('/')
      return
    }
    // the server has revoked every session: a closed tab must not leave the data
    // behind, so the next start finishes a sign-out cut short here. This
    // device's push pass runs beside the sign-out, for the user read before it,
    // and is bounded, so it holds the markers and the redirect at most a second.
    const retired = retireSession()
    const push = signOutDevicePush(markDeletionCleanupOwed(retired?.userId ?? null))
    try {
      await signOutLocally({ retired })
      await push
    } catch {
      // the owed clean-up and the flag stay; the page stays as it is
      return
    } finally {
      clearInFlight()
    }
    clearDeletionCleanupOwed()
    clearCleanupFlag()
    window.location.assign(immediate ? '/login?reason=data-deleted' : '/login?reason=deletion-scheduled')
  }

  return (
    <SettingsShell
      title={t('user.delete_data.header')}
      backTo={RouterPage.SETTINGS_PROFILE}
      crumbs={[
        { label: t('settings.page.header_desktop'), to: RouterPage.SETTINGS },
        { label: t('user.page.settings.profile.menu_item'), to: RouterPage.SETTINGS_PROFILE },
      ]}
    >
      {phase === 'request' ? (
        <form
          key="request"
          className="flex max-w-md flex-col gap-4 py-2"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            submitRequest()
          }}
        >
          {user && showInactivity ? (
            <button
              type="button"
              className="flex items-center justify-between gap-2 rounded-lg bg-econumo-card px-4 py-3.5 text-left text-sm hover:bg-econumo-hover"
              onClick={() => setInactivityOpen(true)}
            >
              {t('user.inactivity.header')}
              <span className="flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
                {pluralPick(t('user.inactivity.months'), user.inactivityMonths, i18n.language)}
                <ChevronRight className="size-4" />
              </span>
            </button>
          ) : null}
          <div className="flex flex-col gap-3 rounded-lg border border-destructive/30 bg-destructive/5 px-4 py-3 text-sm">
            <h2 className="font-medium">{t('user.delete_data.explain.title')}</h2>
            <p>{t('user.delete_data.explain.what')}</p>
            <p>{t('user.delete_data.explain.shared_access')}</p>
            <p>{t('user.delete_data.explain.shared_kept')}</p>
            {appsAvailable() ? <p>{t('user.delete_data.explain.apps')}</p> : null}
            {hasConnections ? (
              <p>
                {t('user.delete_data.sharing.information')}{' '}
                <Link
                  to={RouterPage.SETTINGS_CONNECTIONS}
                  className="text-econumo-link underline underline-offset-2"
                  onClick={() => trackEvent(METRICS.USER_DELETE_DATA_OPEN_SHARING)}
                >
                  {t('user.delete_data.sharing.action', { page: t('connections.pages.settings.menu_item') })}
                </Link>
              </p>
            ) : null}
          </div>
          {askPassword ? (
            <div className="flex flex-col gap-2">
              <Label htmlFor="dd-password">{t('user.delete_data.form.password.label')}</Label>
              <Input
                id="dd-password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                aria-invalid={passwordError ? true : undefined}
                aria-describedby={passwordError ? 'dd-password-error' : undefined}
              />
              {passwordError ? <p id="dd-password-error" role="alert" className="text-sm text-destructive">{passwordError}</p> : null}
            </div>
          ) : null}
          {requestError ? <p role="alert" className="text-sm text-destructive">{requestError}</p> : null}
          <Button type="submit" className="h-10 w-full font-normal lg:w-auto lg:min-w-44 lg:self-start" disabled={requestDeletion.isPending || !online}>
            {/* once an answer carried a code, a restart continues the same way */}
            {immediate ? t('user.delete_data.code.action') : t('user.delete_data.form.submit.label')}
          </Button>
        </form>
      ) : phase === 'code' ? (
        <form
          key="code"
          className="flex max-w-md flex-col gap-4 py-2"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            submitCode()
          }}
        >
          <h2 className="text-sm font-medium">{t('user.delete_data.code.header')}</h2>
          <p className="text-sm text-muted-foreground">{t('user.delete_data.confirm.information')}</p>
          <div className="flex flex-col gap-2">
            <Label htmlFor="dd-code">{t('user.form.code.placeholder')}</Label>
            <Input
              id="dd-code"
              ref={codeInput}
              autoFocus
              inputMode="numeric"
              autoComplete="one-time-code"
              maxLength={6}
              value={code}
              onChange={(e) => setCode(e.target.value)}
              aria-invalid={codeError ? true : undefined}
              aria-describedby={codeError ? 'dd-code-error' : undefined}
            />
            {codeError ? <p id="dd-code-error" role="alert" className="text-sm text-destructive">{codeError}</p> : null}
          </div>
          {codeRequestError ? <p role="alert" className="text-sm text-destructive">{codeRequestError}</p> : null}
          <Button type="submit" className="h-10 w-full font-normal lg:w-auto lg:min-w-44 lg:self-start" disabled={confirmDeletion.isPending || !online}>
            {t('user.delete_data.code.action')}
          </Button>
        </form>
      ) : (
        <form
          key="finish"
          className="flex max-w-md flex-col gap-4 py-2"
          noValidate
          onSubmit={(e) => {
            e.preventDefault()
            void submitSchedule()
          }}
        >
          <h2 className="text-sm font-medium">{t('user.delete_data.confirm.header')}</h2>
          <div className="flex flex-col gap-3 rounded-lg bg-econumo-card px-4 py-3 text-sm">
            <h3 className="font-medium">{t('user.delete_data.confirm.export.title')}</h3>
            <p className="text-muted-foreground">
              {immediate ? t('user.delete_data.confirm.export.desktop_information') : t('user.delete_data.confirm.export.information')}
            </p>
            <Button
              type="button"
              variant="outline"
              className="h-10 w-full font-normal lg:w-auto lg:min-w-44 lg:self-start"
              ref={downloadButton}
              disabled={!exportReady}
              aria-busy={exportState === 'running' ? true : undefined}
              onClick={() => void runExport()}
            >
              {exportState === 'running' ? <Loader2 aria-hidden className="size-4 animate-spin" /> : null}
              {t('user.delete_data.confirm.export.action')}
            </Button>
            {exportState === 'done' ? (
              <p className="text-muted-foreground">
                {/* the desktop shell saves in the background and cannot report back */}
                {desktop ? t('user.delete_data.confirm.export.desktop_done') : t('user.delete_data.confirm.export.done')}
              </p>
            ) : null}
            {exportState === 'none' ? <p className="text-muted-foreground">{t('user.delete_data.confirm.export.none')}</p> : null}
            {exportState === 'failed' ? <p className="text-destructive">{t('user.delete_data.confirm.export.failed')}</p> : null}
            {exportState === 'failed' && !finishUnlocked ? (
              <Button
                type="button"
                variant="link"
                className="h-auto self-start p-0 font-normal"
                onClick={skipExport}
              >
                {t('user.delete_data.confirm.export.skip')}
              </Button>
            ) : null}
          </div>
          {waiting > 0 ? <p className="text-sm text-destructive">{t('user.delete_data.confirm.pending_writes')}</p> : null}
          {scheduleError ? <p role="alert" className="text-sm text-destructive">{scheduleError}</p> : null}
          <p className="text-sm text-muted-foreground">
            {immediate ? t('user.delete_data.confirm.desktop_information') : t('user.delete_data.explain.cancel')}
          </p>
          <Button
            type="submit"
            variant="destructive"
            className="h-10 w-full font-normal lg:w-auto lg:min-w-44 lg:self-start"
            // a running download would be cut off by the sign-out
            disabled={!finishUnlocked || scheduling || !online || !queueSettled || waiting > 0 || exportState === 'running'}
          >
            {immediate ? t('user.delete_data.header') : t('user.delete_data.confirm.action')}
          </Button>
        </form>
      )}

      {phase === 'request' && user && showInactivity ? (
        <InactivityDialog
          open={inactivityOpen}
          onClose={() => setInactivityOpen(false)}
          months={user.inactivityMonths}
          choices={user.inactivityChoices ?? []}
        />
      ) : null}

      <LoadingDialog
        open={requestDeletion.isPending}
        // nothing is emailed in the immediate flow
        label={immediate ? t('common.loader.label') : t('user.change_email.loading.label')}
        // the dialog would hand focus back to the request's submit button, gone with step 1
        onCloseAutoFocus={(e) => {
          const next = codeInput.current ?? downloadButton.current
          if (next) {
            e.preventDefault()
            next.focus()
          }
        }}
      />
    </SettingsShell>
  )
}
