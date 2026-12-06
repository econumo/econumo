import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { createPersonalToken } from '@/api/user'
import { METRICS, trackEvent } from '@/lib/metrics'
import { DesktopAiConnect } from './DesktopAiConnect'

vi.mock('@/api/user', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/user')>()),
  createPersonalToken: vi.fn(),
}))
vi.mock('@/lib/metrics', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/metrics')>()),
  trackEvent: vi.fn(),
}))

function renderIt() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <DesktopAiConnect />
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.mocked(createPersonalToken).mockReset().mockResolvedValue({ id: '1', name: 'AI app', token: 'eco_pat_x', createdAt: '', expiresAt: null })
  vi.mocked(trackEvent).mockClear()
  onlineManager.setOnline(true)
  window.econumoConfig = {
    APP_MODE: 'desktop',
    DESKTOP_MCP_URL: 'http://127.0.0.1:47000/mcp',
    DESKTOP_EXECUTABLE: '/Applications/Econumo.app/Contents/MacOS/Econumo',
  }
})

async function create() {
  renderIt()
  await userEvent.click(screen.getByRole('button', { name: /create a token/i }))
  await screen.findByTestId('desktop-ai-config')
}

it('creates a full-scope token and shows the Claude Desktop config', async () => {
  await create()
  expect(createPersonalToken).toHaveBeenCalledWith('AI app', null, 'full')
  const text = screen.getByTestId('desktop-ai-config').textContent
  expect(text).toContain('"command": "/Applications/Econumo.app/Contents/MacOS/Econumo"')
  expect(text).toContain('"args": ["mcp"]')
  expect(text).toContain('"ECONUMO_TOKEN": "eco_pat_x"')
})

it('shows the Claude Code command with the local URL', async () => {
  await create()
  expect(screen.getByTestId('desktop-ai-command').textContent).toBe(
    'claude mcp add --transport http econumo http://127.0.0.1:47000/mcp --header "Authorization: Bearer eco_pat_x"',
  )
})

it('fires appDesktopAiTokenCreate', async () => {
  await create()
  expect(trackEvent).toHaveBeenCalledWith(METRICS.DESKTOP_AI_TOKEN_CREATE)
})

it('disables token creation offline', () => {
  onlineManager.setOnline(false)
  renderIt()
  expect(screen.getByRole('button', { name: /create a token/i })).toBeDisabled()
})

it('hides token creation once a token is shown', async () => {
  await create()
  expect(screen.queryByRole('button', { name: /create a token/i })).toBeNull()
  expect(createPersonalToken).toHaveBeenCalledTimes(1)
})

it('leaves out the Claude Desktop config when the executable is unknown', async () => {
  window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_MCP_URL: 'http://127.0.0.1:47000/mcp', DESKTOP_EXECUTABLE: '' }
  renderIt()
  await userEvent.click(screen.getByRole('button', { name: /create a token/i }))
  await screen.findByTestId('desktop-ai-command')
  expect(screen.queryByTestId('desktop-ai-config')).toBeNull()
  expect(screen.queryByText(/Edit Config/)).toBeNull()
  expect(screen.queryByText(/Claude Desktop: add this/)).toBeNull()
  expect(screen.getByTestId('desktop-ai-url').textContent).toBe('http://127.0.0.1:47000/mcp')
  expect(screen.getByTestId('desktop-ai-header').textContent).toBe('Authorization: Bearer eco_pat_x')
})
