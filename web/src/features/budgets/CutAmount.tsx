import { useLayoutEffect, useRef, useState } from 'react'

/**
 * A secondary figure in a cell that gives way to its neighbour: the full amount
 * while it fits its parent (an element that truncates), else the short form
 * ("20.9B"), which reads better than a number cut mid-digits. The parent keeps
 * its ellipsis for when even the short form does not fit.
 */
export function CutAmount({ full, short }: { full: string; short: string }) {
  const ref = useRef<HTMLSpanElement>(null)
  // the full amount this decision was made for: a new amount starts from the full form
  const [state, setState] = useState({ full, cut: false, tick: 0 })
  const cut = state.full === full && state.cut

  useLayoutEffect(() => {
    const parent = ref.current?.parentElement
    if (!parent) return
    if (state.full !== full) setState((s) => ({ ...s, full, cut: false }))
    else if (!state.cut && short !== full && parent.scrollWidth > parent.clientWidth + 1) setState((s) => ({ ...s, cut: true }))
  }, [state, full, short])

  useLayoutEffect(() => {
    const parent = ref.current?.parentElement
    if (!parent || typeof ResizeObserver === 'undefined') return
    let width = parent.clientWidth
    const ro = new ResizeObserver(() => {
      const grew = parent.clientWidth > width
      width = parent.clientWidth
      // wider: try the full amount again; narrower: check it still fits
      setState((s) => ({ ...s, cut: grew ? false : s.cut, tick: s.tick + 1 }))
    })
    ro.observe(parent)
    return () => ro.disconnect()
  }, [])

  return <span ref={ref}>{cut ? short : full}</span>
}
