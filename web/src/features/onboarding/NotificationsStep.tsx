import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
import type { CurrentUserDto } from '@/api/dto/user'
import { Spinner } from '@/components/ui/spinner'
import { InstallSteps } from '@/features/install/InstallSteps'
import { isAppInstalled, markInstallPopupShown, subscribeInstallState, useStepInstallMode } from '@/features/install/installPrompt'
import { useInstallApp } from '@/features/install/useInstallApp'
import { formatHour } from '@/features/notifications/formatHour'
import type { TurnOnResult } from '@/features/notifications/push/operations'
import { useThisDevice } from '@/features/notifications/push/useThisDevice'
import { useNotificationSettings } from '@/features/notifications/queries'
import { useOnline } from '@/hooks/useOnline'
import { toastWriteError } from '@/lib/apiError'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isIOS } from '@/lib/platform'
import { cn } from '@/lib/utils'
import type { StepBodyProps } from './OnboardingPage'
import { StepFooter } from './StepFooter'
import { onboardingProgress, storedStepState } from './onboardingProgress'
import { markNotificationsDone, skipNotifications, turnOnReminderStep, writeHandoff } from './notificationsStepApi'
import { useNotificationsStep, type NotificationsStepView } from './useNotificationsStep'

const DEFAULT_REMINDER_HOUR = 20
export const HANDOFF_SLOW_MS = 8000
// grows on phones so the pinned footer reaches the bottom of the screen
const screenClass = 'flex flex-col gap-2 max-sm:flex-1'

export function NotificationsStep(props: StepBodyProps) {
  const view = useNotificationsStep()
  // the installed app never goes back to the install screen, so the first screen holds
  const [screen] = useState(view.screen)
  return screen === 'install' ? <InstallScreen {...props} /> : <TurnOnScreen {...props} view={view} />
}

function StepHeading({ heading, text }: { heading: string; text: string }) {
  return (
    <>
      <h2 className="text-2xl font-normal">{heading}</h2>
      <p className="text-sm text-muted-foreground">{text}</p>
    </>
  )
}

function InstallScreen({ onSkip }: StepBodyProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const online = useOnline()
  const mode = useStepInstallMode()
  const installed = useSyncExternalStore(subscribeInstallState, isAppInstalled)
  const { start } = useInstallApp()
  const [handoff, setHandoff] = useState<'writing' | 'failed' | 'ready'>('writing')
  const [pending, setPending] = useState(false)
  const started = useRef(false)
  const shown = useRef(false)
  const attempt = useRef(0)
  const [slow, setSlow] = useState(false)

  // a hung marker write must not trap the user: Skip appears after a while
  useEffect(() => {
    if (handoff !== 'writing') return
    setSlow(false)
    const timer = setTimeout(() => setSlow(true), HANDOFF_SLOW_MS)
    return () => clearTimeout(timer)
  }, [handoff])

  // Install steps appear only once the server holds the hand-off marker, so the installed app
  // resumes on this step.
  const write = useCallback(() => {
    const run = ++attempt.current
    setHandoff('writing')
    writeHandoff(queryClient).then(
      () => run === attempt.current && setHandoff('ready'),
      () => run === attempt.current && setHandoff('failed'),
    )
  }, [queryClient])
  useEffect(() => {
    if (started.current) return
    started.current = true
    write()
  }, [write])

  useEffect(() => {
    if (handoff !== 'ready' || shown.current) return
    shown.current = true
    trackEvent(METRICS.ONBOARDING_INSTALL_SHOWN, { mode: mode ?? (installed ? 'installed' : 'none') })
  }, [handoff, mode, installed])

  const skip = () => {
    setPending(true)
    skipNotifications(queryClient)
      .then(async () => {
        // a phone that passed on installing is not asked again by the one-time popup
        markInstallPopupShown()
        await onSkip()
      })
      .catch(toastWriteError)
      .finally(() => setPending(false))
  }

  const install = () => {
    setPending(true)
    // accepting does not answer the step: the installed app resumes on it
    void start('onboarding').finally(() => setPending(false))
  }

  const skipButton = (
    <Button type="button" variant="ghost" disabled={pending || !online} onClick={skip}>
      {t('onboarding.skip')}
    </Button>
  )

  if (handoff === 'writing') {
    return (
      <section className={cn(screenClass, 'items-start')}>
        <Spinner className="size-5 text-muted-foreground" />
        <StepFooter pinned>
          {slow ? skipButton : <span />}
          <span />
        </StepFooter>
      </section>
    )
  }

  if (handoff === 'failed') {
    return (
      <section className={screenClass}>
        <p role="alert" className="text-sm text-muted-foreground">{t('onboarding.notifications_step.handoff_failed')}</p>
        <StepFooter pinned>
          {skipButton}
          <Button type="button" disabled={pending || !online} onClick={write}>
            {t('onboarding.retry')}
          </Button>
        </StepFooter>
      </section>
    )
  }

  const guided = mode !== null && mode !== 'prompt'
  return (
    <section className={screenClass}>
      <StepHeading heading={t('onboarding.notifications_step.install_heading')} text={t('onboarding.notifications_step.install_text')} />
      {guided ? (
        <div className="mt-4 rounded-xl border bg-card p-3 [&_ol]:gap-0 [&_ol>li]:px-1 [&_ol>li]:py-2 [&_ol>li+li]:border-t [&_ol>li+li]:border-border/60 [&_li>span:first-child]:bg-primary/10 [&_li_svg]:text-muted-foreground">
          <InstallSteps mode={mode} hint={null} />
        </div>
      ) : null}
      {mode === null && installed ? <p className="mt-4 text-sm">{t('onboarding.notifications_step.installed')}</p> : null}
      {/* on an iPhone one closing line covers both the just-installed and the already-installed case */}
      {mode === null && installed ? null : (
        <p className="mt-2 text-sm text-muted-foreground">
          {t(mode === 'ios' ? 'onboarding.notifications_step.ios_then_open' : 'onboarding.notifications_step.already_installed')}
        </p>
      )}
      <StepFooter pinned>
        {skipButton}
        {mode === 'prompt' ? (
          <Button type="button" disabled={pending || !online} onClick={install}>
            {t('onboarding.notifications_step.install_app')}
          </Button>
        ) : (
          <span />
        )}
      </StepFooter>
    </section>
  )
}

// What the tap saves once this phone is enrolled: the reminder plus the step, or the step alone
// when the reminder was already on. Latched at the tap, so an enrolment that changes the live view
// (or a remote opt-out meanwhile) never changes which write follows.
type Action = { enrol: boolean; save: 'turnOn' | 'done' }
type Phase = 'idle' | 'enrolling' | 'saving' | 'saved' | 'saveFailed' | 'doneFailed' | Exclude<TurnOnResult, 'on'>

// the settings' own hour wins; without one the default is moved into the notification hours,
// and nothing is offered before the range is known
function fallbackHour(range: { from: number; to: number } | undefined): number | null {
  if (!range) return null
  return Math.min(Math.max(DEFAULT_REMINDER_HOUR, range.from), Math.max(range.from, range.to - 1))
}

function actionOf(view: NotificationsStepView): Action {
  if (view.reminderOn) return { enrol: !view.pushOnHere, save: 'done' }
  return { enrol: !view.pushOnHere, save: 'turnOn' }
}

function TurnOnScreen({ onDone, onSkip, view }: StepBodyProps & { view: NotificationsStepView }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const online = useOnline()
  const device = useThisDevice(view.channel, view.refreshChannel)
  const settings = useNotificationSettings()
  const [phase, setPhase] = useState<Phase>('idle')
  const [latched, setLatched] = useState<Action | null>(null)
  const [skipping, setSkipping] = useState(false)
  const [helpOpen, setHelpOpen] = useState(false)
  const action = latched ?? actionOf(view)
  const shown = useRef(false)
  const starting = useRef(false)
  const settledAs = useRef<'done' | 'skipped'>('done')

  useEffect(() => {
    if (shown.current || view.status !== 'shown') return
    shown.current = true
    trackEvent(METRICS.ONBOARDING_REMINDER_SHOWN, { action: action.save === 'done' ? 'notify' : 'turn_on' })
  }, [view.status, action.save])

  const save = async (act: Action) => {
    setPhase('saving')
    let user: CurrentUserDto
    try {
      if (act.save === 'turnOn') user = (await turnOnReminderStep(queryClient)).user
      else user = await markNotificationsDone(queryClient)
    } catch {
      setPhase('saveFailed')
      return
    }
    // A turn-on the server answered as a no-op (turnedOn false) settles on the progress it returned:
    // a skip stored meanwhile (another tab) stays a skip, so the step moves on as skipped.
    const progress = onboardingProgress(user)
    settledAs.current = progress !== null && storedStepState(progress, 'notifications') === 'skipped' ? 'skipped' : 'done'
    await finish()
  }

  const finish = async () => {
    setPhase('saved')
    await (settledAs.current === 'skipped' ? onSkip() : onDone()).catch(() => setPhase('doneFailed'))
  }

  const go = () => {
    // a second click lands before the re-render that disables the button
    if (starting.current) return
    starting.current = true
    const act = action
    setLatched(act)
    if (!act.enrol) {
      void save(act).finally(() => (starting.current = false))
      return
    }
    // the permission prompt is asked inside this click: nothing may be awaited before turnOn
    const enrolling = device.turnOn()
    setPhase('enrolling')
    void enrolling.then(async (result) => {
      // null: no push context, nothing started; offered like any other failure
      const outcome = result ?? 'failed'
      trackEvent(METRICS.ONBOARDING_PUSH_PERMISSION, { result: outcome === 'service' ? 'failed' : outcome })
      if (outcome === 'on') await save(act)
      else setPhase(outcome)
      starting.current = false
    })
  }

  // Permission is allowed in the system settings, outside the app: on coming back the step offers
  // its action again, and the tap asks (now answered at once) as on the first try.
  useEffect(() => {
    if (phase !== 'denied') return
    const recheck = () => {
      if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return
      setLatched(null)
      setHelpOpen(false)
      setPhase('idle')
    }
    window.addEventListener('focus', recheck)
    document.addEventListener('visibilitychange', recheck)
    return () => {
      window.removeEventListener('focus', recheck)
      document.removeEventListener('visibilitychange', recheck)
    }
  }, [phase])

  const skip = () => {
    setSkipping(true)
    skipNotifications(queryClient)
      .then(async () => {
        markInstallPopupShown()
        await onSkip()
      })
      .catch(toastWriteError)
      .finally(() => setSkipping(false))
  }

  const busy = skipping || phase === 'enrolling' || phase === 'saving' || phase === 'saved'
  const disabled = busy || !online
  const hour = view.reminderHour ?? settings.data?.reminder?.hour ?? fallbackHour(settings.data?.range)
  const noAccount = settings.data?.reminder?.paused === 'noAccount'

  const header =
    hour === null ? (
      <>
        <h2 className="text-2xl font-normal">{t('onboarding.notifications_step.reminder_heading')}</h2>
        <div data-testid="reminder-text-loading" className="h-4 w-3/4 animate-pulse rounded bg-muted" />
      </>
    ) : (
      <StepHeading heading={t('onboarding.notifications_step.reminder_heading')} text={t('onboarding.notifications_step.reminder_text', { time: formatHour(hour) })} />
    )

  if (latched === null && view.status === 'pending') {
    return (
      <section className={screenClass}>
        {header}
        <Spinner className="mt-4 size-5 text-muted-foreground" />
        <StepFooter pinned>
          <span />
          <span />
        </StepFooter>
      </section>
    )
  }

  if (latched === null && view.status === 'error') {
    return (
      <section className={screenClass}>
        {/* the error may be the settings read itself: no time is coming, so no placeholder waits for one */}
        {hour === null ? <h2 className="text-2xl font-normal">{t('onboarding.notifications_step.reminder_heading')}</h2> : header}
        <p role="alert" className="mt-2 text-sm text-muted-foreground">{t('onboarding.notifications_step.check_failed')}</p>
        <StepFooter pinned>
          <Button type="button" variant="ghost" disabled={disabled} onClick={skip}>
            {t('onboarding.notifications_step.continue')}
          </Button>
          <Button type="button" disabled={disabled} onClick={view.retry}>
            {t('onboarding.retry')}
          </Button>
        </StepFooter>
      </section>
    )
  }

  if (phase === 'denied') {
    return (
      <section className={screenClass}>
        {header}
        <p role="alert" className="mt-2 text-sm">{t('onboarding.notifications_step.blocked')}</p>
        <div>
          <Button
            type="button"
            variant="link"
            className="h-auto p-0 max-sm:min-h-11"
            aria-expanded={helpOpen}
            onClick={() => setHelpOpen((open) => !open)}
          >
            {t('onboarding.notifications_step.how_to_allow')}
          </Button>
        </div>
        {helpOpen ? (
          <div data-testid="notifications-allow-help" className="flex flex-col gap-2 rounded-xl border bg-card p-3 text-sm text-muted-foreground">
            <p>{isIOS() ? t('onboarding.notifications_step.allow_ios') : t('onboarding.notifications_step.allow_android')}</p>
            <p>{t('onboarding.notifications_step.allow_return')}</p>
          </div>
        ) : null}
        <StepFooter pinned>
          <span />
          <Button type="button" disabled={disabled} onClick={skip}>
            {t('onboarding.notifications_step.continue')}
          </Button>
        </StepFooter>
      </section>
    )
  }

  const retrySave = () => latched && void save(latched)
  let primary: { label: string; onClick: () => void }
  if (phase === 'doneFailed') primary = { label: t('onboarding.retry'), onClick: () => void finish() }
  else if (phase === 'saveFailed') primary = { label: t('onboarding.retry'), onClick: retrySave }
  else if (phase === 'dismissed' || phase === 'failed' || phase === 'service') primary = { label: t('onboarding.retry'), onClick: go }
  else if (action.save === 'done' && !action.enrol) primary = { label: t('onboarding.notifications_step.continue'), onClick: go }
  else if (action.save === 'done') primary = { label: t('onboarding.notifications_step.notify_phone'), onClick: go }
  else primary = { label: t('onboarding.notifications_step.turn_on'), onClick: go }

  return (
    <section className={screenClass}>
      {header}
      {action.save === 'done' && action.enrol ? <p className="mt-2 text-sm">{t('onboarding.notifications_step.already_on')}</p> : null}
      <p className="text-sm text-muted-foreground">{t('onboarding.notifications_step.consent')}</p>
      {noAccount ? <p className="mt-2 text-sm">{t('onboarding.notifications_step.no_account')}</p> : null}
      {phase === 'saveFailed' ? <p role="alert" className="mt-2 text-sm text-destructive">{t('onboarding.notifications_step.save_failed')}</p> : null}
      {phase === 'service' ? (
        <p role="alert" className="mt-2 text-sm">
          {t(device.serviceRefused === 'brave' ? 'notifications.settings.push_service_brave' : 'notifications.settings.push_service_failed')}
        </p>
      ) : null}
      <StepFooter pinned>
        <Button type="button" variant="ghost" disabled={disabled} onClick={skip}>
          {phase === 'failed' || phase === 'service' ? t('onboarding.notifications_step.continue') : t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={disabled} onClick={primary.onClick}>
          {primary.label}
        </Button>
      </StepFooter>
    </section>
  )
}
