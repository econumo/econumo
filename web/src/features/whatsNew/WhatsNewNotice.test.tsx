import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from '@/app/i18n'
import type { CurrentUserDto } from '@/api/dto/user'
import { WhatsNewNotice } from './WhatsNewNotice'

const mocks = vi.hoisted(() => ({
  user: undefined as Partial<CurrentUserDto> | undefined,
  version: 'v1.6.0',
  mutate: vi.fn(),
  trackEvent: vi.fn(),
}))

vi.mock('@/features/user/queries', async (importOriginal) => ({
  isOnboardingCompleted: (await importOriginal<typeof import('@/features/user/queries')>()).isOnboardingCompleted,
  useUserData: () => ({ data: mocks.user }),
  useUpdateLastSeenVersion: () => ({ mutate: mocks.mutate }),
}))
vi.mock('@/lib/config', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/config')>()),
  getVersion: () => mocks.version,
}))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: mocks.trackEvent,
}))

function seen(value: string | null, onboarding = 'completed') {
  mocks.user = {
    options: [
      { name: 'onboarding', value: onboarding },
      ...(value === null ? [] : [{ name: 'last_seen_version', value }]),
    ],
  } as Partial<CurrentUserDto>
}

beforeEach(() => {
  mocks.version = 'v1.6.0'
  mocks.mutate.mockReset()
  mocks.trackEvent.mockReset()
  seen('v1.5.0')
})

it('links to the release notes in a new window after an upgrade', () => {
  render(<WhatsNewNotice />)
  const link = screen.getByRole('link', { name: "What's new in v1.6" })
  expect(link).toHaveAttribute('href', 'https://econumo.com/releases/v1.6.0?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=whats-new')
  expect(link).toHaveAttribute('target', '_blank')
})

it('follows a language switch to the translated release notes', async () => {
  render(<WhatsNewNotice />)
  const tags = '?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=whats-new'
  const link = () => screen.getByRole('link')
  expect(link()).toHaveAttribute('href', `https://econumo.com/releases/v1.6.0${tags}`)
  try {
    await act(() => i18n.changeLanguage('de'))
    expect(link()).toHaveAttribute('href', `https://econumo.com/de/releases/v1.6.0${tags}`)
  } finally {
    await act(() => i18n.changeLanguage('en'))
  }
})

it.each([
  ['a new minor line', 'v1.6.4', 'v1.7.2', 'v1.7'],
  ['a new major line', 'v1.9.0', 'v2.0.3', 'v2.0'],
  ['a user with nothing stored', null, 'v1.7.2', 'v1.7'],
])('names %s without its patch and links its .0 notes', (_, stored, version, line) => {
  mocks.version = version
  seen(stored)
  render(<WhatsNewNotice />)
  const link = screen.getByRole('link')
  expect(link.textContent).toBe(`What's new in ${line}`)
  expect(link).toHaveAttribute('href', `https://econumo.com/releases/${line}.0?utm_source=econumo-selfhosted&utm_medium=app&utm_campaign=whats-new`)
})

it('stores the running version, not the notes version', async () => {
  const user = userEvent.setup()
  mocks.version = 'v1.7.2'
  render(<WhatsNewNotice />)
  await user.click(screen.getByRole('link'))
  expect(mocks.mutate).toHaveBeenCalledWith('v1.7.2')
  expect(mocks.trackEvent).toHaveBeenCalledWith('appWhatsNewOpen', { version: 'v1.7.2', notesVersion: 'v1.7.0' })
})

it('shows for a user who predates the stored version', () => {
  seen(null)
  render(<WhatsNewNotice />)
  expect(screen.getByRole('link')).toBeInTheDocument()
})

it.each([
  ['the version was already seen', 'v1.6.0', 'v1.6.0'],
  ['the upgrade is a patch of the seen line', 'v1.6.1', 'v1.6.0'],
  ['the upgrade is a later patch of the seen line', 'v1.6.5', 'v1.6.3'],
  ['the server was downgraded', 'v1.5.0', 'v1.6.0'],
  ['the build is not a release', 'dev', 'v1.5.0'],
])('renders nothing when %s', (_, version, stored) => {
  mocks.version = version
  seen(stored)
  const { container } = render(<WhatsNewNotice />)
  expect(container).toBeEmptyDOMElement()
})

it('waits until onboarding is completed', () => {
  seen('v1.5.0', 'started')
  const { container } = render(<WhatsNewNotice />)
  expect(container).toBeEmptyDOMElement()
})

it('renders nothing before the user loads', () => {
  mocks.user = undefined
  const { container } = render(<WhatsNewNotice />)
  expect(container).toBeEmptyDOMElement()
})

it('opening the notes marks the version seen and tracks the open', async () => {
  const user = userEvent.setup()
  render(<WhatsNewNotice />)
  await user.click(screen.getByRole('link'))
  expect(mocks.mutate).toHaveBeenCalledWith('v1.6.0')
  expect(mocks.trackEvent).toHaveBeenCalledWith('appWhatsNewOpen', { version: 'v1.6.0', notesVersion: 'v1.6.0' })
  expect(screen.queryByRole('link')).not.toBeInTheDocument()
})

it('dismissing marks the version seen and tracks the dismissal', async () => {
  const user = userEvent.setup()
  render(<WhatsNewNotice />)
  await user.click(screen.getByRole('button', { name: /dismiss/i }))
  expect(mocks.mutate).toHaveBeenCalledWith('v1.6.0')
  expect(mocks.trackEvent).toHaveBeenCalledWith('appWhatsNewDismiss', { version: 'v1.6.0', notesVersion: 'v1.6.0' })
  expect(screen.queryByRole('link')).not.toBeInTheDocument()
})
