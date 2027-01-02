export const CALLBACK_CHANNEL = 'bridge-callback'
const OFFER_MS = 2_000

type Message = { type: 'address'; address: string } | { type: 'taken'; address: string }

function parse(address: string): URL | null {
  try {
    return new URL(address.trim())
  } catch {
    return null
  }
}

function stateOf(url: URL): string {
  return url.searchParams.get('state') ?? new URLSearchParams(url.hash.slice(1)).get('state') ?? ''
}

/** Whether the address came back from this link's sign-in: the state is new for each question. */
export function returnsTo(link: string, address: string): boolean {
  const from = parse(link)
  const back = parse(address)
  if (!from || !back) {
    return false
  }
  const state = stateOf(from)
  const samePage = back.origin === from.origin && back.pathname === from.pathname
  return state !== '' && !samePage && stateOf(back) === state
}

/** Waits for the callback page to bring this link's address. Returns how to stop. */
export function listenForCallback(link: string, onAddress: (address: string) => void): () => void {
  if (typeof BroadcastChannel === 'undefined') {
    return () => {}
  }
  const channel = new BroadcastChannel(CALLBACK_CHANNEL)
  channel.onmessage = ({ data }: MessageEvent<Message>) => {
    if (data?.type === 'address' && typeof data.address === 'string' && returnsTo(link, data.address)) {
      channel.onmessage = null
      channel.postMessage({ type: 'taken', address: data.address } satisfies Message)
      onAddress(data.address)
    }
  }
  return () => channel.close()
}

/** The callback page's side: true when an open sign-in took the address. */
export function offerCallback(address: string, waitMs = OFFER_MS): Promise<boolean> {
  if (typeof BroadcastChannel === 'undefined') {
    return Promise.resolve(false)
  }
  return new Promise((resolve) => {
    const channel = new BroadcastChannel(CALLBACK_CHANNEL)
    const done = (taken: boolean) => {
      clearTimeout(timer)
      channel.close()
      resolve(taken)
    }
    const timer = setTimeout(() => done(false), waitMs)
    channel.onmessage = ({ data }: MessageEvent<Message>) => {
      if (data?.type === 'taken' && data.address === address) {
        done(true)
      }
    }
    channel.postMessage({ type: 'address', address } satisfies Message)
  })
}
