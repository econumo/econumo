import { useLayoutEffect, useState } from 'react'

/**
 * The first of `count` ever-narrower renderings (from `floor`) whose content
 * fits the element's width; attach the returned ref to that element. Each width,
 * `contentKey` or font change starts a new pass from `floor` that only steps down,
 * so a level that fits never flips back and forth. Without layout (jsdom)
 * everything fits: `floor`.
 */
export function useFitLevel(count: number, floor: number, contentKey: string): [number, (el: HTMLElement | null) => void] {
  const [el, setEl] = useState<HTMLElement | null>(null)
  const [pass, setPass] = useState({ key: '', width: -1, level: floor })
  const key = `${contentKey}|${floor}`
  const level = pass.key === key ? pass.level : floor

  useLayoutEffect(() => {
    if (!el) return
    const width = el.clientWidth
    if (pass.key !== key || pass.width !== width) setPass({ key, width, level: floor })
    else if (level < count - 1 && el.scrollWidth > width + 1) setPass({ key, width, level: level + 1 })
  }, [el, key, floor, count, pass, level])

  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === 'undefined') return
    let width = el.clientWidth
    const ro = new ResizeObserver(() => {
      if (el.clientWidth === width) return
      width = el.clientWidth
      setPass((cur) => ({ ...cur, width: -1 }))
    })
    ro.observe(el)
    // a web font arriving late changes the amounts' width at the same table width
    const remeasure = () => setPass((cur) => ({ ...cur, width: -1 }))
    document.fonts?.addEventListener('loadingdone', remeasure)
    return () => {
      ro.disconnect()
      document.fonts?.removeEventListener('loadingdone', remeasure)
    }
  }, [el])

  return [level, setEl]
}
