import { useLayoutEffect, useRef, useState } from 'react'

/**
 * A secondary figure in a cell that gives way to its neighbour: the first of
 * `forms` (full, then shorter ones: "20.9B", "21B") that fits its parent, an
 * element that truncates, which reads better than a number cut mid-digits. The
 * parent keeps its ellipsis for when even the last form does not fit. The
 * parent shrinks to the text, so the cell around it (its parent) is what is
 * watched for more room.
 */
export function CutAmount({ forms }: { forms: string[] }) {
  const ref = useRef<HTMLSpanElement>(null)
  const key = forms.join('|')
  // the forms this step was chosen for: new forms start again from the full one
  const [state, setState] = useState({ key, step: 0 })
  const step = state.key === key ? state.step : 0

  useLayoutEffect(() => {
    const parent = ref.current?.parentElement
    if (!parent) return
    if (state.key !== key) setState({ key, step: 0 })
    else if (step < forms.length - 1 && parent.scrollWidth > parent.clientWidth + 1) setState({ key, step: step + 1 })
  }, [state, key, step, forms.length])

  useLayoutEffect(() => {
    const slot = ref.current?.parentElement?.parentElement
    if (!slot || typeof ResizeObserver === 'undefined') return
    let width = slot.clientWidth
    const ro = new ResizeObserver(() => {
      const grew = slot.clientWidth > width
      width = slot.clientWidth
      // more room: try the full figure again (the check above shortens it back if needed);
      // less: re-check the current one
      setState((s) => ({ ...s, key: grew ? '' : s.key }))
    })
    ro.observe(slot)
    return () => ro.disconnect()
  }, [])

  return <span ref={ref}>{forms[step]}</span>
}
