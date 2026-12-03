import { createContext, useContext } from 'react'
import type { MouseEvent } from 'react'

// One set of columns for every line of the desktop/tablet Budget view (section
// headings, folder lines, rows, children, totals), so headings, sums and amounts
// share their right edges. The first figure column grows to the left for a
// carry-over lead-in; the others are fixed.
// right padding = a small button's own (px-2.5), so the last column ends under the header's Configure
export const LINE = 'group/line flex items-center gap-2 pr-2.5 pl-2 sm:gap-3'
// --name-floor: the least a name keeps before the figures get shorter (set by the Budget view)
export const NAME_COL = 'flex min-w-[var(--name-floor,0px)] flex-1 items-center gap-2'
export const FIRST_COL = 'hidden min-w-24 shrink-0 items-baseline justify-end gap-1.5 text-right tabular-nums sm:flex'
// the second and third columns are at least their old fixed width, wider when an amount needs it
// (useColumnWidths measures --budget-col-2/3 across the table, so the lines keep one edge)
export const SECOND_COL = 'budget-col-2 flex w-[max(var(--budget-col-2,0px),5rem)] shrink-0 justify-end text-right tabular-nums sm:w-[max(var(--budget-col-2,0px),6rem)]'
// every figure, dash and heading in the last column sits inset by a pill's own padding,
// so plain values line up with the digits inside the Available / folder-sum pills
export const THIRD_COL = 'budget-col-3 flex w-[max(var(--budget-col-3,0px),5rem)] shrink-0 justify-end pr-2 text-right tabular-nums sm:w-[max(var(--budget-col-3,0px),7rem)] [&>[data-pill]]:-mr-2'
/** The Plan grid reuses the lines with one figure column per month instead of the
 *  Budget view's three fixed ones. */
export type LineLayout =
  | { kind: 'budget' }
  /** crosshairCol: the clicked or selected column, highlighted on every line (-1 = none) */
  /** crosshairRow: the clicked or selected line's crosshair key (null = none) */
  /** months / monthLabels: the visible months and their names, for per-month controls */
  | { kind: 'plan'; cols: number; selectedCol: number; crosshairCol?: number; crosshairRow?: string | null; months?: string[]; monthLabels?: string[] }
export const LineLayoutContext = createContext<LineLayout>({ kind: 'budget' })
export const useLineLayout = () => useContext(LineLayoutContext)

/** A Plan line's crosshair hooks: the key a click on the line reports, and the row
 *  mark while it is the crosshair's row. Nothing in the Budget view. */
export function rowCrosshair(layout: LineLayout, key: string): { attrs: Record<string, string | undefined>; className: string } {
  if (layout.kind !== 'plan') {
    return { attrs: {}, className: '' }
  }
  const on = layout.crosshairRow === key
  return { attrs: { 'data-crosshair-row': key, 'data-crosshair': on ? 'row' : undefined }, className: on ? ` ${PLAN_CROSSHAIR}` : '' }
}
// The Plan grid's line: no gap and no vertical padding, so each month's cells stack
// edge to edge and the selected month's tint reads as one unbroken column. Its
// horizontal padding is LINE's, which planVisibleCount measures as PLAN_LINE_PADDING_PX.
export const PLAN_LINE = 'group/line flex items-stretch pr-2.5 pl-2'
// the grid sets --plan-name-col to the width the user dragged; 14rem = planMath's PLAN_NAME_COL_PX
export const PLAN_NAME_COL = 'flex w-[var(--plan-name-col,14rem)] shrink-0 min-w-0 items-center gap-2'
// each month column opens with the rows' own hairline, so the grid reads like a sheet
export const PLAN_FIGURE_COL = 'flex min-w-0 flex-1 basis-0 items-center justify-end gap-1 border-l border-border/60 px-2 text-right whitespace-nowrap tabular-nums'
export const PLAN_SELECTED_TINT = 'bg-accent/40'
// the selected cell's row and column, as a spreadsheet marks them: an overlay, so it
// layers over the selected month's tint and a row's hover rather than replacing them
// a whisper of the ring's colour: enough to tell it from the current month's grey
// tint, faint enough that the selected cell's ring stays the strong mark
export const PLAN_CROSSHAIR = 'relative after:pointer-events-none after:absolute after:inset-0 after:bg-ring/[0.055]'
// a section (Savings, Expenses, the totals…) opens with a heavier rule than the rows'
// hairlines, so the blocks read apart without a gap breaking the selected month's tint
export const PLAN_SECTION_RULE = 'border-t-2 border-foreground/25'
/** folder lines sit one step in from their section heading */
export const FOLDER_INDENT = 'pl-6'

/** Rows in a folder sit one more step in, so a row's chevron lines up under its
 *  folder's name, not under the folder's own chevron. Rows with no folder line
 *  above them (no folders at all, Uncategorized, savings) sit at the folder
 *  line's step instead. An envelope's categories go one step past their row. */
export type RowLevel = 'in-folder' | 'top' | 'in-folder-group' | 'top-group'
export const RowLevelContext = createContext<RowLevel>('in-folder')
export const useRowLevel = () => useContext(RowLevelContext)
/** the tags of a same-name group sit one step past the group line */
export const groupedLevel = (level: RowLevel): RowLevel => (level === 'top' || level === 'top-group' ? 'top-group' : 'in-folder-group')
export const ROW_INDENT: Record<RowLevel, string> = { 'in-folder': 'pl-9', top: 'pl-6', 'in-folder-group': 'pl-14', 'top-group': 'pl-11' }
export const CHILD_INDENT: Record<RowLevel, string> = {
  'in-folder': 'pl-17 sm:pl-19',
  top: 'pl-14 sm:pl-16',
  'in-folder-group': 'pl-22 sm:pl-24',
  'top-group': 'pl-19 sm:pl-21',
}
// em dash: a column that carries no value at all, as opposed to a zero
export const EMPTY_CELL = '—'

/** The whole line folds, hover-highlighted like a row. Its own controls (the drag
 *  grip, the folder's plus and menu, an info note) keep their click, and a click in
 *  a portalled menu, which React bubbles through here, never folds. The fold button
 *  itself carries data-fold and no handler: its click, mouse or keyboard, lands here. */
export function foldOnLineClick(onToggle: () => void) {
  return (e: MouseEvent<HTMLElement>) => {
    const target = e.target as HTMLElement
    if (!e.currentTarget.contains(target)) {
      return
    }
    const control = target.closest('button, a, input, [role="menuitem"]')
    if (control && !control.hasAttribute('data-fold')) {
      return
    }
    onToggle()
  }
}

/** the hover and pointer every foldable line shares */
export const FOLD_LINE = 'cursor-pointer rounded-md hover:bg-accent/50'

/** one entry of a line's ⋮ menu */
export interface MenuAction {
  label: string
  onSelect: () => void
  destructive?: boolean
  /** shown, but greyed out: the action exists, the user may not use it here */
  disabled?: boolean
  /** why a disabled action is greyed out, shown after its label: "Edit (no access)" */
  reason?: string
  /** a submenu: the entry only opens these, its own onSelect is never called */
  children?: MenuAction[]
  /** a separator line above this entry */
  separatorBefore?: boolean
}

/** How a line's controls (its ⋮ menu and drag grip) show: under the pointer with a
 *  mouse, or on every line while a touch screen's edit mode is on. */
export type LineControls = 'hover' | 'always'
export const LineControlsContext = createContext<LineControls>('hover')
export const useLineControls = () => useContext(LineControlsContext)

/** the visibility classes for a line control, given how controls show */
export function lineControlClass(controls: LineControls, hoverGroup: 'line' | 'drag' | 'child'): string {
  if (controls === 'always') {
    return ''
  }
  // an envelope's category has its own group: hovering it inside the envelope's
  // row must not show the envelope's grip, nor its siblings'
  const hover = {
    line: 'group-hover/line:opacity-100',
    // ...and a row's grip hides while one of its envelope's categories is hovered
    drag: 'group-hover/drag:opacity-100 group-has-[[data-drag-child]:hover]/drag:opacity-0!',
    child: 'group-hover/child:opacity-100',
  }[hoverGroup]
  return `opacity-0 ${hover} focus-visible:opacity-100 data-[state=open]:opacity-100`
}
