import { useLayoutEffect, useRef, useState } from 'react'

// more than a scrollbar: a wider table brings back the roomier levels, while the
// width a scrollbar appearing or going away takes (from the steps themselves) does not
const GROW_PX = 24

/**
 * The first of `count` ever-narrower renderings (from `floor`) whose content
 * fits the element's width; attach the returned ref to that element. A
 * `contentKey` change, a font load or the element growing by more than
 * GROW_PX starts a new pass from `floor`; within a pass the level only steps
 * down, so it never flips back and forth. Without layout (jsdom) everything
 * fits: `floor`.
 */
export function useFitLevel(
  count: number,
  floor: number,
  contentKey: string,
  /** runs right before each check reads the element (sizing what the check measures) */
  beforeCheck?: (el: HTMLElement) => void,
  /** whether the content does not fit; by default, whether it is wider than the element */
  overflows: (el: HTMLElement) => boolean = (el) => el.scrollWidth > el.clientWidth + 1,
): [number, (el: HTMLElement | null) => void] {
  const [el, setEl] = useState<HTMLElement | null>(null)
  // `width` is the element's width when the level was chosen; `tick` asks for a re-check
  const [pass, setPass] = useState({ key: '', width: 0, level: floor, tick: 0 })
  const key = `${contentKey}|${floor}`
  const level = pass.key === key ? pass.level : floor

  // the latest callback, without it restarting the check
  const before = useRef(beforeCheck)
  const over = useRef(overflows)
  useLayoutEffect(() => {
    before.current = beforeCheck
    over.current = overflows
  })

  useLayoutEffect(() => {
    if (!el) return
    before.current?.(el)
    if (pass.key !== key) setPass({ key, width: el.clientWidth, level: floor, tick: 0 })
    else if (level < count - 1 && over.current(el)) setPass({ ...pass, width: el.clientWidth, level: level + 1 })
  }, [el, key, floor, count, pass, level])

  useLayoutEffect(() => {
    if (!el) return
    const restart = () => setPass((cur) => ({ ...cur, key: '' }))
    const ro = new ResizeObserver(() =>
      setPass((cur) => (el.clientWidth > cur.width + GROW_PX ? { ...cur, key: '' } : { ...cur, tick: cur.tick + 1 })),
    )
    ro.observe(el)
    // a web font arriving late changes the amounts' width at the same table width
    document.fonts?.addEventListener('loadingdone', restart)
    return () => {
      ro.disconnect()
      document.fonts?.removeEventListener('loadingdone', restart)
    }
  }, [el])

  return [level, setEl]
}
