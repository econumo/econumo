import type { Id } from '@/api/types'
import { create } from 'zustand'

interface BillingPortalState {
  /** the minted portal link the dialog shows; null = closed */
  url: string | null
  /** whom the link pays for, so the dialog can mint a fresh one */
  forUserId: Id | undefined
  show: (url: string, forUserId?: Id) => void
  close: () => void
}

export const useBillingPortalStore = create<BillingPortalState>((set) => ({
  url: null,
  forUserId: undefined,
  show: (url, forUserId) => set({ url, forUserId }),
  close: () => set({ url: null, forUserId: undefined }),
}))
