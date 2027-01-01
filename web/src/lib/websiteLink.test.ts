import { afterEach, describe, expect, it } from 'vitest'
import i18n from '@/app/i18n'
import { websiteLink } from './websiteLink'

function setHost(hostname: string, appMode?: string) {
  Object.defineProperty(window, 'location', { value: { ...window.location, hostname }, writable: true })
  window.econumoConfig = { ...(window.econumoConfig ?? {}), APP_MODE: appMode } as typeof window.econumoConfig
}

describe('websiteLink', () => {
  const original = window.location
  afterEach(() => {
    Object.defineProperty(window, 'location', { value: original, writable: true })
    window.econumoConfig = { ...(window.econumoConfig ?? {}), APP_MODE: undefined } as typeof window.econumoConfig
  })

  it('opens the home page, release notes and docs in the language of the app, and only those', async () => {
    const tags = '?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=settings'
    await i18n.changeLanguage('de')
    try {
      expect(websiteLink('https://econumo.com/', 'settings')).toBe(`https://econumo.com/de/${tags}`)
      expect(websiteLink('https://econumo.com', 'settings')).toBe(`https://econumo.com/de/${tags}`)
      expect(websiteLink('https://econumo.com/releases/v1.8.0/', 'settings')).toBe(`https://econumo.com/de/releases/v1.8.0/${tags}`)
      expect(websiteLink('https://econumo.com/releases/v1.8.0/#fixes', 'settings')).toBe(`https://econumo.com/de/releases/v1.8.0/${tags}#fixes`)
      expect(websiteLink('https://econumo.com/docs/user-guide/accounts/#archive', 'settings')).toBe(`https://econumo.com/de/docs/user-guide/accounts/${tags}#archive`)
      for (const path of ['docs/legal/privacy-policy/', 'releases/', 'releases/latest.json', 'fr/releases/v1.8.0/']) {
        expect(websiteLink(`https://econumo.com/${path}`, 'settings')).toBe(`https://econumo.com/${path}${tags}`)
      }
      expect(websiteLink('https://github.com/', 'settings')).toBe('https://github.com/')
      expect(websiteLink('https://example.com/releases/v1.8.0/', 'settings')).toBe('https://example.com/releases/v1.8.0/')
      expect(websiteLink('https://example.com/docs/', 'settings')).toBe('https://example.com/docs/')
    } finally {
      await i18n.changeLanguage('en')
    }
    expect(websiteLink('https://econumo.com/', 'settings')).toBe(`https://econumo.com/${tags}`)
    expect(websiteLink('https://econumo.com/releases/v1.8.0/', 'settings')).toBe(`https://econumo.com/releases/v1.8.0/${tags}`)
    expect(websiteLink('https://econumo.com/docs/user-guide/accounts/', 'settings')).toBe(`https://econumo.com/docs/user-guide/accounts/${tags}`)
  })

  it('tags a website link with where the app runs and the placement', () => {
    setHost('app.econumo.com')
    expect(websiteLink('https://econumo.com/', 'settings')).toBe(
      'https://econumo.com/?utm_source=econumo-cloud&utm_medium=app&utm_campaign=settings',
    )
  })

  it('names a self-hosted server only as a category, never by its address', () => {
    setHost('budget.example.org')
    const url = websiteLink('https://econumo.com/releases/v1.8', 'whats-new')
    expect(url).toBe('https://econumo.com/releases/v1.8?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=whats-new')
    expect(url).not.toContain('example')
  })

  it('names the desktop app', () => {
    setHost('127.0.0.1', 'desktop')
    expect(websiteLink('https://econumo.com/', 'auth-footer')).toContain('utm_source=econumo-desktop')
  })

  it('keeps the path and anchor, and leaves other sites and malformed values alone', () => {
    setHost('app.econumo.com')
    expect(websiteLink('https://econumo.com/docs/guide/#step-2', 'wallet-guide')).toBe(
      'https://econumo.com/docs/guide/?utm_source=econumo-cloud&utm_medium=app&utm_campaign=wallet-guide#step-2',
    )
    expect(websiteLink('https://github.com/econumo/econumo', 'x')).toBe('https://github.com/econumo/econumo')
    expect(websiteLink('https://app.econumo.com/', 'x')).toBe('https://app.econumo.com/')
    expect(websiteLink('not a url', 'x')).toBe('not a url')
  })
})
