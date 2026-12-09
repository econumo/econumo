import { ArrowLeft, EyeOff } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { CommandItem } from '@/components/ui/command'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { dayKey, isFuture } from '@/lib/datetime'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import type { ClassificationType } from '@/lib/search'
import type { AccountDto } from '@/api/dto/account'
import type { CategoryDto } from '@/api/dto/category'
import type { LabelDto } from '@/api/dto/label'
import type { PayeeDto } from '@/api/dto/payee'
import type { TagDto } from '@/api/dto/tag'
import { AccountActionsMenu } from '@/features/accounts/AccountActions'
import { ClassificationActionsMenu } from '@/features/classifications/ClassificationActions'
import { TransactionRow } from '@/features/transactions/TransactionRow'
import type { ViewTransaction } from '@/features/transactions/useAccountTransactions'

export type ClassificationItem = CategoryDto | PayeeDto | TagDto | LabelDto

// rows carry their own trailing ⋯, so cmdk's checkmark slot would only add a gap
const NO_CHECK = '[&>svg:last-child]:hidden'

const PLURAL: Record<ClassificationType, 'categories' | 'payees' | 'tags' | 'labels'> = {
  category: 'categories',
  payee: 'payees',
  tag: 'tags',
  label: 'labels',
}

function classificationIcon(type: ClassificationType, item: ClassificationItem): string {
  switch (type) {
    case 'payee':
      return 'storefront'
    case 'tag':
      return (item as TagDto).icon || 'tag'
    case 'label':
      return (item as LabelDto).icon || 'label'
    case 'category':
      return (item as CategoryDto).icon
  }
}

export function AccountResult({ account, folderName, folderHidden, onSelect }: { account: AccountDto; folderName?: string; folderHidden?: boolean; onSelect: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  return (
    <CommandItem value={`account:${account.id}`} onSelect={onSelect} data-testid={`search-account-${account.id}`} className={NO_CHECK}>
      <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-econumo-card">
        <EntityIcon name={account.icon} className="text-lg text-entity-icon" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{account.name}</span>
        <span className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground">
          <span className="truncate">
            {money.exact(account.balance, account.currency)}
            {folderName ? ` · ${folderName}` : ''}
          </span>
          {folderHidden ? (
            <span title={t('search.hidden_folder')} className="flex shrink-0 items-center">
              <EyeOff className="size-3" aria-label={t('search.hidden_folder')} />
            </span>
          ) : null}
        </span>
      </span>
      {account.sharedAccess.length > 0 ? (
        <span className="flex items-center -space-x-1">
          <span title={account.owner.name}>
            <UserAvatar avatar={account.owner.avatar} size="xs" className="ring-2 ring-background" />
          </span>
          {account.sharedAccess.map((entry) => (
            <span key={entry.user.id} title={entry.user.name}>
              <UserAvatar avatar={entry.user.avatar} size="xs" className="ring-2 ring-background" />
            </span>
          ))}
        </span>
      ) : null}
      <AccountActionsMenu account={account} />
    </CommandItem>
  )
}

export function ClassificationResult({ type, item, onSelect }: { type: ClassificationType; item: ClassificationItem; onSelect: () => void }) {
  const { t } = useTranslation()
  const archived = item.isArchived === 1
  return (
    <CommandItem
      value={`${type}:${item.id}`}
      onSelect={onSelect}
      data-testid={`search-${type}-${item.id}`}
      className={`${NO_CHECK} ${archived ? 'opacity-60' : ''}`}
    >
      <span className="grid size-9 shrink-0 place-items-center">
        <EntityIcon name={classificationIcon(type, item)} className="text-lg text-muted-foreground" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate">{item.name}</span>
        {archived ? (
          <span className="text-xs text-muted-foreground">{t(`classifications.${PLURAL[type]}.pages.settings.archived_item`)}</span>
        ) : null}
      </span>
      <ClassificationActionsMenu type={type} item={item} />
    </CommandItem>
  )
}

export function TransactionResult({ transaction, showAuthor, onSelect }: { transaction: ViewTransaction; showAuthor: boolean; onSelect: () => void }) {
  return (
    <CommandItem value={`tx:${transaction.id}`} onSelect={onSelect} className={`${NO_CHECK} items-stretch p-0 max-md:p-0`}>
      <div className="min-w-0 flex-1">
        <TransactionRow transaction={transaction} showAuthor={showAuthor} />
      </div>
    </CommandItem>
  )
}

export function RecurringResult({ transaction, onSelect }: { transaction: ViewTransaction; onSelect: () => void }) {
  const { t } = useTranslation()
  const rt = transaction.recurring
  if (!rt) {
    return null
  }
  return (
    <CommandItem value={`recurring:${rt.id}`} onSelect={onSelect} data-testid={`search-recurring-${rt.id}`} className={`${NO_CHECK} items-stretch p-0 max-md:p-0`}>
      <div className="min-w-0 flex-1">
        <TransactionRow
          transaction={transaction}
          dimmed={false}
          titleNote={t(`recurring.schedule.${rt.schedule}`)}
          // a past next payment means the template is due
          amountNote={<span className={isFuture(rt.nextPaymentAt) ? undefined : 'text-destructive'}>{dayKey(rt.nextPaymentAt)}</span>}
        />
      </div>
    </CommandItem>
  )
}

export function DrillHeader({ type, item, onBack, className }: { type: ClassificationType; item: ClassificationItem; onBack: () => void; className?: string }) {
  const { t } = useTranslation()
  return (
    <div data-testid="search-drill-header" className={`flex items-center gap-2 pb-1 ${className ?? ''}`}>
      <Button type="button" variant="ghost" size="icon" aria-label={t('search.back')} onClick={onBack}>
        <ArrowLeft className="size-4" />
      </Button>
      <EntityIcon name={classificationIcon(type, item)} className="text-lg text-muted-foreground" />
      <span className="min-w-0 flex-1 truncate font-medium">{item.name}</span>
      <ClassificationActionsMenu type={type} item={item} />
    </div>
  )
}
