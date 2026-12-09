import { useTranslation } from 'react-i18next'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { moneyFormat } from '@/lib/money'
import { useFitLevel } from '@/hooks/useFitLevel'
import type { AccountDto } from '@/api/dto/account'
import { accountCredit, hasLeftLine, kindLabel, leftText } from './accountCredit'
import { CreditStrip } from './CreditStrip'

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
  const credit = accountCredit(account)
  const showLeft = credit !== null && hasLeftLine(credit)
  const fullLeft = showLeft ? leftText(credit, account, t) : ''
  const [fitLevel, fitRef] = useFitLevel(2, 0, fullLeft)
  const kind = kindLabel(account, t)

  return (
    <button
      type="button"
      className="relative flex h-[108px] w-full flex-col items-start overflow-hidden rounded-2xl bg-econumo-card p-3 pb-2 text-left"
      onClick={onOpen}
    >
      <span className="w-full truncate text-sm leading-5" title={account.name}>
        {account.name}
      </span>
      <span className="mt-0.5 text-sm font-medium leading-5 text-muted-foreground">
        {moneyFormat(account.balance, account.currency)}
      </span>
      <span
        ref={fitRef}
        className={`h-4 w-full min-w-0 whitespace-nowrap text-[11px] leading-4 tabular-nums ${
          credit?.over ? 'text-muted-foreground' : 'text-muted-foreground/50'
        }`}
      >
        {showLeft ? (fitLevel === 1 ? leftText(credit, account, t, true) : fullLeft) : null}
      </span>
      <span className="mt-auto flex w-full min-w-0 items-center justify-between gap-2 pb-1">
        <span className="flex min-w-0 items-center gap-1.5">
          <EntityIcon name={account.icon} className="text-xl text-entity-icon" />
          {kind ? <span className="truncate text-[11px] text-muted-foreground">{kind}</span> : null}
        </span>
        {account.sharedAccess.length > 0 ? <TileAvatars account={account} /> : null}
      </span>
      {showLeft ? <CreditStrip credit={credit} selected={false} /> : null}
    </button>
  )
}
