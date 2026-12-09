import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AppActivityOnly, AppsOnly } from './AppsOnly'

function renderAt(path: string) {
  const router = createMemoryRouter(
    [
      { path: '/', element: <div>HOME</div> },
      { element: <AppActivityOnly />, children: [{ path: '/settings/apps/activity', element: <div>ACTIVITY</div> }] },
      {
        element: <AppsOnly />,
        children: [
          { path: '/apps/:appId', element: <div>APP</div> },
          { path: '/settings/apps', element: <div>APPS SETTINGS</div> },
          { path: '/settings/apps/:appId', element: <div>APP SETTINGS</div> },
        ],
      },
    ],
    { initialEntries: [path] },
  )
  render(<RouterProvider router={router} />)
  return router
}

afterEach(() => {
  window.econumoConfig = {}
})

it('shows the apps pages while apps are on', async () => {
  window.econumoConfig = { APPS: true, MCP_URL: 'https://econumo.example.test/mcp' }
  renderAt('/settings/apps')
  expect(await screen.findByText('APPS SETTINGS')).toBeInTheDocument()
})

it.each([
  ['/apps/0190d9f0-0000-7000-8000-000000000001', 'APP'],
  ['/settings/apps', 'APPS SETTINGS'],
  ['/settings/apps/0190d9f0-0000-7000-8000-000000000001', 'APP SETTINGS'],
])('sends %s home while apps are off', async (path, page) => {
  window.econumoConfig = { APPS: false, MCP_URL: 'https://econumo.example.test/mcp' }
  const router = renderAt(path)
  expect(await screen.findByText('HOME')).toBeInTheDocument()
  expect(screen.queryByText(page)).not.toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/')
})

it('keeps the activity page while apps are off but the OAuth server is on', async () => {
  window.econumoConfig = { APPS: false, MCP_URL: 'https://econumo.example.test/mcp' }
  renderAt('/settings/apps/activity')
  expect(await screen.findByText('ACTIVITY')).toBeInTheDocument()
})

it('sends the activity page home while the OAuth server is off', async () => {
  window.econumoConfig = { APPS: false, MCP_URL: '' }
  const router = renderAt('/settings/apps/activity')
  expect(await screen.findByText('HOME')).toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/')
})
