import { useId, useState, type FormEvent, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import type { AppPreviewDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { isAppsAllowHttpEnabled } from '@/lib/config'
import { AppApproval, notificationsAcknowledgement, type AppApprovalFacts } from './AppApproval'
import { appRefusalOf } from './errors'
import { useAppInstall, usePreviewApp } from './queries'

interface Shown {
  preview: AppPreviewDto
  changed: boolean
}

export function InstallByAddress(): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const online = useOnline()
  const { state } = useAccessState()
  const previewApp = usePreviewApp()
  const install = useAppInstall()
  const inputId = useId()
  const [address, setAddress] = useState('')
  const [shown, setShown] = useState<Shown | null>(null)
  const [error, setError] = useState<string | null>(null)

  const readonly = state === 'readonly'
  const allowHttp = isAppsAllowHttpEnabled()
  const url = address.trim()

  const runPreview = (target: string, changed: boolean) => {
    setError(null)
    previewApp.mutate(target, {
      onSuccess: (preview) => setShown({ preview, changed }),
      onError: (err) => {
        setShown(null)
        setError(apiErrorMessage(err))
      },
    })
  }

  const onContinue = (e: FormEvent) => {
    e.preventDefault()
    if (!online || readonly || url === '' || previewApp.isPending || install.isPending) {
      return
    }
    setShown(null)
    runPreview(url, false)
  }

  // Submits the previewed origin and the facts on screen, never the field's
  // current text: the user approves only what the preview showed.
  const onAllow = (preview: AppPreviewDto, facts: AppApprovalFacts) => {
    if (!online) {
      return
    }
    setError(null)
    install.mutate(
      { url: preview.origin, access: facts.access, notifications: facts.notifications, ...notificationsAcknowledgement(facts) },
      {
        onSuccess: (app) => void navigate(RouterPage.APP(app.id)),
        onError: (err) => {
          if (appRefusalOf(err) === 'manifest_changed') {
            runPreview(preview.origin, true)
            return
          }
          setShown(null)
          setError(apiErrorMessage(err))
        },
      },
    )
  }

  return (
    <section className="flex flex-col gap-3">
      <h2 className="px-1 text-xs uppercase text-muted-foreground">{t('apps.settings.address.title')}</h2>
      <form noValidate className="flex flex-col gap-2 px-1" onSubmit={onContinue}>
        <Label htmlFor={inputId}>{t('apps.settings.address.label')}</Label>
        <div className="flex gap-2">
          <Input
            id={inputId}
            type="url"
            inputMode="url"
            autoComplete="off"
            spellCheck={false}
            placeholder={t(allowHttp ? 'apps.settings.address.placeholderLocal' : 'apps.settings.address.placeholder')}
            value={address}
            disabled={readonly}
            onChange={(e) => setAddress(e.target.value)}
          />
          <Button type="submit" variant="secondary" disabled={!online || readonly || url === '' || previewApp.isPending || install.isPending}>
            {t('apps.settings.address.continue')}
          </Button>
        </div>
        {error && <p className="text-sm text-destructive">{error}</p>}
        <p className="text-xs text-muted-foreground">
          {readonly ? t('apps.settings.address.readonly') : t(allowHttp ? 'apps.settings.address.hintLocal' : 'apps.settings.address.hint')}
        </p>
      </form>
      {shown && shown.preview.existingId !== '' && (
        <div className="flex items-center gap-3 rounded-lg bg-econumo-card px-3 py-2.5">
          <p className="min-w-0 flex-1 text-sm">{t('apps.settings.address.existing')}</p>
          <Button asChild variant="secondary" size="sm">
            <Link to={RouterPage.APP(shown.preview.existingId)}>{t('apps.settings.address.open')}</Link>
          </Button>
        </div>
      )}
      {shown && shown.preview.existingId === '' && (
        <AppApproval
          key={shown.preview.origin}
          facts={{ ...factsOf(shown.preview), isGlobal: false }}
          allowLabel={t('apps.approval.install')}
          pending={install.isPending || install.isSuccess || previewApp.isPending || !online}
          changed={shown.changed}
          onAllow={(facts) => onAllow(shown.preview, facts)}
          onNotNow={() => setShown(null)}
        />
      )}
    </section>
  )
}

function factsOf(preview: AppPreviewDto): Omit<AppApprovalFacts, 'isGlobal'> {
  return {
    name: preview.name,
    description: preview.description,
    logo: preview.logo,
    icon: preview.icon,
    origin: preview.origin,
    access: preview.access,
    notifications: preview.notifications,
  }
}
