import { useTranslation } from 'react-i18next'
import { CopyAddress } from '@/components/CopyAddress'
import { Label } from '@/components/ui/label'
import { METRICS, trackEvent } from '@/lib/metrics'

// The address of the app's own MCP server, for the user to add to an assistant.
// Information only: connecting and disconnecting happen in the assistant and
// under Connected apps.
export function AppMcpSection({ address }: { address: string }) {
  const { t } = useTranslation()
  return (
    <div className="flex flex-col gap-2">
      <Label asChild>
        <h3>{t('apps.mcp.title')}</h3>
      </Label>
      <CopyAddress
        address={address}
        copyLabel={t('apps.mcp.copy')}
        copiedLabel={t('apps.mcp.copied')}
        onCopied={() => trackEvent(METRICS.APP_MCP_URL_COPY)}
      />
      <p className="px-1 text-xs text-muted-foreground">{t('apps.mcp.hint')}</p>
    </div>
  )
}
