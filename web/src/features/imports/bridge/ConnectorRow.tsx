import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Wallet } from 'lucide-react'
import { pluralPick } from '@/lib/plural'

const lookClass = 'w-full rounded-lg bg-econumo-card text-sm hover:bg-econumo-hover disabled:cursor-default disabled:opacity-60 disabled:hover:bg-econumo-card'
export const connectorRowClass = `flex items-center gap-3 px-4 py-3 text-left ${lookClass}`
export const connectorTileClass = `flex h-full flex-col items-center gap-2 px-2 py-4 text-center ${lookClass}`

/** Apple does not let others use its Wallet logo. */
export const walletIcon = <Wallet className="size-5" />

interface IconProps { name: string; logo?: string; icon?: ReactNode }

function ConnectorIcon({ name, logo, icon }: IconProps) {
  return (
    <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-background text-base text-muted-foreground">
      {icon ?? (logo ? <img src={logo} alt="" className="size-full object-contain" /> : ([...name][0] ?? '').toUpperCase())}
    </span>
  )
}

export function ConnectorRowBody({ name, sub, via, where, logo, icon, tone = 'text-muted-foreground' }: IconProps & { sub?: string; via?: string; where?: string; tone?: string }) {
  const { t } = useTranslation()
  const source = via ? t('imports.institutions.via', { name: via }) : where
  return (
    <>
      <ConnectorIcon name={name} logo={logo} icon={icon} />
      <span className="min-w-0 flex-1">
        <span className="block truncate">{name}</span>
        {source ? <span className="block truncate text-xs text-muted-foreground">{source}</span> : null}
        {sub ? <span className={`block truncate text-xs ${tone}`}>{sub}</span> : null}
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </>
  )
}

/** `lines` go under the name, the empty ones left out. */
export function ConnectorTileBody({ name, logo, icon, lines = [] }: IconProps & { lines?: string[] }) {
  return (
    <>
      <ConnectorIcon name={name} logo={logo} icon={icon} />
      <span className="w-full min-w-0">
        <span className="line-clamp-2 break-words">{name}</span>
        {lines.filter((l) => l !== '').map((l) => <span key={l} className="line-clamp-2 text-xs break-words text-muted-foreground">{l}</span>)}
      </span>
    </>
  )
}

/** Names up to two countries and counts more: a tile has no room for a list. */
export function useCountriesText(): (codes?: string[]) => string {
  const { t, i18n } = useTranslation()
  return (codes = []) => {
    if (codes.length > 2) {
      return pluralPick(t('imports.institutions.countries'), codes.length, i18n.language)
    }
    const names = new Intl.DisplayNames([i18n.language], { type: 'region', style: 'short' })
    return new Intl.ListFormat(i18n.language, { type: 'conjunction' }).format(codes.map((c) => names.of(c) ?? c))
  }
}
