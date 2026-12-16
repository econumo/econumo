import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useLayoutEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { onlineManager } from '@tanstack/react-query'
import i18n from '@/app/i18n'
import { ARM_DELAY_MS } from '@/features/authserver/useInteractionArmed'
import { AppApproval, approvalIdentity, type AppApprovalFacts, type AppApprovalProps } from './AppApproval'

const facts: AppApprovalFacts = {
  name: 'Notes',
  description: 'Keeps notes next to your money.',
  logo: '',
  icon: 'note',
  origin: 'https://notes.example.test',
  permissions: ['read'],
  isGlobal: true,
}

function props(over: Partial<AppApprovalProps> = {}): AppApprovalProps {
  return { facts, allowLabel: 'Allow', pending: false, onAllow: vi.fn(), onNotNow: vi.fn(), ...over }
}

function pointerMove(dx: number) {
  const e = new Event('pointermove')
  Object.assign(e, { movementX: dx, movementY: 0 })
  act(() => {
    window.dispatchEvent(e)
  })
}

// Layout effects run in the commit that shows the new facts, before any passive
// effect could disarm the button, so they see what that very render produced.
function CommitProbe({ label, commits }: { facts: AppApprovalFacts; label: string; commits: boolean[] }) {
  useTranslation()
  useLayoutEffect(() => {
    commits.push((screen.getByRole('button', { name: label }) as HTMLButtonElement).disabled)
  })
  return null
}

function allowButton() {
  return screen.getByRole('button', { name: 'Allow' })
}

beforeEach(() => {
  vi.spyOn(document, 'hasFocus').mockReturnValue(true)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  onlineManager.setOnline(true)
})

afterEach(async () => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  await act(() => i18n.changeLanguage('en'))
})

test('shows name, Official for a global app, description and the read permission words', () => {
  render(<AppApproval {...props()} />)
  expect(screen.getByText('Open an app in Econumo')).toBeInTheDocument()
  expect(screen.getByText('Notes')).toBeInTheDocument()
  expect(screen.getByText('Official')).toBeInTheDocument()
  expect(screen.getByText('Keeps notes next to your money.')).toBeInTheDocument()
  expect(screen.getByText('Read your data')).toBeInTheDocument()
  expect(screen.getByText(/It will see your accounts, transactions/)).toBeInTheDocument()
  expect(screen.queryByText(/Installed by its address/)).not.toBeInTheDocument()
  expect(screen.queryByText(/^From /)).not.toBeInTheDocument()
})

function renderEmbedded(over: Partial<AppApprovalProps>) {
  const footer = document.createElement('div')
  document.body.append(footer)
  render(<AppApproval {...props({ embedded: true, actionsTarget: footer, ...over })} />)
  return footer
}

test('embedded: no heading, logo, name or source, and Not now / Allow in the given footer', () => {
  const footer = renderEmbedded({ facts: { ...facts, permissions: ['read', 'notifications'] } })
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
  expect(screen.queryByText('Notes')).not.toBeInTheDocument()
  expect(screen.queryByText('Official')).not.toBeInTheDocument()
  expect(screen.queryByRole('img')).not.toBeInTheDocument()
  expect(screen.getByText('Keeps notes next to your money.')).toBeInTheDocument()
  expect(screen.getByText(/It will see your accounts, transactions/)).toBeInTheDocument()
  expect(screen.getByTestId('app-permission-notifications')).toBeInTheDocument()
  expect(within(footer).getAllByRole('button').map((b) => b.textContent)).toEqual(['Not now', 'Allow'])
  footer.remove()
})

test('embedded shows the changed notice and the unverified line', () => {
  const footer = renderEmbedded({ changed: true, facts: { ...facts, isGlobal: false, origin: 'https://notes.example.test' } })
  expect(screen.getByText(/This app changed since you looked at it/)).toBeInTheDocument()
  expect(screen.getByText(/Installed by its address/)).toBeInTheDocument()
  footer.remove()
})

test('shows "From <host>" and the unverified line for an app installed by address', () => {
  render(<AppApproval {...props({ facts: { ...facts, isGlobal: false, origin: 'https://notes.example.test:8443' } })} />)
  expect(screen.getByText('From notes.example.test:8443')).toBeInTheDocument()
  expect(screen.getByText("Installed by its address. Econumo doesn't check what this app does.")).toBeInTheDocument()
  expect(screen.queryByText('Official')).not.toBeInTheDocument()
})

function permissionRows() {
  return within(screen.getByRole('list', { name: 'Access' })).getAllByRole('listitem')
}

test('one row per permission, in the order read, write, import, notifications', () => {
  render(<AppApproval {...props({ facts: { ...facts, permissions: ['notifications', 'import', 'read', 'write'] } })} />)
  expect(permissionRows().map((row) => row.dataset.testid)).toEqual([
    'app-permission-read', 'app-permission-write', 'app-permission-import', 'app-permission-notifications', 'app-permission-notifications-dot',
  ])
  expect(screen.getByText('Add and change transactions')).toBeInTheDocument()
  expect(screen.getByText(/add, change and delete transactions and comment on budgets/)).toBeInTheDocument()
  expect(screen.getByText('Import data')).toBeInTheDocument()
  expect(screen.getByText(/import files and bank transactions/)).toBeInTheDocument()
  expect(screen.getByTestId('app-permission-notifications')).toHaveTextContent('Send you notifications')
  expect(screen.getByTestId('app-permission-notifications')).toHaveTextContent("Notifications from this app reach you the same way as Econumo's own.")
  expect(screen.getByTestId('app-permission-notifications-dot')).toHaveTextContent('Show a dot on the icon')
  expect(screen.getByTestId('app-permission-notifications-dot')).toHaveTextContent('The dot stays while the app has notifications waiting.')
})

test('an app that asks for users alone shows its people row, not the read row', () => {
  render(<AppApproval {...props({ facts: { ...facts, permissions: ['users'] } })} />)
  expect(permissionRows().map((row) => row.dataset.testid)).toEqual(['app-permission-users'])
  expect(screen.getByTestId('app-permission-users')).toHaveTextContent('See your profile and connected people')
  expect(screen.getByTestId('app-permission-users')).toHaveTextContent(/your name, email and settings, and the people you're connected with/)
  expect(within(screen.getByTestId('app-permission-users')).queryByRole('switch')).not.toBeInTheDocument()
})

test('notifications are two optional switches, Send and Dot, on by default; required rows have none', () => {
  render(<AppApproval {...props({ facts: { ...facts, permissions: ['read', 'notifications'] } })} />)
  const row = screen.getByTestId('app-permission-notifications')
  expect(row).toHaveTextContent('Optional')
  expect(within(row).getByRole('switch', { name: 'Send you notifications' })).toBeChecked()
  const dot = screen.getByTestId('app-permission-notifications-dot')
  expect(dot).toHaveTextContent('Optional')
  expect(within(dot).getByRole('switch', { name: 'Show a dot on the icon' })).toBeChecked()
  expect(within(screen.getByTestId('app-permission-read')).queryByRole('switch')).not.toBeInTheDocument()
})

test('an app that does not ask shows no notifications row', () => {
  render(<AppApproval {...props()} />)
  expect(screen.queryByTestId('app-permission-notifications')).not.toBeInTheDocument()
  expect(screen.queryByText(/send you notifications/i)).not.toBeInTheDocument()
})

test("no can't-change sentence under a read-only list", () => {
  render(<AppApproval {...props()} />)
  expect(screen.queryByText("It can't change anything.")).not.toBeInTheDocument()
})

test('Allow grants notifications with both switches by default, and none once both are switched off', async () => {
  const onAllow = vi.fn()
  const shown = { ...facts, permissions: ['read', 'notifications'] as AppApprovalFacts['permissions'] }
  render(<AppApproval {...props({ facts: shown, onAllow })} />)
  pointerMove(4)
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'notifications'], grant: ['notifications'], notify: { send: true, dot: true } })
  await userEvent.click(screen.getByRole('switch', { name: 'Send you notifications' }))
  await userEvent.click(screen.getByRole('switch', { name: 'Show a dot on the icon' }))
  expect(allowButton()).toBeEnabled()
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'notifications'], grant: [] })
  expect(onAllow.mock.lastCall![1]).not.toHaveProperty('notify')
})

test('Allow with only the dot switched off grants notifications and passes Send on, Dot off', async () => {
  const onAllow = vi.fn()
  const shown = { ...facts, permissions: ['read', 'notifications'] as AppApprovalFacts['permissions'] }
  render(<AppApproval {...props({ facts: shown, onAllow })} />)
  pointerMove(4)
  await userEvent.click(screen.getByRole('switch', { name: 'Show a dot on the icon' }))
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'notifications'], grant: ['notifications'], notify: { send: true, dot: false } })
})

test('Allow with only Send switched off still grants notifications, for the dot', async () => {
  const onAllow = vi.fn()
  const shown = { ...facts, permissions: ['read', 'notifications'] as AppApprovalFacts['permissions'] }
  render(<AppApproval {...props({ facts: shown, onAllow })} />)
  pointerMove(4)
  await userEvent.click(screen.getByRole('switch', { name: 'Send you notifications' }))
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'notifications'], grant: ['notifications'], notify: { send: false, dot: true } })
})

test('the ai permission is an optional row, on until switched off', async () => {
  const onAllow = vi.fn()
  const shown = { ...facts, permissions: ['read', 'ai'] as AppApprovalFacts['permissions'] }
  render(<AppApproval {...props({ facts: shown, onAllow })} />)
  expect(permissionRows().map((row) => row.dataset.testid)).toEqual(['app-permission-read', 'app-permission-ai'])
  const row = screen.getByTestId('app-permission-ai')
  expect(within(row).getByText('Use AI with your data')).toBeInTheDocument()
  expect(within(row).getByText('It will be able to send your data, including amounts and transaction descriptions, to the AI provider.')).toBeInTheDocument()
  const toggle = screen.getByRole('switch', { name: 'Use AI with your data' })
  expect(toggle).toBeChecked()
  pointerMove(4)
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'ai'], grant: ['ai'] })
  await userEvent.click(toggle)
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'ai'], grant: [] })
})

test('a name this build does not know is neither shown nor passed to onAllow', async () => {
  const onAllow = vi.fn()
  const shown = { ...facts, permissions: ['read', 'admin', 'notifications'] as AppApprovalFacts['permissions'] }
  render(<AppApproval {...props({ facts: shown, onAllow })} />)
  expect(permissionRows().map((row) => row.dataset.testid)).toEqual(['app-permission-read', 'app-permission-notifications', 'app-permission-notifications-dot'])
  pointerMove(4)
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenLastCalledWith(shown, { permissions: ['read', 'notifications'], grant: ['notifications'], notify: { send: true, dot: true } })
})

test('a changed manifest keeps a switched-off optional row off and a newly asked one on', async () => {
  const shown = { ...facts, permissions: ['read', 'notifications'] as AppApprovalFacts['permissions'] }
  const { rerender } = render(<AppApproval {...props({ facts: shown })} />)
  await userEvent.click(screen.getByRole('switch', { name: 'Send you notifications' }))
  expect(screen.getByRole('switch', { name: 'Send you notifications' })).not.toBeChecked()
  rerender(<AppApproval {...props({ facts: { ...shown, description: 'New text', permissions: ['read', 'write', 'notifications', 'ai'] } })} />)
  expect(screen.getByRole('switch', { name: 'Send you notifications' })).not.toBeChecked()
  expect(screen.getByRole('switch', { name: 'Use AI with your data' })).toBeChecked()
})

test('shows the changed, readonly and error lines when asked', () => {
  render(<AppApproval {...props({ changed: true, readonlyNote: true, error: 'Too many apps.' })} />)
  expect(screen.getByText(/This app changed since you looked at it/)).toBeInTheDocument()
  expect(screen.getByText(/Your account is read-only/)).toBeInTheDocument()
  expect(screen.getByText('Too many apps.')).toBeInTheDocument()
})

test('Allow is disabled until armed and passes exactly the rendered facts', async () => {
  const onAllow = vi.fn()
  render(<AppApproval {...props({ onAllow })} />)
  expect(allowButton()).toBeDisabled()
  pointerMove(4)
  expect(allowButton()).toBeEnabled()
  await userEvent.click(allowButton())
  expect(onAllow).toHaveBeenCalledTimes(1)
  expect(onAllow.mock.calls[0]).toEqual([facts, { permissions: ['read'], grant: [] }])
})

test('Allow stays disabled while pending, awaiting facts or offline', () => {
  const { rerender } = render(<AppApproval {...props({ pending: true })} />)
  pointerMove(4)
  expect(allowButton()).toBeDisabled()
  rerender(<AppApproval {...props({ awaitingFacts: true })} />)
  expect(allowButton()).toBeDisabled()
  act(() => onlineManager.setOnline(false))
  rerender(<AppApproval {...props()} />)
  expect(allowButton()).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Not now' })).toBeEnabled()
})

test.each<[string, Partial<AppApprovalFacts> | string]>([
  ['permissions', { permissions: ['read', 'write'] }],
  ['language', 'ru'],
  ['logo', { logo: 'data:image/png;base64,QUJD' }],
  ['official status', { isGlobal: false }],
  ['icon', { icon: 'event' }],
  ['origin host', { origin: 'https://other.test' }],
])('changing %s while armed disables Allow in the same render and re-arms after 500 ms', async (_what, change) => {
  const allowLabel = 'Go'
  const onAllow = vi.fn()
  const next = typeof change === 'string' ? facts : { ...facts, ...change }
  const commits: boolean[] = []
  const view = (f: AppApprovalFacts) => (
    <>
      <AppApproval {...props({ facts: f, allowLabel, onAllow })} />
      <CommitProbe facts={f} label={allowLabel} commits={commits} />
    </>
  )
  const { rerender } = render(view(facts))
  pointerMove(4)
  const go = () => screen.getByRole('button', { name: allowLabel })
  expect(go()).toBeEnabled()
  commits.length = 0

  vi.useFakeTimers()
  if (typeof change === 'string') {
    await act(() => i18n.changeLanguage(change))
  } else {
    rerender(view(next))
  }
  expect(go()).toBeDisabled()
  expect(commits.length).toBeGreaterThan(0)
  expect(commits.every((disabled) => disabled)).toBe(true)
  act(() => {
    vi.advanceTimersByTime(ARM_DELAY_MS - 1)
  })
  expect(go()).toBeDisabled()
  act(() => {
    vi.advanceTimersByTime(1)
  })
  expect(go()).toBeEnabled()
  act(() => {
    go().click()
  })
  expect(onAllow).toHaveBeenCalledWith(next, { permissions: next.permissions, grant: [] })
})

test('name/description pairs that collide under a | join get different identities', () => {
  const a = approvalIdentity({ ...facts, name: 'a|b', description: 'c' }, 'en')
  const b = approvalIdentity({ ...facts, name: 'a', description: 'b|c' }, 'en')
  expect(a).not.toBe(b)
})

test('the identity covers every fact on screen and the language', () => {
  const base = approvalIdentity(facts, 'en')
  for (const over of [
    { name: 'Other' }, { description: 'x' }, { logo: 'data:image/png;base64,QUJD' }, { icon: 'event' },
    { isGlobal: false }, { origin: 'https://notes.example.test:8443' }, { origin: 'http://notes.example.test' },
    { permissions: ['read', 'write'] as AppApprovalFacts['permissions'] }, { permissions: ['read', 'notifications'] as AppApprovalFacts['permissions'] },
  ]) {
    expect(approvalIdentity({ ...facts, ...over }, 'en'), JSON.stringify(over)).not.toBe(base)
  }
  expect(approvalIdentity(facts, 'ru')).not.toBe(base)
})

test('Not now calls onNotNow; nothing else approves', async () => {
  const onAllow = vi.fn()
  const onNotNow = vi.fn()
  render(<AppApproval {...props({ onAllow, onNotNow })} />)
  pointerMove(4)
  act(() => {
    window.postMessage({ econumo: 1, type: 'approve' }, '*')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
  })
  await userEvent.click(screen.getByRole('button', { name: 'Not now' }))
  expect(onNotNow).toHaveBeenCalledTimes(1)
  expect(onAllow).not.toHaveBeenCalled()
})
