import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { changesNothing, type AppDto, type AppPermissionChoice } from '@/api/dto/apps'
import { Button } from '@/components/ui/button'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { AppApproval, approvalIdentity, type AppApprovalFacts } from './AppApproval'
import { authorityTick } from './appKeys'
import { requestAppsRefetch, requestFreshAnswer, useListSettledSince } from './connectivity'
import { appRefusalOf } from './errors'
import { appPermissions, useAppApprove } from './queries'

function factsOf(app: AppDto): AppApprovalFacts {
  return {
    name: app.name,
    description: app.description,
    logo: app.logo,
    icon: app.icon,
    origin: app.origin,
    permissions: appPermissions(app),
    isGlobal: app.isGlobal,
  }
}

export function ApproveAppPanel({
  app,
  onApproved,
  onGone,
  onNotNow,
}: {
  app: AppDto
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
  // The tick the refreshed facts must be requested after: the refusal, then each Try again.
  const [awaitingSince, setAwaitingSince] = useState<number | null>(null)
  const settled = useListSettledSince(queryClient, awaitingSince)

  const facts = factsOf(app)
  const refusal = approve.error ? appRefusalOf(approve.error) : null
  const changed = refusal === 'manifest_changed'
  // After manifest_changed the facts on screen are the refused ones: Allow waits
  // for the list refetched after the refusal. Whatever it brings, even the same
  // facts, is then what Allow submits.
  const showingSentFacts = changed && sentFacts === approvalIdentity(facts, '')
  const awaitingFacts = showingSentFacts && settled?.result !== 'success'
  // The refreshed facts may never come: then the wait ends in Try again, not a
  // forever-disabled Allow.
  const listFailed = showingSentFacts && settled?.result === 'error'

  const refetchFacts = () => {
    const tick = authorityTick()
    setAwaitingSince(tick)
    void requestAppsRefetch(queryClient)
    // During recovery the refetch above only marks the list stale: a request started after the
    // tick must still follow, also after one already on the wire.
    requestFreshAnswer(queryClient, tick)
  }
  const gone = refusal === 'not_found' || refusal === 'not_installed'
  const error = refusal && !changed && !gone ? apiErrorMessage(approve.error) : null

  const onAllow = (shown: AppApprovalFacts, choice: AppPermissionChoice) => {
    if (!online) {
      return
    }
    setSentFacts(approvalIdentity(shown, ''))
    approve.mutate(
      { id: app.id, origin: shown.origin, ...choice },
      {
        onSuccess: (approved) => onApproved(approved),
        onError: (err) => {
          const r = appRefusalOf(err)
          if (r === 'manifest_changed') {
            refetchFacts()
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
        <Button variant="outline" disabled={!online} onClick={refetchFacts}>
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
      readonlyNote={state === 'readonly' && !changesNothing(facts.permissions)}
      onAllow={onAllow}
      onNotNow={onNotNow}
    />
  )
}
