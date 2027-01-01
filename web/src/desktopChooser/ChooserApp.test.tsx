import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ChooserApp } from './ChooserApp'
import { resetDesktopBridgeForTests, desktopDocForTests } from '@/lib/desktopBridge'
import en from '../../../locales/en.json'
import de from '../../../locales/de.json'

const t = en.desktopChooser

function stubState(state: Record<string, unknown>) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify(state))))
}

describe('ChooserApp', () => {
  let posted: Array<Record<string, unknown>>

  beforeEach(() => {
    resetDesktopBridgeForTests()
    posted = []
    ;(window as unknown as { webkit: unknown }).webkit = {
      messageHandlers: { econumo: { postMessage: (m: string) => posted.push(JSON.parse(m)) } },
    }
  })

  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
    delete (window as unknown as { webkit?: unknown }).webkit
    delete (window as unknown as { chrome?: unknown }).chrome
  })

  for (const location of ['cloud', 'local'] as const) {
    it(`choose view: ${location} posts its choice with the document id`, async () => {
      stubState({ current: '', view: 'choose' })
      render(<ChooserApp />)
      expect(await screen.findByText(t.title)).toBeInTheDocument()
      expect(screen.getByText(t.localHint)).toBeInTheDocument()
      expect(screen.getByText(t.cloudHint)).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: t.cancel })).not.toBeInTheDocument()

      await userEvent.click(screen.getByRole('button', { name: new RegExp(t[location]) }))
      expect(posted).toEqual([{ op: 'location.choose', location, doc: desktopDocForTests() }])
    })
  }

  it('the language switcher starts on the system language and changes the page in place', async () => {
    stubState({ current: '', view: 'choose' })
    render(<ChooserApp />)
    const select = await screen.findByRole('combobox', { name: t.language })
    expect(select).toHaveValue('en')
    expect(screen.getAllByRole('option')[0]).toHaveTextContent('English')
    await userEvent.selectOptions(select, 'de')
    expect(screen.getByText(de.desktopChooser.title)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: de.desktopChooser.language })).toHaveValue('de')
    expect(document.documentElement.lang).toBe('de')
    expect(posted).toEqual([])
  })

  it('the footer links to the website in a new window, which the shell opens in the browser', async () => {
    stubState({ current: '', view: 'choose' })
    render(<ChooserApp />)
    const link = await screen.findByRole('link', { name: 'econumo.com' })
    expect(link).toHaveAttribute('href', 'https://econumo.com/?utm_source=econumo-desktop&utm_medium=app&utm_campaign=location-chooser')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: t.language }), 'de')
    expect(link).toHaveAttribute('href', 'https://econumo.com/de/?utm_source=econumo-desktop&utm_medium=app&utm_campaign=location-chooser')
  })

  it('choose view: after a choice both locations wait for the window to move, without a second post', async () => {
    stubState({ current: '', view: 'choose' })
    render(<ChooserApp />)
    const local = await screen.findByRole('button', { name: new RegExp(t.local) })
    const cloud = screen.getByRole('button', { name: new RegExp(t.cloud) })
    await userEvent.click(local)
    expect(local).toBeDisabled()
    expect(local).toHaveAttribute('aria-busy', 'true')
    expect(cloud).toBeDisabled()
    await userEvent.click(local)
    await userEvent.click(cloud)
    expect(posted.map((m) => m.location)).toEqual(['local'])
  })

  it('choose view with a current location marks it and offers Cancel', async () => {
    stubState({ current: 'cloud', view: 'choose' })
    render(<ChooserApp />)
    const cloud = await screen.findByRole('button', { name: new RegExp(t.cloud) })
    expect(cloud).toHaveTextContent(t.current)
    expect(screen.getByRole('button', { name: new RegExp(t.local) })).not.toHaveTextContent(t.current)
    await userEvent.click(screen.getByRole('button', { name: t.cancel }))
    expect(posted).toEqual([{ op: 'location.cancel', doc: desktopDocForTests() }])
  })

  it('offline view: Retry posts location.retry, Switch Location posts location.switch and shows choose', async () => {
    stubState({ current: 'cloud', view: 'offline' })
    render(<ChooserApp />)
    expect(await screen.findByText(t.offlineTitle)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: t.retry }))
    expect(screen.getByRole('button', { name: t.retry })).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: t.retry }))
    await userEvent.click(screen.getByRole('button', { name: t.switchLocation }))
    expect(posted.map((m) => m.op)).toEqual(['location.retry', 'location.switch'])
    expect(await screen.findByText(t.title)).toBeInTheDocument()
    // Switch Location leaves the retry behind: the choice is open again.
    expect(screen.getByRole('button', { name: new RegExp(t.local) })).toBeEnabled()
  })

  it('localFailed view: Retry and Switch Location, no new-address button by default', async () => {
    stubState({ current: 'local', view: 'localFailed' })
    render(<ChooserApp />)
    expect(await screen.findByText(t.localFailedTitle)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: t.newAddress })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: t.retry }))
    await userEvent.click(screen.getByRole('button', { name: t.switchLocation }))
    expect(posted.map((m) => m.op)).toEqual(['location.retry', 'location.switch'])
  })

  it('localFailed view with portTaken offers Start on a new address and its warning', async () => {
    stubState({ current: 'local', view: 'localFailed', portTaken: true })
    render(<ChooserApp />)
    expect(await screen.findByText(t.newAddressWarning)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: t.newAddress }))
    expect(posted).toEqual([{ op: 'location.newAddress', doc: desktopDocForTests() }])
    expect(screen.getByRole('button', { name: t.newAddress })).toBeDisabled()
    expect(screen.getByRole('button', { name: t.retry })).toBeDisabled()
  })

  it('offline view explains the failure; localFailed explains a taken address only when it is taken', async () => {
    stubState({ current: 'cloud', view: 'offline' })
    render(<ChooserApp />)
    expect(await screen.findByText(t.offlineHint)).toBeInTheDocument()
    expect(screen.queryByText(t.portTakenHint)).not.toBeInTheDocument()
    cleanup()

    stubState({ current: 'local', view: 'localFailed' })
    render(<ChooserApp />)
    await screen.findByText(t.localFailedTitle)
    expect(screen.queryByText(t.portTakenHint)).not.toBeInTheDocument()
    expect(screen.queryByText(t.offlineHint)).not.toBeInTheDocument()
    cleanup()

    stubState({ current: 'local', view: 'localFailed', portTaken: true })
    render(<ChooserApp />)
    expect(await screen.findByText(t.portTakenHint)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: t.newAddress })).toHaveAccessibleDescription(t.newAddressWarning)
  })

  it('names the current location in its accessible name and describes each choice by its hint', async () => {
    stubState({ current: 'local', view: 'choose' })
    render(<ChooserApp />)
    const local = await screen.findByRole('button', { name: t.local + ' ' + t.current })
    expect(local).toHaveAccessibleDescription(t.localHint)
    expect(screen.getByRole('button', { name: t.cloud })).toHaveAccessibleDescription(t.cloudHint)
  })

  it('moves focus to the heading when the view changes', async () => {
    stubState({ current: 'cloud', view: 'offline' })
    render(<ChooserApp />)
    expect(await screen.findByRole('heading', { name: t.offlineTitle })).toHaveFocus()
    await userEvent.click(screen.getByRole('button', { name: t.switchLocation }))
    expect(await screen.findByRole('heading', { name: t.title })).toHaveFocus()
  })

  it('posts through the WebView2 transport too, and does nothing without one', async () => {
    stubState({ current: '', view: 'choose' })
    const sent: string[] = []
    delete (window as unknown as { webkit?: unknown }).webkit
    render(<ChooserApp />)
    // Without a transport nothing is sent and the page does not wait for a reply.
    await userEvent.click(await screen.findByRole('button', { name: new RegExp(t.cloud) }))
    expect(screen.getByRole('button', { name: new RegExp(t.local) })).toBeEnabled()

    ;(window as unknown as { chrome: unknown }).chrome = { webview: { postMessage: (m: string) => sent.push(m) } }
    await userEvent.click(screen.getByRole('button', { name: new RegExp(t.local) }))
    expect(sent).toHaveLength(1)
    expect(JSON.parse(sent[0])).toMatchObject({ op: 'location.choose', location: 'local' })
  })

  it('uses the browser language, falling back to English', async () => {
    stubState({ current: '', view: 'choose' })
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['de-DE'])
    render(<ChooserApp />)
    expect(await screen.findByText(de.desktopChooser.title)).toBeInTheDocument()
    cleanup()
    vi.spyOn(navigator, 'languages', 'get').mockReturnValue(['xx-YY'])
    render(<ChooserApp />)
    expect(await screen.findByText(t.title)).toBeInTheDocument()
  })

  it('falls back to the choose view when state.json cannot be read', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('down') }))
    render(<ChooserApp />)
    await waitFor(() => expect(screen.getByText(t.title)).toBeInTheDocument())
    expect(screen.queryByRole('button', { name: t.cancel })).not.toBeInTheDocument()
  })
})
