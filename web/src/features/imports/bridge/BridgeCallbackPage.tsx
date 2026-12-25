import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { copyText } from '@/lib/clipboard'
import { offerCallback } from './callback'

// React's strict mode mounts twice, and only the first offer of an address is taken.
const offers = new Map<string, Promise<boolean>>()

function offerOnce(address: string): Promise<boolean> {
  const offer = offers.get(address) ?? offerCallback(address)
  offers.set(address, offer)
  return offer
}

/** Where a bank's own sign-in page sends the user back. Rendered without the rest of the app: the
 *  address holds a one-time code, so nothing here loads data, analytics or the router. */
export function BridgeCallbackPage({ address }: { address: string }) {
  const { t } = useTranslation()
  const [taken, setTaken] = useState<boolean | null>(null)
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    let mounted = true
    void offerOnce(address).then((result) => {
      if (mounted) {
        setTaken(result)
      }
    })
    return () => {
      mounted = false
    }
  }, [address])

  if (taken === null) {
    return null
  }
  return (
    <main className="mx-auto flex min-h-dvh max-w-md flex-col justify-center gap-4 p-6 text-sm">
      <h1 className="text-xl">{t(taken ? 'imports.institutions.callback.taken_title' : 'imports.institutions.callback.title')}</h1>
      {taken ? (
        <p>{t('imports.institutions.callback.taken_text')}</p>
      ) : (
        <>
          <p>{t('imports.institutions.callback.text')}</p>
          <code className="rounded-lg bg-econumo-card px-4 py-3 text-xs break-all">{address}</code>
          <Button type="button" className="h-11" onClick={() => void copyText(address).then(setCopied)}>
            {t(copied ? 'imports.institutions.callback.copied' : 'imports.institutions.callback.copy')}
          </Button>
          <p role="alert" className="rounded-lg bg-amber-500/10 px-4 py-3 text-amber-800 dark:text-amber-200">{t('imports.institutions.callback.warning')}</p>
        </>
      )}
    </main>
  )
}
