import { useEffect, useId, useRef, useState, type FormEvent, type JSX } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router'
import type { AppPreviewDto } from '@/api/dto/apps'
import { RouterPage } from '@/app/router-pages'
import { OfflineNotice } from '@/components/OfflineNotice'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useAccessState } from '@/features/user/queries'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { isAppsAllowHttpEnabled } from '@/lib/config'
import { AppApproval, notificationsAcknowledgement, type AppApprovalFacts } from './AppApproval'
import { AppAddress, AppIdentity } from './AppIdentity'
import { appRefusalOf } from './errors'
import { useAppInstall, usePreviewApp } from './queries'

interface Shown {
  preview: AppPreviewDto
  changed: boolean
}

// One popup, two steps: the address, then the consent for what its preview
// showed. Closing it drops both.
export function InstallByAddressDialog({ onClose }: { onClose: () => void }): JSX.Element {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const online = useOnline()
  const { state } = useAccessState()
  const previewApp = usePreviewApp()
  const install = useAppInstall()
  const inputId = useId()
  const formId = useId()
  const input = useRef<HTMLInputElement>(null)
  const body = useRef<HTMLDivElement>(null)
  const [address, setAddress] = useState('')
  const [shown, setShown] = useState<Shown | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [installError, setInstallError] = useState<string | null>(null)
  const [actions, setActions] = useState<HTMLDivElement | null>(null)

  const readonly = state === 'readonly'
  const allowHttp = isAppsAllowHttpEnabled()
  const url = address.trim()
  const confirming = shown !== null && shown.preview.existingId === ''

  // The step's own content replaces the other's, so focus follows it rather
  // than falling to the dialog's edge.
  useEffect(() => {
    if (confirming) {
      body.current?.focus()
    } else {
      input.current?.focus()
    }
  }, [confirming])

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

  const continueDisabled = !online || readonly || url === '' || previewApp.isPending || install.isPending

  const onContinue = (e: FormEvent) => {
    e.preventDefault()
    if (continueDisabled) {
      return
    }
    setShown(null)
    setInstallError(null)
    runPreview(url, false)
  }

  // Submits the previewed origin and the facts on screen, never the field's
  // current text: the user approves only what the preview showed.
  const onAllow = (preview: AppPreviewDto, facts: AppApprovalFacts) => {
    if (!online) {
      return
    }
    setInstallError(null)
    install.mutate(
      { url: preview.origin, access: facts.access, notifications: facts.notifications, ...notificationsAcknowledgement(facts) },
      {
        onSuccess: (app) => void navigate(RouterPage.APP(app.id)),
        onError: (err) => {
          if (appRefusalOf(err) === 'manifest_changed') {
            runPreview(preview.origin, true)
            return
          }
          setInstallError(apiErrorMessage(err))
        },
      },
    )
  }

  const onNotNow = () => {
    // An install on its way still answers: leaving now would lose its refusal,
    // or bring this step back when the app turns out to have changed.
    if (install.isPending || install.isSuccess) {
      return
    }
    setShown(null)
    setInstallError(null)
  }

  const footer = confirming ? (
    // The consent's own Not now / Install land here, so it keeps its state and arming.
    <div ref={setActions} className={dialogActionsClass} />
  ) : (
    <div className={dialogActionsClass}>
      <Button type="button" variant="secondary" onClick={onClose}>
        {t('common.button.cancel.label')}
      </Button>
      {shown ? (
        // Asking again would only repeat the answer: the app is opened instead.
        <Button asChild>
          <Link to={RouterPage.APP(shown.preview.existingId)}>{t('apps.settings.address.open')}</Link>
        </Button>
      ) : (
        <Button type="submit" form={formId} disabled={continueDisabled}>
          {t('apps.settings.address.continue')}
        </Button>
      )}
    </div>
  )

  return (
    <ResponsiveDialog
      open
      caps
      fullScreen
      scrollBody
      initialFocus={input}
      onOpenChange={(open) => !open && onClose()}
      title={t('apps.settings.address.installCustom')}
      footer={footer}
    >
      <div ref={body} tabIndex={-1} className="flex flex-col gap-4 outline-none">
        <OfflineNotice />
        {shown && confirming ? (
          <>
            <AppIdentity app={{ ...shown.preview, isGlobal: false }} />
            <AppAddress origin={shown.preview.origin} />
            <AppApproval
              key={shown.preview.origin}
              embedded
              actionsTarget={actions}
              facts={{ ...factsOf(shown.preview), isGlobal: false }}
              allowLabel={t('apps.approval.install')}
              pending={install.isPending || install.isSuccess || previewApp.isPending || !online || readonly}
              changed={shown.changed}
              error={installError}
              onAllow={(facts) => onAllow(shown.preview, facts)}
              onNotNow={onNotNow}
            />
          </>
        ) : (
          <form id={formId} noValidate className="flex flex-col gap-2 px-1" onSubmit={onContinue}>
            <Label htmlFor={inputId}>{t('apps.settings.address.label')}</Label>
            <Input
              ref={input}
              id={inputId}
              type="url"
              inputMode="url"
              autoComplete="off"
              spellCheck={false}
              placeholder={t(allowHttp ? 'apps.settings.address.placeholderLocal' : 'apps.settings.address.placeholder')}
              value={address}
              disabled={readonly}
              onChange={(e) => {
                setAddress(e.target.value)
                setShown(null)
              }}
            />
            {error && <p className="text-sm text-destructive">{error}</p>}
            <p className="text-xs text-muted-foreground">
              {readonly ? t('apps.settings.address.readonly') : t(allowHttp ? 'apps.settings.address.hintLocal' : 'apps.settings.address.hint')}
            </p>
            {shown && (
              <p className="mt-2 rounded-lg bg-econumo-card px-3 py-2.5 text-sm">{t('apps.settings.address.existing')}</p>
            )}
          </form>
        )}
      </div>
    </ResponsiveDialog>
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
