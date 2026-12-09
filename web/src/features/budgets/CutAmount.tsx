import { useLayoutEffect, useRef, useState } from 'react'
import { useMoneyFormat } from '@/features/numberFormat/useMoneyFormat'
import { recipeKey } from '@/lib/numberFormat/recipe'

/**
 * A secondary figure in a cell that gives way to its neighbour: the first of
 * `forms` (full, then shorter ones: "20.9B", "21B") that fits its parent, an
 * element that truncates, which reads better than a number cut mid-digits. The
 * parent keeps its ellipsis for when even the last form does not fit. The
 * parent shrinks to the text, so its room comes from the cell around it and the
 * figures beside it (a plan, its editor): when either changes, it starts again
 * from the full figure.
 */
export function CutAmount({ forms }: { forms: string[] }) {
  return forms.length > 1 ? <FittedForms forms={forms} /> : <>{forms[0]}</>
}

function FittedForms({ forms }: { forms: string[] }) {
  const ref = useRef<HTMLSpanElement>(null)
  const money = useMoneyFormat()
  const key = `${recipeKey(money.recipe)}|${forms.join('|')}`
  // the forms this step was chosen for: new forms start again from the full one
  const [state, setState] = useState({ key, step: 0 })
  const step = state.key === key ? state.step : 0
  const neighbours = useRef<number | null>(null)

  useLayoutEffect(() => {
    const parent = ref.current?.parentElement
    if (!parent) return
    if (state.key !== key) setState({ key, step: 0 })
    else if (step < forms.length - 1 && parent.scrollWidth > parent.clientWidth) setState({ key, step: step + 1 })
  }, [state, key, step, forms.length])

  // the figures beside it, after every render of the row: a plan edited or its editor opened
  useLayoutEffect(() => {
    const parent = ref.current?.parentElement
    const slot = parent?.parentElement
    if (!parent || !slot) return
    let width = 0
    for (const sibling of slot.children) if (sibling !== parent) width += (sibling as HTMLElement).offsetWidth
    if (neighbours.current !== null && neighbours.current !== width) setState((s) => ({ ...s, key: '' }))
    neighbours.current = width
    // `forms` is a new array on every render of the row: this runs after each of them
  }, [forms])

  // the cell itself: the window or the name column resized
  useLayoutEffect(() => {
    const slot = ref.current?.parentElement?.parentElement
    if (!slot || typeof ResizeObserver === 'undefined') return
    let width = slot.clientWidth
    const ro = new ResizeObserver(() => {
      if (slot.clientWidth === width) return
      width = slot.clientWidth
      setState((s) => ({ ...s, key: '' }))
    })
    ro.observe(slot)
    // a web font arriving late changes the figure's width in the same cell
    const restart = () => setState((s) => ({ ...s, key: '' }))
    document.fonts?.addEventListener('loadingdone', restart)
    return () => {
      ro.disconnect()
      document.fonts?.removeEventListener('loadingdone', restart)
    }
  }, [])

  return <span ref={ref}>{forms[step]}</span>
}
