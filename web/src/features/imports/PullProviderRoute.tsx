import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useParams } from 'react-router'
import type { BridgeProvider } from '@/api/dto/imports'
import { RouterPage } from '@/app/router-pages'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { useBridgeGate } from './bridgeGate'
import { BridgeListError, BridgeListStatus } from './BridgeListStatus'
import { ImportRunPage } from './ImportRunPage'
import { simplefinDescriptor, type PullProviderDescriptor } from './providers'
import { PullSourceHistoryPage } from './PullSourceHistoryPage'
import { PullSourcePage } from './PullSourcePage'

type Screen = 'page' | 'history' | 'run'

function PullScreen({ screen, descriptor, notice }: { screen: Screen; descriptor: PullProviderDescriptor; notice?: ReactNode }) {
  switch (screen) {
    case 'page':
      return <PullSourcePage descriptor={descriptor} notice={notice} />
    case 'history':
      return <PullSourceHistoryPage descriptor={descriptor} notice={notice} />
    case 'run':
      return <ImportRunPage descriptor={descriptor} notice={notice} />
  }
}

export function SimpleFINRoute({ screen }: { screen: Screen }) {
  return <PullScreen key={simplefinDescriptor.provider} screen={screen} descriptor={simplefinDescriptor} />
}

// Keyed by provider, so moving from one bridge's page to another's starts from nothing.
export function BridgeRoute({ screen }: { screen: Screen }) {
  const { t } = useTranslation()
  const { bridge = '' } = useParams()
  const { gate, error, retry } = useBridgeGate(`bridge:${bridge}` as BridgeProvider)
  if (gate.kind === 'ready') {
    // a failed refresh of a list that still has this bridge keeps the page and what was typed in it
    const notice = gate.failed ? <BridgeListError error={error} retry={retry} /> : undefined
    return <PullScreen key={gate.descriptor.provider} screen={screen} descriptor={gate.descriptor} notice={notice} />
  }
  return (
    <SettingsShell backTo={RouterPage.SETTINGS} title={t('settings.page.header')}>
      <div className="mx-auto flex w-full max-w-xl flex-col gap-2">
        <BridgeListStatus gate={gate} error={error} retry={retry} />
      </div>
    </SettingsShell>
  )
}
