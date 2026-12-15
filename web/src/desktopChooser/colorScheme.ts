interface SchemeQuery {
  readonly matches: boolean
  addEventListener(type: 'change', listener: () => void): void
}

// The chooser's CSP forbids inline scripts, so the theme class is set from the bundle.
export function followColorScheme(root: HTMLElement, query: SchemeQuery) {
  const apply = () => {
    root.classList.toggle('dark', query.matches)
    root.classList.toggle('light', !query.matches)
  }
  apply()
  query.addEventListener('change', apply)
}
