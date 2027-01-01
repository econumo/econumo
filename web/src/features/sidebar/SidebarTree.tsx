import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useMatch, useNavigate, useParams } from 'react-router'
import type { AccountDto } from '@/api/dto/account'
import type { CurrencyDto } from '@/api/dto/currency'
import { RouterPage } from '@/app/router-pages'
import { useSidebarStore, useUiStore } from '@/app/uiStore'
import { EntityIcon } from '@/components/EntityIcon'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { AccountRow } from '@/features/accounts/AccountRow'
import { AccountTile } from '@/features/accounts/AccountTile'
import { accountIdsWithPending } from '@/features/accounts/pendingBank'
import { PendingMark } from '@/features/accounts/PendingMark'
import { useAccounts, useFolders } from '@/features/accounts/queries'
import { AppLauncher } from '@/features/apps/AppLauncher'
import { AppsLiveContext } from '@/features/apps/appsLive'
import { isUsableNow, useAppList } from '@/features/apps/queries'
import { useLauncherApps } from '@/features/apps/useOfflineRecord'
import { useCurrencies } from '@/features/currencies/queries'
import { useExchange } from '@/features/currencies/useExchange'
import { usePendingBankTransactions } from '@/features/imports/queries'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { useUserData, userCurrencyId } from '@/features/user/queries'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { buildSidebarTree, defaultAccountFolderId, LOOSE_APPS_ID, type SidebarGroup, type SidebarRow } from './sidebarTree'

function FirstAccountPrompt({ folderName, currency }: { folderName: string | undefined; currency: CurrencyDto | null }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  return (
    <div className="px-3 py-2">
      <div className="flex items-center justify-between py-1 text-sm font-medium">
        <span>{folderName ?? t('accounts.folders.default_folder')}</span>
        <span className="text-muted-foreground">{currency ? money.exact('0', currency) : '0'}</span>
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

function RailAccount({ account, selected, pending, onOpen }: { account: AccountDto; selected: boolean; pending: boolean; onOpen: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const pendingSuffix = pending ? ` · ${t('accounts.pending.mark')}` : ''
  return (
    <button
      type="button"
      aria-label={`${account.name}${pendingSuffix}`}
      aria-current={selected ? 'page' : undefined}
      title={`${account.name} — ${money.exact(account.balance, account.currency)}${pendingSuffix}`}
      className={`relative grid size-10 shrink-0 place-items-center rounded-lg ${
        selected ? 'bg-gradient-to-r from-econumo-magenta to-econumo-magenta-dark' : 'bg-econumo-card hover:bg-econumo-hover'
      }`}
      onClick={onOpen}
    >
      <EntityIcon name={account.icon} className={`text-lg ${selected ? 'text-white' : 'text-entity-icon'}`} />
      {pending ? (
        <PendingMark className={`absolute right-0.5 top-0.5 [&>svg]:size-3 ${selected ? 'text-econumo-yellow' : ''}`} />
      ) : null}
    </button>
  )
}

function GroupHeader({ group, open, compact }: { group: SidebarGroup; open: boolean; compact: boolean }) {
  const money = useMoneyFormat()
  const total = group.total === null ? null : money.exact(group.total, group.currency)
  const Chevron = open ? ChevronDown : ChevronRight
  const { name } = group.folder
  if (compact) {
    // Vue mobile home: big folder header (name over the converted
    // total) with a square chevron button on the right.
    return (
      <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-2xl py-1.5 pl-2">
        <span className="flex min-w-0 flex-1 flex-col text-left">
          <span className="truncate text-lg" title={name}>
            {name}
          </span>
          {total === null ? null : <span className="text-sm font-medium text-muted-foreground">{total}</span>}
        </span>
        <span className="grid size-12 shrink-0 place-items-center rounded-lg bg-econumo-card">
          <Chevron className="size-5 text-muted-foreground" />
        </span>
      </CollapsibleTrigger>
    )
  }
  return (
    <CollapsibleTrigger className="flex w-full items-center gap-2 rounded-md px-2 py-2.5 text-[15px] hover:bg-accent">
      <span className="flex-1 truncate text-left" title={name}>
        {name}
      </span>
      {total === null ? null : <span className="text-[13px] text-muted-foreground">{total}</span>}
      <Chevron className="size-4 text-muted-foreground" />
    </CollapsibleTrigger>
  )
}

/** The user's folders with their accounts and apps; collapsed, a flat rail of their icons. */
export function SidebarTree({ collapsed = false }: { collapsed?: boolean }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const isCompact = useIsCompact()
  const online = useOnline()
  const { id: selectedAccountId } = useParams()
  const openAppId = useMatch(RouterPage.APP(':appId'))?.params.appId
  const { data: accounts } = useAccounts()
  const { data: folders } = useFolders()
  const appList = useAppList()
  const apps = useLauncherApps()
  const { data: currencies } = useCurrencies()
  const { data: user } = useUserData()
  const exchange = useExchange()
  const { folderOpen, toggleFolder, appsOpen, toggleApps } = useSidebarStore()
  const { data: pendingRows } = usePendingBankTransactions()
  const withPending = accountIdsWithPending(pendingRows)

  if (!accounts || !folders) {
    return null
  }

  const userCurrency = currencies?.find((c) => c.id === userCurrencyId(user)) ?? null
  const tree = buildSidebarTree({
    accounts, folders, apps, userCurrency, exchange,
    names: { accounts: t('accounts.folders.default_folder'), apps: t('apps.sidebar.group') },
  })

  // also for a user whose accounts are all in hidden folders
  const showsAccount = tree.some((group) => group.rows.some((row) => row.kind === 'account'))

  const renderRow = (row: SidebarRow, layout: 'rail' | 'tile' | 'row') => {
    if (row.kind === 'app') {
      return <AppLauncher key={row.id} app={row.app} variant={layout} selected={row.id === openAppId} onOpen={() => navigate(RouterPage.APP(row.id))} />
    }
    const props = { account: row.account, pending: withPending.has(row.id), onOpen: () => navigate(RouterPage.ACCOUNT(row.id)) }
    if (layout === 'tile') {
      return <AccountTile key={row.id} {...props} />
    }
    const Account = layout === 'rail' ? RailAccount : AccountRow
    return <Account key={row.id} {...props} selected={row.id === selectedAccountId} />
  }

  const renderGroup = (group: SidebarGroup) => {
    const { id } = group.folder
    const [open, toggle] = id === LOOSE_APPS_ID ? [appsOpen, toggleApps] : [folderOpen[id] ?? true, () => toggleFolder(id)]
    return (
      <Collapsible key={id} open={open} onOpenChange={toggle}>
        <GroupHeader group={group} open={open} compact={isCompact} />
        <CollapsibleContent>
          <ul className={isCompact ? 'grid grid-cols-2 gap-2 pt-2 sm:grid-cols-3' : 'flex flex-col gap-0.5'}>
            {group.rows.map((row) => (
              <li key={row.id}>{renderRow(row, isCompact ? 'tile' : 'row')}</li>
            ))}
          </ul>
        </CollapsibleContent>
      </Collapsible>
    )
  }

  return (
    <AppsLiveContext value={isUsableNow(appList, online)}>
      {!showsAccount ? (
        <FirstAccountPrompt
          folderName={folders.find((f) => f.id === defaultAccountFolderId(folders, accounts, appList.data))?.name}
          currency={userCurrency}
        />
      ) : null}
      {tree.length === 0 ? null : collapsed ? (
        // Icon rail: a flat list of icons, folders elided.
        <nav className="flex flex-col items-center gap-1 px-2 py-1">{tree.flatMap((group) => group.rows).map((row) => renderRow(row, 'rail'))}</nav>
      ) : (
        <nav className={isCompact ? 'flex flex-col gap-3 px-4 py-3' : 'flex flex-col gap-1 px-3 py-2'}>{tree.map(renderGroup)}</nav>
      )}
    </AppsLiveContext>
  )
}
