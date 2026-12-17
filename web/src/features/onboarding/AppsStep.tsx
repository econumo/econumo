import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import type { Id } from '@/api/types'
import { Button } from '@/components/ui/button'
import { AppLogo } from '@/features/apps/AppLogo'
import { useAppInstall, useAppList } from '@/features/apps/queries'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { toastWriteError } from '@/lib/apiError'
import type { StepBodyProps } from './OnboardingPage'
import { StepFooter } from './StepFooter'
import { offeredApps } from './useOnboardingSteps'

export function AppsStep({ onDone, onSkip }: StepBodyProps) {
  const { t } = useTranslation()
  const online = useOnline()
  const readonly = useAccessState().state === 'readonly'
  const list = useAppList()
  const install = useAppInstall()
  const [installing, setInstalling] = useState<Id | null>(null)
  const [answering, setAnswering] = useState(false)
  // the apps offered when the step opened stay listed, an installed one marked so, rather than vanishing
  const [shownIds, setShownIds] = useState<Id[] | null>(null)
  if (shownIds === null && list.data !== undefined) setShownIds(offeredApps(list.data).map((app) => app.id))
  const shown = (list.data ?? []).filter((app) => shownIds?.includes(app.id))

  const answer = (act: () => Promise<void>) => {
    setAnswering(true)
    void act().finally(() => setAnswering(false))
  }

  const installApp = (id: Id) => {
    setInstalling(id)
    install.mutate({ id }, { onError: toastWriteError, onSettled: () => setInstalling(null) })
  }

  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-2xl font-normal">{t('onboarding.apps_step.heading')}</h2>
      <p className="text-sm text-muted-foreground">{t('onboarding.apps_step.text')}</p>
      {readonly ? <p className="text-sm text-muted-foreground">{t('apps.settings.address.readonly')}</p> : null}
      <div className="mt-4 flex flex-col gap-3">
        {shown.map((app) => (
          <div key={app.id} data-testid={`onboarding-app-${app.id}`} className="flex items-center gap-3 rounded-xl border bg-card p-4">
            <AppLogo app={app} className="size-8 shrink-0 rounded" iconClassName="text-2xl text-muted-foreground" />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-base" title={app.name}>{app.name}</span>
              {app.description ? <span className="text-sm text-muted-foreground">{app.description}</span> : null}
            </span>
            {app.isInstalled ? (
              <span className="inline-flex shrink-0 items-center gap-1 text-sm text-muted-foreground">
                <Check className="size-4" />
                {t('onboarding.apps_step.installed')}
              </span>
            ) : (
              <Button
                type="button"
                variant="secondary"
                size="sm"
                className="shrink-0"
                aria-label={t('onboarding.apps_step.install_label', { name: app.name })}
                disabled={!online || readonly || installing !== null || answering}
                onClick={() => installApp(app.id)}
              >
                {t('apps.settings.install')}
              </Button>
            )}
          </div>
        ))}
      </div>
      <p className="mt-2 text-sm text-muted-foreground">{t('onboarding.apps_step.later')}</p>
      <StepFooter>
        <Button type="button" variant="ghost" disabled={answering || installing !== null} onClick={() => answer(onSkip)}>
          {t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={answering || installing !== null} onClick={() => answer(onDone)}>
          {t('onboarding.apps_step.continue')}
        </Button>
      </StepFooter>
    </section>
  )
}
