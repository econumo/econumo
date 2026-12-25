import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'

export const connectorRowClass = 'flex w-full items-center gap-3 rounded-lg bg-econumo-card px-4 py-3 text-left text-sm hover:bg-econumo-hover disabled:cursor-default disabled:opacity-60 disabled:hover:bg-econumo-card'

export function ConnectorRowBody({ name, sub, via, logo, tone = 'text-muted-foreground' }: { name: string; sub?: string; via?: string; logo?: string; tone?: string }) {
  const { t } = useTranslation()
  return (
    <>
      <span aria-hidden="true" className="flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-lg bg-background text-base text-muted-foreground">
        {logo ? <img src={logo} alt="" className="size-full object-contain" /> : ([...name][0] ?? '').toUpperCase()}
      </span>
      <span className="min-w-0 flex-1">
        <span className="block truncate">{name}</span>
        {via ? <span className="block truncate text-xs text-muted-foreground">{t('imports.institutions.via', { name: via })}</span> : null}
        {sub ? <span className={`block truncate text-xs ${tone}`}>{sub}</span> : null}
      </span>
      <ChevronRight className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </>
  )
}
