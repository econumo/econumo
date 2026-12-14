import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Archive, ArchiveRestore, GripVertical, Plus, Trash2 } from 'lucide-react'
import { v7 as uuidv7 } from 'uuid'
import { Button } from '@/components/ui/button'
import { EntityIcon } from '@/components/EntityIcon'
import { IconPicker } from '@/components/IconPicker'
import { ResponsiveDialog } from '@/components/ResponsiveDialog'
import { SortableList, type SortableHandleProps } from '@/components/SortableList'
import type { Id } from '@/api/types'
import { useCategories } from '@/features/classifications/queries'
import { IconSuggestion } from '@/features/iconSuggestion/useIconSuggestion'
import { useUserData } from '@/features/user/queries'
import { useIsCompact } from '@/hooks/useIsCompact'
import { apiErrorMessage } from '@/lib/apiError'
import { defaultCategoryIcon, placeholderIcon } from '@/lib/icons'
import { cn } from '@/lib/utils'
import type { CategoriesForm, CategoryRow } from './draft'
import { DEFAULT_EXPENSE_CATEGORIES, DEFAULT_INCOME_CATEGORIES } from './defaults'
import { labelled, nameLengthValid, NAME_MAX, NAME_MIN } from './names'
import { ImportFileLink, ImportSetupStatus } from './ImportFileLink'
import type { StepBodyProps } from './OnboardingPage'
import { StepLoadError } from './StepLoadError'
import { useDay0, type CategoryReview } from './useDay0'
import { useSettled } from './useSettled'
import { StepFooter } from './StepFooter'

type CategoryType = CategoryRow['type']
type ListItem = { id: string; existing?: ExistingCategory; row?: CategoryRow }

export interface ExistingCategory {
  id: Id
  name: string
  type: CategoryType
  icon: string
  // archived on the server; the review may flip it
  archived?: boolean
}

interface CategoriesStepProps {
  // the user's own categories, archived ones too: listed name-read-only among the new rows, each
  // with an icon to change and an Archive / Restore toggle. A default named like any of them is not offered.
  existing: ExistingCategory[]
  // icons picked for existing categories in the last submit
  initialIcons?: Record<Id, string>
  // the rows last submitted, so a retry keeps their keys
  initialRows?: CategoryRow[]
  // the order last submitted after a reorder: existing category ids and row keys
  initialOrder?: string[]
  // the form as the user left it, unsaved changes included; wins over the last submit
  initialForm?: CategoriesForm
  // called with the form on every change, so a reload brings it back
  onFormChange?: (form: CategoriesForm) => void
  // order is passed only once the user has reordered, so an untouched list never re-sorts the server's
  onContinue: (rows: CategoryRow[], order?: string[], offered?: string[], review?: CategoryReview) => void
  onSkip: () => void
  pending: boolean
  error?: ReactNode
  // the Import a file link, placed by the step
  importLink?: ReactNode
}

const nameKey = (type: CategoryType, name: string) => `${type}:${name.trim().toLowerCase()}`

export const rowTile = 'grid size-8 shrink-0 place-items-center rounded-lg bg-primary/10 text-primary'
export const rowInput =
  'min-w-0 flex-1 rounded-md bg-transparent px-1 py-1 outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring/50 aria-invalid:ring-2 aria-invalid:ring-destructive/40'

export function CategoriesStep({
  existing,
  initialRows,
  initialIcons,
  initialOrder,
  initialForm,
  onFormChange,
  onContinue,
  onSkip,
  pending,
  error,
  importLink,
}: CategoriesStepProps) {
  const { t } = useTranslation()
  const isCompact = useIsCompact()
  const taken = new Set(existing.map((c) => nameKey(c.type, c.name)))
  const live = existing.filter((c) => !c.archived)
  const [stored, setRows] = useState<CategoryRow[]>(() => {
    // a draft from before rows could be removed kept unticked rows as `checked: false`
    // a live category of the same name created meanwhile (an import) takes the row's place; a
    // row named like an archived one stays, to restore it on submit
    if (initialForm) {
      const liveNames = new Set(live.map((c) => nameKey(c.type, c.name)))
      return initialForm.rows.filter((r) => !liveNames.has(nameKey(r.type, labelled(r, t).name)))
    }
    const kept = (initialRows ?? []).filter((r) => (r as { checked?: boolean }).checked !== false)
    const seeded = kept.filter((r) => !taken.has(nameKey(r.type, labelled(r, t).name)))
    if (initialRows && initialRows.length > 0) return seeded
    // every offered row is created unless removed, so a user who already has categories is offered none
    if (live.length > 0) return []
    const build = (list: typeof DEFAULT_EXPENSE_CATEGORIES, type: CategoryType): CategoryRow[] =>
      list.map((c) => {
        const labelKey = `onboarding.categories.${c.key}`
        return { key: uuidv7(), name: t(labelKey), labelKey, defaultKey: c.key, type, icon: c.icon }
      })
    return [...build(DEFAULT_EXPENSE_CATEGORIES, 'expense'), ...build(DEFAULT_INCOME_CATEGORIES, 'income')].filter(
      (r) => !taken.has(nameKey(r.type, r.name)),
    )
  })
  // the defaults this form offered; a resumed draft no longer knows, so useDay0 keeps the first submit's list
  const [offered] = useState<string[]>(() =>
    initialForm ? initialForm.offered : initialRows && initialRows.length > 0 ? [] : stored.flatMap((r) => (r.defaultKey ? [r.defaultKey] : [])),
  )
  // defaults are offered only to a user with no categories: should theirs arrive after the form was
  // seeded (an import landing late), the defaults the user has not renamed are withdrawn
  const [fromDefaults] = useState(() => (initialForm ? initialForm.fromDefaults : !(initialRows && initialRows.length > 0) && live.length === 0))
  const withdrawn = fromDefaults && live.length > 0
  const hidden = (r: CategoryRow) => Boolean(withdrawn && r.defaultKey && r.labelKey)
  const rows = stored.filter((r) => !hidden(r)).map((r) => labelled(r, t))
  // the rows as the suggestions applied in this commit left them: every row's suggestion runs in
  // its own effect, before the state they set is rendered
  const latest = useRef(stored)
  useLayoutEffect(() => {
    latest.current = stored
  })
  const [order, setOrder] = useState<string[]>(() => initialForm?.order ?? initialOrder ?? [])
  const [reordered, setReordered] = useState(() => (initialForm ? initialForm.reordered : Boolean(initialOrder && initialOrder.length > 0)))
  const [drafts, setDrafts] = useState<Record<CategoryType, string>>(() => initialForm?.adding ?? { expense: '', income: '' })
  const [pickingKey, setPickingKey] = useState<string | null>(null)
  const [pickingExisting, setPickingExisting] = useState<Id | null>(null)
  // icons picked for existing categories, kept apart so a refetch of the list never drops them
  const [iconEdits, setIconEdits] = useState<Readonly<Record<Id, string>>>(() => initialForm?.icons ?? initialIcons ?? {})
  const iconOf = (c: ExistingCategory) => iconEdits[c.id] ?? c.icon
  // the archived state the user chose for existing categories; only those differing from the server's are sent
  const [wanted, setWanted] = useState<Readonly<Record<Id, boolean>>>(() => initialForm?.archived ?? {})
  const isArchived = (c: ExistingCategory) => wanted[c.id] ?? Boolean(c.archived)
  const toggleArchived = (id: Id) => {
    const c = existing.find((x) => x.id === id)
    if (!c) return
    // back to the server's state is no choice at all
    setWanted(({ [id]: was, ...rest }) => ((was ?? Boolean(c.archived)) === !c.archived ? rest : { ...rest, [id]: !c.archived }))
    setIconEdits(({ [id]: _dropped, ...rest }) => rest)
  }
  const formChanged = useRef(onFormChange)
  useLayoutEffect(() => {
    formChanged.current = onFormChange
  })
  useEffect(() => {
    formChanged.current?.({ rows: stored, order, reordered, icons: iconEdits, archived: wanted, adding: drafts, offered, fromDefaults })
  }, [stored, order, reordered, iconEdits, wanted, drafts, offered, fromDefaults])
  // a name still being typed is short on its way to valid, so its error waits for blur
  const [nameTouched, setNameTouched] = useState<ReadonlySet<string>>(new Set())
  const touch = (key: string) => setNameTouched((prev) => new Set(prev).add(key))

  const shown = rows
  const rank = new Map(order.map((id, i) => [id, i]))
  const byRank = (a: ListItem, b: ListItem) => (rank.get(a.id) ?? order.length) - (rank.get(b.id) ?? order.length)
  const itemsOf = (type: CategoryType): ListItem[] =>
    [
      ...existing.filter((c) => c.type === type).map((c) => ({ id: c.id, existing: c })),
      ...shown.filter((r) => r.type === type).map((r) => ({ id: r.key, row: r })),
    ].sort(byRank)
  const fullOrder = (type?: CategoryType, ids?: string[]) =>
    (['expense', 'income'] as const).flatMap((g) => (g === type && ids ? ids : itemsOf(g).map((i) => i.id)))
  const reorder = (type: CategoryType, ids: string[]) => {
    setOrder(fullOrder(type, ids))
    setReordered(true)
  }
  const update = (key: string, patch: Partial<CategoryRow>) => setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)))
  // Two rows answered with the same icon in one batch would each see it taken by the other and
  // both give it up, then both take it back: the row applied first keeps it, the other asks again.
  // Only shown rows count; false when refused.
  const applySuggested = (key: string, icon: string) => {
    if (icon !== placeholderIcon && latest.current.some((r) => r.key !== key && !hidden(r) && r.icon === icon)) return false
    const place = (list: CategoryRow[]) => list.map((r) => (r.key === key ? { ...r, icon } : r))
    latest.current = place(latest.current)
    setRows(place)
    return true
  }
  const remove = (key: string) => setRows((prev) => prev.filter((r) => r.key !== key))

  // a name the user already has as an archived category means that category: it is restored, not duplicated
  const archivedNamed = (type: CategoryType, name: string) =>
    existing.find((c) => isArchived(c) && nameKey(c.type, c.name) === nameKey(type, name))

  const addDraft = (type: CategoryType) => {
    const name = drafts[type].trim()
    if (name === '') return
    const match = archivedNamed(type, name)
    if (match) {
      toggleArchived(match.id)
      setDrafts((prev) => ({ ...prev, [type]: '' }))
      return
    }
    const key = uuidv7()
    setRows((prev) => [...prev, { key, name, type, icon: defaultCategoryIcon }])
    touch(key)
    setDrafts((prev) => ({ ...prev, [type]: '' }))
  }

  // Text still under Add your own (a reload leaves it there, unfocused) is saved like a row
  // added from it, so Save and continue never drops what the field shows.
  const [pendingKeys] = useState(() => ({ expense: uuidv7(), income: uuidv7() }))
  const typedRows = (['expense', 'income'] as const).flatMap((type): CategoryRow[] => {
    const name = drafts[type].trim()
    return name === '' ? [] : [{ key: pendingKeys[type], name, type, icon: defaultCategoryIcon }]
  })
  const submitted = [...rows, ...typedRows]

  // a blank row or a second row of the same name is left out
  const normalized = () => {
    const seen = new Set(taken)
    return submitted.flatMap((r) => {
      const name = r.name.trim()
      const id = nameKey(r.type, name)
      if (name === '' || seen.has(id)) return []
      seen.add(id)
      return [{ ...r, name }]
    })
  }

  const invalidName = new Set(submitted.filter((r) => r.name.trim() !== '' && !nameLengthValid(r.name)).map((r) => r.key))
  // a renamed row that names an archived category restores it on submit
  const revived = new Set(submitted.flatMap((r) => (r.name.trim() === '' ? [] : [archivedNamed(r.type, r.name.trim())?.id ?? []].flat())))
  const finallyArchived = (c: ExistingCategory) => isArchived(c) && !revived.has(c.id)
  const keptExisting = existing.filter((c) => !finallyArchived(c)).length
  const canContinue = !pending && invalidName.size === 0 && keptExisting + normalized().length > 0
  const submit = () => {
    if (!canContinue) return
    const ids = fullOrder()
    const at = new Map(ids.map((id, i) => [id, i]))
    const sorted = normalized().sort((a, b) => (at.get(a.key) ?? ids.length) - (at.get(b.key) ?? ids.length))
    onContinue(sorted, reordered ? ids : undefined, withdrawn ? [] : offered, {
      archive: existing.filter((c) => !c.archived && finallyArchived(c)).map((c) => c.id),
      restore: existing.filter((c) => c.archived && !finallyArchived(c)).map((c) => c.id),
      // an archived category keeps its icon
      icons: existing.filter((c) => !finallyArchived(c) && iconOf(c) !== c.icon).map((c) => ({ id: c.id, icon: iconOf(c) })),
    })
  }

  const editing = rows.find((r) => r.key === pickingKey)
  const editingExisting = existing.find((c) => c.id === pickingExisting && !isArchived(c))

  const handle = (name: string, props: SortableHandleProps) =>
    isCompact ? null : (
      <button
        type="button"
        aria-label={t('onboarding.categories_step.reorder_label', { name })}
        className="-ml-1 grid size-6 shrink-0 cursor-grab touch-none place-items-center rounded-md text-muted-foreground hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
        {...props.attributes}
        {...(props.listeners ?? {})}
      >
        <GripVertical className="size-4" />
      </button>
    )

  const renderItem = (item: ListItem, props: SortableHandleProps) => {
    if (item.existing) {
      const c = item.existing
      const off = isArchived(c)
      return (
        <div className="flex items-center gap-3 bg-card px-3 py-2" data-testid="category-row" data-archived={off || undefined}>
          {handle(c.name, props)}
          {off ? (
            <span className={cn(rowTile, 'bg-muted text-muted-foreground')}>
              <EntityIcon name={c.icon} className="text-lg" />
            </span>
          ) : (
            <button
              type="button"
              className={cn(rowTile, 'hover:bg-primary/15')}
              aria-label={t('onboarding.categories_step.icon_label')}
              onClick={() => setPickingExisting(c.id)}
            >
              <EntityIcon name={iconOf(c)} className="text-lg" />
            </button>
          )}
          <span className={cn('min-w-0 flex-1 truncate px-1', off && 'text-muted-foreground')}>{c.name}</span>
          {off && <span className="hidden shrink-0 text-xs text-muted-foreground sm:inline">{t('onboarding.archived')}</span>}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="-mr-1 shrink-0 text-muted-foreground"
            aria-label={t(off ? 'onboarding.restore_label' : 'onboarding.archive_label', { name: c.name })}
            onClick={() => toggleArchived(c.id)}
          >
            {off ? <ArchiveRestore className="size-4" /> : <Archive className="size-4" />}
            {/* on a phone a live row shows the icon alone; Restore keeps its word so an archived row reads as one */}
            <span className={off ? undefined : 'hidden sm:inline'}>{t(off ? 'onboarding.restore' : 'onboarding.archive')}</span>
          </Button>
        </div>
      )
    }
    const row = item.row
    if (!row) return null
    const showInvalid = invalidName.has(row.key) && nameTouched.has(row.key)
    return (
      <div className="bg-card px-3 py-2" data-testid="category-row">
        {/* a name the user typed or edited (an untouched default keeps its curated icon) */}
        <IconSuggestion
          kind="category"
          name={row.name}
          type={row.type}
          enabled={!row.labelKey && !row.iconPicked}
          exclude={[...rows.filter((r) => r.key !== row.key).map((r) => r.icon), ...existing.filter((c) => !finallyArchived(c)).map(iconOf)]}
          current={row.icon}
          onApply={(icon) => applySuggested(row.key, icon)}
        />
        <div className="flex items-center gap-3">
          {handle(row.name, props)}
          <button
            type="button"
            className={cn(rowTile, 'hover:bg-primary/15')}
            aria-label={t('onboarding.categories_step.icon_label')}
            onClick={() => setPickingKey(row.key)}
          >
            <EntityIcon name={row.icon} className="text-lg" />
          </button>
          <input
            className={rowInput}
            aria-label={t('onboarding.categories_step.name_label')}
            maxLength={64}
            value={row.name}
            aria-invalid={showInvalid}
            onChange={(e) => update(row.key, { name: e.target.value, labelKey: undefined })}
            onBlur={() => touch(row.key)}
          />
          <button
            type="button"
            aria-label={t('onboarding.remove_label', { name: row.name })}
            className="-mr-1 grid size-8 shrink-0 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:outline-none"
            onClick={() => remove(row.key)}
          >
            <Trash2 className="size-4" />
          </button>
        </div>
        {showInvalid && (
          <p className={cn('mt-1 text-sm text-destructive', isCompact ? 'pl-11' : 'pl-[4.75rem]')}>
            {t('errors.category.name_length', { min: NAME_MIN, max: NAME_MAX })}
          </p>
        )}
      </div>
    )
  }

  const group = (type: CategoryType, title: string) => {
    const items = itemsOf(type)
    return (
      <section data-testid={`group-${type}`}>
        <h3 className="mt-4 mb-1.5 text-xs tracking-wider text-muted-foreground uppercase">{title}</h3>
        <div className="overflow-hidden rounded-xl border bg-card">
          <SortableList
            items={items}
            disabled={isCompact}
            className="divide-y divide-border/60"
            onReorder={(ids) => reorder(type, ids)}
            renderItem={renderItem}
          />
          <div className={cn('flex items-center gap-3 px-3 py-2', items.length > 0 && 'border-t border-border/60')}>
            <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-muted text-muted-foreground">
              <Plus className="size-4" />
            </span>
            <input
              className={rowInput}
              aria-label={`${title}: ${t('onboarding.categories_step.add_placeholder')}`}
              placeholder={t('onboarding.categories_step.add_placeholder')}
              maxLength={64}
              value={drafts[type]}
              onChange={(e) => setDrafts((prev) => ({ ...prev, [type]: e.target.value }))}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  addDraft(type)
                }
              }}
              onBlur={() => addDraft(type)}
            />
          </div>
        </div>
      </section>
    )
  }

  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-start justify-between gap-4">
        <h2 className="text-2xl font-normal">{t('onboarding.categories_step.heading')}</h2>
        {isCompact ? null : importLink}
      </div>
      <p className="text-sm text-muted-foreground">{t('onboarding.categories_step.subtext')}</p>
      {isCompact ? importLink : null}
      {importLink ? <ImportSetupStatus className="mt-1" /> : null}

      {group('expense', t('onboarding.categories_step.expenses'))}
      {group('income', t('onboarding.categories_step.income'))}

      {error}
      <StepFooter>
        <Button type="button" variant="ghost" disabled={pending} onClick={onSkip}>
          {t('onboarding.skip')}
        </Button>
        <Button type="button" disabled={!canContinue} onClick={submit}>
          {t('onboarding.save_continue')}
        </Button>
      </StepFooter>

      <ResponsiveDialog
        open={editing !== undefined || editingExisting !== undefined}
        onOpenChange={(o) => {
          if (!o) {
            setPickingKey(null)
            setPickingExisting(null)
          }
        }}
        title={t('onboarding.categories_step.icon_label')}
      >
        {editing && (
          <IconPicker
            value={editing.icon}
            onChange={(icon) => {
              update(editing.key, { icon, iconPicked: true })
              setPickingKey(null)
            }}
            aria-label={t('onboarding.categories_step.icon_label')}
          />
        )}
        {editingExisting && (
          <IconPicker
            value={iconOf(editingExisting)}
            onChange={(icon) => {
              setIconEdits((prev) => ({ ...prev, [editingExisting.id]: icon }))
              setPickingExisting(null)
            }}
            aria-label={t('onboarding.categories_step.icon_label')}
          />
        )}
      </ResponsiveDialog>
    </section>
  )
}

export function CategoriesStepBody({ onDone, onSkip, onImportResult }: StepBodyProps) {
  const { data: user } = useUserData()
  const categories = useCategories()
  const day0 = useDay0()
  const [skipping, setSkipping] = useState(false)
  // the list cached before an import is stale: wait for its refetch before seeding the form
  const settled = useSettled(day0.ready && !categories.isPending && !categories.isFetching)
  if (categories.isError) return <StepLoadError error={categories.error} onRetry={() => void categories.refetch()} />
  if (!settled) return null
  const own = (categories.data ?? []).filter((c) => c.ownerUserId === user?.id)
  return (
    <CategoriesStep
      existing={own.map((c) => ({ id: c.id, name: c.name, type: c.type, icon: c.icon, archived: c.isArchived === 1 }))}
      initialRows={day0.draft?.categoryRows}
      initialIcons={day0.draft?.categoryIcons}
      initialOrder={day0.draft?.categoryOrder}
      initialForm={day0.draft?.forms?.categories}
      onFormChange={(form) => day0.saveForm('categories', form)}
      importLink={<ImportFileLink step="categories" onImportResult={onImportResult} />}
      pending={day0.pending || skipping}
      error={
        day0.error != null ? (
          <p role="alert" className="text-sm text-destructive">
            {apiErrorMessage(day0.error)}
          </p>
        ) : undefined
      }
      onContinue={(rows, order, offered, review) => {
        void day0
          .saveCategories(rows, order, offered, review)
          .then(() => onDone())
          .catch(() => undefined)
      }}
      onSkip={() => {
        setSkipping(true)
        void onSkip().finally(() => setSkipping(false))
      }}
    />
  )
}
