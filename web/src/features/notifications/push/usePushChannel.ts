import { useEffect } from 'react'
import { onlineManager } from '@tanstack/react-query'
import { create } from 'zustand'
import type { WebPushChannelDto } from '@/api/dto/notification'
import { getToken } from '@/lib/storage'
import { fetchPushChannel } from './operations'

export interface HeldPushChannel {
  channel: WebPushChannelDto | null
  token: string
}

// Memory only, shared by every holder on a page: a persisted copy of the settings could say push is
// available when the guarded read would not.
const useStore = create<{ held: HeldPushChannel | undefined }>(() => ({ held: undefined }))

let seq = 0
// Only a newer success supersedes an answer: a newer read that fails must not throw away an older
// one still in flight, or nothing is held until the next refresh.
let applied = 0
let inFlight = 0

const RETRY_MS = 30_000

function holdsCurrent(): boolean {
  const held = useStore.getState().held
  return !!held && held.token === getToken()
}

// Until one guarded read succeeds the push controls stay hidden, so a failed first read is retried
// on reconnect and on a timer rather than left for the page's lifetime.
function retryIfEmpty(): void {
  if (inFlight === 0 && !holdsCurrent() && onlineManager.isOnline()) {
    void refreshPushChannel()
  }
}

export async function refreshPushChannel(): Promise<void> {
  const token = getToken()
  if (!token) {
    return
  }
  const mine = ++seq
  inFlight++
  const result = await fetchPushChannel({ token }).finally(() => {
    inFlight--
  })
  if (mine > applied && result.ok && getToken() === token) {
    applied = mine
    useStore.setState({ held: { channel: result.channel, token } })
  }
}

export function resetPushChannelForTests(): void {
  applied = ++seq
  useStore.setState({ held: undefined })
}

export function usePushChannel(enabled = true): { held: HeldPushChannel | undefined; refresh: () => Promise<void> } {
  const stored = useStore((s) => s.held)
  const held = stored && stored.token === getToken() ? stored : undefined

  useEffect(() => {
    if (!enabled) {
      return
    }
    void refreshPushChannel()
    const unsubscribe = onlineManager.subscribe((online) => {
      if (online) retryIfEmpty()
    })
    const timer = setInterval(retryIfEmpty, RETRY_MS)
    return () => {
      unsubscribe()
      clearInterval(timer)
    }
  }, [enabled])

  return { held, refresh: refreshPushChannel }
}
