import { useRef, useState } from 'react'

const sameField = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

export type FormChange<S> = Partial<S> | ((prev: S) => Partial<S>)

/**
 * Form state that knows which fields the user edited.
 *
 * `edit` is for user actions: it names the fields the action's own control
 * edits, and `onEdit` hears each of them that changed. Values the action
 * derives are not named. `patch` is for automatic changes and reports nothing.
 * `current` reads the latest state, ahead of a re-render.
 */
export function useTrackedForm<S extends object>(initial: () => S, onEdit?: (field: keyof S) => void) {
  const [form, setForm] = useState<S>(initial)
  const latest = useRef(form)
  const apply = (next: S) => {
    latest.current = next
    setForm(next)
  }
  const patch = (partial: Partial<S>) => apply({ ...latest.current, ...partial })
  const edit = (change: FormChange<S>, fields: (keyof S)[]) => {
    const prev = latest.current
    const next = { ...prev, ...(typeof change === 'function' ? change(prev) : change) }
    for (const field of fields) {
      if (!sameField(prev[field], next[field])) onEdit?.(field)
    }
    apply(next)
  }
  const current = () => latest.current
  return { form, patch, edit, current }
}
