import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ExternalLink, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogTitle } from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { queryKeys } from '@/app/queryKeys'
import { METRICS, trackEvent } from '@/lib/metrics'
import { useBillingPortalStore } from './billingPortalStore'

// The portal announces itself with `ready` once its page runs framed. A portal
// that never does (an older one still refusing to be framed, a blocked cookie)
// leaves a blank frame, so after this long the dialog offers the tab instead.
const READY_TIMEOUT_MS = 10_000

type PortalMessage = { source: 'econumo-billing'; type: 'ready' | 'close' | 'paid' }

function portalMessage(data: unknown): PortalMessage | null {
  if (typeof data !== 'object' || data === null) return null
  const record = data as Record<string, unknown>
  if (record.source !== 'econumo-billing') return null
  return record.type === 'ready' || record.type === 'close' || record.type === 'paid' ? (record as PortalMessage) : null
}

function originOf(url: string): string | null {
  try {
    return new URL(url).origin
  } catch {
    return null
  }
}

export function BillingPortalDialog() {
  const url = useBillingPortalStore((s) => s.url)
  const close = useBillingPortalStore((s) => s.close)
  const queryClient = useQueryClient()

  // A purchase changes this user's or a partner's access: refetch what the
  // banners and Settings read, on the portal's word and again on close.
  const refreshAccess = () => {
    void queryClient.invalidateQueries({ queryKey: queryKeys.user })
    void queryClient.invalidateQueries({ queryKey: queryKeys.billingAccess })
    void queryClient.invalidateQueries({ queryKey: queryKeys.connections })
  }

  const onOpenChange = (open: boolean) => {
    if (open) return
    close()
    refreshAccess()
  }

  return (
    <Dialog open={url !== null} onOpenChange={onOpenChange}>
      {url !== null && (
        <PortalFrame key={url} url={url} onClose={() => onOpenChange(false)} onPaid={refreshAccess} />
      )}
    </Dialog>
  )
}

function PortalFrame({ url, onClose, onPaid }: { url: string; onClose: () => void; onPaid: () => void }) {
  const { t } = useTranslation()
  const [ready, setReady] = useState(false)
  const [stalled, setStalled] = useState(false)
  const origin = originOf(url)

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (origin === null || event.origin !== origin) return
      const message = portalMessage(event.data)
      if (message?.type === 'ready') setReady(true)
      if (message?.type === 'paid') onPaid()
      if (message?.type === 'close') onClose()
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [origin, onClose, onPaid])

  useEffect(() => {
    if (ready) return
    const timer = window.setTimeout(() => setStalled(true), READY_TIMEOUT_MS)
    return () => window.clearTimeout(timer)
  }, [ready])

  const openInTab = () => {
    trackEvent(METRICS.SUBSCRIPTION_PORTAL_NEW_TAB, { stalled: stalled && !ready })
    window.open(url, '_blank', 'noopener')
    onClose()
  }

  return (
    <DialogContent
      showCloseButton={false}
      className="inset-0 top-0 left-0 flex h-dvh w-screen max-w-none translate-x-0 translate-y-0 flex-col gap-0 rounded-none p-0 ring-0 sm:max-w-none data-open:zoom-in-100 data-closed:zoom-out-100"
    >
      <div className="flex shrink-0 items-center gap-2 border-b px-4 py-2 pt-[max(0.5rem,env(safe-area-inset-top))]">
        <DialogTitle className="min-w-0 flex-1 truncate">{t('subscription.portal.title')}</DialogTitle>
        <DialogDescription className="sr-only">{t('subscription.portal.description')}</DialogDescription>
        <Button type="button" variant="ghost" size="sm" onClick={openInTab}>
          <ExternalLink />
          <span className="max-sm:sr-only">{t('subscription.portal.new_tab')}</span>
        </Button>
        <Button type="button" variant="ghost" size="icon-sm" onClick={onClose} aria-label={t('subscription.portal.close')}>
          <X />
        </Button>
      </div>
      <div className="relative min-h-0 grow">
        <iframe
          src={url}
          title={t('subscription.portal.title')}
          // Paddle's checkout is a frame inside this one; wallets and 3-D
          // Secure need the Payment Request permission at every level.
          allow="payment"
          className="absolute inset-0 size-full border-0 bg-background"
        />
        {!ready && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-4 bg-background p-6 text-center">
            {stalled ? (
              <>
                <p className="max-w-sm text-muted-foreground">{t('subscription.portal.stalled')}</p>
                <Button type="button" onClick={openInTab}>
                  <ExternalLink />
                  {t('subscription.portal.new_tab')}
                </Button>
              </>
            ) : (
              <Spinner className="size-6" />
            )}
          </div>
        )}
      </div>
    </DialogContent>
  )
}
