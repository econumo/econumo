import { useId, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import * as importsApi from '@/api/imports'
import type { ImportCredentialKeyDto } from '@/api/dto/imports'
import { queryKeys } from '@/app/queryKeys'
import { CardField, cardFieldControlClass } from '@/components/CardField'
import { PasswordInput } from '@/components/PasswordInput'
import { dialogActionsClass } from '@/components/ResponsiveDialog'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { apiErrorMessage } from '@/lib/apiError'
import { MIN_PASSPHRASE_LENGTH, WrongPassphraseError, prepareKey, unlockKey } from '@/lib/importCrypto'
import { METRICS, trackEvent } from '@/lib/metrics'
import { isRefusal } from './deviceKey'

interface Props {
  /** null: no passphrase was chosen yet */
  wrapped: ImportCredentialKeyDto | null
  /** this device knows an earlier passphrase */
  stale: boolean
  /** `replaced`: a new passphrase took the place of a forgotten one, which ended every connection */
  onDone: (replaced: boolean) => void
  onCancel?: () => void
  /** on a card the field takes the color of the page */
  onCard?: boolean
}

/** Chooses the one passphrase of all bank connections, or unlocks this device with it. */
export function PassphraseStep({ wrapped, stale, onDone, onCancel, onCard }: Props) {
  const { t } = useTranslation()
  const online = useOnline()
  const queryClient = useQueryClient()
  const id = useId()
  const [known, setKnown] = useState({ wrapped, stale })
  const [forgotten, setForgotten] = useState(false)
  const [passphrase, setPassphrase] = useState('')
  const [repeated, setRepeated] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const choosing = known.wrapped === null || forgotten

  const switchTo = (next: { forgotten: boolean }) => {
    setForgotten(next.forgotten)
    setPassphrase('')
    setRepeated('')
    setError('')
  }

  const done = async (action: 'choose' | 'enter' | 'reset', saved?: ImportCredentialKeyDto) => {
    trackEvent(METRICS.BRIDGE_PASSPHRASE, { action })
    await queryClient.invalidateQueries({ queryKey: queryKeys.importLocalKey })
    // after this device's half: in between, a page would ask for the new passphrase again
    if (saved) {
      queryClient.setQueryData(queryKeys.importCredentialKey, saved)
    }
    if (action === 'reset') {
      await queryClient.invalidateQueries({ queryKey: queryKeys.importSources })
    }
    onDone(action === 'reset')
  }

  const choose = async () => {
    if (passphrase.length < MIN_PASSPHRASE_LENGTH) {
      setError(t('imports.simplefin.connect.errors.passphrase_short'))
      return
    }
    if (passphrase !== repeated) {
      setError(t('imports.simplefin.connect.errors.passphrase_mismatch'))
      return
    }
    const replaces = known.wrapped?.revision ?? 0
    const prepared = await prepareKey(passphrase)
    let saved: ImportCredentialKeyDto
    try {
      saved = await importsApi.setImportCredentialKey({ ...prepared.wrapped, replaces })
    } catch (err) {
      // the refusal does not say why
      const now = isRefusal(err) ? await importsApi.getImportCredentialKey() : null
      if (!now || now.revision === replaces) {
        throw err
      }
      queryClient.setQueryData(queryKeys.importCredentialKey, now)
      setKnown({ wrapped: now, stale: true })
      switchTo({ forgotten: false })
      return
    }
    await prepared.commit()
    await done(known.wrapped ? 'reset' : 'choose', saved)
  }

  // The key on the page may be a cached one: another device may have changed the passphrase since.
  const unlock = async (wrapped: ImportCredentialKeyDto) => {
    try {
      await unlockKey(passphrase, wrapped)
    } catch (err) {
      const now = err instanceof WrongPassphraseError ? await importsApi.getImportCredentialKey().catch(() => null) : null
      if (!now || now.wrappedDataKey === wrapped.wrappedDataKey) {
        throw err
      }
      setKnown({ wrapped: now, stale: true })
      await unlockKey(passphrase, now)
      queryClient.setQueryData(queryKeys.importCredentialKey, now)
    }
  }

  const submit = async () => {
    setError('')
    setBusy(true)
    try {
      if (choosing) {
        await choose()
      } else if (known.wrapped) {
        await unlock(known.wrapped)
        await done('enter')
      }
    } catch (err) {
      setError(err instanceof WrongPassphraseError ? t('imports.simplefin.unlock.wrong_passphrase') : apiErrorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  const text = known.wrapped === null ? 'choose_text' : forgotten ? 'forgotten_text' : known.stale ? 'changed_text' : 'enter_text'
  const field = (key: string, label: string, value: string, change: (value: string) => void) => (
    <CardField className={onCard ? 'bg-background' : undefined} label={label} htmlFor={`${id}-${key}`}>
      <PasswordInput
        id={`${id}-${key}`} value={value} disabled={busy} onChange={(e) => change(e.target.value)}
        autoComplete={choosing ? 'new-password' : 'current-password'} className={`${cardFieldControlClass} pr-8`}
      />
    </CardField>
  )
  return (
    <form
      className="flex flex-col gap-3 text-sm"
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <p>{t(`imports.institutions.passphrase.${text}`)}</p>
      {field('first', t(choosing ? 'imports.simplefin.connect.passphrase_new' : 'imports.simplefin.connect.passphrase_existing'), passphrase, setPassphrase)}
      {choosing ? field('second', t('imports.simplefin.connect.passphrase_confirm'), repeated, setRepeated) : null}
      {choosing ? <p className="px-1 text-xs text-muted-foreground">{t('imports.simplefin.connect.passphrase_help')}</p> : null}
      {error ? <p role="alert" className="text-destructive">{error}</p> : null}
      {known.wrapped ? (
        <button type="button" className="self-start text-econumo-link underline-offset-2 hover:underline disabled:opacity-50" disabled={busy} onClick={() => switchTo({ forgotten: !forgotten })}>
          {t(forgotten ? 'imports.institutions.passphrase.remembered' : 'imports.institutions.passphrase.forgotten')}
        </button>
      ) : null}
      <div className={onCancel ? dialogActionsClass : 'grid [&_button]:h-11'}>
        {onCancel ? <Button type="button" variant="secondary" onClick={onCancel}>{t('common.button.cancel.label')}</Button> : null}
        <Button type="submit" disabled={busy || !online || !passphrase}>
          {t(forgotten ? 'imports.institutions.passphrase.submit_new' : 'imports.institutions.question.continue')}
        </Button>
      </div>
    </form>
  )
}
