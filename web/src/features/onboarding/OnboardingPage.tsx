import { useCallback, useEffect, useRef, useState, type ComponentType } from 'react'
import { useTranslation } from 'react-i18next'
import { Menu } from 'lucide-react'
import { Link, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import { queryKeys } from '@/app/queryKeys'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { OfflineNotice } from '@/components/OfflineNotice'
import { useOnline } from '@/hooks/useOnline'
import { isStandalone } from '@/features/install/installPrompt'
import { useCompleteOnboarding, useUserData } from '@/features/user/queries'
import type { RetryFailedChunks } from '@/features/csvImport/ImportWizard'
import type { ImportResult } from '@/features/csvImport/upload'
import { ImportResultDialog } from '@/features/transactions/ImportResultDialog'
import { useIsCompact } from '@/hooks/useIsCompact'
import { apiErrorMessage } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { AccountsStepBody } from './AccountsStep'
import { AppsStep } from './AppsStep'
import { CategoriesStepBody } from './CategoriesStep'
import { ConnectStep } from './ConnectStep'
import { finishDraft } from './draft'
import { NotificationsStep } from './NotificationsStep'
import { handoffPending as handoffPendingIn, onboardingProgress } from './onboardingProgress'
import { ImportSetupStatus } from './ImportFileLink'
import { importFinalizeStatus, useImportFinalize } from './importFinalize'
import { PlanStep } from './PlanStep'
import { StepFooterNote } from './stepFooterNote'
import { Stepper } from './Stepper'
import { isStepLocked, useOnboardingSteps, type OnboardingStepKey } from './useOnboardingSteps'

export interface StepBodyProps {
  onDone: () => Promise<void>
  onSkip: () => Promise<void>
  onGoTo?: (key: OnboardingStepKey) => void
  // categories and accounts are done, so the rest of the guide may be wrapped up from this step
  coreStepsDone?: boolean
  // the install hand-off waits for the phone: only an explicit Complete setup may end it
  handoffPending?: boolean
  // skips every open step but `doneKey` (marked done), completes onboarding and lands on `to`;
  // skipHandoff (on by default, for an explicit Complete setup) also ends a pending install hand-off
  onCompleteSetup?: (to: string, doneKey?: OnboardingStepKey, skipHandoff?: boolean) => Promise<void>
  // marks `doneKey` done and leaves for `to`, completing nothing
  onLeave?: (to: string, doneKey: OnboardingStepKey) => Promise<void>
  // an import that left rows out; shown here because the step it came from may already be done
  onImportResult?: (result: ImportResult, retry?: RetryFailedChunks) => void
}

const STEP_BODIES: Record<OnboardingStepKey, ComponentType<StepBodyProps>> = {
  categories: CategoriesStepBody,
  accounts: AccountsStepBody,
  plan: PlanStep,
  apps: AppsStep,
  notifications: NotificationsStep,
  connect: ConnectStep,
}

const DONE_STEP_PAGES: Partial<Record<OnboardingStepKey, string>> = {
  categories: RouterPage.SETTINGS_CATEGORIES,
  accounts: RouterPage.SETTINGS_ACCOUNTS,
}

export function OnboardingPage() {
  const { t } = useTranslation()
  const online = useOnline()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const queryClient = useQueryClient()
  const { steps, current, allResolved, handoffPending, markDone, skip, ready } = useOnboardingSteps()
  const complete = useCompleteOnboarding()
  const { data: user } = useUserData()
  const userId = user?.id
  // loads the user's unsettled imports on every step and sends again one that was under way
  const finalizer = useImportFinalize()
  const [selected, setSelected] = useState<OnboardingStepKey | null>(null)
  const [skippingAll, setSkippingAll] = useState(false)
  const [importResult, setImportResult] = useState<{ result: ImportResult; retry?: RetryFailedChunks } | null>(null)
  const completing = useRef(false)
  // an import's result dialog holds the page: completing would navigate away from it
  const resultShown = useRef(false)
  const finishWaiting = useRef(false)
  // a Complete setup held by the import's result dialog stays explicit when the dialog closes
  const waitingExplicit = useRef(false)
  const autoCompleted = useRef(false)
  // a link out of the guide answered its step: the page it leaves must not complete onboarding
  const leaving = useRef(false)
  // whether the last refused completion was an explicit Complete setup: only its Finish retry
  // ends a pending hand-off and goes ahead of an import still being set up
  const retryExplicit = useRef(false)
  // where a completion lands, kept so the Finish retry after a failure goes there too
  const landing = useRef<string>(RouterPage.PLAN)
  // a link's page: a stale tab whose completion waits for the phone still opens it
  const linkTo = useRef<string | null>(null)

  const finish = useCallback(async (explicit = false) => {
    if (resultShown.current) {
      finishWaiting.current = true
      waitingExplicit.current ||= explicit
      return
    }
    // An import still being set up would be dropped by the completion (the server sets up nothing
    // after it), so only an explicit Complete setup goes ahead; the rest waits for it to settle.
    // A link answered its step already and opens its page meanwhile.
    if (!explicit && userId && importFinalizeStatus(userId) !== null) {
      finishWaiting.current = true
      if (linkTo.current) {
        leaving.current = true
        navigate(linkTo.current)
      }
      return
    }
    if (completing.current) return
    completing.current = true
    try {
      await complete.mutateAsync(explicit ? { skipHandoff: true } : {})
      if (userId) finishDraft(userId)
      // a phone's home is the account list, which is where it starts its day, not the Plan
      navigate(isCompact && landing.current === RouterPage.PLAN ? RouterPage.HOME : landing.current)
    } catch (err) {
      retryExplicit.current = explicit
      // The refusal's code is not readable: the user it refetched tells. A hand-off this tab had
      // not seen is no error; the page waits for the phone and finishes on its own once it is answered.
      const user = queryClient.getQueryData<CurrentUserDto>(queryKeys.user)
      if (!explicit && handoffPendingIn(onboardingProgress(user))) {
        complete.reset()
        autoCompleted.current = false
        if (linkTo.current) {
          leaving.current = true
          navigate(linkTo.current)
        }
        return
      }
      throw err
    } finally {
      completing.current = false
      linkTo.current = null
    }
  }, [complete, navigate, userId, queryClient, isCompact])

  useEffect(() => {
    if (finalizer.status === null && finishWaiting.current && !resultShown.current) {
      finishWaiting.current = false
      const explicit = waitingExplicit.current
      waitingExplicit.current = false
      void finish(explicit).catch(() => undefined)
    }
  }, [finalizer.status, finish])

  // Steps answered elsewhere (another device, the budget page) finish the
  // flow on arrival; only once, so a failure waits for the Finish button.
  useEffect(() => {
    if (ready && allResolved && !autoCompleted.current && !leaving.current) {
      autoCompleted.current = true
      void finish().catch(() => undefined)
    }
  }, [ready, allResolved, finish])

  if (!ready || steps.length === 0) {
    return null
  }

  // the installed app was opened to finish the hand-off, so it resumes there whatever else is open
  const resumed = isStandalone() && handoffPending && steps.some((s) => s.key === 'notifications' && s.state === 'open') ? 'notifications' : null
  // a locked step is read-only, so a selection that became locked falls back to the first open step;
  // null only while every listed step is answered (finishing, or waiting for the phone)
  const active = steps.find((s) => s.key === selected && !isStepLocked(s))?.key ?? resumed ?? current
  const waiting = handoffPending && active === null

  // The steps read here are the ones rendered, so the answered step still
  // counts as open in them and is excluded by key.
  const answer = (act: (key: OnboardingStepKey) => Promise<void>) => async () => {
    // only a rendered step answers, so there is one
    if (active === null) return
    await act(active)
    const open = steps.filter((s) => s.key !== active && s.state === 'open')
    if (open.length === 0) {
      // the hand-off's own answer clears the marker; the effect above finishes once it does
      if (handoffPending) {
        setSelected(null)
        return
      }
      autoCompleted.current = true
      await finish().catch(() => undefined)
      return
    }
    const after = open.find((s) => steps.indexOf(s) > steps.findIndex((x) => x.key === active))
    setSelected((after ?? open[0]).key)
  }

  const completeSetup = async (to?: string, doneKey?: OnboardingStepKey, endHandoff = true) => {
    setSkippingAll(true)
    if (to) {
      landing.current = to
      if (!endHandoff) linkTo.current = to
    } else trackEvent(METRICS.ONBOARDING_SKIP, active ? { step: active } : {})
    try {
      // a skipped step reopened and finished from counts as done too
      const answered = steps.filter((s) => s.state === 'open' || (s.key === doneKey && s.state === 'skipped'))
      await Promise.all(answered.map((s) => (s.key === doneKey ? markDone(s.key) : skip(s.key))))
      autoCompleted.current = true
      await finish(endHandoff)
    } catch {
      // the completion error stays in the mutation state and is shown below
    } finally {
      // a later refused completion must not open this link's page
      if (!completing.current) linkTo.current = null
      setSkippingAll(false)
    }
  }

  // a done step cannot be reopened, so a link to it opens the settings page holding its data
  const goTo = (key: OnboardingStepKey) => {
    const settings = DONE_STEP_PAGES[key]
    if (steps.find((s) => s.key === key)?.state === 'done' && settings) navigate(settings)
    else setSelected(key)
  }

  const showImportResult = (result: ImportResult, retry?: RetryFailedChunks) => {
    resultShown.current = true
    setImportResult({ result, retry })
  }
  const closeImportResult = () => {
    setImportResult(null)
    resultShown.current = false
    if (finishWaiting.current) {
      finishWaiting.current = false
      const explicit = waitingExplicit.current
      waitingExplicit.current = false
      void finish(explicit).catch(() => undefined)
    }
  }

  const leave = async (to: string, doneKey: OnboardingStepKey) => {
    leaving.current = true
    await markDone(doneKey)
    navigate(to)
  }

  const Body = active === null || allResolved ? null : STEP_BODIES[active]
  const coreStepsDone = steps.filter((s) => s.key === 'categories' || s.key === 'accounts').every((s) => s.state === 'done')

  return (
    <div className="mx-auto flex h-full w-full max-w-3xl scroll-pb-24 flex-col gap-6 overflow-y-auto p-4 scrollbar-slim lg:px-8">
      {/* the page title is spoken; the stepper's own line shows it on a phone */}
      <h1 className="sr-only">{t('onboarding.steps_nav.title')}</h1>
      <div className="flex items-center justify-between">
        {isCompact ? (
          <Link to="/?menu=1" aria-label={t('onboarding.steps_nav.menu')} className="-ml-2 grid size-10 place-items-center rounded-lg text-muted-foreground hover:bg-accent">
            <Menu className="size-5" />
          </Link>
        ) : (
          <span />
        )}
        {/* the Connect step has its own Complete setup button; the placeholder keeps the row's height */}
        {active === 'connect' ? (
          <span className="h-7" />
        ) : (
          <Button type="button" variant="ghost" size="sm" className="text-muted-foreground" disabled={skippingAll || !online} onClick={() => void completeSetup()}>
            {t('onboarding.steps_nav.complete_setup')}
          </Button>
        )}
      </div>
      <OfflineNotice />
      <Stepper steps={steps} current={active} onSelect={setSelected} />
      {complete.error != null ? (
        <div className="flex items-center justify-between gap-4">
          <p role="alert" className="text-sm text-destructive">
            {apiErrorMessage(complete.error)}
          </p>
          {allResolved ? (
            <Button type="button" disabled={complete.isPending || !online} onClick={() => void finish(retryExplicit.current).catch(() => undefined)}>
              {t('onboarding.steps_nav.finish')}
            </Button>
          ) : null}
        </div>
      ) : null}
      {waiting ? (
        <section className="flex flex-col items-start gap-2">
          <h2 className="text-2xl font-normal">{t('onboarding.notifications_step.waiting_heading')}</h2>
          <p className="text-sm text-muted-foreground">{t('onboarding.notifications_step.waiting')}</p>
          <Button type="button" className="mt-2" disabled={skippingAll || !online} onClick={() => void completeSetup()}>
            {t('onboarding.steps_nav.complete_setup')}
          </Button>
        </section>
      ) : null}
      {Body ? (
        // Categories and Accounts show the import's status under their intro, the later steps above their footer
        <StepFooterNote.Provider value={active === 'categories' || active === 'accounts' ? null : <ImportSetupStatus className="mt-6" />}>
          <Body
            key={active}
            onDone={answer(markDone)}
            onSkip={answer(skip)}
            onGoTo={goTo}
            coreStepsDone={coreStepsDone}
            handoffPending={handoffPending}
            onCompleteSetup={completeSetup}
            onLeave={leave}
            onImportResult={showImportResult}
          />
        </StepFooterNote.Provider>
      ) : (
        <ImportSetupStatus />
      )}
      <ImportResultDialog
        open={importResult !== null}
        result={importResult?.result ?? null}
        onClose={closeImportResult}
        onRetry={
          importResult?.retry
            ? async () => {
                const retry = importResult.retry
                if (retry) setImportResult({ result: await retry(), retry })
              }
            : undefined
        }
      />
    </div>
  )
}
