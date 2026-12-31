import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { ChevronRight, Cloud, Loader2, Monitor } from 'lucide-react'
import { postToShell } from '@/lib/desktopBridge'
import { Button } from '@/components/ui/button'
import { getLocaleOptions, websiteHomePath } from '@/lib/config'

// Opened in the system browser with no referrer: the tags are how the site tells these visits apart.
const websiteUrl = (lang: string) =>
  `https://econumo.com${websiteHomePath(lang)}?utm_source=econumo-desktop&utm_medium=app&utm_campaign=location-chooser`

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

// The three gold rings of the wordmark (assets/econumo-coins.svg), inline: the CSP allows no data: images.
const COINS_D = 'M183.901 0.000509983C181.214 0.000509983 178.782 1.06519 176.986 2.79367C177.772 3.81892 178.395 4.98218 178.815 6.23089C179.968 4.66672 181.817 3.65461 183.901 3.65461C187.395 3.65461 190.227 6.49377 190.227 9.99672C190.227 13.4997 187.395 16.3388 183.901 16.3388C181.817 16.3388 179.962 15.3267 178.815 13.7626C178.395 15.0178 177.772 16.1745 176.986 17.1998C178.782 18.9282 181.214 19.9929 183.901 19.9929C189.407 19.9929 193.878 15.5173 193.878 9.99015C193.878 4.46956 189.414 -0.0126343 183.901 -0.0126343V0.000509983ZM151.304 0.000509983C145.798 0.000509983 141.328 4.47613 141.328 10.0033C141.328 15.5239 145.792 20.0061 151.304 20.0061C156.81 20.0061 161.281 15.5305 161.281 10.0033C161.281 4.4827 156.817 0.000509983 151.304 0.000509983ZM151.304 3.66119C147.811 3.66119 144.979 6.50035 144.979 10.0033C144.979 13.5062 147.811 16.3454 151.304 16.3454C154.798 16.3454 157.63 13.5062 157.63 10.0033C157.63 6.50035 154.798 3.66119 151.304 3.66119ZM167.599 0.000509983C164.912 0.000509983 162.48 1.06519 160.684 2.79367C161.471 3.81892 162.093 4.98218 162.513 6.23089C163.667 4.66672 165.515 3.65461 167.599 3.65461C171.093 3.65461 173.925 6.49377 173.925 9.99672C173.925 13.4997 171.093 16.3388 167.599 16.3388C165.515 16.3388 163.66 15.3267 162.513 13.7626C162.093 15.0178 161.471 16.1745 160.684 17.1998C162.48 18.9282 164.912 19.9929 167.599 19.9929C173.105 19.9929 177.576 15.5173 177.576 9.99015C177.576 4.46956 173.112 -0.0126343 167.599 -0.0126343V0.000509983Z'

const catalogueOf = (lang: string) => blocks[`../../../locales/${lang}.json`]
const languages = getLocaleOptions().filter((o) => catalogueOf(o.value))

function systemLanguage(): string {
  const tags = navigator.languages?.length ? navigator.languages : [navigator.language]
  for (const tag of tags) {
    const primary = (tag || '').toLowerCase().split('-')[0]
    if (catalogueOf(primary)) {
      return primary
    }
  }
  return 'en'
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
  const [pending, setPending] = useState<string | null>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const ids = useId()
  // Kept only while the chooser is open: it has a new address every launch, so the browser
  // cannot remember it, and the next screens have their own switcher.
  const [lang, setLang] = useState(systemLanguage)
  const strings = catalogueOf(lang)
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

  // Switch Location… replaces the page in place: keyboard and screen-reader users start again at its question.
  useLayoutEffect(() => {
    heading.current?.focus()
  }, [state, view])

  if (!state) {
    return null
  }

  const send = (op: string, extra: Record<string, unknown> = {}) => postToShell({ op, ...extra })
  // The shell answers these by navigating the window, to the location or back to a freshly
  // loaded chooser, and starting the local server can take seconds: until then a repeat click
  // would only queue the same work again.
  const act = (key: string, op: string, extra: Record<string, unknown> = {}) => {
    if (pending === null && send(op, extra)) {
      setPending(key)
    }
  }
  const spinner = (key: string) => (pending === key ? <Loader2 className="size-4 animate-spin" aria-hidden /> : null)
  const title = (text: string, hint?: string) => (
    <header className="flex flex-col items-center text-center">
      <svg viewBox="141 0 53 20" className="mb-5 h-5 w-auto text-econumo-yellow" aria-hidden="true">
        <path fill="currentColor" fillRule="evenodd" clipRule="evenodd" d={COINS_D} />
      </svg>
      <h1 ref={heading} tabIndex={-1} className="text-2xl leading-tight text-balance text-foreground outline-none">
        {text}
      </h1>
      {hint && <p className="mt-2 text-sm leading-relaxed text-balance text-entity-icon">{hint}</p>}
    </header>
  )

  let body: ReactNode
  if (view === 'choose') {
    const options: Array<{ location: Location; title: string; hint: string; icon: typeof Monitor }> = [
      { location: 'local', title: t('desktopChooser.local'), hint: t('desktopChooser.localHint'), icon: Monitor },
      { location: 'cloud', title: t('desktopChooser.cloud'), hint: t('desktopChooser.cloudHint'), icon: Cloud },
    ]
    body = (
      <>
        {title(t('desktopChooser.title'))}
        <div className="mt-6 flex flex-col gap-3">
          {options.map((o) => {
            const current = state.current === o.location
            const id = `${ids}-${o.location}`
            const Icon = o.icon
            return (
              <button
                key={o.location}
                type="button"
                disabled={pending !== null}
                aria-busy={pending === o.location}
                aria-labelledby={current ? `${id}-title ${id}-current` : `${id}-title`}
                aria-describedby={`${id}-hint`}
                data-current={current || undefined}
                onClick={() => act(o.location, 'location.choose', { location: o.location })}
                className="flex w-full items-center gap-4 rounded-xl border border-border bg-card p-4 text-left text-card-foreground transition-colors hover:bg-econumo-hover active:bg-accent disabled:pointer-events-none disabled:not-aria-busy:opacity-60 data-current:border-entity-icon/60"
              >
                <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-foreground/6 text-entity-icon">
                  <Icon className="size-5" strokeWidth={1.75} aria-hidden />
                </span>
                <span className="flex min-w-0 flex-1 flex-col gap-1">
                  <span className="flex flex-wrap items-center gap-2 text-base">
                    <span id={`${id}-title`}>{o.title}</span>
                    {current && (
                      <span id={`${id}-current`} className="rounded-md bg-muted px-2 py-0.5 text-xs text-entity-icon">
                        {t('desktopChooser.current')}
                      </span>
                    )}
                  </span>
                  <span id={`${id}-hint`} className="text-sm text-entity-icon">
                    {o.hint}
                  </span>
                </span>
                {spinner(o.location) ?? <ChevronRight className="size-5 shrink-0 text-entity-icon" aria-hidden />}
              </button>
            )
          })}
        </div>
        {state.current !== '' && (
          <div className="mt-3 flex justify-end">
            <Button variant="ghost" onClick={() => send('location.cancel')}>
              {t('desktopChooser.cancel')}
            </Button>
          </div>
        )}
      </>
    )
  } else {
    const failed = view === 'localFailed'
    const warning = `${ids}-warning`
    let hint: string | undefined
    if (!failed) {
      hint = t('desktopChooser.offlineHint')
    } else if (state.portTaken) {
      hint = t('desktopChooser.portTakenHint')
    }
    body = (
      <>
        {title(t(failed ? 'desktopChooser.localFailedTitle' : 'desktopChooser.offlineTitle'), hint)}
        <div className="mt-6 flex flex-wrap justify-center gap-2">
          <Button
            size="lg"
            className="bg-econumo-magenta-dark px-4 text-white hover:bg-econumo-magenta-dark hover:underline"
            disabled={pending !== null}
            aria-busy={pending === 'retry'}
            onClick={() => act('retry', 'location.retry')}
          >
            {spinner('retry')}
            {t('desktopChooser.retry')}
          </Button>
          <Button
            size="lg"
            variant="outline"
            className="px-4"
            onClick={() => {
              send('location.switch')
              setPending(null)
              setView('choose')
            }}
          >
            {t('desktopChooser.switchLocation')}
          </Button>
        </div>
        {failed && state.portTaken && (
          <div className="mt-6 flex flex-col items-start gap-2 border-t border-border pt-5">
            <Button
              size="lg"
              variant="outline"
              className="px-4"
              disabled={pending !== null}
              aria-busy={pending === 'newAddress'}
              aria-describedby={warning}
              onClick={() => act('newAddress', 'location.newAddress')}
            >
              {spinner('newAddress')}
              {t('desktopChooser.newAddress')}
            </Button>
            <p id={warning} className="text-sm leading-relaxed text-entity-icon">
              {t('desktopChooser.newAddressWarning')}
            </p>
          </div>
        )}
      </>
    )
  }

  return (
    <main className="desktop-chooser relative flex min-h-screen flex-col items-center bg-econumo-card px-6">
      <div className="absolute top-4 right-4 rounded-md border border-border bg-background px-1.5 py-0.5 text-xs font-medium text-muted-foreground transition-colors focus-within:ring-2 focus-within:ring-ring hover:text-foreground">
        <span aria-hidden>{languages.find((o) => o.value === lang)?.short ?? 'EN'}</span>
        {/* A native list over the pill: no popup layer, which the chooser's CSP would refuse. */}
        <select
          aria-label={t('desktopChooser.language')}
          title={t('desktopChooser.language')}
          value={lang}
          onChange={(e) => {
            const picked = languages.find((o) => o.value === e.target.value)?.value ?? 'en'
            setLang(picked)
            document.documentElement.lang = picked
          }}
          className="absolute inset-0 cursor-pointer opacity-0"
        >
          {languages.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      </div>
      <div className="flex w-full flex-1 items-center justify-center py-6">
        <div className="w-full max-w-[480px] rounded-2xl border border-border bg-background p-6 sm:p-8">{body}</div>
      </div>
      <footer className="pb-5 text-sm text-entity-icon">
        {/* A new window is never opened in place: both shells hand it to the system browser. */}
        <a href={websiteUrl(lang)} target="_blank" rel="noopener noreferrer" className="hover:underline">
          econumo.com
        </a>
      </footer>
    </main>
  )
}
