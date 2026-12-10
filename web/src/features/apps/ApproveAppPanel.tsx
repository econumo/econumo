import { useCallback, useState, useSyncExternalStore } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import type { AppDto } from '@/api/dto/apps'
import { queryKeys } from '@/app/queryKeys'
import { Button } from '@/components/ui/button'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { AppApproval, approvalIdentity, notificationsAcknowledgement, type AppApprovalFacts } from './AppApproval'
import { appRefusalOf } from './errors'
import { useAppApprove } from './queries'

function factsOf(app: AppDto): AppApprovalFacts {
  return {
    name: app.name,
    description: app.description,
    logo: app.logo,
    icon: app.icon,
    origin: app.origin,
    access: app.access,
    notifications: app.notifications,
    isGlobal: app.isGlobal,
  }
}

// invalidateQueries cancels a fetch already in flight, so the next fetch to
// settle after the refusal is one started after it.
function settledFetches(queryClient: QueryClient): number {
  const list = queryClient.getQueryState(queryKeys.apps)
  return list ? list.dataUpdateCount + list.errorUpdateCount : 0
}

export function ApproveAppPanel({
  app,
  onApproved,
  onGone,
  onNotNow,
  embedded,
  actionsTarget,
}: {
  app: AppDto
  embedded?: boolean
  actionsTarget?: HTMLElement | null
  onApproved: (app: AppDto) => void
  onGone: () => void
  onNotNow: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const approve = useAppApprove()
  const online = useOnline()
  const { state } = useAccessState()
  const [sentFacts, setSentFacts] = useState<string | null>(null)
  const [listAtRefusal, setListAtRefusal] = useState<{ errors: number; settled: number } | null>(null)
  const subscribe = useCallback((onChange: () => void) => queryClient.getQueryCache().subscribe(onChange), [queryClient])
  const listErrors = useSyncExternalStore(subscribe, () => {
    const list = queryClient.getQueryState(queryKeys.apps)
    return list?.status === 'error' ? list.errorUpdateCount : -1
  })
  const listSettled = useSyncExternalStore(subscribe, () => settledFetches(queryClient))

  const facts = factsOf(app)
  const refusal = approve.error ? appRefusalOf(approve.error) : null
  const changed = refusal === 'manifest_changed'
  // After manifest_changed the facts on screen are the refused ones: Allow waits
  // for the list refetched after the refusal. Whatever it brings, even the same
  // facts, is then what Allow submits.
  const showingSentFacts = changed && sentFacts === approvalIdentity(facts, '')
  const awaitingFacts = showingSentFacts && !(listAtRefusal !== null && listSettled > listAtRefusal.settled)
  // The refreshed facts may never come: then the wait ends in Try again, not a
  // forever-disabled Allow.
  const listFailed = showingSentFacts && listAtRefusal !== null && listErrors > listAtRefusal.errors
  const gone = refusal === 'not_found' || refusal === 'not_installed'
  const error = refusal && !changed && !gone ? apiErrorMessage(approve.error) : null

  const onAllow = (shown: AppApprovalFacts) => {
    if (!online) {
      return
    }
    setSentFacts(approvalIdentity(shown, ''))
    approve.mutate(
      { id: app.id, origin: shown.origin, access: shown.access, notifications: shown.notifications, ...notificationsAcknowledgement(shown) },
      {
        onSuccess: (approved) => onApproved(approved),
        onError: (err) => {
          const r = appRefusalOf(err)
          if (r === 'manifest_changed') {
            setListAtRefusal({ errors: queryClient.getQueryState(queryKeys.apps)?.errorUpdateCount ?? 0, settled: settledFetches(queryClient) })
            void queryClient.invalidateQueries({ queryKey: queryKeys.apps })
          } else if (r === 'not_found' || r === 'not_installed') {
            onGone()
          }
        },
      },
    )
  }

  if (listFailed) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center">
        <p className="text-sm text-muted-foreground">{t('apps.page.listFailed')}</p>
        <Button variant="outline" disabled={!online} onClick={() => void queryClient.refetchQueries({ queryKey: queryKeys.apps })}>
          {t('apps.frame.retry')}
        </Button>
      </div>
    )
  }

  return (
    <AppApproval
      facts={facts}
      allowLabel={t('apps.approval.allow')}
      pending={approve.isPending || approve.isSuccess || !online}
      error={error}
      changed={changed}
      awaitingFacts={awaitingFacts}
      readonlyNote={state === 'readonly' && facts.access === 'write'}
      onAllow={onAllow}
      onNotNow={onNotNow}
      embedded={embedded}
      actionsTarget={actionsTarget}
    />
  )
}
