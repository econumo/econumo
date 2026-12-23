import { Check, Copy } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { useCopy } from '@/hooks/useCopy'
import { METRICS, trackEvent } from '@/lib/metrics'

// The address of the app's own MCP server, for the user to add to an assistant.
// Information only: connecting and disconnecting happen in the assistant and
// under Connected apps.
export function AppMcpSection({ address }: { address: string }) {
  const { t } = useTranslation()
  const { copied, copy } = useCopy(address, () => trackEvent(METRICS.APP_MCP_URL_COPY))
  const label = copied ? t('apps.mcp.copied') : t('apps.mcp.copy')
  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3>{t('apps.mcp.title')}</h3>
      </Label>
      <div className="flex items-center justify-between gap-4 rounded-lg bg-econumo-card px-4 py-3.5">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="select-text text-sm [overflow-wrap:anywhere]">{address}</span>
          <span className="text-xs text-muted-foreground">{t('apps.mcp.hint')}</span>
        </div>
        <Button type="button" size="icon" variant="ghost" className="-mr-2 shrink-0" aria-label={label} title={label} onClick={() => void copy()}>
          {copied ? <Check className="size-5" /> : <Copy className="size-5" />}
        </Button>
      </div>
    </div>
  )
}
