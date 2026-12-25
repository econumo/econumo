import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import * as importsApi from '@/api/imports'
import { queryKeys } from '@/app/queryKeys'
import { CardField, cardFieldControlClass } from '@/components/CardField'
import { Checkbox } from '@/components/ui/checkbox'
import { PasswordInput } from '@/components/PasswordInput'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { MIN_PASSPHRASE_LENGTH, WrongPassphraseError, encryptCredential, prepareKey, unlockKey } from '@/lib/importCrypto'
import type { ImportSourceDto } from '@/api/dto/imports'
import { isRefusal } from './bridge/deviceKey'
import type { PullProviderDescriptor } from './providers'
import type { ImportKeyState } from './useImportKey'
import { useClaimSetupToken, useCreateImportSource, useSetImportCredentialKey } from './queries'

// the form is itself a card, so its fields take the page background
const onCard = 'bg-background'

interface Attempt {
  token: string | null
  accessUrl: string | null
  passphrase: string | null
  prepared: Awaited<ReturnType<typeof prepareKey>> | null
  keyAcked: boolean
}

const freshAttempt = (): Attempt => ({ token: null, accessUrl: null, passphrase: null, prepared: null, keyAcked: false })

// The whole connect flow, in order: (1) unlock an existing key here, which
// sends nothing, so a wrong passphrase never spends the one-time token;
// (2) claim the setup token (the server returns the access URL and forgets
// it); (3) only then, when a new key is needed, send it and store it on this
// device once the server has it; (4) encrypt the URL here and store only the
// ciphertext. A press after a failure resumes where the last one stopped: the
// claimed URL and an acknowledged or prepared key are kept for the same token
// and passphrase. The parent gets the source the server saved, never the
// access URL, which is not persisted.
export function PullSourceConnect({ descriptor, keyState, onConnected, onHold, onCancel, onDisconnect, disconnecting = false, reconnect = false }: {
  descriptor: PullProviderDescriptor
  keyState: Exclude<ImportKeyState, { status: 'loading' } | { status: 'error' }>
  onConnected: (source: ImportSourceDto) => void
  // true while a submit runs, or after this attempt saved a key or spent the one-time token: the key
  // state may change under the form (none turns locked), and the parent must keep it mounted regardless
  onHold?: (held: boolean) => void
  onCancel?: () => void
  // a source that cannot be reconnected (its token is lost) must still be removable
  onDisconnect?: () => void
  disconnecting?: boolean
  reconnect?: boolean
}) {
  const { t } = useTranslation()
  const online = useOnline()
  const queryClient = useQueryClient()
  const claim = useClaimSetupToken()
  const setKey = useSetImportCredentialKey()
  const create = useCreateImportSource({ handlesOwnErrors: true })
  const [setupToken, setSetupToken] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [confirm, setConfirm] = useState('')
  const [resetKey, setResetKey] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const attempt = useRef<Attempt>(freshAttempt())
  const holdRef = useRef(onHold)
  holdRef.current = onHold
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      attempt.current = freshAttempt()
      holdRef.current?.(false)
    }
  }, [])

  // once the server took a key from this form, this device holds it, though keyState reads
  // locked until the parent refreshes it: a retry asks only for what is still missing
  const [keySaved, setKeySaved] = useState(false)
  const locked = keyState.status === 'locked' && !keySaved
  const needsNewKey = !keySaved && (keyState.status === 'none' || (locked && resetKey))
  const needsPassphrase = needsNewKey || locked

  // The field switches between the old passphrase and a new one, so what was typed goes, and
  // so does a key prepared from it; a claimed access URL stays with its token.
  const toggleReset = (on: boolean) => {
    setResetKey(on)
    setPassphrase('')
    setConfirm('')
    setError(null)
    attempt.current.prepared = null
    attempt.current.passphrase = null
  }

  const submit = async () => {
    setError(null)
    if (!setupToken.trim()) {
      setError(t('imports.simplefin.connect.errors.token_required'))
      return
    }
    if (locked && !resetKey && !passphrase) {
      setError(t('imports.simplefin.unlock.wrong_passphrase'))
      return
    }
    if (needsNewKey && passphrase.length < MIN_PASSPHRASE_LENGTH) {
      setError(t('imports.simplefin.connect.errors.passphrase_short'))
      return
    }
    if (needsNewKey && passphrase !== confirm) {
      setError(t('imports.simplefin.connect.errors.passphrase_mismatch'))
      return
    }
    const current = attempt.current
    const token = setupToken.trim()
    setBusy(true)
    onHold?.(true)
    let connected = false
    try {
      if (!current.keyAcked && keyState.status === 'locked' && !resetKey) {
        await unlockKey(passphrase, keyState.wrapped)
      }
      let accessUrl = current.token === token ? current.accessUrl : null
      if (accessUrl === null) {
        accessUrl = await claim.mutateAsync({ setupToken: token, provider: descriptor.provider })
        current.token = token
        current.accessUrl = accessUrl
      }
      if (needsNewKey && !current.keyAcked) {
        if (current.passphrase !== passphrase) {
          current.prepared = null
        }
        current.passphrase = passphrase
        current.prepared ??= await prepareKey(passphrase)
        const replaces = keyState.status === 'none' ? 0 : keyState.wrapped.revision
        try {
          await setKey.mutateAsync({ ...current.prepared.wrapped, replaces })
        } catch (err) {
          // another device may have set a passphrase first; the refusal does not say why
          const now = isRefusal(err) ? await importsApi.getImportCredentialKey() : null
          if (!now || now.revision === replaces) {
            throw err
          }
          toggleReset(false)
          queryClient.setQueryData(queryKeys.importCredentialKey, now)
          setError(t('imports.institutions.passphrase.changed_text'))
          return
        }
        await current.prepared.commit()
        current.keyAcked = true
        current.prepared = null
        current.passphrase = null
        setKeySaved(true)
      }
      const credentialCiphertext = await encryptCredential(accessUrl)
      const saved = await create.mutateAsync({ provider: descriptor.provider, name: descriptor.name, credentialCiphertext })
      connected = true
      onConnected(saved)
    } catch (err) {
      setError(err instanceof WrongPassphraseError ? t('imports.simplefin.unlock.wrong_passphrase') : apiErrorMessage(err))
    } finally {
      setBusy(false)
      // an unmounted form (a disconnect, a route change) has already released its hold
      if (!connected && mounted.current) {
        onHold?.(current.keyAcked || current.accessUrl !== null)
      }
    }
  }

  return (
    <form
      className="flex flex-col gap-4 rounded-lg bg-econumo-card px-4 py-4 text-sm"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="flex flex-col gap-2">
        <p className="text-muted-foreground">{t(reconnect ? 'imports.simplefin.connect.reconnect_intro' : 'imports.simplefin.intro', { name: descriptor.name })}</p>
        <p className="text-xs text-muted-foreground">{t('imports.simplefin.disclaimer', { name: descriptor.name })}</p>
      </div>
      <div className="flex flex-col gap-1.5">
        <CardField className={onCard} label={t('imports.simplefin.connect.token_label')} htmlFor="pull-token">
          <Textarea
            id="pull-token" rows={3} value={setupToken} disabled={busy}
            onChange={(e) => {
              setSetupToken(e.target.value)
              if (attempt.current.token !== e.target.value.trim()) {
                attempt.current.token = null
                attempt.current.accessUrl = null
              }
            }}
            className={`${cardFieldControlClass} min-h-16 resize-none break-all`}
            placeholder={descriptor.site ? t('imports.simplefin.connect.token_placeholder') : undefined}
          />
        </CardField>
        {descriptor.site ? (
          <TokenHelp site={descriptor.site} label={`${descriptor.name} Bridge`} text={t('imports.simplefin.connect.token_help', { bridge: '\u0000' })} />
        ) : (
          <p className="px-1 text-xs text-muted-foreground">{t('imports.simplefin.connect.token_help_bridge', { name: descriptor.name })}</p>
        )}
      </div>
      {locked ? (
        <div className="flex flex-col gap-1">
          <label className="flex items-center gap-2">
            <Checkbox checked={resetKey} disabled={busy} onCheckedChange={(v) => toggleReset(v === true)} />
            {t('imports.simplefin.connect.forgot_passphrase')}
          </label>
          {resetKey ? <p className="text-xs text-muted-foreground">{t('imports.simplefin.connect.forgot_passphrase_note')}</p> : null}
        </div>
      ) : null}
      {needsPassphrase ? (
        <div className="flex flex-col gap-1.5">
          <CardField
            className={onCard}
            label={t(needsNewKey ? 'imports.simplefin.connect.passphrase_new' : 'imports.simplefin.connect.passphrase_existing')}
            htmlFor="pull-passphrase"
          >
            <PasswordInput
              id="pull-passphrase" value={passphrase} disabled={busy}
              onChange={(e) => {
                setPassphrase(e.target.value)
                attempt.current.prepared = null
                attempt.current.passphrase = null
              }}
              autoComplete="new-password" className={`${cardFieldControlClass} pr-8`}
            />
          </CardField>
          {needsNewKey ? (
            <>
              <CardField className={onCard} label={t('imports.simplefin.connect.passphrase_confirm')} htmlFor="pull-passphrase-confirm">
                <PasswordInput
                  id="pull-passphrase-confirm" value={confirm} disabled={busy} onChange={(e) => setConfirm(e.target.value)}
                  autoComplete="new-password" className={`${cardFieldControlClass} pr-8`}
                />
              </CardField>
              <p className="px-1 text-xs text-muted-foreground">{t('imports.simplefin.connect.passphrase_help')}</p>
            </>
          ) : null}
        </div>
      ) : null}
      {error ? <p role="alert" className="text-destructive">{error}</p> : null}
      <div className="flex flex-col gap-2 sm:flex-row-reverse sm:justify-start">
        <Button type="submit" className="h-11 sm:min-w-40" disabled={busy || !online}>
          {t(locked && resetKey ? 'imports.simplefin.connect.submit_reset' : reconnect ? 'imports.simplefin.connect.submit_reconnect' : 'imports.simplefin.connect.submit')}
        </Button>
        {onCancel ? <Button type="button" variant="secondary" className="h-11" disabled={busy} onClick={onCancel}>{t('common.button.cancel.label')}</Button> : null}
      </div>
      {onDisconnect ? (
        <div className="flex justify-center pt-2">
          <Button type="button" variant="ghost" className="text-destructive hover:text-destructive" disabled={busy || disconnecting || !online} onClick={onDisconnect}>
            {t('imports.simplefin.disconnect_full', { name: descriptor.name })}
          </Button>
        </div>
      ) : null}
    </form>
  )
}

// The catalogue holds {bridge} where the link goes, so every language places it itself.
function TokenHelp({ site, label, text }: { site: string; label: string; text: string }) {
  const [before, after = ''] = text.split('\u0000')
  return (
    <p className="px-1 text-xs text-muted-foreground">
      {before}
      <a href={site} target="_blank" rel="noopener" className="text-econumo-link underline-offset-2 hover:underline">{label}</a>
      {after}
    </p>
  )
}
