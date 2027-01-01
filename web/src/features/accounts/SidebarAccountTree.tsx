import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useNavigate, useParams } from 'react-router'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { EntityIcon } from '@/components/EntityIcon'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useSidebarStore, useUiStore } from '@/app/uiStore'
import { RouterPage } from '@/app/router-pages'
import { useAccounts, useFolders } from './queries'
import { useCurrencies } from '@/features/currencies/queries'
import { useExchange } from '@/features/currencies/useExchange'
import { useUserData, userCurrencyId } from '@/features/user/queries'
import { usePendingBankTransactions } from '@/features/imports/queries'
import { useAppList } from '@/features/apps/queries'
import { defaultAccountFolderId } from '@/features/sidebar/sidebarTree'
import { buildAccountsTree } from './accountsTree'
import { AccountTile } from './AccountTile'
import { accountCredit, creditLimitText, hasLeftLine, kindLabel } from './accountCredit'
import { accountIdsWithPending } from './pendingBank'
import { PendingMark } from './PendingMark'
import type { AccountDto } from '@/api/dto/account'

// Vue marks shared accounts with the Material "group" icon in the desktop
// sidebar; the compact (mobile) account tiles show the people instead.
function SharedMark({ account, selected }: { account: AccountDto; selected: boolean }) {
  if (account.sharedAccess.length === 0) {
    return null
  }
  return <EntityIcon name="group" aria-label="shared" className={`text-lg ${selected ? 'text-white/80' : 'text-muted-foreground'}`} />
}

export function SidebarAccountTree({ collapsed = false }: { collapsed?: boolean }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const { id: selectedAccountId } = useParams()
  const { data: accounts } = useAccounts()
  const { data: folders } = useFolders()
  const { data: apps } = useAppList()
  const { data: currencies } = useCurrencies()
  const { data: user } = useUserData()
  const exchangeFn = useExchange()
  const { folderOpen, toggleFolder } = useSidebarStore()
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  const { data: pendingRows } = usePendingBankTransactions()
  const withPending = accountIdsWithPending(pendingRows)

  if (!accounts || !folders) {
    return null
  }

  const userCurrency = currencies?.find((c) => c.id === userCurrencyId(user)) ?? null
  const tree = buildAccountsTree(accounts, folders, userCurrency, exchangeFn, t('accounts.folders.default_folder'))

  if (tree.length === 0) {
    const defaultFolderId = defaultAccountFolderId(folders, accounts, apps)
    return (
      <div className="px-3 py-2">
        <div className="flex items-center justify-between py-1 text-sm font-medium">
          <span>{folders.find((f) => f.id === defaultFolderId)?.name ?? t('accounts.folders.default_folder')}</span>
          <span className="text-muted-foreground">{userCurrency ? money.exact('0', userCurrency) : '0'}</span>
        </div>
        <button
          type="button"
          className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-accent"
          onClick={() => openAccountModal({})}
        >
          <EntityIcon name="add_card" className="text-base" />
          <span className="flex-1 truncate text-left">{t('common.nav.create_account')}</span>
          <span className="text-muted-foreground">0</span>
        </button>
      </div>
    )
  }

  if (collapsed) {
    // Icon rail: a flat list of account icons, folders elided.
    return (
      <nav className="flex flex-col items-center gap-1 px-2 py-1">
        {tree.flatMap((item) => item.accounts).map((account) => {
          const selected = account.id === selectedAccountId
          const pendingSuffix = withPending.has(account.id) ? ` · ${t('accounts.pending.mark')}` : ''
          return (
            <button
              key={account.id}
              type="button"
              aria-label={`${account.name}${pendingSuffix}`}
              aria-current={selected ? 'page' : undefined}
              title={`${account.name} — ${money.exact(account.balance, account.currency)}${pendingSuffix}`}
              className={`relative grid size-10 shrink-0 place-items-center rounded-lg ${
                selected ? 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark' : 'bg-econumo-card hover:bg-econumo-hover'
              }`}
              onClick={() => navigate(RouterPage.ACCOUNT(account.id))}
            >
              <EntityIcon name={account.icon} className={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
              {pendingSuffix ? (
                <PendingMark className={`absolute right-0.5 top-0.5 [&>svg]:size-3 ${selected ? 'text-econumo-yellow' : ''}`} />
              ) : null}
            </button>
          )
        })}
      </nav>
    )
  }

  return (
    <nav className={isCompact ? 'flex flex-col gap-3 px-4 py-3' : 'flex flex-col gap-1 px-3 py-2'}>
      {tree.map((item) => {
        const open = folderOpen[item.folder.id] ?? true
        return (
          <Collapsible key={item.folder.id} open={open} onOpenChange={() => toggleFolder(item.folder.id)}>
            {isCompact ? (
              // Vue mobile home: big folder header (name over the converted
              // total) with a square chevron button on the right.
              <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-2xl py-1.5 pl-2">
                <span className="flex min-w-0 flex-1 flex-col text-left">
                  <span className="truncate text-lg" title={item.folder.name}>
                    {item.folder.name}
                  </span>
                  <span className="text-sm font-medium text-muted-foreground">
                    {money.exact(item.total, item.currency)}
                  </span>
                </span>
                <span className="grid size-12 shrink-0 place-items-center rounded-lg bg-econumo-card">
                  {open ? (
                    <ChevronDown className="size-5 text-muted-foreground" />
                  ) : (
                    <ChevronRight className="size-5 text-muted-foreground" />
                  )}
                </span>
              </CollapsibleTrigger>
            ) : (
              <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-md px-2 py-2.5 text-[15px] hover:bg-accent">
                <span className="flex-1 truncate text-left" title={item.folder.name}>
                  {item.folder.name}
                </span>
                <span className="text-[13px] text-muted-foreground">
                  {money.exact(item.total, item.currency)}
                </span>
                {open ? (
                  <ChevronDown className="size-4 text-muted-foreground" />
                ) : (
                  <ChevronRight className="size-4 text-muted-foreground" />
                )}
              </CollapsibleTrigger>
            )}
            <CollapsibleContent>
              <ul className={isCompact ? 'grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3' : 'flex flex-col gap-0.5'}>
                {item.accounts.map((account) => {
                  const selected = account.id === selectedAccountId
                  const pending = withPending.has(account.id)
                  const credit = accountCredit(account)
                  const left = credit && hasLeftLine(credit) ? creditLimitText(money, credit, account, t) : null
                  // like the phone tile's footer: the limit line already says the type, so one or the other
                  const detail = left ?? kindLabel(account, t)
                  const balance = money.exact(account.balance, account.currency)
                  const leftTone = credit?.over
                    ? selected ? 'text-white/70' : 'text-muted-foreground/70'
                    : selected ? 'text-white/45' : 'text-muted-foreground/40'
                  return (
                    <li key={account.id}>
                      {isCompact ? (
                        <AccountTile account={account} pending={pending} onOpen={() => navigate(RouterPage.ACCOUNT(account.id))} />
                      ) : (
                        <button
                          type="button"
                          aria-current={selected ? 'page' : undefined}
                          title={detail ? `${account.name} — ${balance} · ${detail}` :`${account.name} — ${balance}`}
                          className={`flex w-full items-center gap-3 rounded-lg px-2 py-2 text-left ${
                            selected
                              ? 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark text-white'
                              : 'hover:bg-accent'
                          }`}
                          onClick={() => navigate(RouterPage.ACCOUNT(account.id))}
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
                      )}
                    </li>
                  )
                })}
              </ul>
            </CollapsibleContent>
          </Collapsible>
        )
      })}
    </nav>
  )
}
