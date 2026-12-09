import { useMemo, useState } from 'react'
import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router'
import type { CurrencyListItemDto } from '@/api/dto/currency'
import type { NotificationDto, NotificationListDto } from '@/api/dto/notification'
import { RouterPage } from '@/app/router-pages'
import { useUiStore } from '@/app/uiStore'
import { Button } from '@/components/ui/button'
import type { AccountPageState } from '@/features/accounts/AccountPage'
import { useCurrencies } from '@/features/currencies/queries'
import { PushPromptCard } from '@/features/notifications/PushPromptCard'
import { useDismissNotification } from '@/features/notifications/queries'
import { useRecurring } from '@/features/recurring/queries'
import { useOnline } from '@/hooks/useOnline'
import { formatDate, isToday, parseDateTime } from '@/lib/datetime'
import { moneyFormatter, type MoneyCurrency } from '@/lib/money'
import { parseRecipe } from '@/lib/numberFormat/recipe'
import { useNumberRecipe } from '@/features/numberFormat/useNumberFormat'

function isTomorrow(day: string): boolean {
  const d = new Date()
  d.setDate(d.getDate() + 1)
  return day === formatDate(d)
}

// The server rounded both amounts to the currency's current precision: the Inbox shows exactly the
// digits it sent, so it never disagrees with a push over a day-old cached currency.
const wireDecimals = (amount: string) => amount.split('.')[1]?.length ?? 0

/** the item's own label; one from an older server takes the cached currency's */
function itemCurrency(n: NotificationDto, currencies: CurrencyListItemDto[] | undefined): MoneyCurrency | null {
  if (n.currencySymbol !== undefined || n.currencyCode !== undefined) {
    return { symbol: n.currencySymbol ?? '', code: n.currencyCode ?? '', fractionDigits: 0 }
  }
  return currencies?.find((c) => c.id === n.currencyId) ?? null
}

export function LowBalanceSection({ list }: { list: NotificationListDto }) {
  const { items } = list
  const { t, i18n } = useTranslation()
  // the format the push text uses, so a format changed on another device shows here as soon as there
  const profileRecipe = useNumberRecipe()
  const money = useMemo(
    () => moneyFormatter({ recipe: parseRecipe(list.numberFormat) ?? profileRecipe, lang: i18n.language }),
    [list.numberFormat, profileRecipe, i18n.language],
  )
  const amountText = (amount: string, currency: MoneyCurrency | null) => money.exact(amount, currency, { decimals: wireDecimals(amount) })
  const navigate = useNavigate()
  const online = useOnline()
  const { data: currencies } = useCurrencies()
  const { data: recurringList, isLoading: recurringLoading, refetch: refetchRecurring } = useRecurring()
  const [rereading, setRereading] = useState<string | null>(null)
  const openRecurringModal = useUiStore((s) => s.openRecurringModal)
  const dismiss = useDismissNotification()

  const paymentName = (n: NotificationDto): string => {
    if (n.nameKind === 'transfer') {
      return n.name === null ? t('notifications.lowBalance.transfer') : t('notifications.lowBalance.transferTo', { account: n.name })
    }
    return n.name ? n.name : t('notifications.lowBalance.payment')
  }

  const dateText = (day: string): string => {
    if (isToday(day)) return t('inbox.due.today')
    if (isTomorrow(day)) return t('inbox.low_balance.tomorrow')
    return new Intl.DateTimeFormat(i18n.language, { day: 'numeric', month: 'short' }).format(parseDateTime(day))
  }

  const open = async (n: NotificationDto) => {
    if (n.paymentKind === 'recurring') {
      let recurring = recurringList?.find((rt) => rt.id === n.paymentId)
      // the list is cached for minutes: a template made on another device may be missing; offline
      // a refetch would pause until the connection is back, so the account page opens instead
      if (!recurring && online) {
        setRereading(n.id)
        try {
          recurring = (await refetchRecurring()).data?.find((rt) => rt.id === n.paymentId)
        } finally {
          setRereading(null)
        }
      }
      if (recurring) {
        openRecurringModal({ recurring })
        return
      }
    }
    const state: AccountPageState = { date: n.paymentDate }
    navigate(RouterPage.ACCOUNT(n.accountId), { state })
  }

  return (
    <div className="flex flex-col gap-2">
      {items.length > 0 ? <PushPromptCard /> : null}
      {items.map((n) => {
        const currency = itemCurrency(n, currencies)
        // until the list answers a recurring row cannot tell its editor from the account page
        const waiting = n.paymentKind === 'recurring' && (recurringLoading || rereading === n.id)
        return (
          <div key={n.id} data-testid={`low-balance-${n.id}`} className="flex items-stretch rounded-lg bg-econumo-card">
            <button
              type="button"
              className="flex min-w-0 flex-1 flex-col gap-0.5 rounded-lg px-3 py-2 text-left hover:bg-econumo-hover disabled:cursor-default"
              disabled={waiting}
              onClick={() => { void open(n) }}
            >
              <span className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1 truncate">{paymentName(n)}</span>
                <span className="shrink-0 tabular-nums">{amountText(n.amount, currency)}</span>
              </span>
              <span className="flex items-baseline gap-2 text-sm">
                <span className="min-w-0 flex-1 truncate text-muted-foreground">{n.accountName} · {dateText(n.paymentDate)}</span>
                <span className="shrink-0 text-destructive">{t('inbox.low_balance.needed', { amount: amountText(n.needed, currency) })}</span>
              </span>
            </button>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="self-center"
              aria-label={t('inbox.low_balance.dismiss')}
              title={t('inbox.low_balance.dismiss')}
              disabled={!online || (dismiss.isPending && dismiss.variables === n.id)}
              onClick={() => dismiss.mutate(n.id)}
            >
              <X className="size-4" />
            </Button>
          </div>
        )
      })}
    </div>
  )
}
