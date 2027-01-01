import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { CurrencyDto } from '@/api/dto/currency'
import type { FolderDto } from '@/api/dto/folder'
import type { Id } from '@/api/types'
import { add } from '@/lib/decimal'

export type SidebarRow = { kind: 'account'; id: Id; account: AccountDto } | { kind: 'app'; id: Id; app: AppDto }

export interface SidebarGroup {
  folder: FolderDto
  rows: SidebarRow[]
  /** null when the group holds no account */
  total: string | null
  /** the accounts' shared currency, or the user currency when mixed */
  currency: CurrencyDto | null
  /** a group that is no folder; of these only the one of apps takes drops (`takesRow`) */
  synthetic: boolean
}

export type ExchangeFn = (fromCurrencyId: string, toCurrencyId: string, amount: string) => string

export const LOOSE_ACCOUNTS_ID = '0'
export const LOOSE_APPS_ID = 'apps'

/** Whether the row may be dropped on the group: on any folder, and an app on the group of apps without one. */
export function takesRow(group: SidebarGroup, row: SidebarRow): boolean {
  return !group.synthetic || (group.folder.id === LOOSE_APPS_ID && row.kind === 'app')
}

// Keys are opaque and compared bytewise, as the server does: never by locale.
function compareKeys(a: { id: Id; sortKey?: string }, b: { id: Id; sortKey?: string }): number {
  const [x, y] = [a.sortKey ?? '', b.sortKey ?? '']
  if (x !== y) {
    return x < y ? -1 : 1
  }
  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0
}

// Apps without a key come last in the order they were listed, as the server lists them.
function byKey(apps: AppDto[]): AppDto[] {
  return [...apps.filter((a) => a.sortKey).sort(compareKeys), ...apps.filter((a) => !a.sortKey)]
}

const byPosition = <T extends { position: number }>(items: readonly T[]): T[] => [...items].sort((a, b) => a.position - b.position)

/**
 * The rows of one folder. Accounts keep their order by position and apps are slotted in by key,
 * so two lists fetched at different moments still merge. An account without a key (an older
 * cache, one just moved) bounds no app: it follows the account before it.
 */
export function mergeRows(accounts: AccountDto[], apps: AppDto[]): SidebarRow[] {
  const rows: SidebarRow[] = []
  const waiting = byKey(apps)
  let next = 0
  for (const account of byPosition(accounts)) {
    while (account.sortKey && next < waiting.length && waiting[next].sortKey && compareKeys(waiting[next], account) < 0) {
      rows.push({ kind: 'app', id: waiting[next].id, app: waiting[next] })
      next++
    }
    rows.push({ kind: 'account', id: account.id, account })
  }
  return [...rows, ...waiting.slice(next).map((app): SidebarRow => ({ kind: 'app', id: app.id, app }))]
}

interface PlacedApps {
  inFolder: (folderId: Id) => AppDto[]
  loose: AppDto[]
}

// An app stands in a folder only with both a key and a folder the list knows.
function placeApps(apps: AppDto[], folders: FolderDto[]): PlacedApps {
  const known = new Set(folders.map((f) => f.id))
  const stands = (app: AppDto) => Boolean(app.sortKey && app.folderId && known.has(app.folderId))
  return {
    inFolder: (folderId) => byKey(apps.filter((a) => a.folderId === folderId && stands(a))),
    loose: byKey(apps.filter((a) => !stands(a))),
  }
}

function accountsTotal(
  accounts: AccountDto[],
  userCurrency: CurrencyDto | null,
  exchange: ExchangeFn,
): Pick<SidebarGroup, 'total' | 'currency'> {
  if (accounts.length === 0) {
    return { total: null, currency: null }
  }
  const shared = accounts[0].currency
  if (accounts.every((a) => a.currency.id === shared.id)) {
    return { total: accounts.reduce((sum, a) => add(sum, a.balance), '0'), currency: shared }
  }
  const converted = (a: AccountDto) => (userCurrency ? exchange(a.currency.id, userCurrency.id, a.balance) : a.balance)
  return { total: accounts.reduce((sum, a) => add(sum, converted(a)), '0'), currency: userCurrency }
}

/**
 * The user's folders with their accounts and installed apps, in the order the user gave them.
 * Rows of a hidden folder disappear with it; a row with no folder, or one the folder list does
 * not know yet, goes to a trailing group.
 */
export function buildSidebarTree(input: {
  accounts: AccountDto[]
  folders: FolderDto[]
  apps: AppDto[]
  userCurrency: CurrencyDto | null
  exchange: ExchangeFn
  names: { accounts: string; apps: string }
  includeEmpty?: boolean
  includeHidden?: boolean
}): SidebarGroup[] {
  const { accounts, userCurrency, exchange, names } = input
  const folders = byPosition(input.folders)
  const placed = placeApps(input.apps.filter((a) => a.isInstalled), folders)

  const group = (folder: FolderDto, groupAccounts: AccountDto[], apps: AppDto[], synthetic: boolean): SidebarGroup => ({
    folder,
    rows: mergeRows(groupAccounts, apps),
    ...accountsTotal(groupAccounts, userCurrency, exchange),
    synthetic,
  })
  const trailing = (id: Id, name: string): FolderDto => ({ id, name, position: folders.length, isVisible: 1 })

  const known = new Set(folders.map((f) => f.id))
  const looseAccounts = accounts.filter((a) => !a.folderId || !known.has(a.folderId))
  return [
    ...folders
      .filter((f) => input.includeHidden || f.isVisible === 1)
      .map((f) => group(f, accounts.filter((a) => a.folderId === f.id), placed.inFolder(f.id), false))
      .filter((g) => input.includeEmpty || g.rows.length > 0),
    ...[
      group(trailing(LOOSE_ACCOUNTS_ID, names.accounts), looseAccounts, [], true),
      group(trailing(LOOSE_APPS_ID, names.apps), [], placed.loose, true),
    ].filter((g) => g.rows.length > 0),
  ]
}

/** The given apps in the order of the sidebar, those without a place last. */
export function orderedApps(apps: AppDto[], folders: FolderDto[], opts: { hidden?: 'keep' | 'drop'; keepId?: Id } = {}): AppDto[] {
  const placed = placeApps(apps, folders)
  const shown = (folder: FolderDto) => (app: AppDto) => opts.hidden !== 'drop' || folder.isVisible === 1 || app.id === opts.keepId
  return [...byPosition(folders).flatMap((f) => placed.inFolder(f.id).filter(shown(f))), ...placed.loose]
}

/**
 * The folder for a new or accepted account when the user named none: the first visible one that
 * is not apps-only, so a folder the user keeps for apps at the top does not become the default,
 * else the first visible one. The kept place of an uninstalled app counts, as on the server. Null
 * when none is visible.
 */
export function defaultAccountFolderId(
  folders: FolderDto[] | undefined,
  accounts: AccountDto[] | undefined,
  apps: AppDto[] | undefined,
): Id | null {
  const appsOnly = (folder: FolderDto) =>
    accounts !== undefined &&
    (apps ?? []).some((a) => a.folderId === folder.id) &&
    !accounts.some((a) => a.folderId === folder.id)
  const visible = byPosition(folders ?? []).filter((f) => f.isVisible === 1)
  return (visible.find((f) => !appsOnly(f)) ?? visible[0])?.id ?? null
}

/** Whether the server makes the folder of an account sent without one; otherwise it refuses. */
export function blankFolderAccepted(folders: FolderDto[] | undefined): boolean {
  return !folders || folders.length === 0
}

/** The folder a form sends by default: a hidden one, where the account would disappear, only when none is visible. */
export function folderForNewAccount(
  folders: FolderDto[] | undefined,
  accounts: AccountDto[] | undefined,
  apps: AppDto[] | undefined,
): Id | null {
  return defaultAccountFolderId(folders, accounts, apps) ?? byPosition(folders ?? [])[0]?.id ?? null
}
