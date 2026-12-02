import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, Copy } from 'lucide-react'
import { Link } from 'react-router'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { useCreatePersonalToken } from '@/features/settings/security'
import { useOnline } from '@/hooks/useOnline'
import { copyText } from '@/lib/clipboard'
import { desktopExecutable, desktopMcpUrl } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'

function CopyBlock({ label, value, testId }: { label: string; value: string; testId: string }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex flex-col gap-1">
      <span className="text-sm">{label}</span>
      <div className="flex items-start gap-2 rounded-lg bg-econumo-card px-3 py-2">
        <pre data-testid={testId} className="min-w-0 flex-1 whitespace-pre-wrap break-all text-xs">{value}</pre>
        <Button type="button" size="sm" variant="secondary" onClick={() => void copyText(value).then(setCopied)}>
          {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
          {copied ? t('desktop.ai_connect.copied') : t('desktop.ai_connect.copy')}
        </Button>
      </div>
    </div>
  )
}

export function DesktopAiConnect({ compact = false }: { compact?: boolean }) {
  const { t } = useTranslation()
  const online = useOnline()
  const createToken = useCreatePersonalToken()
  const [token, setToken] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  const url = desktopMcpUrl()

  const create = () => {
    setFailed(false)
    createToken.mutate(
      { name: 'AI app', expiresAt: null, scope: 'full' },
      {
        onSuccess: (created) => {
          trackEvent(METRICS.DESKTOP_AI_TOKEN_CREATE)
          setToken(created.token)
        },
        onError: () => setFailed(true),
      },
    )
  }

  const executable = desktopExecutable()
  const desktopConfig = token
    ? `{\n  "mcpServers": {\n    "econumo": {\n      "command": ${JSON.stringify(executable)},\n      "args": ["mcp"],\n      "env": { "ECONUMO_TOKEN": ${JSON.stringify(token)} }\n    }\n  }\n}`
    : ''
  const codeCommand = token ? `claude mcp add --transport http econumo ${url} --header "Authorization: Bearer ${token}"` : ''

  return (
    <div data-testid="desktop-ai-connect" className="flex flex-col gap-3">
      {compact ? null : <p className="text-sm text-muted-foreground">{t('desktop.ai_connect.text')}</p>}
      {token ? null : (
        <div>
          <Button type="button" variant="secondary" disabled={!online || createToken.isPending} onClick={create}>
            {t('desktop.ai_connect.create')}
          </Button>
        </div>
      )}
      {failed ? <p role="alert" className="text-sm text-destructive">{t('desktop.ai_connect.failed')}</p> : null}
      {token ? (
        <>
          <p className="text-sm">{t('desktop.ai_connect.token_once')}</p>
          <CopyBlock label={t('desktop.ai_connect.token_label')} value={token} testId="desktop-ai-token" />
          {/* `econumo serve` in desktop mode has no app binary for Claude Desktop to start. */}
          {executable ? (
            <>
              <CopyBlock label={t('desktop.ai_connect.claude_desktop')} value={desktopConfig} testId="desktop-ai-config" />
              {compact ? null : <p className="text-xs text-muted-foreground">{t('desktop.ai_connect.claude_desktop_hint')}</p>}
            </>
          ) : null}
          <CopyBlock label={t('desktop.ai_connect.claude_code')} value={codeCommand} testId="desktop-ai-command" />
          <CopyBlock label={t('desktop.ai_connect.other_url')} value={url} testId="desktop-ai-url" />
          <CopyBlock label={t('desktop.ai_connect.other_header')} value={`Authorization: Bearer ${token}`} testId="desktop-ai-header" />
        </>
      ) : null}
      <Link to={RouterPage.SETTINGS_TOKENS} className="text-sm text-econumo-link underline-offset-2 hover:underline">
        {t('desktop.ai_connect.revoke_link')}
      </Link>
    </div>
  )
}
