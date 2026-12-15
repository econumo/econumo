import { desktopShellInfo, inDesktopShell } from './desktopShell'

const WEBKIT =
  'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) EconumoDesktop/1.9.0 (mas)'
const EDGE =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0 EconumoDesktop/1.9.0-rc.1 (msstore)'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('desktopShellInfo', () => {
  it('reads the marker from a WebKit user agent', () => {
    expect(desktopShellInfo(WEBKIT)).toEqual({ version: '1.9.0', channel: 'mas' })
  })

  it('reads the marker from an Edge WebView2 user agent', () => {
    expect(desktopShellInfo(EDGE)).toEqual({ version: '1.9.0-rc.1', channel: 'msstore' })
  })

  it('is null without the marker or with an unknown channel', () => {
    expect(desktopShellInfo('Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15')).toBeNull()
    expect(desktopShellInfo('Mozilla/5.0 EconumoDesktop/1.9.0 (beta)')).toBeNull()
    expect(desktopShellInfo('')).toBeNull()
  })
})

describe('inDesktopShell', () => {
  it('follows the page user agent', () => {
    const ua = vi.spyOn(navigator, 'userAgent', 'get')
    ua.mockReturnValue(WEBKIT)
    expect(inDesktopShell()).toBe(true)
    ua.mockReturnValue('Mozilla/5.0 (X11; Linux x86_64) Firefox/133.0')
    expect(inDesktopShell()).toBe(false)
  })
})
