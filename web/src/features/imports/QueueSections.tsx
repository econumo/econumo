import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { toast } from 'sonner'
import type { ImportCardDto, ImportFailedEventDto, ImportQueuedEventDto } from '@/api/dto/imports'
import { useUiStore } from '@/app/uiStore'
import { Button } from '@/components/ui/button'
import { useOnline } from '@/hooks/useOnline'
import { useAccounts } from '@/features/accounts/queries'
import { apiErrorMessage } from '@/lib/apiError'
import { formatDateTime, parseDateTime } from '@/lib/datetime'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { codeCurrency, type CurrencyLike, type MoneyFormatter } from '@/lib/money'
import { useCurrencies } from '@/features/currencies/queries'
import { sub } from '@/lib/decimal'
import { MapAccountDialog } from './MapAccountDialog'
import { sourceDescriptor, isBankProvider, sourceDisplayName } from './providers'
import { useBridges } from './useBridges'
import { useDiscardImportEvent, useIgnoreImportAccount, useImportSources, useRetryImportEvent, useSkipQueuedEvent, useUnskipQueuedEvent } from './queries'
import { useBankAccountName, useKnownBankName } from './useBankAccountName'

function groupByCard(rows: ImportQueuedEventDto[]): Map<string, ImportQueuedEventDto[]> {
  const out = new Map<string, ImportQueuedEventDto[]>()
  for (const row of rows) {
    const key = `${row.sourceId} ${row.externalAccountId}`
    out.set(key, [...(out.get(key) ?? []), row])
  }
  return out
}

function reasonText(t: TFunction, row: ImportQueuedEventDto, pull: boolean): string {
  return row.reason === 'no_rate'
    ? t('imports.queue.reason.no_rate', { currency: row.currency })
    : row.reason === 'account_deleted'
      ? t('imports.queue.reason.account_deleted')
      : row.reason === 'no_access'
        ? t('imports.queue.reason.no_access')
        : pull
          ? t('imports.queue.reason.unmapped_account')
          : t('imports.queue.reason.unmapped')
}

// Where a pull row came from: two bridges can each report an account with the same id, so the
// source's name is what tells their rows apart. A row whose source is not known (yet) keeps
// the card wording every row had before pull sources got their own.
function usePullOrigin(row: ImportQueuedEventDto): { pull: boolean; source: string; account: string } {
  const { t } = useTranslation()
  const bankName = useBankAccountName()
  const { data: sources = [] } = useImportSources()
  const { bridges } = useBridges()
  const source = sources.find((s) => s.id === row.sourceId)
  if (!source || !isBankProvider(source.provider)) {
    return { pull: false, source: '', account: '' }
  }
  return {
    pull: true,
    source: sourceDisplayName(t, source, sourceDescriptor(source, bridges)),
    account: bankName(source, row.externalAccountId),
  }
}

// a queue row carries only the ISO code: a currency Econumo knows by that code is
// shown like every other amount (its symbol, the user's number format), any
// other one is labelled by its code
function rowAmount(money: MoneyFormatter, r: ImportQueuedEventDto, currencies: CurrencyLike[] | undefined): string {
  const known = currencies?.find((c) => c.code === r.currency)
  const format = (amount: string) => money.exact(amount, known ?? codeCurrency(r.currency), { extraDigits: true })
  return r.type === 'expense' ? format(sub('0', r.amount)) : money.signed(r.amount, format)
}

function QueueRow({ row, action, cardName }: { row: ImportQueuedEventDto; action: ReactNode; cardName?: string }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const { data: currencies } = useCurrencies()
  const openTransactionModal = useUiStore((s) => s.openTransactionModal)
  const origin = usePullOrigin(row)
  const pull = origin.pull
  const review = () =>
    openTransactionModal({
      importQueued: {
        linkId: row.linkId, type: row.type, accountId: row.accountId, amount: row.amount, currency: row.currency, payee: row.payee, date: row.postedAt, pull,
        ...(pull ? { origin: `${origin.source} · ${origin.account}` } : {}),
      },
    })
  return (
    <div className="flex items-center gap-3 rounded-lg bg-econumo-card px-4 py-3 text-sm">
      <button type="button" className="min-w-0 flex-1 text-left" title={t('imports.queue.import')} onClick={review}>
        <span className="block truncate font-medium">{row.payee}</span>
        <span className="block text-xs text-muted-foreground">
          {cardName ? `${pull ? origin.account : cardName} · ` : ''}{formatDateTime(parseDateTime(row.postedAt))} · {reasonText(t, row, pull)}
        </span>
      </button>
      <div className={`shrink-0 ${row.type === 'expense' ? 'text-expense' : 'text-income'}`}>{rowAmount(money, row, currencies)}</div>
      {action}
    </div>
  )
}

function GroupHeading({ row }: { row: ImportQueuedEventDto }) {
  const origin = usePullOrigin(row)
  // wraps rather than truncates: on a phone the end that would be cut is the source's name,
  // the only thing telling two bridges' same-named accounts apart
  return <span className="min-w-0 flex-1 break-words font-medium">{origin.pull ? `${origin.account} · ${origin.source}` : row.externalAccountId}</span>
}

export function ToReviewSection({ queued }: { queued: ImportQueuedEventDto[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const { data: sources = [] } = useImportSources()
  const { data: accounts = [] } = useAccounts()
  const skip = useSkipQueuedEvent()
  const ignore = useIgnoreImportAccount()
  const knownName = useKnownBankName()
  const [mapTarget, setMapTarget] = useState<{ sourceId: string; card: ImportCardDto } | null>(null)
  const onError = (err: unknown) => toast.error(apiErrorMessage(err))

  const sourceOf = (row: ImportQueuedEventDto) => sources.find((s) => s.id === row.sourceId)
  const cardOf = (row: ImportQueuedEventDto): ImportCardDto =>
    // a queued row is already in the ledger, so the stand-in counts it: it has synced
    sourceOf(row)?.cards.find((c) => c.externalAccountId === row.externalAccountId) ?? {
      externalAccountId: row.externalAccountId, externalName: row.externalAccountId, externalCurrency: row.currency,
      state: 'unmapped', accountId: '', queuedCount: 1, tapCount: 1, lastSeenAt: '',
    }
  const accountName = (id: string) => accounts.find((a) => a.id === id)?.name ?? ''

  return (
    <div className="flex flex-col gap-2">
      {[...groupByCard(queued).entries()].map(([key, rows]) => {
        const first = rows[0]
        const card = cardOf(first)
        const state = card.state
        const ns = isBankProvider(sourceOf(first)?.provider) ? 'imports.simplefin.accounts' : 'imports.apple_wallet.cards'
        return (
          <div key={key} className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2 px-1 pt-2 text-sm">
              <GroupHeading row={first} />
              {state === 'unmapped' ? (
                <span className="flex shrink-0 gap-3">
                  <button type="button" className="text-econumo-link underline-offset-2 hover:underline disabled:opacity-50" disabled={!online} onClick={() => setMapTarget({ sourceId: first.sourceId, card })}>
                    {t(`${ns}.map`)}
                  </button>
                  <button type="button" className="text-muted-foreground underline-offset-2 hover:underline disabled:opacity-50"
                    disabled={!online || (ignore.isPending && ignore.variables?.sourceId === first.sourceId && ignore.variables?.externalAccountId === first.externalAccountId)}
                    onClick={() => ignore.mutate({ sourceId: first.sourceId, externalAccountId: first.externalAccountId, externalName: knownName(sourceOf(first), first.externalAccountId) }, { onError })}>
                    {t('imports.apple_wallet.cards.ignore')}
                  </button>
                </span>
              ) : first.accountId ? (
                <span className="text-xs text-muted-foreground">{accountName(first.accountId)}</span>
              ) : null}
            </div>
            {rows.map((r) => (
              <QueueRow
                key={r.linkId}
                row={r}
                action={
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    aria-label={`${t('imports.queue.skip')} ${r.payee}`}
                    disabled={!online || (skip.isPending && skip.variables === r.linkId)}
                    onClick={() => skip.mutate(r.linkId, { onError })}
                  >
                    {t('imports.queue.skip')}
                  </Button>
                }
              />
            ))}
          </div>
        )
      })}
      <MapAccountDialog
        sourceId={mapTarget?.sourceId ?? ''}
        provider={sources.find((s) => s.id === mapTarget?.sourceId)?.provider}
        card={mapTarget?.card ?? null}
        onClose={() => setMapTarget(null)}
      />
    </div>
  )
}

export function SkippedSection({ skipped }: { skipped: ImportQueuedEventDto[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const unskip = useUnskipQueuedEvent()
  const onError = (err: unknown) => toast.error(apiErrorMessage(err))
  return (
    <div className="flex flex-col gap-2">
      {skipped.map((r) => (
        <QueueRow
          key={r.linkId}
          row={r}
          cardName={r.externalAccountId}
          action={
            <Button
              type="button"
              size="sm"
              variant="ghost"
              aria-label={`${t('imports.queue.unskip')} ${r.payee}`}
              disabled={!online || (unskip.isPending && unskip.variables === r.linkId)}
              onClick={() => unskip.mutate(r.linkId, { onError })}
            >
              {t('imports.queue.unskip')}
            </Button>
          }
        />
      ))}
    </div>
  )
}

export function FailedImportsSection({ failed }: { failed: ImportFailedEventDto[] }) {
  const { t } = useTranslation()
  const online = useOnline()
  const retry = useRetryImportEvent()
  const discard = useDiscardImportEvent({ handlesOwnErrors: true })
  const onError = (err: unknown) => toast.error(apiErrorMessage(err))

  const retryResultText = (status: string) =>
    status === 'created'
      ? t('imports.queue.retry_result.created')
      : status === 'queued'
        ? t('imports.queue.retry_result.queued')
        : status === 'skipped'
          ? t('imports.queue.retry_result.skipped')
          : status === 'duplicate'
            ? t('imports.queue.retry_result.duplicate')
            : t('imports.queue.retry_result.failed')

  const retryEvent = (ev: ImportFailedEventDto) =>
    retry.mutate(ev.eventId, {
      onSuccess: (result) => toast.success(retryResultText(result.status)),
      onError,
    })

  return (
    <div className="flex flex-col gap-2">
      {failed.map((ev) => (
        <div key={ev.eventId} className="flex flex-col gap-2 rounded-lg bg-econumo-card px-4 py-3 text-sm">
          <div className="text-xs text-muted-foreground">{t('imports.queue.received', { date: formatDateTime(parseDateTime(ev.receivedAt)) })}</div>
          <div className="text-destructive">{ev.error}</div>
          <pre className="overflow-x-auto whitespace-pre-wrap break-all text-xs text-muted-foreground">{ev.payload}</pre>
          <div className="flex gap-2">
            <Button
              type="button"
              size="sm"
              variant="secondary"
              aria-label={`${t('imports.queue.retry')} ${t('imports.queue.received', { date: formatDateTime(parseDateTime(ev.receivedAt)) })}`}
              disabled={!online || (retry.isPending && retry.variables === ev.eventId)}
              onClick={() => retryEvent(ev)}
            >
              {t('imports.queue.retry')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              aria-label={`${t('imports.queue.discard')} ${t('imports.queue.received', { date: formatDateTime(parseDateTime(ev.receivedAt)) })}`}
              disabled={!online || (discard.isPending && discard.variables === ev.eventId)}
              onClick={() => discard.mutate(ev.eventId, { onError })}
            >
              {t('imports.queue.discard')}
            </Button>
          </div>
        </div>
      ))}
    </div>
  )
}
