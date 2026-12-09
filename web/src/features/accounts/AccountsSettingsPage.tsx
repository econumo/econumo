import { useMemo, useState } from 'react'
import { DndContext, DragOverlay, KeyboardSensor, MeasuringStrategy, PointerSensor, closestCenter, useSensor, useSensors, useDroppable } from '@dnd-kit/core'
import type { DragEndEvent, DragOverEvent, DragStartEvent } from '@dnd-kit/core'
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
import type { FolderDto } from '@/api/dto/folder'
import { SettingsShell } from '@/features/settings/SettingsShell'
import { ShareEntryList } from '@/features/connections/ShareEntryList'
import { buildShareEntries, hasAccountAdminAccess } from '@/features/connections/shared'
import { useConnections } from '@/features/connections/queries'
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
  useMoveAccount,
} from './queries'
import { settingsParts } from './accountCredit'
import { AccountActionsMenu } from './AccountActions'
import { useAccountActions } from './useAccountActions'
import type { FolderBucket } from './accountOrdering'
import { accountCollisions, bucketsFromAccounts, moveAccount, accountMoveFrom } from './accountOrdering'
import { snapRowToPointer } from '@/lib/dnd'

const COLLAPSED_FOLDERS_KEY = 'settings.accounts.collapsedFolders'


function AccountRow({ account, onPreview }: { account: AccountDto; onPreview: () => void }) {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const isCompact = useIsCompact()
  const online = useOnline()
  const [menuOpen, setMenuOpen] = useState(false)
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id: account.id, disabled: !online })
  const [type, ...amounts] = settingsParts(money, account, t)
  return (
    <li ref={setNodeRef} style={{ transform: CSS.Transform.toString(transform), transition }} className={isDragging ? 'opacity-60' : undefined}>
      {/* the whole row is the click target: compact opens the preview sheet, desktop the context menu */}
      <div
        className={`flex items-center gap-2 rounded-md px-1 py-1.5 ${isCompact ? 'active:bg-econumo-hover' : 'cursor-pointer hover:bg-econumo-hover'}`}
        onClick={() => (isCompact ? onPreview() : setMenuOpen(true))}
      >
        <button
          type="button"
          aria-label={`drag ${account.name}`}
          disabled={!online}
          className="cursor-grab touch-none text-muted-foreground disabled:cursor-not-allowed disabled:opacity-40"
          onClick={(e) => e.stopPropagation()}
          {...attributes}
          {...(listeners ?? {})}
        >
          <GripVertical className="size-4" />
        </button>
        <span className="grid size-9 shrink-0 place-items-center rounded-lg bg-econumo-card">
          <EntityIcon name={account.icon} className="text-lg text-entity-icon" />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm leading-tight" title={account.name}>
            {account.name}
          </span>
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-1 text-[13px] leading-tight text-muted-foreground">
            <span className="flex min-w-0 max-w-full items-baseline gap-x-1">
              <span className="whitespace-nowrap">{money.exact(account.balance, account.currency)}</span>
              {type ? (
                <>
                  <span aria-hidden="true">·</span>
                  <span className="min-w-0 truncate">{type}</span>
                </>
              ) : null}
            </span>
            {amounts.map((part, index) => (
              <span key={index} className="inline-flex gap-x-1 whitespace-nowrap">
                <span aria-hidden="true">·</span>
                {part}
              </span>
            ))}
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
      </div>
    </li>
  )
}

function FolderSection({
  folder,
  accounts,
  index,
  total,
  collapsed,
  folderDragging,
  onToggleCollapse,
  onAction,
  children,
}: {
  folder: FolderDto
  accounts: AccountDto[]
  index: number
  total: number
  /** user-toggled collapse (persisted) */
  collapsed: boolean
  /** a folder drag is in progress: every folder renders collapsed */
  folderDragging: boolean
  onToggleCollapse: () => void
  onAction: (action: 'add' | 'up' | 'down' | 'rename' | 'hide' | 'show' | 'delete') => void
  children: React.ReactNode
}) {
  const { t } = useTranslation()
  const isCompact = useIsCompact()
  const online = useOnline()
  const [menuOpen, setMenuOpen] = useState(false)
  // the section is both a sortable item (folder reorder, desktop) and a drop
  // container for accounts; the account droppable pauses during a folder drag
  const { attributes, listeners, setNodeRef: setSortableRef, transform, transition, isDragging } = useSortable({
    id: folder.id,
    disabled: isCompact || !online,
  })
  const { setNodeRef: setDroppableRef } = useDroppable({ id: `folder:${folder.id}`, disabled: folderDragging })
  const isHidden = folder.isVisible === 0
  const showAccounts = !collapsed && !folderDragging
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
        className={`flex items-center gap-2 rounded-md px-1 ${isCompact ? '' : 'cursor-pointer hover:bg-econumo-hover'} ${showAccounts ? 'mb-1' : ''}`}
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
        {!showAccounts && accounts.length > 0 ? (
          <span className="text-xs text-muted-foreground" data-testid={`folder-count-${folder.name}`}>
            {accounts.length}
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
            {index > 0 ? (
              <DropdownMenuItem variant="destructive" disabled={!online} onSelect={() => onAction('delete')}>
                {t('common.button.delete.label')}
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuContent>
        </DropdownMenu>
      </header>
      {showAccounts ? (
        <SortableContext items={accounts.map((a) => a.id)} strategy={verticalListSortingStrategy}>
          <ul>{children}</ul>
        </SortableContext>
      ) : null}
    </section>
  )
}

export function AccountsSettingsPage() {
  const { t } = useTranslation()
  const money = useMoneyFormat()
  const online = useOnline()
  const { data: accounts = [] } = useAccounts()
  const { data: folders = [] } = useFolders()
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
  const moveAccountMutation = useMoveAccount()

  const [createOpen, setCreateOpen] = useState(false)
  const [renameTarget, setRenameTarget] = useState<FolderDto | null>(null)
  const [deleteFolderTarget, setDeleteFolderTarget] = useState<FolderDto | null>(null)
  const [previewAccount, setPreviewAccount] = useState<AccountDto | null>(null)

  // read the live cache copy so optimistic grant/revoke updates show immediately
  const previewLive = previewAccount ? accounts.find((a) => a.id === previewAccount.id) ?? previewAccount : null

  const previewEntries = user && previewLive ? buildShareEntries(connections, previewLive.sharedAccess, user.id, previewLive.owner.id) : []

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  )

  const folderIds = useMemo(() => folders.map((f) => f.id), [folders])
  const serverBuckets = useMemo(() => bucketsFromAccounts(accounts, folderIds), [accounts, folderIds])

  // Live drag preview: while dragging (and until the reorder round-trip lands)
  // the list renders from this local arrangement so the drop never snaps back.
  const [dragBuckets, setDragBuckets] = useState<FolderBucket[] | null>(null)
  const buckets = dragBuckets ?? serverBuckets

  // While a folder itself is dragged, every section collapses to a bare header
  // so the reorder reads as a plain folder list.
  const [draggingFolderId, setDraggingFolderId] = useState<string | null>(null)
  const draggingFolder = draggingFolderId ? folders.find((f) => f.id === draggingFolderId) ?? null : null

  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(
    () => new Set((getItem(COLLAPSED_FOLDERS_KEY) as string[] | null) ?? []),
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

  const accountsById = useMemo(() => new Map(accounts.map((a) => [a.id, a])), [accounts])
  const bucketAccounts = (folderId: string): AccountDto[] =>
    (buckets.find((b) => b.folderId === folderId)?.accountIds ?? [])
      .map((id) => accountsById.get(id))
      .filter((a): a is AccountDto => a !== undefined)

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

  const handleDragStart = (event: DragStartEvent) => {
    if (folderIds.includes(String(event.active.id))) {
      setDraggingFolderId(String(event.active.id))
      return
    }
    setDragBuckets(serverBuckets)
  }

  const handleDragOver = (event: DragOverEvent) => {
    const { active, over } = event
    // folder reorder previews via the sortable transforms, no bucket math needed
    if (draggingFolderId || !over || active.id === over.id) {
      return
    }
    setDragBuckets((prev) => moveAccount(prev ?? serverBuckets, String(active.id), String(over.id)))
  }

  const handleDragEnd = (event: DragEndEvent) => {
    const { active, over } = event
    if (draggingFolderId) {
      setDraggingFolderId(null)
      const overId = over ? String(over.id).replace(/^folder:/, '') : null
      const from = folderIds.indexOf(draggingFolderId)
      const to = overId ? folderIds.indexOf(overId) : -1
      if (from === -1 || to === -1 || from === to) {
        return
      }
      const reordered = arrayMove(folderIds, from, to)
      moveFolder.mutate({ id: draggingFolderId, afterId: afterIdFromDrop(reordered, draggingFolderId) })
      return
    }
    const final =
      over && active.id !== over.id
        ? moveAccount(dragBuckets ?? serverBuckets, String(active.id), String(over.id))
        : dragBuckets ?? serverBuckets
    const move = accountMoveFrom(final, String(active.id))
    if (!move) {
      setDragBuckets(null)
      return
    }
    // keep the preview until the server echoes the new order (or roll back on error)
    setDragBuckets(final)
    moveAccountMutation.mutate(move, { onSettled: () => setDragBuckets(null) })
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
        <button type="button" disabled={!online} className="px-1 py-2 text-sm text-econumo-link underline disabled:no-underline disabled:opacity-50" onClick={() => openAccountModal({ folderId: folders[0]?.id ?? null })}>
          {t('settings.accounts.list_empty_create')} {t('settings.accounts.list_empty_new_account')}
        </button>
      ) : null}

      <DndContext
        sensors={sensors}
        collisionDetection={draggingFolderId ? closestCenter : accountCollisions(buckets)}
        // collapsing the folders on drag start reshuffles the layout, so the
        // droppable rects must be re-measured mid-drag, not cached from before
        measuring={{ droppable: { strategy: MeasuringStrategy.Always } }}
        modifiers={draggingFolderId ? [snapRowToPointer] : undefined}
        onDragStart={handleDragStart}
        onDragOver={handleDragOver}
        onDragEnd={handleDragEnd}
        onDragCancel={() => {
          setDragBuckets(null)
          setDraggingFolderId(null)
        }}
      >
        <SortableContext items={folderIds} strategy={verticalListSortingStrategy}>
          <div className="mt-3 flex flex-col gap-3">
            {folders.map((folder, index) => (
              <FolderSection
                key={folder.id}
                folder={folder}
                index={index}
                total={folders.length}
                accounts={bucketAccounts(folder.id)}
                collapsed={collapsedIds.has(folder.id)}
                folderDragging={draggingFolderId !== null}
                onToggleCollapse={() => toggleCollapsed(folder.id)}
                onAction={(action) => handleFolderAction(folder, index, action)}
              >
                {bucketAccounts(folder.id)
                  .map((account) => (
                    <AccountRow key={account.id} account={account} onPreview={() => setPreviewAccount(account)} />
                  ))}
              </FolderSection>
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
                {bucketAccounts(draggingFolder.id).length > 0 ? (
                  <span className="text-xs text-muted-foreground">{bucketAccounts(draggingFolder.id).length}</span>
                ) : null}
              </header>
            </section>
          ) : null}
        </DragOverlay>
      </DndContext>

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
            const fallback = [...folders].reverse().find((f) => f.id !== deleteFolderTarget.id)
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
    </SettingsShell>
  )
}
