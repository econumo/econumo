import { useTranslation } from 'react-i18next'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { recipeKey } from '@/lib/numberFormat/recipe'
import { useFitLevel } from '@/hooks/useFitLevel'
import type { AccountDto } from '@/api/dto/account'
import { type AmountFit, accountCredit, creditLimitText, hasLeftLine, kindLabel, shortMoney } from './accountCredit'
import { CreditStrip } from './CreditStrip'
import { PendingMark } from './PendingMark'

const FITS: AmountFit[] = ['full', 'whole', 'compact']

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
  const fullLeft = showLeft ? creditLimitText(money, credit, account, t) : ''
  const fullBalance = money.exact(account.balance, account.currency)
  const format = recipeKey(money.recipe)
  // the balance and the footer fit apart, so the avatars beside a limit never cost the balance digits
  const [balanceLevel, balanceRef] = useFitLevel(FITS.length, 0, `${format}|${fullBalance}`)
  const [footerLevel, footerRef] = useFitLevel(FITS.length, 0, `${format}|${fullLeft}`)
  const fit = FITS[balanceLevel]
  const footerFit = FITS[footerLevel]
  const balance = fit === 'full' ? fullBalance : (shortMoney(money, account.balance, account.currency, fit) ?? fullBalance)
  const left = showLeft ? (footerFit === 'full' ? fullLeft : creditLimitText(money, credit, account, t, footerFit)) : ''
  // "limit …" and "overdraft …" already say the type, and the footer has no room for both
  const kind = showLeft ? null : kindLabel(account, t)

  return (
    <button
      type="button"
      className="relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl bg-econumo-card p-3 pb-2 text-left"
      onClick={onOpen}
    >
      <span className="flex w-full min-w-0 items-center gap-1">
        <span className="min-w-0 truncate text-sm leading-5 text-muted-foreground" title={account.name}>
          {account.name}
        </span>
        {pending ? <PendingMark /> : null}
      </span>
      <span ref={balanceRef} className="mt-0.5 w-full min-w-0 whitespace-nowrap text-sm leading-5 tabular-nums">
        {balance}
      </span>
      <span className="mt-auto flex w-full min-w-0 items-center justify-between gap-2 pb-1">
        <span className="flex min-w-0 flex-1 items-center gap-1.5 text-[11px] text-muted-foreground">
          <EntityIcon name={account.icon} className="shrink-0 text-xl text-entity-icon" />
          {kind ? <span className="truncate">{kind}</span> : null}
          {showLeft ? (
            // only the last step cuts it, beside a shared account's avatars on the narrowest phones
            <span ref={footerRef} title={fullLeft} className={`min-w-0 flex-1 truncate tabular-nums ${credit.over ? 'text-foreground/80' : ''}`}>
              {left}
            </span>
          ) : null}
        </span>
        {account.sharedAccess.length > 0 ? <TileAvatars account={account} /> : null}
      </span>
      {showLeft ? <CreditStrip credit={credit} /> : null}
    </button>
  )
}
