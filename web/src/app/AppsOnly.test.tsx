import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { AppsOnly } from './AppsOnly'

function renderAt(path: string) {
  const router = createMemoryRouter(
    [
      { path: '/', element: <div>HOME</div> },
      {
        element: <AppsOnly />,
        children: [
          { path: '/apps/:appId', element: <div>APP</div> },
          { path: '/settings/apps', element: <div>APPS SETTINGS</div> },
          { path: '/settings/apps/activity', element: <div>ACTIVITY</div> },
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
  window.econumoConfig = { APPS: true }
  renderAt('/settings/apps')
  expect(await screen.findByText('APPS SETTINGS')).toBeInTheDocument()
})

it.each([
  ['/apps/0190d9f0-0000-7000-8000-000000000001', 'APP'],
  ['/settings/apps', 'APPS SETTINGS'],
  ['/settings/apps/activity', 'ACTIVITY'],
  ['/settings/apps/0190d9f0-0000-7000-8000-000000000001', 'APP SETTINGS'],
])('sends %s home while apps are off', async (path, page) => {
  window.econumoConfig = { APPS: false }
  const router = renderAt(path)
  expect(await screen.findByText('HOME')).toBeInTheDocument()
  expect(screen.queryByText(page)).not.toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/')
})
