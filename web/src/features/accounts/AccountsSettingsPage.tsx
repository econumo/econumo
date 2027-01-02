import { useMemo, useState, type ReactNode } from 'react'
import { useNavigate, useSearchParams } from 'react-router'
import { DndContext, DragOverlay, KeyboardSensor, MeasuringStrategy, PointerSensor, closestCenter, useSensor, useSensors, useDroppable } from '@dnd-kit/core'
import type { DragEndEvent, DragOverEvent, DragStartEvent, KeyboardCoordinateGetter } from '@dnd-kit/core'
import { SortableContext, arrayMove, sortableKeyboardCoordinates, useSortable, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { ChevronDown, EyeOff, FolderPlus, GripVertical, MoreVertical, PlusCircle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { EntityIcon } from '@/components/EntityIcon'
import { UserAvatar } from '@/components/UserAvatar'
import { InfoBox } from '@/components/InfoBox'
import { PromptDialog } from '@/components/PromptDialog'
import { ResponsiveDialog, dialogActionsClass } from '@/components/ResponsiveDialog'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { afterIdFromDrop } from '@/lib/ordering'
import { getItem, setItem } from '@/lib/storage'
import { isNotEmpty, isValidFolderName } from '@/lib/validation'
import { useIsCompact } from '@/hooks/useIsCompact'
import { useOnline } from '@/hooks/useOnline'
import { useUiStore } from '@/app/uiStore'
import { RouterPage } from '@/app/router-pages'
import type { AccountDto } from '@/api/dto/account'
import type { AppDto } from '@/api/dto/apps'
import type { FolderDto } from '@/api/dto/folder'
import { AppLogo } from '@/features/apps/AppLogo'
import { AppSettingsDialog } from '@/features/apps/AppSettingsDialog'
import { useAppList } from '@/features/apps/queries'
import { APP_SETTINGS_PUSHED, useCloseAppSettings } from '@/features/apps/settingsHistory'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { ShareEntryList } from '@/features/connections/ShareEntryList'
import { buildShareEntries, hasAccountAdminAccess } from '@/features/connections/shared'
import { useConnections } from '@/features/connections/queries'
import { applyRowMove } from '@/features/sidebar/sidebarDrop'
import { buildSidebarTree, LOOSE_APPS_ID, type SidebarGroup, type SidebarRow, takesRow } from '@/features/sidebar/sidebarTree'
import { useCanLift } from '@/features/sidebar/useCanLift'
import { useMoveRow } from '@/features/sidebar/useMoveRow'
import { useShownTree } from '@/features/sidebar/useShownTree'
import { useUserData } from '@/features/user/queries'
import {
  useAccounts,
  useFolders,
  useCreateFolder,
  useUpdateFolder,
  useReplaceFolder,
  useHideFolder,
  useShowFolder,
  useMoveFolder,
} from './queries'
import { accountSummary } from './accountCredit'
import { AccountActionsMenu } from './AccountActions'
import { useAccountActions } from './useAccountActions'
import type { FolderBucket } from './accountOrdering'
import { bucketsFromTree, moveRowInBuckets, rowCollisions, rowMoveFrom, stepRowInBuckets } from './accountOrdering'
import { snapRowToPointer } from '@/lib/dnd'
import { appsAvailable } from '@/lib/config'

const COLLAPSED_FOLDERS_KEY = 'settings.accounts.collapsedFolders'

interface Grip {
  /** the row may be moved at all */
  enabled: boolean
  /** not now, another move is under way: its grip stays enabled, or a key's drop would lose the focus */
  paused: boolean
}

// One place in a folder. A row that cannot be lifted still takes another one beside it.
function SortableRow({ id, name, grip, onClick, children }: {
  id: string
  name: string
  grip: Grip
  onClick: () => void
  children: ReactNode
}) {
  const isCompact = useIsCompact()
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({
    id,
    disabled: { draggable: !grip.enabled || grip.paused },
  })
  return (
    <li ref={setNodeRef} style={{ transform: CSS.Transform.toString(transform), transition }} className={isDragging ? 'opacity-60' : undefined}>
      {/* the whole row is the click target */}
      <div
        className={`flex items-center gap-2 rounded-md px-1 py-1.5 ${isCompact ? 'active:bg-econumo-hover' : 'cursor-pointer hover:bg-econumo-hover'}`}
        onClick={onClick}
      >
        <button
          type="button"
          aria-label={`drag ${name}`}
          disabled={!grip.enabled}
          className="cursor-grab touch-none text-muted-foreground disabled:cursor-not-allowed disabled:opacity-40"
          onClick={(e) => e.stopPropagation()}
          {...attributes}
          {...(listeners ?? {})}
        >
          <GripVertical className="size-4" />
        </button>
        {children}
      </div>
    </li>
  )
}

function AppRow({ app, grip }: { app: AppDto; grip: Grip }) {
  const navigate = useNavigate()
  return (
    <SortableRow
      id={app.id}
      name={app.name}
      grip={grip}
      onClick={() => void navigate(RouterPage.SETTINGS_ACCOUNTS_APP(app.id), { state: APP_SETTINGS_PUSHED })}
    >
      {/* for the keyboard; its click is the row's */}
      <button type="button" className="flex min-w-0 flex-1 cursor-[inherit] items-center gap-2 text-left">
        <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-econumo-card">
          <AppLogo app={app} className="size-6 rounded" iconClassName="text-lg text-entity-icon" />
        </span>
        <span className="truncate text-sm leading-tight" title={app.name}>
          {app.name}
        </span>
      </button>
    </SortableRow>
  )
}

/** The settings of the app the address names, over this page. */
function OpenAppSettings() {
  const navigate = useNavigate()
  const appId = useSearchParams()[0].get('app')
  const close = useCloseAppSettings(() => void navigate(RouterPage.SETTINGS_ACCOUNTS, { replace: true }))
  return appId && appsAvailable() ? <AppSettingsDialog key={appId} appId={appId} onClose={close} /> : null
}

function AccountRow({ account, grip, onPreview }: { account: AccountDto; grip: Grip; onPreview: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const isCompact = useIsCompact()
  const [menuOpen, setMenuOpen] = useState(false)
  const summary = accountSummary(money, account, t)
  return (
    // compact opens the preview sheet, desktop the context menu
    <SortableRow
      id={account.id}
      name={account.name}
      grip={grip}
      onClick={() => (isCompact ? onPreview() : setMenuOpen(true))}
    >
      <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-econumo-card">
        <EntityIcon name={account.icon} className="text-lg text-entity-icon" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm leading-tight" title={account.name}>
          {account.name}
        </span>
        <span className="flex min-w-0 items-baseline gap-x-1 text-[13px] leading-tight text-muted-foreground">
          <span className="whitespace-nowrap">{money.exact(account.balance, account.currency)}</span>
          {summary ? (
            <>
              <span aria-hidden="true">·</span>
              <span className="min-w-0 truncate tabular-nums">{summary}</span>
            </>
          ) : null}
        </span>
      </span>
      {account.sharedAccess.length > 0 ? (
        <span className="flex items-center -space-x-2" data-testid={`shared-avatars-${account.name}`}>
          <span title={account.owner.name}>
            <UserAvatar avatar={account.owner.avatar} size="sm" className="size-7 ring-2 ring-background" />
          </span>
          {account.sharedAccess.map((entry) => (
            <span key={entry.user.id} title={entry.user.name}>
              <UserAvatar avatar={entry.user.avatar} size="sm" className="size-7 ring-2 ring-background" />
            </span>
          ))}
        </span>
      ) : null}
      {!isCompact ? (
        <AccountActionsMenu account={account} open={menuOpen} onOpenChange={setMenuOpen} />
      ) : null}
    </SortableRow>
  )
}

function FolderSection({
  folder,
  rows,
  index,
  total,
  canDelete,
  collapsed,
  folderDragging,
  onToggleCollapse,
  onAction,
  children,
}: {
  folder: FolderDto
  rows: SidebarRow[]
  index: number
  total: number
  canDelete: boolean
  /** user-toggled collapse (persisted) */
  collapsed: boolean
  /** a folder drag is in progress: every folder renders collapsed */
  folderDragging: boolean
  onToggleCollapse: () => void
  onAction: (action: 'add' | 'up' | 'down' | 'rename' | 'hide' | 'show' | 'delete') => void
  children: ReactNode
}) {
  const { t } = useTranslation()
  const isCompact = useIsCompact()
  const online = useOnline()
  const [menuOpen, setMenuOpen] = useState(false)
  // the section is both a sortable item (folder reorder, desktop) and a drop
  // container for rows; the droppable pauses during a folder drag
  const { attributes, listeners, setNodeRef: setSortableRef, transform, transition, isDragging } = useSortable({
    id: folder.id,
    disabled: isCompact || !online,
  })
  const { setNodeRef: setDroppableRef } = useDroppable({ id: `folder:${folder.id}`, disabled: folderDragging })
  const isHidden = folder.isVisible === 0
  const showRows = !collapsed && !folderDragging
  return (
    <section
      ref={(el) => {
        setSortableRef(el)
        setDroppableRef(el)
      }}
      style={{ transform: CSS.Transform.toString(transform), transition }}
      className={`rounded-md border p-2 ${isHidden ? 'border-dashed bg-muted/50' : ''} ${isDragging ? 'opacity-40' : ''}`}
      data-testid={`folder-${folder.name}`}
    >
      <header
        className={`flex items-center gap-2 rounded-md px-1 ${isCompact ? '' : 'cursor-pointer hover:bg-econumo-hover'} ${showRows ? 'mb-1' : ''}`}
        onClick={() => (isCompact ? undefined : setMenuOpen(true))}
      >
        {!isCompact ? (
          <button
            type="button"
            aria-label={`drag folder ${folder.name}`}
            disabled={!online}
            className="cursor-grab touch-none text-muted-foreground disabled:cursor-not-allowed disabled:opacity-40"
            onClick={(e) => e.stopPropagation()}
            {...attributes}
            {...(listeners ?? {})}
          >
            <GripVertical className="size-4" />
          </button>
        ) : null}
        <span className={`flex-1 truncate text-sm font-medium ${isHidden ? 'text-muted-foreground' : ''}`} title={folder.name}>
          {folder.name}
        </span>
        {!showRows && rows.length > 0 ? (
          <span className="text-xs text-muted-foreground" data-testid={`folder-count-${folder.name}`}>
            {rows.length}
          </span>
        ) : null}
        {isHidden ? <EyeOff className="size-4 text-muted-foreground" aria-label="hidden" /> : null}
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={`toggle folder ${folder.name}`}
          title={t('settings.accounts.folder_toggle')}
          onClick={(e) => {
            e.stopPropagation()
            onToggleCollapse()
          }}
        >
          <ChevronDown className={`size-4 transition-transform ${collapsed ? '-rotate-90' : ''}`} />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          aria-label={`add account to ${folder.name}`}
          disabled={!online}
          onClick={(e) => {
            e.stopPropagation()
            onAction('add')
          }}
        >
          <PlusCircle className="size-4" />
        </Button>
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label={`folder actions ${folder.name}`}
              onClick={(e) => e.stopPropagation()}
            >
              <MoreVertical className="size-4" />
            </Button>
          </DropdownMenuTrigger>
          {/* portaled content still bubbles React clicks to the header — don't reopen the menu */}
          <DropdownMenuContent align="end" onClick={(e) => e.stopPropagation()}>
            {index > 0 ? <DropdownMenuItem disabled={!online} onSelect={() => onAction('up')}>{t('common.button.up.label')}</DropdownMenuItem> : null}
            {index < total - 1 ? (
              <DropdownMenuItem disabled={!online} onSelect={() => onAction('down')}>{t('common.button.down.label')}</DropdownMenuItem>
            ) : null}
            <DropdownMenuItem disabled={!online} onSelect={() => onAction('rename')}>{t('common.button.edit.label')}</DropdownMenuItem>
            <DropdownMenuItem disabled={!online} onSelect={() => onAction(folder.isVisible === 1 ? 'hide' : 'show')}>
              {folder.isVisible === 1 ? t('common.button.hide.label') : t('common.button.show.label')}
            </DropdownMenuItem>
            {canDelete ? (
              <DropdownMenuItem variant="destructive" disabled={!online} onSelect={() => onAction('delete')}>
                {t('common.button.delete.label')}
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuContent>
        </DropdownMenu>
      </header>
      {showRows ? (
        <SortableContext items={rows.map((r) => r.id)} strategy={verticalListSortingStrategy}>
          <ul>{children}</ul>
        </SortableContext>
      ) : null}
    </section>
  )
}

/** Accounts or apps without a folder. An app may be dragged back here, an account may not. */
function LooseSection({ group, rows, folderDragging, children }: { group: SidebarGroup; rows: SidebarRow[]; folderDragging: boolean; children: ReactNode }) {
  const { id, name } = group.folder
  const { setNodeRef } = useDroppable({ id: `folder:${id}`, disabled: folderDragging || id !== LOOSE_APPS_ID })
  return (
    <section ref={setNodeRef} className="rounded-md border border-dashed p-2" data-testid="loose-rows">
      <header className="px-1 text-sm font-medium text-muted-foreground">{name}</header>
      {folderDragging ? null : (
        <SortableContext items={rows.map((r) => r.id)} strategy={verticalListSortingStrategy}>
          <ul>{children}</ul>
        </SortableContext>
      )}
    </section>
  )
}

/**
 * What a screen reader is told of a drag. The place of a row comes from the preview, that of a folder
 * is its index in the list; the text of the end is fixed, as the lists fetched after the move would
 * have it read out again.
 */
type DragStatus = { kind: 'lifted' | 'moved'; id: string; folderIndex?: number } | { text: string }

// dnd-kit hears of no step that the arrows take through the preview, and knows no names: the page tells of drags itself.
const silent = () => undefined
const ANNOUNCEMENTS = { onDragStart: silent, onDragOver: silent, onDragEnd: silent, onDragCancel: silent }

const NO_ACCOUNTS: AccountDto[] = []
const NO_FOLDERS: FolderDto[] = []

export function AccountsSettingsPage() {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const online = useOnline()
  const { data: accounts = NO_ACCOUNTS, isSuccess: accountsLoaded } = useAccounts()
  const { data: loadedFolders } = useFolders()
  const folders = loadedFolders ?? NO_FOLDERS
  const { data: apps } = useAppList()
  const { data: user } = useUserData()
  const { data: connections = [] } = useConnections()
  const openAccountModal = useUiStore((s) => s.openAccountModal)
  const previewActions = useAccountActions()

  const createFolder = useCreateFolder()
  const updateFolder = useUpdateFolder()
  const replaceFolder = useReplaceFolder()
  const hideFolder = useHideFolder()
  const showFolder = useShowFolder()
  const moveFolder = useMoveFolder()
  const { move: moveRow, pending } = useMoveRow()
  const { canLift, isMovable, appsLive } = useCanLift(pending)

  const [createOpen, setCreateOpen] = useState(false)
  const [renameTarget, setRenameTarget] = useState<FolderDto | null>(null)
  const [deleteFolderTarget, setDeleteFolderTarget] = useState<FolderDto | null>(null)
  const [previewAccount, setPreviewAccount] = useState<AccountDto | null>(null)

  // read the live cache copy so optimistic grant/revoke updates show immediately
  const previewLive = previewAccount ? accounts.find((a) => a.id === previewAccount.id) ?? previewAccount : null

  const previewEntries = user && previewLive ? buildShareEntries(connections, previewLive.sharedAccess, user.id, previewLive.owner.id) : []

  const folderIds = useMemo(() => folders.map((f) => f.id), [folders])
  const live = useMemo(
    () =>
      buildSidebarTree({
        accounts, folders, apps: appsAvailable() ? (apps ?? []) : [],
        // this page shows no totals
        userCurrency: null, exchange: (_from, _to, amount) => amount,
        names: { accounts: t('accounts.folders.default_folder'), apps: t('apps.sidebar.group') },
        includeEmpty: true, includeHidden: true,
      }),
    [accounts, folders, apps, t],
  )
  const tree = useShownTree(live, pending)
  const rowsById = new Map(tree.flatMap((g) => g.rows).map((r) => [r.id, r]))
  const serverBuckets = useMemo(() => bucketsFromTree(tree), [tree])

  // Live drag preview; from the drop until the move is done `tree` keeps the arrangement.
  const [dragBuckets, setDragBuckets] = useState<FolderBucket[] | null>(null)
  const buckets = dragBuckets ?? serverBuckets

  const [dragStatus, setDragStatus] = useState<DragStatus | null>(null)
  const rowText = (kind: 'lifted' | 'moved' | 'dropped' | 'cancelled', id: string, shown: FolderBucket[]): string => {
    const bucket = shown.find((b) => b.rowIds.includes(id))
    const group = tree.find((g) => g.folder.id === bucket?.folderId)
    const row = rowsById.get(id)
    // gone from the lists during the drag
    if (!bucket || !group || !row) {
      return ''
    }
    const rowIds = bucket.rowIds.filter((rowId) => rowsById.has(rowId))
    return t(`settings.accounts.row_drag.${kind}`, {
      name: row.kind === 'app' ? row.app.name : row.account.name,
      place: group.synthetic ? group.folder.name : t('settings.accounts.row_drag.folder', { folder: group.folder.name }),
      position: rowIds.indexOf(id) + 1,
      total: rowIds.length,
    })
  }
  const folderText = (kind: 'lifted' | 'moved' | 'dropped' | 'cancelled', id: string, index: number): string => {
    const folder = folders.find((f) => f.id === id)
    return folder ? t(`settings.accounts.folder_drag.${kind}`, { name: folder.name, position: index + 1, total: folders.length }) : ''
  }
  const statusText = (status: DragStatus | null): string => {
    if (!status) {
      return ''
    }
    if ('text' in status) {
      return status.text
    }
    return status.folderIndex === undefined ? rowText(status.kind, status.id, buckets) : folderText(status.kind, status.id, status.folderIndex)
  }
  // While a folder itself is dragged, every section collapses to a bare header
  // so the reorder reads as a plain folder list.
  const [draggingFolderId, setDraggingFolderId] = useState<string | null>(null)
  const draggingFolder = draggingFolderId ? folders.find((f) => f.id === draggingFolderId) ?? null : null

  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(
    () => new Set((getItem(COLLAPSED_FOLDERS_KEY) as string[] | null) ?? []),
  )
  const takes = (bucket: FolderBucket, id: string): boolean => {
    const group = tree.find((g) => g.folder.id === bucket.folderId)
    const row = rowsById.get(id)
    return group !== undefined && row !== undefined && takesRow(group, row)
  }
  // An app of the apps group that comes back to it stands where it was: the group keeps its order.
  const preview = (id: string, next: (prev: FolderBucket[]) => FolderBucket[]) => {
    const inGroup = (all: FolderBucket[]) => all.some((b) => b.folderId === LOOSE_APPS_ID && b.rowIds.includes(id))
    setDragBuckets((prev) => {
      const moved = next(prev ?? serverBuckets)
      return inGroup(moved) && inGroup(serverBuckets) ? serverBuckets : moved
    })
    setDragStatus({ kind: 'moved', id })
  }

  // The arrows step a row through the preview itself. A folder is carried by its position on the
  // screen: its preview is made of transforms. A folded folder is passed over: it would hide the row.
  const keyboardCoordinates: KeyboardCoordinateGetter = (event, args) => {
    if (folderIds.includes(String(args.active))) {
      return sortableKeyboardCoordinates(event, args)
    }
    if (event.code === 'ArrowUp' || event.code === 'ArrowDown') {
      event.preventDefault()
      const id = String(args.active)
      const open = (b: FolderBucket) => takes(b, id) && !collapsedIds.has(b.folderId)
      preview(id, (prev) => stepRowInBuckets(prev, id, event.code === 'ArrowUp' ? -1 : 1, open))
      const { draggableNodes } = args.context
      requestAnimationFrame(() => draggableNodes.get(args.active)?.node.current?.scrollIntoView({ block: 'nearest' }))
    }
    return undefined
  }
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: keyboardCoordinates }),
  )

  const toggleCollapsed = (id: string) => {
    setCollapsedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) {
        next.delete(id)
      } else {
        next.add(id)
      }
      setItem(COLLAPSED_FOLDERS_KEY, [...next])
      return next
    })
  }

  const bucketRows = (folderId: string): SidebarRow[] =>
    (buckets.find((b) => b.folderId === folderId)?.rowIds ?? []).flatMap((id) => rowsById.get(id) ?? [])
  const gripOf = (row: SidebarRow): Grip => ({ enabled: isMovable(row), paused: pending !== null })
  const renderRow = (row: SidebarRow) =>
    row.kind === 'app' ? (
      <AppRow key={row.id} app={row.app} grip={gripOf(row)} />
    ) : (
      <AccountRow key={row.id} account={row.account} grip={gripOf(row)} onPreview={() => setPreviewAccount(row.account)} />
    )

  // The first folder is where accounts go by default, so it stays while it holds one.
  const canDeleteFolder = (folder: FolderDto, index: number) =>
    folders.length > 1 && (index > 0 || (accountsLoaded && !accounts.some((a) => a.folderId === folder.id)))

  const folderNameValidator = (value: string): string | null => {
    if (!isNotEmpty(value)) {
      return t('accounts.form.folder.validation.empty_name')
    }
    if (!isValidFolderName(value)) {
      return t('accounts.form.folder.validation.error_name_length')
    }
    return null
  }

  const handleFolderAction = (folder: FolderDto, index: number, action: 'add' | 'up' | 'down' | 'rename' | 'hide' | 'show' | 'delete') => {
    if (action === 'add') {
      openAccountModal({ folderId: folder.id })
    } else if (action === 'rename') {
      setRenameTarget(folder)
    } else if (action === 'hide') {
      hideFolder.mutate(folder.id)
    } else if (action === 'show') {
      showFolder.mutate(folder.id)
    } else if (action === 'delete') {
      setDeleteFolderTarget(folder)
    } else {
      const swapWith = action === 'up' ? index - 1 : index + 1
      const orderedIds = folders.map((f) => f.id)
      ;[orderedIds[index], orderedIds[swapWith]] = [orderedIds[swapWith], orderedIds[index]]
      moveFolder.mutate({ id: folder.id, afterId: afterIdFromDrop(orderedIds, folder.id) })
    }
  }

  const folderIndexOf = (overId: string | number) => folderIds.indexOf(String(overId).replace(/^folder:/, ''))

  const handleDragStart = (event: DragStartEvent) => {
    const folderIndex = folderIds.indexOf(String(event.active.id))
    if (folderIndex !== -1) {
      setDraggingFolderId(String(event.active.id))
      setDragStatus({ kind: 'lifted', id: String(event.active.id), folderIndex })
      return
    }
    setDragBuckets(serverBuckets)
    setDragStatus({ kind: 'lifted', id: String(event.active.id) })
  }

  const handleDragOver = (event: DragOverEvent) => {
    const { active, over } = event
    // folder reorder previews via the sortable transforms, no bucket math needed
    if (draggingFolderId) {
      const folderIndex = over ? folderIndexOf(over.id) : -1
      // the lift itself comes here too, over the folder's own place: it must not replace "Lifted"
      if (folderIndex !== -1) {
        setDragStatus((prev) =>
          prev && 'folderIndex' in prev && prev.folderIndex === folderIndex ? prev : { kind: 'moved', id: draggingFolderId, folderIndex },
        )
      }
      return
    }
    if (!over || active.id === over.id) {
      return
    }
    preview(String(active.id), (prev) => moveRowInBuckets(prev, String(active.id), String(over.id)))
  }

  const handleDragEnd = (event: DragEndEvent) => {
    const { active, over } = event
    if (draggingFolderId) {
      setDraggingFolderId(null)
      const from = folderIds.indexOf(draggingFolderId)
      const to = over ? folderIndexOf(over.id) : -1
      // the connection may have gone since the lift
      if (from === -1 || to === -1 || !online) {
        setDragStatus({ text: folderText('cancelled', draggingFolderId, from) })
        return
      }
      setDragStatus({ text: folderText('dropped', draggingFolderId, to) })
      if (from === to) {
        return
      }
      const reordered = arrayMove(folderIds, from, to)
      moveFolder.mutate({ id: draggingFolderId, afterId: afterIdFromDrop(reordered, draggingFolderId) })
      return
    }
    // what is shown is what is sent: every new target already went into the preview
    const id = String(active.id)
    const move = rowMoveFrom(tree, dragBuckets ?? serverBuckets, id, appsLive)
    setDragBuckets(null)
    // the connection may have gone since the lift
    if (move && !canLift(move.row)) {
      setDragStatus({ text: rowText('cancelled', id, serverBuckets) })
      return
    }
    // where it lands, which without app anchors may be above the place it was let go at
    setDragStatus({ text: rowText('dropped', id, move ? bucketsFromTree(applyRowMove(tree, move)) : serverBuckets) })
    if (move) {
      moveRow(move)
    }
  }

  return (
    <SettingsShell
      title={t('settings.accounts.header')}
      backTo={RouterPage.SETTINGS}
      actions={
        <Button type="button" size="sm" disabled={!online} onClick={() => setCreateOpen(true)}>
          <FolderPlus className="size-4" />
          <span className="hidden sm:inline">{t('settings.accounts.create_folder')}</span>
        </Button>
      }
    >
      <InfoBox>{t('settings.accounts.info')}</InfoBox>

      {accounts.length === 0 ? (
        <button type="button" disabled={!online} className="px-1 py-2 text-sm text-econumo-link underline disabled:no-underline disabled:opacity-50" onClick={() => openAccountModal({})}>
          {t('settings.accounts.list_empty_create')} {t('settings.accounts.list_empty_new_account')}
        </button>
      ) : null}

      <DndContext
        sensors={sensors}
        collisionDetection={draggingFolderId ? closestCenter : (args) => rowCollisions(buckets.filter((b) => takes(b, String(args.active.id))))(args)}
        // collapsing the folders on drag start reshuffles the layout, so the
        // droppable rects must be re-measured mid-drag, not cached from before
        measuring={{ droppable: { strategy: MeasuringStrategy.Always } }}
        modifiers={draggingFolderId ? [snapRowToPointer] : undefined}
        onDragStart={handleDragStart}
        onDragOver={handleDragOver}
        onDragEnd={handleDragEnd}
        onDragCancel={({ active }) => {
          setDragBuckets(null)
          setDraggingFolderId(null)
          const id = String(active.id)
          setDragStatus({ text: draggingFolderId ? folderText('cancelled', id, folderIds.indexOf(id)) : rowText('cancelled', id, serverBuckets) })
        }}
        accessibility={{ announcements: ANNOUNCEMENTS, screenReaderInstructions: { draggable: t('settings.accounts.drag_instructions') } }}
      >
        <SortableContext items={folderIds} strategy={verticalListSortingStrategy}>
          <div className="mt-3 flex flex-col gap-3">
            {folders.map((folder, index) => (
              <FolderSection
                key={folder.id}
                folder={folder}
                index={index}
                total={folders.length}
                rows={bucketRows(folder.id)}
                canDelete={canDeleteFolder(folder, index)}
                collapsed={collapsedIds.has(folder.id)}
                folderDragging={draggingFolderId !== null}
                onToggleCollapse={() => toggleCollapsed(folder.id)}
                onAction={(action) => handleFolderAction(folder, index, action)}
              >
                {bucketRows(folder.id).map(renderRow)}
              </FolderSection>
            ))}
            {/* without the folders every row would stand here, with nowhere to go */}
            {(loadedFolders ? tree : [])
              .filter((group) => group.synthetic)
              .map((group) => (
                <LooseSection key={group.folder.id} group={group} rows={bucketRows(group.folder.id)} folderDragging={draggingFolderId !== null}>
                  {bucketRows(group.folder.id).map(renderRow)}
                </LooseSection>
              ))}
          </div>
        </SortableContext>
        {/* the pointer-following copy: the in-list section only marks the drop slot,
            so the collapse-on-grab layout shift cannot fling the dragged folder away */}
        <DragOverlay>
          {draggingFolder ? (
            <section
              className={`rounded-md border bg-background p-2 shadow-lg ${
                draggingFolder.isVisible === 0 ? 'border-dashed bg-muted/50' : ''
              }`}
            >
              <header className="flex items-center gap-2 px-1">
                <GripVertical className="size-4 cursor-grabbing text-muted-foreground" />
                <span
                  className={`flex-1 truncate text-sm font-medium ${
                    draggingFolder.isVisible === 0 ? 'text-muted-foreground' : ''
                  }`}
                >
                  {draggingFolder.name}
                </span>
                {bucketRows(draggingFolder.id).length > 0 ? (
                  <span className="text-xs text-muted-foreground">{bucketRows(draggingFolder.id).length}</span>
                ) : null}
              </header>
            </section>
          ) : null}
        </DragOverlay>
      </DndContext>
      {/* at the top: below a long list it would give the page a second scroll area */}
      <div role="status" aria-live="assertive" aria-atomic="true" className="sr-only top-0 left-0" data-testid="drag-status">
        {statusText(dragStatus)}
      </div>

      {previewActions.dialogs}

      <PromptDialog
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onSubmit={(name) => {
          createFolder.mutate(name, { onSuccess: () => setCreateOpen(false) })
        }}
        title={t('settings.accounts.create_folder_modal.header')}
        inputLabel={t('accounts.form.folder.label')}
        validate={folderNameValidator}
        submitLabel={t('common.button.create.label')}
        cancelLabel={t('common.button.cancel.label')}
      />

      <PromptDialog
        open={renameTarget !== null}
        onClose={() => setRenameTarget(null)}
        onSubmit={(name) => {
          if (renameTarget) {
            updateFolder.mutate({ id: renameTarget.id, name }, { onSuccess: () => setRenameTarget(null) })
          }
        }}
        title={t('settings.accounts.update_folder_modal.header')}
        inputLabel={t('accounts.form.folder.label')}
        initialValue={renameTarget?.name ?? ''}
        validate={folderNameValidator}
        submitLabel={t('common.button.update.label')}
        cancelLabel={t('common.button.cancel.label')}
      />

      <ConfirmDialog
        open={deleteFolderTarget !== null}
        onClose={() => setDeleteFolderTarget(null)}
        onConfirm={() => {
          if (deleteFolderTarget) {
            const others = folders.filter((f) => f.id !== deleteFolderTarget.id)
            const fallback = others.find((f) => f.isVisible === 1) ?? others.at(0)
            if (fallback) {
              replaceFolder.mutate({ id: deleteFolderTarget.id, replaceId: fallback.id }, { onSettled: () => setDeleteFolderTarget(null) })
            }
          }
        }}
        title={t('settings.accounts.delete_folder_modal.title')}
        question={t('settings.accounts.delete_folder_modal.question', { folder: deleteFolderTarget?.name ?? '' })}
        confirmLabel={t('common.button.delete.label')}
        cancelLabel={t('common.button.cancel.label')}
        destructive
      />

      {previewLive ? (
        <ResponsiveDialog
          open
          onOpenChange={(o) => !o && setPreviewAccount(null)}
          title={t('settings.accounts.preview_account_modal.header')}
        >
          <div className="flex items-center gap-3">
            <EntityIcon name={previewLive.icon} className="text-2xl text-muted-foreground" />
            <span className="flex min-w-0 flex-col">
              <span className="truncate text-sm font-medium">{previewLive.name}</span>
              <span className="text-xs text-muted-foreground">
                {money.exact(previewLive.balance, previewLive.currency, { extraDigits: true })}
              </span>
            </span>
          </div>
          {user && hasAccountAdminAccess(previewLive, user.id) ? (
            <div className="mt-4 flex flex-col gap-1">
              <span className="text-[11px] text-muted-foreground">{t('settings.accounts.list_actions.access')}</span>
              {previewEntries.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t('connections.modals.share_access.list_empty')}</p>
              ) : (
                <ShareEntryList
                  kind="accounts"
                  entries={previewEntries}
                  onPick={(entry) => {
                    if (entry.role !== 'owner') {
                      previewActions.pickLevel(previewLive.id, entry)
                    }
                  }}
                />
              )}
            </div>
          ) : previewLive.sharedAccess.length > 0 ? (
            <div className="mt-4 flex flex-col gap-1">
              <span className="text-[11px] text-muted-foreground">{t('settings.accounts.list_actions.access')}</span>
              <ShareEntryList
                kind="accounts"
                entries={[
                  { user: previewLive.owner, role: 'owner' },
                  ...previewLive.sharedAccess.map((a) => ({ user: a.user, role: a.role, isAccepted: a.isAccepted === 1 })),
                ]}
              />
            </div>
          ) : null}
          <div className={`mt-4 ${dialogActionsClass}`}>
            <Button
              type="button"
              variant="destructive"
              disabled={!online}
              onClick={() => {
                previewActions.remove(previewLive)
                setPreviewAccount(null)
              }}
            >
              {t(previewLive.owner.id === user?.id ? 'common.button.delete.label' : 'common.button.decline.label')}
            </Button>
            <Button
              type="button"
              onClick={() => {
                previewActions.edit(previewLive)
                setPreviewAccount(null)
              }}
            >
              {t('common.button.edit.label')}
            </Button>
          </div>
        </ResponsiveDialog>
      ) : null}
      <OpenAppSettings />
    </SettingsShell>
  )
}
