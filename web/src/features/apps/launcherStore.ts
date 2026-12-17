import { create } from 'zustand'
import type { AppDto } from '@/api/dto/apps'
import type { Id } from '@/api/types'

// Text a live frame sent with `launcher`: this tab only, never persisted.
export const useLauncherOverrides = create<{ texts: Record<Id, string> }>()(() => ({ texts: {} }))

export function setLauncherOverride(appId: Id, text: string): void {
  useLauncherOverrides.setState((s) => ({ texts: { ...s.texts, [appId]: text } }))
}

export function clearLauncherOverride(appId: Id): void {
  useLauncherOverrides.setState((s) => {
    if (!Object.hasOwn(s.texts, appId)) {
      return s
    }
    const { [appId]: _dropped, ...texts } = s.texts
    return { texts }
  })
}

export function resetLauncherOverrides(): void {
  useLauncherOverrides.setState({ texts: {} })
}

// Shown only under Allow notifications with Status text on. A live frame's
// text is kept while hidden, so turning Status text back on shows it again.
export function useLauncherText(app: Pick<AppDto, 'id' | 'launcherText' | 'isApproved' | 'granted' | 'notificationSettings'>): string {
  const override = useLauncherOverrides((s) => (Object.hasOwn(s.texts, app.id) ? s.texts[app.id] : undefined))
  // A list an earlier build wrote may lack both fields.
  const listed: Partial<typeof app> = app
  const shown = app.isApproved && (listed.granted ?? []).includes('notifications') && listed.notificationSettings?.status !== false
  if (!shown) {
    return ''
  }
  return override ?? app.launcherText
}
