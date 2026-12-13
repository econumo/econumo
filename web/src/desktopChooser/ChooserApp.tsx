import { useEffect, useState, type ReactNode } from 'react'
import { postToShell } from '@/lib/desktopBridge'
import { Button } from '@/components/ui/button'

type Location = 'local' | 'cloud'
type View = 'choose' | 'offline' | 'localFailed'

interface State {
  current: Location | ''
  view: View
  portTaken: boolean
}

// Only this page's block of each catalogue is bundled, not the whole file.
const blocks = import.meta.glob<Record<string, string>>('../../../locales/*.json', {
  import: 'desktopChooser',
  eager: true,
})

function catalogue(): Record<string, string> {
  const tags = navigator.languages?.length ? navigator.languages : [navigator.language]
  for (const tag of tags) {
    const primary = (tag || '').toLowerCase().split('-')[0]
    const block = blocks[`../../../locales/${primary}.json`]
    if (block) {
      return block
    }
  }
  return blocks['../../../locales/en.json']
}

function parseState(raw: unknown): State {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
  return {
    current: r.current === 'local' || r.current === 'cloud' ? r.current : '',
    view: r.view === 'offline' || r.view === 'localFailed' ? r.view : 'choose',
    portTaken: r.portTaken === true,
  }
}

export function ChooserApp() {
  const [state, setState] = useState<State | null>(null)
  const [view, setView] = useState<View>('choose')
  const strings = catalogue()
  const t = (key: string) => strings[key.replace('desktopChooser.', '')] ?? key

  useEffect(() => {
    let live = true
    fetch('/state.json')
      .then((r) => r.json())
      .catch(() => ({}))
      .then((raw) => {
        if (!live) return
        const next = parseState(raw)
        setState(next)
        setView(next.view)
      })
    return () => {
      live = false
    }
  }, [])

  if (!state) {
    return null
  }

  const send = (op: string, extra: Record<string, unknown> = {}) => {
    postToShell({ op, ...extra })
  }

  let body: ReactNode
  if (view === 'choose') {
    const options: Array<{ location: Location; title: string; hint: string }> = [
      { location: 'local', title: t('desktopChooser.local'), hint: t('desktopChooser.localHint') },
      { location: 'cloud', title: t('desktopChooser.cloud'), hint: t('desktopChooser.cloudHint') },
    ]
    body = (
      <>
        <h1 className="text-xl text-foreground">{t('desktopChooser.title')}</h1>
        <div className="flex w-full flex-col gap-3">
          {options.map((o) => (
            <button
              key={o.location}
              type="button"
              onClick={() => send('location.choose', { location: o.location })}
              className="flex w-full flex-col gap-1 rounded-xl border border-border bg-card p-4 text-left text-card-foreground transition-colors hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none"
            >
              <span className="flex items-center justify-between gap-2 text-base">
                {o.title}
                {state.current === o.location && (
                  <span className="rounded-md bg-muted px-2 py-0.5 text-xs text-muted-foreground">{t('desktopChooser.current')}</span>
                )}
              </span>
              <span className="text-sm text-muted-foreground">{o.hint}</span>
            </button>
          ))}
        </div>
        {state.current !== '' && (
          <Button variant="ghost" onClick={() => send('location.cancel')}>
            {t('desktopChooser.cancel')}
          </Button>
        )}
      </>
    )
  } else {
    const failed = view === 'localFailed'
    body = (
      <>
        <h1 className="text-xl text-foreground">{t(failed ? 'desktopChooser.localFailedTitle' : 'desktopChooser.offlineTitle')}</h1>
        <div className="flex gap-2">
          <Button onClick={() => send('location.retry')}>{t('desktopChooser.retry')}</Button>
          <Button
            variant="outline"
            onClick={() => {
              send('location.switch')
              setView('choose')
            }}
          >
            {t('desktopChooser.switchLocation')}
          </Button>
        </div>
        {failed && state.portTaken && (
          <div className="flex flex-col items-center gap-2">
            <Button variant="outline" onClick={() => send('location.newAddress')}>
              {t('desktopChooser.newAddress')}
            </Button>
            <p className="text-sm text-muted-foreground">{t('desktopChooser.newAddressWarning')}</p>
          </div>
        )}
      </>
    )
  }

  return <main className="mx-auto flex min-h-screen max-w-md flex-col items-center justify-center gap-6 p-6 text-center">{body}</main>
}
