import { beginSignIn, cancelSignIn, desktopDocForTests, onSignInEvent, openInBrowser, resetDesktopBridgeForTests } from './desktopBridge'

const SHELL_UA = 'Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)'

type W = Window & {
  webkit?: unknown
  chrome?: unknown
  __econumoDesktop?: { receive(message: unknown): void }
}
const w = window as W

function sent(postMessage: ReturnType<typeof vi.fn>): Array<Record<string, unknown>> {
  return postMessage.mock.calls.map(([text]) => {
    expect(typeof text).toBe('string')
    return JSON.parse(text as string) as Record<string, unknown>
  })
}

function receive(message: unknown) {
  w.__econumoDesktop!.receive(message)
}

beforeEach(() => {
  resetDesktopBridgeForTests()
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL_UA)
})

afterEach(() => {
  delete w.webkit
  delete w.chrome
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('macOS transport', () => {
  let postMessage: ReturnType<typeof vi.fn>
  beforeEach(() => {
    postMessage = vi.fn()
    w.webkit = { messageHandlers: { econumo: { postMessage } } }
  })

  it('sends a JSON string with the page doc and resolves only on its own id', async () => {
    let settled = false
    const begin = beginSignIn().then((r) => {
      settled = true
      return r
    })
    const [msg] = sent(postMessage)
    expect(msg).toEqual({ id: expect.any(String), op: 'signin.begin', doc: desktopDocForTests() })
    receive({ id: 'someone-else', ok: true, port: 1, nonce: 'x', doc: desktopDocForTests() })
    receive({ id: msg.id, ok: true, port: 2, nonce: 'y', doc: 'another-document' })
    receive({ id: msg.id, op: 'signin.begin', doc: desktopDocForTests() })
    await Promise.resolve()
    expect(settled).toBe(false)
    receive({ id: msg.id, ok: true, port: 51234, nonce: 'n1', doc: desktopDocForTests() })
    await expect(begin).resolves.toEqual({ port: 51234, nonce: 'n1' })
  })

  it('rejects on ok:false', async () => {
    const begin = beginSignIn()
    const [msg] = sent(postMessage)
    receive({ id: msg.id, ok: false, doc: desktopDocForTests() })
    await expect(begin).rejects.toThrow()
  })

  it('rejects after 5 s without an answer', async () => {
    vi.useFakeTimers()
    const open = openInBrowser('https://idp.example/end')
    const assertion = expect(open).rejects.toThrow()
    expect(sent(postMessage)[0]).toMatchObject({ op: 'open', url: 'https://idp.example/end' })
    vi.advanceTimersByTime(4999)
    vi.advanceTimersByTime(1)
    await assertion
  })

  it('sends signin.cancel fire-and-forget', () => {
    cancelSignIn('n9')
    expect(sent(postMessage)).toEqual([{ op: 'signin.cancel', nonce: 'n9', doc: desktopDocForTests() }])
  })

  it('delivers sign-in events of this document only, and ignores junk', () => {
    const events: unknown[] = []
    const off = onSignInEvent((e) => events.push(e))
    receive({ event: 'signin.expired', nonce: 'n1', doc: 'old-document' })
    receive(42)
    receive(null)
    receive('not json')
    receive({ event: 'signin.result', nonce: 'n1', kind: 'login', code: 'c1', doc: desktopDocForTests() })
    off()
    receive({ event: 'signin.expired', nonce: 'n1', doc: desktopDocForTests() })
    expect(events).toEqual([{ event: 'signin.result', nonce: 'n1', kind: 'login', code: 'c1', doc: desktopDocForTests() }])
  })
})

describe('Windows transport', () => {
  it('posts a string through chrome.webview and ignores its echo', async () => {
    const target = new EventTarget()
    const postMessage = vi.fn((text: string) => {
      target.dispatchEvent(Object.assign(new Event('message'), { data: JSON.parse(text) }))
    })
    w.chrome = { webview: Object.assign(target, { postMessage }) }
    let settled = false
    const begin = beginSignIn().finally(() => {
      settled = true
    })
    await Promise.resolve()
    expect(settled).toBe(false)
    const [msg] = sent(postMessage)
    receive({ id: msg.id, ok: true, port: 4000, nonce: 'w1', doc: desktopDocForTests() })
    await expect(begin).resolves.toEqual({ port: 4000, nonce: 'w1' })
  })
})

it('rejects at once when the window has no bridge', async () => {
  vi.useFakeTimers()
  await expect(beginSignIn()).rejects.toThrow()
  await expect(openInBrowser('https://x.example')).rejects.toThrow()
})

it('installs no receiver outside the desktop window', () => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 Chrome/140')
  onSignInEvent(() => {})
  expect(w.__econumoDesktop).toBeUndefined()
})
