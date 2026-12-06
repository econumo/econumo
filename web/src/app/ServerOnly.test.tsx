import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { ServerOnly } from './ServerOnly'

function renderAt(path: string) {
  const router = createMemoryRouter(
    [
      { path: '/', element: <div>HOME</div> },
      { element: <ServerOnly />, children: [{ path: '/settings/connections', element: <div>CONNECTIONS</div> }] },
    ],
    { initialEntries: [path] },
  )
  render(<RouterProvider router={router} />)
  return router
}

afterEach(() => {
  window.econumoConfig = {}
})

it('shows the page on a server', async () => {
  window.econumoConfig = {}
  renderAt('/settings/connections')
  expect(await screen.findByText('CONNECTIONS')).toBeInTheDocument()
})

it('sends the desktop app home instead', async () => {
  window.econumoConfig = { APP_MODE: 'desktop' }
  const router = renderAt('/settings/connections')
  expect(await screen.findByText('HOME')).toBeInTheDocument()
  expect(screen.queryByText('CONNECTIONS')).not.toBeInTheDocument()
  expect(router.state.location.pathname).toBe('/')
})
