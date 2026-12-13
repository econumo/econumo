import { desktopDocForTests, resetDesktopBridgeForTests } from '@/lib/desktopBridge'

export const SHELL_UA = 'Mozilla/5.0 AppleWebKit/605.1.15 EconumoDesktop/1.9.0 (direct)'

type ShellMessage = { op: string; id?: string; nonce?: string; url?: string; doc: string }

interface Options {
  // false: the shell refuses `open`; 'silent': it never answers
  open?: boolean | 'silent'
}

// A stand-in for the native shell behind window.webkit.messageHandlers.econumo: answers
// signin.begin with a fresh nonce per attempt and acknowledges open.
export function installFakeShell(options: Options = {}) {
  resetDesktopBridgeForTests()
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(SHELL_UA)
  const messages: ShellMessage[] = []
  let attempts = 0
  const w = window as unknown as {
    webkit?: unknown
    __econumoDesktop?: { receive(message: unknown): void }
  }
  const reply = (message: Record<string, unknown>) => {
    queueMicrotask(() => w.__econumoDesktop?.receive({ ...message, doc: desktopDocForTests() }))
  }
  w.webkit = {
    messageHandlers: {
      econumo: {
        postMessage(text: string) {
          const message = JSON.parse(text) as ShellMessage
          messages.push(message)
          if (message.op === 'signin.begin') {
            attempts += 1
            reply({ id: message.id, ok: true, port: 50000 + attempts, nonce: `nonce-${attempts}` })
          } else if (message.op === 'open') {
            const open = options.open ?? true
            if (open !== 'silent') {
              reply({ id: message.id, ok: open })
            }
          }
        },
      },
    },
  }
  return {
    messages,
    opened: () => messages.filter((m) => m.op === 'open').map((m) => m.url),
    cancelled: () => messages.filter((m) => m.op === 'signin.cancel').map((m) => m.nonce),
    emit: (event: Record<string, unknown>) => w.__econumoDesktop?.receive({ ...event, doc: desktopDocForTests() }),
    uninstall: () => {
      delete w.webkit
      resetDesktopBridgeForTests()
    },
  }
}
