import { act } from '@testing-library/react'

function openSavedDb(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open('econumo-apps', 1)
    req.onupgradeneeded = () => {
      req.result.createObjectStore('saved', { keyPath: ['userId', 'issuer', 'appId'] })
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

export async function savedRowCount(): Promise<number> {
  const db = await openSavedDb()
  const n = await new Promise<number>((resolve, reject) => {
    const req = db.transaction('saved', 'readonly').objectStore('saved').count()
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
  db.close()
  return n
}

// Another tab's read-write transaction on the saved-data store that does not end until released:
// every transaction of this tab on the store waits behind it.
export async function holdSavedStore(): Promise<() => void> {
  const db = await openSavedDb()
  const t = db.transaction('saved', 'readwrite')
  let held = true
  const spin = () => {
    if (held) {
      t.objectStore('saved').get(['none', 'none', 'none']).onsuccess = spin
    }
  }
  spin()
  return () => {
    held = false
    t.oncomplete = () => db.close()
  }
}

export function resetPageFrames(origin: string): HTMLIFrameElement[] {
  return [...document.querySelectorAll<HTMLIFrameElement>('iframe')].filter((f) => f.getAttribute('src') === `${origin}/.well-known/econumo-reset.html`)
}

// Answers the one reset page of the origin; ok: false is answered to the retry as well.
export async function answerResetPage(origin: string, ok = true): Promise<void> {
  const frames = resetPageFrames(origin)
  if (frames.length !== 1) {
    throw new Error(`expected one reset page, found ${frames.length}`)
  }
  const frame = frames[0]
  const post = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {})
  act(() => {
    frame.dispatchEvent(new Event('load'))
  })
  const id = (post.mock.calls[0][0] as { id: string }).id
  const answer = () => act(async () => {
    window.dispatchEvent(new MessageEvent('message', { data: { econumo: 1, type: 'reset', id, ok }, origin, source: frame.contentWindow }))
  })
  await answer()
  if (!ok) {
    for (let i = 0; i < 100 && post.mock.calls.length < 2; i++) {
      await act(() => new Promise((r) => setTimeout(r, 10)))
    }
    await answer()
  }
}
