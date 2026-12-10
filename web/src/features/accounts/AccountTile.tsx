import { useTranslation } from 'react-i18next'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { recipeKey } from '@/lib/numberFormat/recipe'
import { useFitLevel } from '@/hooks/useFitLevel'
import type { AccountDto } from '@/api/dto/account'
import { type AmountFit, accountCredit, creditLimitText, hasLeftLine, kindLabel, shortMoney } from './accountCredit'
import { CreditStrip } from './CreditStrip'

const FITS: AmountFit[] = ['full', 'whole', 'compact']

// the balance and the limit in the footer step down together, so whichever is longer decides
function anyLineOverflows(el: HTMLElement) {
  return Array.from(el.querySelectorAll<HTMLElement>('[data-fit-line]')).some((line) => line.scrollWidth > line.clientWidth + 1)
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

export function AccountTile({ account, onOpen }: { account: AccountDto; onOpen: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const credit = accountCredit(account)
  const showLeft = credit !== null && hasLeftLine(credit)
  const fullLeft = showLeft ? creditLimitText(money, credit, account, t) : ''
  const fullBalance = money.exact(account.balance, account.currency)
  const [fitLevel, fitRef] = useFitLevel(FITS.length, 0, `${recipeKey(money.recipe)}|${fullBalance}|${fullLeft}`, undefined, anyLineOverflows)
  const fit = FITS[fitLevel]
  const balance = fit === 'full' ? fullBalance : (shortMoney(money, account.balance, account.currency, fit) ?? fullBalance)
  // "limit …" and "overdraft …" already say the type, and the footer has no room for both
  const kind = showLeft ? null : kindLabel(account, t)

  return (
    <button
      ref={fitRef}
      type="button"
      className="relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl bg-econumo-card p-3 pb-2 text-left"
      onClick={onOpen}
    >
      <span className="w-full truncate text-sm leading-5" title={account.name}>
        {account.name}
      </span>
      <span data-fit-line className="mt-0.5 w-full min-w-0 whitespace-nowrap text-base leading-6 tabular-nums">
        {balance}
      </span>
      <span className="mt-auto flex w-full min-w-0 items-center justify-between gap-2 pb-1">
        <span data-fit-line className="flex min-w-0 items-center gap-1.5 text-[11px] text-muted-foreground">
          <EntityIcon name={account.icon} className="shrink-0 text-xl text-entity-icon" />
          {kind ? <span className="truncate">{kind}</span> : null}
          {showLeft ? (
            <span className={`shrink-0 whitespace-nowrap tabular-nums ${credit.over ? 'text-foreground/80' : ''}`}>
              {fit === 'full' ? fullLeft : creditLimitText(money, credit, account, t, fit)}
            </span>
          ) : null}
        </span>
        {account.sharedAccess.length > 0 ? <TileAvatars account={account} /> : null}
      </span>
      {showLeft ? <CreditStrip credit={credit} /> : null}
    </button>
  )
}
