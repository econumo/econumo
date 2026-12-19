import { useEffect, useState, type JSX } from 'react'
import { CoinLoader } from '@/components/CoinLoader'

export const APP_LOADER_DELAY_MS = 500

// Counted from `since`, the page's mount, not from this loader's own: a quick open shows the
// plain background, and once the deadline passed every later loading state shows the loader at once.
export function AppLoader({ since, className }: { since: number; className?: string }): JSX.Element {
  const [due, setDue] = useState(() => Date.now() - since >= APP_LOADER_DELAY_MS)
  useEffect(() => {
    if (due) {
      return
    }
    const timer = setTimeout(() => setDue(true), Math.max(0, since + APP_LOADER_DELAY_MS - Date.now()))
    return () => clearTimeout(timer)
  }, [due, since])
  return <div className={className}>{due ? <CoinLoader /> : null}</div>
}
