import { create } from 'zustand'

interface BillingPortalState {
  /** the minted portal link the dialog shows; null = closed */
  url: string | null
  show: (url: string) => void
  close: () => void
}

export const useBillingPortalStore = create<BillingPortalState>((set) => ({
  url: null,
  show: (url) => set({ url }),
  close: () => set({ url: null }),
}))
