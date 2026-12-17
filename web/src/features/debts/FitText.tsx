import type { ReactNode } from 'react'
import { useFitLevel } from '@/hooks/useFitLevel'

/**
 * A single figure that steps its font down through `sizes` while it is wider
 * than its box, starting again from the first size when `contentKey` changes.
 * At the last size it may break anywhere rather than paint past the card.
 */
export function FitText({ as: Tag = 'p', sizes, contentKey, className = '', 'data-testid': testId, children }: {
  as?: 'p' | 'span' | 'div'
  sizes: readonly string[]
  contentKey: string
  className?: string
  'data-testid'?: string
  children: ReactNode
}) {
  const [level, ref] = useFitLevel(sizes.length, 0, contentKey)
  const last = level >= sizes.length - 1
  // nowrap until the last size: a figure that wrapped at its space would never read as too wide
  const wrap = last ? '[overflow-wrap:anywhere]' : 'whitespace-nowrap'
  return (
    <Tag ref={ref} data-testid={testId} data-fit={level} className={`block min-w-0 max-w-full ${wrap} ${sizes[level]} ${className}`.trim()}>
      {children}
    </Tag>
  )
}
