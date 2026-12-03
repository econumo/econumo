import { useContext, useEffect, useRef, useState } from 'react'
import { QueryClientContext } from '@tanstack/react-query'
import type { CurrentUserDto } from '@/api/dto/user'
import { suggestIcon, type SuggestIconParams } from '@/api/onboarding'
import { useOnline } from '@/hooks/useOnline'
import { queryKeys } from '@/app/queryKeys'
import { userAiIconsActive } from '@/features/user/queries'
import { isAiDecisionsEnabled } from '@/lib/config'
import { METRICS, trackEvent } from '@/lib/metrics'
import { availableIcons, placeholderIcon } from '@/lib/icons'
import { getSessionUserId } from '@/lib/storage'
import { answers } from './answers'

export type IconSuggestionOptions = SuggestIconParams & {
  // false once the user picked an icon, or while the name is not theirs to rename
  enabled: boolean
}

const selectable = new Set(availableIcons.filter((i) => i !== placeholderIcon))
// the server refuses a longer list
const EXCLUDE_MAX = 256

// the icons to keep out of a suggestion: only those the AI can pick (an old or custom icon
// string is no use to it), no repeats, a stable order, within the server's cap
export function normalizeExclude(exclude: string[] | undefined): string[] {
  return [...new Set((exclude ?? []).filter((i) => selectable.has(i)))].sort().slice(0, EXCLUDE_MAX)
}

const DEBOUNCE_MS = 600
const NAME_MIN = 2
const NAME_MAX = 64

// The icon the server's AI suggests for a name being typed, once the typing has paused; null
// while there is none. Without an AI provider, with the user's AI or "Suggest icons" option off
// or readonly access, or offline it asks nothing at all.
export function useIconSuggestion({ kind, name, type, currency, enabled, exclude }: IconSuggestionOptions): string | null {
  const online = useOnline()
  // read from the cache on every render (no fetch, and no provider needed): an opt-out applies
  // from the next keystroke
  const aiOn = userAiIconsActive(useContext(QueryClientContext)?.getQueryData<CurrentUserDto>(queryKeys.user))
  const trimmed = name.trim()
  const length = [...trimmed].length
  const excluded = normalizeExclude(exclude)
  const excludedKey = excluded.join(',')
  const baseKey =
    enabled && online && isAiDecisionsEnabled() && aiOn && length >= NAME_MIN && length <= NAME_MAX
      ? [getSessionUserId() ?? '', kind, type ?? '', currency ?? '', trimmed.toLowerCase()].join('\0')
      : null
  const key = baseKey === null ? null : `${baseKey}\0${excludedKey}`
  const [answered, setAnswered] = useState<{ key: string; baseKey: string; icon: string } | null>(null)

  useEffect(() => {
    if (!key || baseKey === null) return
    const taken = excludedKey ? excludedKey.split(',') : []
    const controller = new AbortController()
    const timer = setTimeout(() => {
      const cached = answers.get(baseKey)
      // A remembered icon stands for any icons to avoid unless it is taken now. "" is never
      // remembered: it may be a refusal, a timeout, or the only good icon being taken for now.
      // The server keeps the model's raw answer, so asking again costs no AI call. A category
      // always asks: the server also avoids the icons the user's categories show, which this
      // tab's list may be missing (another tab just used one).
      if (kind !== 'category' && cached !== undefined && !taken.includes(cached)) {
        setAnswered({ key, baseKey, icon: cached })
        return
      }
      suggestIcon(
        { kind, name: trimmed, ...(type ? { type } : {}), ...(currency ? { currency } : {}), ...(taken.length > 0 ? { exclude: taken } : {}) },
        controller.signal,
      )
        .then((icon) => {
          if (icon) answers.set(baseKey, icon)
          if (!controller.signal.aborted) setAnswered({ key, baseKey, icon })
        })
        // a failed request is no suggestion; typing never shows an error
        .catch(() => undefined)
    }, DEBOUNCE_MS)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [key, baseKey, kind, trimmed, type, currency, excludedKey])

  if (key === null || !answered?.icon) return null
  if (answered.key === key) return answered.icon
  // Only the icons to avoid moved (another row took or freed one): the answer stands while the
  // new one is pending unless its icon is taken now. Dropping it would put the row back on its
  // starting icon, which moves the other rows' lists again, and the rows would flip forever.
  return answered.baseKey === baseKey && !excluded.includes(answered.icon) ? answered.icon : null
}

// where a suggestion was applied, for the metric
export type IconSuggestionSource = 'dialog' | 'onboarding' | 'import'

// Applies a suggestion through onApply while the hook is enabled; onApply returns false when it
// refused the icon (another row took it first). The metric fires the first time a suggestion
// changes the item's icon. `current` is the icon shown now. An icon put there
// for an earlier name gives way to the item's starting icon as soon as the name changes, until
// the new name has a suggestion of its own; an icon set any other way is never touched.
export function useApplyIconSuggestion(
  options: IconSuggestionOptions,
  current: string,
  onApply: (icon: string) => boolean | void,
  source: IconSuggestionSource,
): void {
  const suggestion = useIconSuggestion(options)
  const apply = useRef(onApply)
  const reported = useRef(false)
  // the icon this hook put there (while it is still shown) and the one it replaced
  const applied = useRef<string | null>(null)
  const start = useRef<string | null>(null)
  const subject = [options.kind, options.type ?? '', options.currency ?? '', options.name.trim().toLowerCase()].join('\0')
  useEffect(() => {
    apply.current = onApply
  })
  useEffect(() => {
    if (!options.enabled) {
      reported.current = false
      applied.current = null
      start.current = null
      return
    }
    if (applied.current !== null && current !== applied.current) {
      // changed by other means since: no longer ours to change back
      applied.current = null
      start.current = null
    }
    if (suggestion) {
      if (suggestion === current) return
      if (apply.current(suggestion) === false) return
      if (applied.current === null) start.current = current
      applied.current = suggestion
      if (!reported.current) {
        reported.current = true
        trackEvent(METRICS.ICON_SUGGESTION_APPLIED, { kind: options.kind, source })
      }
    } else if (applied.current !== null && start.current !== null) {
      // the starting icon may show on another row by now
      if (apply.current(start.current) === false) apply.current(placeholderIcon)
      applied.current = null
      start.current = null
    }
    // runs when the name or the suggestion moves, not when the icon does because of it
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [subject, suggestion, options.enabled])
}

// useApplyIconSuggestion for an onboarding row, rendered by a callback where a hook cannot be called.
export function IconSuggestion({
  current,
  onApply,
  ...options
}: IconSuggestionOptions & { current: string; onApply: (icon: string) => boolean | void }) {
  useApplyIconSuggestion(options, current, onApply, 'onboarding')
  return null
}
