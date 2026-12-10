import { useEffect, useState } from 'react'
import { Clock } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { AccountDto } from '@/api/dto/account'
import type { ImportPendingTransactionDto } from '@/api/dto/imports'
import { Button } from '@/components/ui/button'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { formatDate, formatShortInstantDay, isToday, parseUtcDateTime } from '@/lib/datetime'
import { METRICS, trackEvent } from '@/lib/metrics'
import { codeCurrency } from '@/lib/money'
import { firstPendingShow, oldestCheckedAt, PENDING_CARD_ROWS, pendingExpanded, pendingHint, rememberPendingExpanded, showsSourceNames } from './pendingBank'

export function PendingBankCard({ account, rows }: { account: AccountDto; rows: ImportPendingTransactionDto[] }) {
  const { t, i18n } = useTranslation()
  const money = useMoneyFormat()
  const [wantsAll, setShowAll] = useState(pendingExpanded)

  useEffect(() => {
    if (rows.length === 0 || !firstPendingShow()) return
    trackEvent(METRICS.ACCOUNT_PENDING_SHOW, { rows: rows.length })
  }, [rows.length])

  if (rows.length === 0) return null

  const lang = i18n.language
  // the same sum as the hint under the balance; holds in another currency cannot be summed
  const total = pendingHint(rows, account.currency.code)
  const heading =
    total?.kind === 'sum'
      ? t('accounts.pending.heading_sum', {
          amount: money.signed(total.amount, (a) => money.exact(a, account.currency, { extraDigits: true })),
        })
      : t('accounts.pending.heading', { count: rows.length })
  const withSource = showsSourceNames(rows)
  // a remembered Show all means nothing on a card short enough to show whole
  const showAll = wantsAll && rows.length > PENDING_CARD_ROWS
  const visible = showAll ? rows : rows.slice(0, PENDING_CARD_ROWS)
  const checkedAt = oldestCheckedAt(rows)
  let checkedText: string | null = null
  if (checkedAt !== '') {
    const at = parseUtcDateTime(checkedAt)
    if (isToday(formatDate(at))) {
      const time = new Intl.DateTimeFormat(lang, { hour: 'numeric', minute: '2-digit' }).format(at)
      checkedText = t('accounts.pending.checked_today', { time })
    } else {
      const date = formatShortInstantDay(checkedAt, lang)
      checkedText = t('accounts.pending.checked', { date })
    }
  }

  return (
    <section
      role="region"
      aria-label={heading}
      data-testid="pending-bank-card"
      className="flex shrink-0 flex-col gap-1 rounded-xl bg-avatar-amber-tint px-3 py-2.5"
    >
      <p className="flex items-center gap-2 text-base text-foreground">
        <Clock className="size-4 shrink-0 text-avatar-amber" aria-hidden />
        <span>{heading}</span>
      </p>
      {/* the expanded list scrolls inside the card; the fade says there is more below */}
      <div
        className={`flex flex-col ${showAll ? 'max-h-[40vh] overflow-y-auto pb-6 [mask-image:linear-gradient(to_bottom,black_calc(100%-1.5rem),transparent)]' : ''}`}
      >
        {visible.map((row) => {
          const own = row.currency === account.currency.code
          // a code-only currency has no known precision, and the signed format strips trailing
          // zeros, so a foreign hold shows exactly the digits the bank sent ("0.40", not "0.4")
          const format = own
            ? (a: string) => money.exact(a, account.currency, { extraDigits: true })
            : (a: string) => money.exact(a, codeCurrency(row.currency), { decimals: row.amount.split('.')[1]?.length ?? 0 })
          const date = row.date === '' ? t('accounts.pending.no_date') : formatShortInstantDay(row.date, lang)
          return (
            <div
              key={`${row.sourceId}:${row.id}`}
              data-testid="pending-bank-row"
              className="flex items-start gap-2 py-1.5 text-sm text-muted-foreground"
            >
              <Clock className="mt-0.5 size-4 shrink-0 opacity-60" aria-hidden />
              <div className="min-w-0 flex-1">
                <p className="flex min-w-0 gap-1.5">
                  {row.payee !== '' ? <span className="min-w-0 max-w-full truncate text-foreground/80">{row.payee}</span> : null}
                  {row.description !== '' ? <span className="truncate">{row.description}</span> : null}
                </p>
                <p className="truncate text-xs text-muted-foreground/80">
                  {date}
                  {withSource ? ` · ${row.sourceName}` : null}
                </p>
              </div>
              <span className="shrink-0 tabular-nums text-foreground">
                {money.signed(row.amount, format)}
              </span>
            </div>
          )
        })}
      </div>
      {rows.length > PENDING_CARD_ROWS ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="-ml-2.5 self-start text-muted-foreground"
          onClick={() => {
            rememberPendingExpanded(!showAll)
            setShowAll(!showAll)
          }}
        >
          {showAll ? t('accounts.pending.show_fewer') : t('accounts.pending.show_all', { count: rows.length })}
        </Button>
      ) : null}
      {checkedText ? <p className="text-xs text-muted-foreground/70">{checkedText}</p> : null}
    </section>
  )
}
