import { useTranslation } from 'react-i18next'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { recipeKey } from '@/lib/numberFormat/recipe'
import { useFitLevel } from '@/hooks/useFitLevel'
import type { AccountDto } from '@/api/dto/account'
import { type AmountFit, accountCredit, hasLeftLine, kindLabel, leftText, shortMoney } from './accountCredit'
import { CreditStrip } from './CreditStrip'
import { PendingMark } from './PendingMark'

const FITS: AmountFit[] = ['full', 'whole', 'compact']

// the balance and the left line step down together, so whichever is longer decides
function anyLineOverflows(el: HTMLElement) {
  return Array.from(el.children).some((line) => line.scrollWidth > line.clientWidth + 1)
}

function TileAvatars({ account }: { account: AccountDto }) {
  const { t } = useTranslation()
  const people = [account.owner, ...account.sharedAccess.map((access) => access.user)]
  return (
    <span role="img" aria-label={t('accounts.page.toolbar.shared_with')} className="flex shrink-0 -space-x-1.5">
      {people.map((person) => (
        <span key={person.id} title={person.name}>
          <UserAvatar avatar={person.avatar} size="xs" className="size-5 border border-econumo-card" />
        </span>
      ))}
    </span>
  )
}

export function AccountTile({ account, onOpen, pending = false }: { account: AccountDto; onOpen: () => void; pending?: boolean }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const credit = accountCredit(account)
  const showLeft = credit !== null && hasLeftLine(credit)
  const fullLeft = showLeft ? leftText(money, credit, account, t) : ''
  const fullBalance = money.exact(account.balance, account.currency)
  const [fitLevel, fitRef] = useFitLevel(FITS.length, 0, `${recipeKey(money.recipe)}|${fullBalance}|${fullLeft}`, undefined, anyLineOverflows)
  const fit = FITS[fitLevel]
  const balance = fit === 'full' ? fullBalance : (shortMoney(money, account.balance, account.currency, fit) ?? fullBalance)
  const kind = kindLabel(account, t)

  return (
    <button
      type="button"
      className="relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl bg-econumo-card p-3 pb-2 text-left"
      onClick={onOpen}
    >
      <span className="flex w-full min-w-0 items-center gap-1">
        <span className="min-w-0 truncate text-sm leading-5" title={account.name}>
          {account.name}
        </span>
        {pending ? <PendingMark className="text-muted-foreground" /> : null}
      </span>
      <span ref={fitRef} className="mt-0.5 flex w-full min-w-0 flex-col">
        <span className="w-full min-w-0 whitespace-nowrap text-sm font-medium leading-5 text-muted-foreground">{balance}</span>
        <span
          className={`h-4 w-full min-w-0 whitespace-nowrap text-[11px] leading-4 tabular-nums ${
            credit?.over ? 'text-muted-foreground' : 'text-muted-foreground/50'
          }`}
        >
          {showLeft ? (fit === 'full' ? fullLeft : leftText(money, credit, account, t, fit)) : null}
        </span>
      </span>
      <span className="mt-auto flex w-full min-w-0 items-center justify-between gap-2 pb-1">
        <span className="flex min-w-0 items-center gap-1.5">
          <EntityIcon name={account.icon} className="text-xl text-entity-icon" />
          {kind ? <span className="truncate text-[11px] text-muted-foreground">{kind}</span> : null}
        </span>
        {account.sharedAccess.length > 0 ? <TileAvatars account={account} /> : null}
      </span>
      {showLeft ? <CreditStrip credit={credit} /> : null}
    </button>
  )
}
