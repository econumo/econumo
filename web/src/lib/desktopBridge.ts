import { v4 as uuidv4 } from 'uuid'
import { inDesktopShell } from './desktopShell'

export type SignInEvent =
  | { event: 'signin.result'; nonce: string; kind: 'login' | 'link' | 'error'; code?: string; error?: string; intent?: string }
  | { event: 'signin.expired'; nonce: string }

interface Reply {
  id: string
  ok: boolean
  port?: number
  nonce?: string
}

interface ShellWindow {
  webkit?: { messageHandlers?: { econumo?: { postMessage(message: string): void } } }
  chrome?: { webview?: { postMessage(message: unknown): void } }
  __econumoDesktop?: { receive(message: unknown): void }
}

const TIMEOUT_MS = 5000

// The shell refused a request, did not answer it, or answered it malformed: the page tells this
// apart from a server error.
export class ShellRequestError extends Error {}

// One id per page load: a reply or event the shell meant for an earlier document of this
// window (before a reload or a navigation) carries a different one and is dropped. Minted on
// first use and with the uuid package, because crypto.randomUUID is missing on plain http.
let doc = ''
const pending = new Map<string, (reply: Reply | null) => void>()
const listeners = new Set<(event: SignInEvent) => void>()

function newId(): string {
  return uuidv4()
}

function docId(): string {
  doc ||= newId()
  return doc
}

function shellWindow(): ShellWindow {
  return window as unknown as ShellWindow
}

function install(): void {
  if (!inDesktopShell()) {
    return
  }
  shellWindow().__econumoDesktop = { receive }
}

function post(message: Record<string, unknown>): boolean {
  install()
  const w = shellWindow()
  const text = JSON.stringify({ ...message, doc: docId() })
  const webkit = w.webkit?.messageHandlers?.econumo
  if (webkit) {
    webkit.postMessage(text)
    return true
  }
  // Only the shell's ExecuteScript answers reach the page: go-webview2 echoes every posted
  // message back as a `message` event, so those events are never listened to.
  const webview = w.chrome?.webview
  if (webview) {
    webview.postMessage(text)
    return true
  }
  return false
}

function receive(raw: unknown): void {
  let message = raw
  if (typeof message === 'string') {
    try {
      message = JSON.parse(message)
    } catch {
      return
    }
  }
  if (!message || typeof message !== 'object') {
    return
  }
  const m = message as Record<string, unknown>
  if (m.doc !== docId()) {
    return
  }
  if (typeof m.id === 'string' && typeof m.ok === 'boolean') {
    pending.get(m.id)?.(m as unknown as Reply)
    return
  }
  if ((m.event === 'signin.result' || m.event === 'signin.expired') && typeof m.nonce === 'string') {
    for (const listener of [...listeners]) {
      listener(m as unknown as SignInEvent)
    }
  }
}

function request(op: string, extra: Record<string, unknown> = {}): Promise<Reply> {
  return new Promise((resolve, reject) => {
    const id = newId()
    const timer = setTimeout(() => settle(null), TIMEOUT_MS)
    function settle(reply: Reply | null) {
      clearTimeout(timer)
      pending.delete(id)
      if (reply?.ok) {
        resolve(reply)
      } else {
        reject(new ShellRequestError(reply ? `desktop shell refused ${op}` : `desktop shell did not answer ${op}`))
      }
    }
    pending.set(id, settle)
    if (!post({ id, op, ...extra })) {
      settle(null)
    }
  })
}

export async function beginSignIn(): Promise<{ port: number; nonce: string }> {
  const reply = await request('signin.begin')
  if (!Number.isInteger(reply.port) || typeof reply.nonce !== 'string' || reply.nonce === '') {
    throw new ShellRequestError('desktop shell answered signin.begin without a port and nonce')
  }
  return { port: reply.port as number, nonce: reply.nonce }
}

export function cancelSignIn(nonce: string): void {
  post({ op: 'signin.cancel', nonce })
}

export async function openInBrowser(url: string): Promise<void> {
  await request('open', { url })
}

// Fire-and-forget message to the shell (the bundled location chooser's buttons); false when
// the page has no shell transport, which the caller ignores.
export function postToShell(message: Record<string, unknown>): boolean {
  return post(message)
}

export function onSignInEvent(cb: (event: SignInEvent) => void): () => void {
  install()
  listeners.add(cb)
  return () => {
    listeners.delete(cb)
  }
}

export function resetDesktopBridgeForTests(): void {
  doc = ''
  pending.clear()
  listeners.clear()
  delete shellWindow().__econumoDesktop
}

export function desktopDocForTests(): string {
  return docId()
}
