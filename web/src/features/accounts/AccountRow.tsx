import { useTranslation } from 'react-i18next'
import type { AccountDto } from '@/api/dto/account'
import { EntityIcon } from '@/components/EntityIcon'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { accountCredit, creditLimitText, hasLeftLine, kindLabel } from './accountCredit'
import { PendingMark } from './PendingMark'

// Vue marks shared accounts with the Material "group" icon in the desktop
// sidebar; the compact (mobile) account tiles show the people instead.
function SharedMark({ account, selected }: { account: AccountDto; selected: boolean }) {
  if (account.sharedAccess.length === 0) {
    return null
  }
  return <EntityIcon name="group" aria-label="shared" className={`text-lg ${selected ? 'text-white/80' : 'text-muted-foreground'}`} />
}

/** An account in the desktop sidebar; a phone shows an AccountTile. */
export function AccountRow({ account, selected, pending, onOpen }: { account: AccountDto; selected: boolean; pending: boolean; onOpen: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const credit = accountCredit(account)
  const left = credit && hasLeftLine(credit) ? creditLimitText(money, credit, account, t) : null
  // like the phone tile's footer: the limit line already says the type, so one or the other
  const detail = left ?? kindLabel(account, t)
  const balance = money.exact(account.balance, account.currency)
  const leftTone = credit?.over
    ? selected ? 'text-white/70' : 'text-muted-foreground/70'
    : selected ? 'text-white/45' : 'text-muted-foreground/40'
  return (
    <button
      type="button"
      aria-current={selected ? 'page' : undefined}
      title={detail ? `${account.name} — ${balance} · ${detail}` : `${account.name} — ${balance}`}
      className={`flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left ${
        selected
          ? 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark text-white'
          : 'hover:bg-accent'
      }`}
      onClick={onOpen}
    >
      <span
        className={`grid size-9 shrink-0 place-items-center rounded-lg ${selected ? 'bg-white/20' : 'bg-econumo-card'}`}
      >
        <EntityIcon name={account.icon} className={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-center gap-1">
          <span className="truncate text-sm leading-tight" title={account.name}>
            {account.name}
          </span>
          {pending ? <PendingMark className={selected ? 'text-econumo-yellow' : undefined} /> : null}
        </span>
        <span
          className={`flex flex-wrap items-baseline gap-x-1 text-[13px] leading-tight ${selected ? 'text-white/85' : 'text-muted-foreground'}`}
        >
          <span>{balance}</span>
          {detail && (
            <span className={`whitespace-nowrap text-[11px] tabular-nums ${leftTone}`}>
              <span aria-hidden="true">·</span> {detail}
            </span>
          )}
        </span>
      </span>
      <SharedMark account={account} selected={selected} />
    </button>
  )
}
