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
  access: 'read',
  notifications: false,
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

test('shows name, Official for a global app, description and the read access words', () => {
  render(<AppApproval {...props()} />)
  expect(screen.getByText('Open an app in Econumo')).toBeInTheDocument()
  expect(screen.getByText('Notes')).toBeInTheDocument()
  expect(screen.getByText('Official')).toBeInTheDocument()
  expect(screen.getByText('Keeps notes next to your money.')).toBeInTheDocument()
  expect(screen.getByText(/read your accounts, transactions/)).toBeInTheDocument()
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
  const footer = renderEmbedded({ facts: { ...facts, notifications: true } })
  expect(screen.queryByText('Open an app in Econumo')).not.toBeInTheDocument()
  expect(screen.queryByText('Notes')).not.toBeInTheDocument()
  expect(screen.queryByText('Official')).not.toBeInTheDocument()
  expect(screen.queryByRole('img')).not.toBeInTheDocument()
  expect(screen.getByText('Keeps notes next to your money.')).toBeInTheDocument()
  expect(screen.getByText(/read your accounts, transactions/)).toBeInTheDocument()
  expect(screen.getByTestId('app-approval-notifications')).toBeInTheDocument()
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

test('shows the write access words for write', () => {
  render(<AppApproval {...props({ facts: { ...facts, access: 'write' } })} />)
  expect(screen.getByText(/add, change and delete transactions, comment on budgets and import files/)).toBeInTheDocument()
  expect(screen.queryByText(/read your accounts/)).not.toBeInTheDocument()
})

test('an app that asks for notifications shows the notifications row in the Access list', () => {
  render(<AppApproval {...props({ facts: { ...facts, notifications: true } })} />)
  expect(screen.getByRole('list', { name: 'Access' })).toContainElement(screen.getByTestId('app-approval-notifications'))
  expect(screen.getByTestId('app-approval-notifications')).toHaveTextContent('Send you notifications')
})

test('an app that does not ask shows no notifications sentence', () => {
  render(<AppApproval {...props()} />)
  expect(screen.queryByTestId('app-approval-notifications')).not.toBeInTheDocument()
  expect(screen.queryByText(/send you notifications/i)).not.toBeInTheDocument()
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
  expect(onAllow.mock.calls[0][0]).toEqual(facts)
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
  ['access', { access: 'write' }],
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
  expect(onAllow).toHaveBeenCalledWith(next)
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
    { access: 'write' as const }, { notifications: true },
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
