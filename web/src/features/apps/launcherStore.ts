import { useCallback, useSyncExternalStore } from 'react'
import { create } from 'zustand'
import type { AppDto } from '@/api/dto/apps'
import type { Id } from '@/api/types'
import { onAppKeysChanged, readStop } from './appKeys'

// Text a live frame sent with `launcher`: this tab only, never persisted. Each text is bound to
// the stop key the frame was opened under (null with the store off: kept until a loss clears it).
export const useLauncherOverrides = create<{ texts: Record<Id, string>; stops: Record<Id, string | null> }>()(() => ({ texts: {}, stops: {} }))

export function setLauncherOverride(appId: Id, text: string, stopId: string | null): void {
  useLauncherOverrides.setState((s) => ({ texts: { ...s.texts, [appId]: text }, stops: { ...s.stops, [appId]: stopId } }))
}

export function clearLauncherOverride(appId: Id): void {
  useLauncherOverrides.setState((s) => {
    if (!Object.hasOwn(s.texts, appId)) {
      return s
    }
    const { [appId]: _dropped, ...texts } = s.texts
    const { [appId]: _stop, ...stops } = s.stops ?? {}
    return { texts, stops }
  })
}

export function resetLauncherOverrides(): void {
  useLauncherOverrides.setState({ texts: {}, stops: {} })
}

export function useStopId(appId: Id): string | null {
  const subscribe = useCallback((changed: () => void) => onAppKeysChanged((id) => {
    if (id === null || id === appId) {
      changed()
    }
  }), [appId])
  const read = () => readStop(appId)?.id ?? null
  return useSyncExternalStore(subscribe, read, read)
}

// Shown only under Allow notifications with Status text on. A live frame's
// text is kept while hidden, so turning Status text back on shows it again.
export function useLauncherText(app: Pick<AppDto, 'id' | 'launcherText' | 'isApproved' | 'granted' | 'notificationSettings'>): string {
  const text = useLauncherOverrides((s) => (Object.hasOwn(s.texts, app.id) ? s.texts[app.id] : undefined))
  const bound = useLauncherOverrides((s) => s.stops?.[app.id] ?? null)
  const stopId = useStopId(app.id)
  const override = bound === null || bound === stopId ? text : undefined
  // A list an earlier build wrote may lack both fields.
  const listed: Partial<typeof app> = app
  const shown = app.isApproved && (listed.granted ?? []).includes('notifications') && listed.notificationSettings?.status !== false
  if (!shown) {
    return ''
  }
  return override ?? app.launcherText
}
