import { createElement } from 'react'
import { act, render, renderHook } from '@testing-library/react'
import { installMode, listenForInstallPrompt, promptInstall, resetInstallStateForTests, stepInstallMode, useInstallMode } from './installPrompt'
import { InstallBanner } from './InstallBanner'

const ANDROID_CHROME = 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36'

const ua = vi.spyOn(navigator, 'userAgent', 'get')

function firePrompt(outcome: 'accepted' | 'dismissed' = 'accepted') {
  const event = Object.assign(new Event('beforeinstallprompt', { cancelable: true }), {
    prompt: vi.fn().mockResolvedValue(undefined),
    userChoice: Promise.resolve({ outcome }),
  })
  window.dispatchEvent(event)
  return event
}

beforeAll(() => listenForInstallPrompt())

beforeEach(() => {
  resetInstallStateForTests()
  ua.mockReturnValue('Mozilla/5.0 (X11; Linux x86_64) Chrome/140.0')
})

it('offers nothing on a browser that cannot install', () => {
  expect(installMode()).toBeNull()
})

it('offers the Share-menu instructions on iOS', () => {
  ua.mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604.1')
  expect(installMode()).toBe('ios')
})

it.each([
  ['Firefox for Android', 'Mozilla/5.0 (Android 15; Mobile; rv:140.0) Gecko/140.0 Firefox/140.0', 'android_firefox'],
  ['Safari 17+ on macOS', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15', 'macos_safari'],
  ['Safari 16 on macOS (no Add to Dock)', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.6 Safari/605.1.15', null],
  ['Chrome on macOS without its prompt yet', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36', null],
  ['Edge on macOS', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Edg/140.0', null],
  ['Firefox on macOS', 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:140.0) Gecko/20100101 Firefox/140.0', null],
  ['Firefox on Windows', 'Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0', null],
  ['Chrome on Android without its prompt', ANDROID_CHROME, null],
])('%s', (_, agent, expected) => {
  ua.mockReturnValue(agent)
  expect(installMode()).toBe(expected)
})

describe('stepInstallMode (the onboarding notifications step only)', () => {
  it.each([
    ['Chrome on Android without its prompt', ANDROID_CHROME, 'android_chrome'],
    ['Samsung Internet', 'Mozilla/5.0 (Linux; Android 15; SM-S928B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/27.0 Chrome/125.0.0.0 Mobile Safari/537.36', null],
    ['Mi Browser', 'Mozilla/5.0 (Linux; Android 14; 23078PND5G) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36 XiaoMi/MiuiBrowser/18.4.30', null],
    ['Huawei Browser', 'Mozilla/5.0 (Linux; Android 12; NOH-NX9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/114.0.0.0 HuaweiBrowser/14.0 Mobile Safari/537.36', null],
    ['Opera on Android', 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36 OPR/85.0', null],
    ['Edge on Android', 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36 EdgA/140.0', null],
    ['Yandex Browser', 'Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 YaBrowser/25.1 Mobile Safari/537.36', null],
    ['an Android web view', 'Mozilla/5.0 (Linux; Android 15; Pixel 9; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/140.0.0.0 Mobile Safari/537.36', null],
    ['Firefox for Android', 'Mozilla/5.0 (Android 15; Mobile; rv:140.0) Gecko/140.0 Firefox/140.0', 'android_firefox'],
    ['iOS Safari', 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604.1', 'ios'],
  ])('%s', (_, agent, expected) => {
    ua.mockReturnValue(agent)
    expect(stepInstallMode()).toBe(expected)
  })

  it('prefers the Chrome prompt over the menu steps', () => {
    ua.mockReturnValue(ANDROID_CHROME)
    firePrompt()
    expect(stepInstallMode()).toBe('prompt')
  })

  it('offers nothing after the browser finished an install', () => {
    ua.mockReturnValue(ANDROID_CHROME)
    window.dispatchEvent(new Event('appinstalled'))
    expect(stepInstallMode()).toBeNull()
  })
})

it('shows no install banner on Chrome for Android before its prompt arrives', () => {
  ua.mockReturnValue(ANDROID_CHROME)
  localStorage.removeItem('econumo.install-notice-dismissed')
  const { container } = render(createElement(InstallBanner))
  expect(container).toBeEmptyDOMElement()
  act(() => {
    firePrompt()
  })
  expect(container).not.toBeEmptyDOMElement()
})

it('prefers the browser prompt over the menu steps', () => {
  ua.mockReturnValue('Mozilla/5.0 (Android 15; Mobile; rv:140.0) Gecko/140.0 Firefox/140.0')
  firePrompt()
  expect(installMode()).toBe('prompt')
})

it('offers nothing once running as an installed app', () => {
  ua.mockReturnValue('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Safari/604.1')
  Object.defineProperty(navigator, 'standalone', { value: true, configurable: true })
  try {
    expect(installMode()).toBeNull()
  } finally {
    Object.defineProperty(navigator, 'standalone', { value: undefined, configurable: true })
  }
})

it('keeps the browser prompt for a later click and uses it once', async () => {
  const { result } = renderHook(() => useInstallMode())
  let event!: ReturnType<typeof firePrompt>
  act(() => {
    event = firePrompt('accepted')
  })
  expect(event.defaultPrevented).toBe(true)
  expect(result.current).toBe('prompt')

  let accepted = false
  await act(async () => {
    accepted = await promptInstall()
  })
  expect(event.prompt).toHaveBeenCalledOnce()
  expect(accepted).toBe(true)
  expect(result.current).toBeNull()
})

it('hides the offer once the app is installed', () => {
  firePrompt()
  window.dispatchEvent(new Event('appinstalled'))
  expect(installMode()).toBeNull()
})

it('offers nothing in the desktop app, even when its web view reads as macOS Safari', () => {
  ua.mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15')
  expect(installMode()).toBe('macos_safari')
  window.econumoConfig = { APP_MODE: 'desktop' }
  try {
    expect(installMode()).toBeNull()
  } finally {
    window.econumoConfig = {}
  }
})

it('offers nothing inside the desktop window, Cloud included', () => {
  ua.mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15 EconumoDesktop/1.9.0 (mas)')
  expect(installMode()).toBeNull()
  firePrompt()
  expect(installMode()).toBeNull()
  ua.mockReturnValue(`${ANDROID_CHROME} EconumoDesktop/1.9.0 (direct)`)
  expect(stepInstallMode()).toBeNull()
})
