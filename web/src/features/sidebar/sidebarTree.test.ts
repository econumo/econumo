import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { FolderDto } from '@/api/dto/folder'
import { accountRow, appRow, folderRow, usd } from '@/test/sidebarRows'
import {
  blankFolderAccepted,
  buildSidebarTree,
  defaultAccountFolderId,
  folderForNewAccount,
  LOOSE_ACCOUNTS_ID,
  LOOSE_APPS_ID,
  mergeRows,
  orderedApps,
  type SidebarGroup,
} from './sidebarTree'

const eur = { id: 'eur', code: 'EUR', name: 'Euro', symbol: '€', fractionDigits: 2 }

const build = (
  input: { accounts?: AccountDto[]; folders?: FolderDto[]; apps?: AppDto[] },
  opts: { includeEmpty?: boolean; includeHidden?: boolean } = {},
): SidebarGroup[] =>
  buildSidebarTree({
    accounts: input.accounts ?? [],
    folders: input.folders ?? [folderRow({})],
    apps: input.apps ?? [],
    userCurrency: usd,
    // returns the amount unchanged
    exchange: (_from, _to, amount) => amount,
    names: { accounts: 'All accounts', apps: 'Apps' },
    ...opts,
  })

const ids = (rows: { id: string }[]) => rows.map((r) => r.id)
const shape = (groups: SidebarGroup[]) => groups.map((g) => [g.folder.id, ids(g.rows)])

describe('mergeRows', () => {
  const first = accountRow({ id: 'acc-1', position: 0, sortKey: 'a0' })
  const second = accountRow({ id: 'acc-2', position: 1, sortKey: 'a2' })
  const app = appRow({ id: 'app-1', sortKey: 'a1' })

  it('puts an app between the accounts its key stands between', () => {
    const rows = mergeRows([second, first], [app])
    expect(ids(rows)).toEqual(['acc-1', 'app-1', 'acc-2'])
    expect(rows.map((r) => r.kind)).toEqual(['account', 'app', 'account'])
  })

  it('merges lists of different age: an account gone from one list shifts no row', () => {
    expect(ids(mergeRows([{ ...second, position: 0 }], [app]))).toEqual(['app-1', 'acc-2'])
  })

  it('compares keys bytewise and breaks ties by id', () => {
    expect(ids(mergeRows([accountRow({ id: 'acc', sortKey: 'aa' })], [appRow({ id: 'app', sortKey: 'aZ' })]))).toEqual(['app', 'acc'])
    expect(ids(mergeRows([accountRow({ id: 'm', sortKey: 'a1' })], [appRow({ id: 'z', sortKey: 'a1' }), appRow({ id: 'b', sortKey: 'a1' })]))).toEqual(['b', 'm', 'z'])
  })

  it('an account without a key keeps its position and follows the account before it', () => {
    const legacy = accountRow({ id: 'acc-0', position: 0, sortKey: '' })
    const moved = accountRow({ id: 'moved', position: 2 })
    expect(ids(mergeRows([legacy, { ...first, position: 1 }, moved, { ...second, position: 3 }], [app]))).toEqual(['acc-0', 'acc-1', 'moved', 'app-1', 'acc-2'])
  })
})

describe('buildSidebarTree', () => {
  it('groups position-sorted accounts into visible position-sorted folders', () => {
    const tree = build({
      accounts: [accountRow({ id: 'a2', folderId: 'f2', position: 1, balance: '5' }), accountRow({ id: 'a1', position: 0, balance: '3' })],
      folders: [folderRow({ id: 'f2', name: 'Second', position: 1 }), folderRow({})],
    })
    expect(shape(tree)).toEqual([['f1', ['a1']], ['f2', ['a2']]])
    expect(tree.every((g) => !g.synthetic)).toBe(true)
  })

  it('mixes the rows of each folder by key', () => {
    const tree = build({
      accounts: [accountRow({ id: 'a1', position: 0, sortKey: 'a0' }), accountRow({ id: 'a2', position: 1, sortKey: 'a2' })],
      apps: [appRow({ id: 'p1', sortKey: 'a1' })],
    })
    expect(shape(tree)).toEqual([['f1', ['a1', 'p1', 'a2']]])
  })

  it('a hidden folder hides its accounts and its apps', () => {
    const input = {
      accounts: [accountRow({ id: 'a1', folderId: 'fh' })],
      apps: [appRow({ id: 'p1', folderId: 'fh' })],
      folders: [folderRow({ id: 'fh', isVisible: 0 })],
    }
    expect(build(input)).toEqual([])
    expect(shape(build(input, { includeHidden: true }))).toEqual([['fh', ['a1', 'p1']]])
  })

  it('drops folders with no rows unless they are asked for', () => {
    const input = { accounts: [accountRow({ id: 'a1' })], folders: [folderRow({}), folderRow({ id: 'f-empty', position: 1 }), folderRow({ id: 'f-hidden', position: 2, isVisible: 0 })] }
    expect(shape(build(input))).toEqual([['f1', ['a1']]])
    expect(shape(build(input, { includeEmpty: true }))).toEqual([['f1', ['a1']], ['f-empty', []]])
    expect(shape(build(input, { includeEmpty: true, includeHidden: true }))).toEqual([['f1', ['a1']], ['f-empty', []], ['f-hidden', []]])
  })

  it('puts folderless accounts into a trailing synthetic translated folder', () => {
    const tree = build({ accounts: [accountRow({ id: 'a1' }), accountRow({ id: 'a2', folderId: null, position: 1 })] })
    expect(shape(tree)).toEqual([['f1', ['a1']], [LOOSE_ACCOUNTS_ID, ['a2']]])
    expect(tree[1]).toMatchObject({ folder: { name: 'All accounts', isVisible: 1 }, synthetic: true })
  })

  it('puts an app without a place into the trailing apps group, also one from an older list', () => {
    const { folderId: _f, sortKey: _k, ...older } = appRow({ id: 'p-old' })
    const tree = build({
      accounts: [accountRow({ id: 'a1' }), accountRow({ id: 'a2', folderId: null, position: 1 })],
      apps: [appRow({ id: 'p-new', folderId: null, sortKey: '' }), older, appRow({ id: 'p-loose', folderId: null, sortKey: 'a1' })],
    })
    expect(shape(tree)).toEqual([['f1', ['a1']], [LOOSE_ACCOUNTS_ID, ['a2']], [LOOSE_APPS_ID, ['p-loose', 'p-new', 'p-old']]])
    expect(tree[2]).toMatchObject({ folder: { name: 'Apps' }, synthetic: true, total: null, currency: null })
  })

  it('a row whose folder is not in the folder list goes to its trailing group', () => {
    const tree = build({ accounts: [accountRow({ id: 'a1', folderId: 'f-new' })], apps: [appRow({ id: 'p1', folderId: 'f-new' })] })
    expect(shape(tree)).toEqual([[LOOSE_ACCOUNTS_ID, ['a1']], [LOOSE_APPS_ID, ['p1']]])
  })

  it('leaves out an app that is not installed, even with a folder from before', () => {
    expect(build({ apps: [appRow({ isInstalled: false })] })).toEqual([])
  })

  it('a folder holding only apps has no total', () => {
    expect(build({ apps: [appRow({})] })[0]).toMatchObject({ total: null, currency: null })
  })

  it('uses the native currency total when a folder has one currency, and no app counts in it', () => {
    const [group] = build({
      accounts: [accountRow({ id: 'a1', balance: '10', currency: eur }), accountRow({ id: 'a2', position: 1, balance: '5', currency: eur })],
      apps: [appRow({})],
    })
    expect(group).toMatchObject({ total: '15', currency: eur })
  })

  it('converts to the user currency when the folder mixes currencies', () => {
    const [group] = build({ accounts: [accountRow({ id: 'a1', balance: '10', currency: eur }), accountRow({ id: 'a2', position: 1, balance: '5' })] })
    expect(group).toMatchObject({ total: '15', currency: usd })
  })

  it('sums large decimal values without loss of precision', () => {
    const [group] = build({ accounts: [accountRow({ id: 'a1', balance: '9007199254740993' }), accountRow({ id: 'a2', position: 1, balance: '9007199254740993' })] })
    expect(group).toMatchObject({ total: '18014398509481986', currency: usd })
  })
})

describe('orderedApps', () => {
  const folders = [folderRow({ id: 'f2', position: 2 }), folderRow({ id: 'fh', position: 1, isVisible: 0 }), folderRow({})]
  const apps = [
    appRow({ id: 'loose', folderId: null, sortKey: '' }),
    appRow({ id: 'second', folderId: 'f2', sortKey: 'a0' }),
    appRow({ id: 'hidden', folderId: 'fh', sortKey: 'a1' }),
    appRow({ id: 'first-b', sortKey: 'a9' }),
    appRow({ id: 'first-a', sortKey: 'a8' }),
  ]

  it('is folder-first, then by key, with the unplaced last', () => {
    expect(ids(orderedApps(apps, folders))).toEqual(['first-a', 'first-b', 'hidden', 'second', 'loose'])
  })

  it('drops the apps of hidden folders on request, except the one to keep', () => {
    expect(ids(orderedApps(apps, folders, { hidden: 'drop' }))).toEqual(['first-a', 'first-b', 'second', 'loose'])
    expect(ids(orderedApps(apps, folders, { hidden: 'drop', keepId: 'hidden' }))).toEqual(['first-a', 'first-b', 'hidden', 'second', 'loose'])
  })
})

describe('defaultAccountFolderId', () => {
  const appsFolder = folderRow({ id: 'fa', name: 'Apps', position: 0 })
  const general = folderRow({ id: 'f1', position: 1 })
  const app = appRow({ folderId: 'fa' })

  it('takes the first visible folder by position', () => {
    expect(defaultAccountFolderId([folderRow({ id: 'h', isVisible: 0 }), folderRow({ id: 'v', position: 1 })], [], [])).toBe('v')
    expect(defaultAccountFolderId([folderRow({ id: 'b', position: 1 }), folderRow({ id: 'a' })], [], [])).toBe('a')
  })

  it('skips a folder that holds an app and no account', () => {
    expect(defaultAccountFolderId([appsFolder, general], [accountRow({ folderId: 'f1' })], [app])).toBe('f1')
    expect(defaultAccountFolderId([appsFolder, general], [accountRow({ folderId: 'fa' })], [app])).toBe('fa')
  })

  it('keeps an empty folder', () => {
    expect(defaultAccountFolderId([appsFolder, general], [], [appRow({ folderId: 'f1' })])).toBe('fa')
  })

  it('skips the kept place of an uninstalled app too, as the server does', () => {
    expect(defaultAccountFolderId([appsFolder, general], [], [{ ...app, isInstalled: false }])).toBe('f1')
  })

  it('does not judge a folder by a list that is not there yet', () => {
    expect(defaultAccountFolderId([appsFolder, general], undefined, [app])).toBe('fa')
    expect(defaultAccountFolderId([appsFolder, general], [], undefined)).toBe('fa')
  })

  it('is null when no folder is left', () => {
    expect(defaultAccountFolderId([appsFolder], [], [app])).toBeNull()
    expect(defaultAccountFolderId([folderRow({ isVisible: 0 })], [], [])).toBeNull()
    expect(defaultAccountFolderId([], [], [])).toBeNull()
    expect(defaultAccountFolderId(undefined, [], [])).toBeNull()
  })
})

it('blankFolderAccepted: no folder at all, or no account while an app has a folder', () => {
  const app = appRow({})
  expect(blankFolderAccepted([], [], [])).toBe(true)
  expect(blankFolderAccepted(undefined, undefined, undefined)).toBe(true)
  expect(blankFolderAccepted([folderRow({})], [], [app])).toBe(true)
  expect(blankFolderAccepted([folderRow({})], [], [{ ...app, isInstalled: false }])).toBe(true)
  expect(blankFolderAccepted([folderRow({})], [], [])).toBe(false)
  expect(blankFolderAccepted([folderRow({})], [accountRow({})], [app])).toBe(false)
})

it('folderForNewAccount: the default, else blank where the server takes it, else the first visible folder, else the first', () => {
  const appsFolder = folderRow({ id: 'fa', position: 0 })
  const hidden = folderRow({ id: 'fh', position: 1, isVisible: 0 })
  const app = appRow({ folderId: 'fa' })
  expect(folderForNewAccount([appsFolder, folderRow({ id: 'f2', position: 1 })], [], [app])).toBe('f2')
  expect(folderForNewAccount([appsFolder], [], [app])).toBeNull()
  expect(folderForNewAccount([], [], [])).toBeNull()
  expect(folderForNewAccount([hidden], [accountRow({ folderId: 'fh' })], [])).toBe('fh')
  // an account put into the hidden folder would disappear
  expect(folderForNewAccount([{ ...hidden, position: 0 }, { ...appsFolder, position: 1 }], [accountRow({ folderId: 'fh' })], [app])).toBe('fa')
})
