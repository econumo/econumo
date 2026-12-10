import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/button'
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
import type { StepBodyProps } from './OnboardingPage'
import { StepFooter } from './StepFooter'
import { markNotificationsDone, skipNotifications, turnOnReminderStep, writeHandoff } from './notificationsStepApi'
import { useNotificationsStep, type NotificationsStepView } from './useNotificationsStep'

const DEFAULT_REMINDER_HOUR = 20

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
      <section className="flex flex-col items-start gap-2">
        <Spinner className="size-5 text-muted-foreground" />
      </section>
    )
  }

  if (handoff === 'failed') {
    return (
      <section className="flex flex-col gap-2">
        <p role="alert" className="text-sm text-muted-foreground">{t('onboarding.notifications_step.handoff_failed')}</p>
        <StepFooter>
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
    <section className="flex flex-col gap-2">
      <StepHeading heading={t('onboarding.notifications_step.install_heading')} text={t('onboarding.notifications_step.install_text')} />
      {guided ? (
        <div className="mt-4 rounded-xl border bg-card p-3 [&_ol]:gap-0 [&_ol>li]:px-1 [&_ol>li]:py-2 [&_ol>li+li]:border-t [&_ol>li+li]:border-border/60 [&_li>span:first-child]:bg-primary/10 [&_li_svg]:text-muted-foreground">
          <InstallSteps mode={mode} hint={mode === 'ios' ? t('onboarding.notifications_step.ios_then_open') : null} />
        </div>
      ) : null}
      {mode === null && installed ? <p className="mt-4 text-sm">{t('onboarding.notifications_step.installed')}</p> : null}
      <p className="mt-2 text-sm text-muted-foreground">{t('onboarding.notifications_step.already_installed')}</p>
      <StepFooter>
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
type Phase = 'idle' | 'enrolling' | 'saving' | 'saved' | 'saveFailed' | Exclude<TurnOnResult, 'on'>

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

  useEffect(() => {
    if (shown.current || view.status !== 'shown') return
    shown.current = true
    trackEvent(METRICS.ONBOARDING_REMINDER_SHOWN, { action: action.save === 'done' ? 'notify' : 'turn_on' })
  }, [view.status, action.save])

  const save = async (act: Action) => {
    setPhase('saving')
    try {
      if (act.save === 'turnOn') await turnOnReminderStep(queryClient)
      else await markNotificationsDone(queryClient)
    } catch {
      setPhase('saveFailed')
      return
    }
    setPhase('saved')
    await onDone().catch(() => undefined)
  }

  const go = () => {
    const act = action
    setLatched(act)
    if (!act.enrol) {
      void save(act)
      return
    }
    const before = phase
    // the permission prompt is asked inside this click: nothing may be awaited before turnOn
    const enrolling = device.turnOn()
    setPhase('enrolling')
    void enrolling.then((result) => {
      if (result === null) {
        setPhase(before)
        return
      }
      trackEvent(METRICS.ONBOARDING_PUSH_PERMISSION, { result })
      if (result === 'on') void save(act)
      else setPhase(result)
    })
  }

  const skip = () => {
    setSkipping(true)
    skipNotifications(queryClient)
      .then(() => onSkip())
      .catch(toastWriteError)
      .finally(() => setSkipping(false))
  }

  const busy = skipping || phase === 'enrolling' || phase === 'saving' || phase === 'saved'
  const disabled = busy || !online
  const hour = view.reminderHour ?? settings.data?.reminder?.hour ?? DEFAULT_REMINDER_HOUR
  const noAccount = settings.data?.reminder?.paused === 'noAccount'

  const header = (
    <StepHeading heading={t('onboarding.notifications_step.reminder_heading')} text={t('onboarding.notifications_step.reminder_text', { time: formatHour(hour) })} />
  )

  if (latched === null && view.status === 'pending') {
    return (
      <section className="flex flex-col gap-2">
        {header}
        <Spinner className="mt-4 size-5 text-muted-foreground" />
      </section>
    )
  }

  if (latched === null && view.status === 'error') {
    return (
      <section className="flex flex-col gap-2">
        {header}
        <p role="alert" className="mt-2 text-sm text-muted-foreground">{t('onboarding.notifications_step.check_failed')}</p>
        <StepFooter>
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
      <section className="flex flex-col gap-2">
        {header}
        <p role="alert" className="mt-2 text-sm">{t('onboarding.notifications_step.blocked')}</p>
        <div>
          <Button type="button" variant="link" className="h-auto p-0" aria-expanded={helpOpen} onClick={() => setHelpOpen((open) => !open)}>
            {t('onboarding.notifications_step.how_to_allow')}
          </Button>
        </div>
        {helpOpen ? (
          <p data-testid="notifications-allow-help" className="rounded-xl border bg-card p-3 text-sm text-muted-foreground">
            {isIOS() ? t('onboarding.notifications_step.allow_ios') : t('onboarding.notifications_step.allow_android')}
          </p>
        ) : null}
        <StepFooter>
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
  if (phase === 'saveFailed') primary = { label: t('onboarding.retry'), onClick: retrySave }
  else if (phase === 'dismissed' || phase === 'failed') primary = { label: t('onboarding.retry'), onClick: go }
  else if (action.save === 'done' && !action.enrol) primary = { label: t('onboarding.notifications_step.continue'), onClick: go }
  else if (action.save === 'done') primary = { label: t('onboarding.notifications_step.notify_phone'), onClick: go }
  else primary = { label: t('onboarding.notifications_step.turn_on'), onClick: go }

  return (
    <section className="flex flex-col gap-2">
      {header}
      <p className="text-sm text-muted-foreground">{t('onboarding.notifications_step.consent')}</p>
      {noAccount ? <p className="mt-2 text-sm">{t('onboarding.notifications_step.no_account')}</p> : null}
      {phase === 'saveFailed' ? <p role="alert" className="mt-2 text-sm text-destructive">{t('onboarding.notifications_step.save_failed')}</p> : null}
      <StepFooter>
        <Button type="button" variant="ghost" disabled={disabled} onClick={skip}>
          {phase === 'failed' ? t('onboarding.notifications_step.continue') : t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={disabled} onClick={primary.onClick}>
          {primary.label}
        </Button>
      </StepFooter>
    </section>
  )
}
