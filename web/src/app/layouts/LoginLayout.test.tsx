import { render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { LoginLayout } from './LoginLayout'

function renderAt(path: string) {
  const router = createMemoryRouter(
    [
      {
        element: <LoginLayout />,
        children: [
          { path: '/login', element: <div>LOGIN FORM</div> },
          { path: '/register', element: <div>REGISTER FORM</div> },
        ],
      },
      { path: '/profiles', element: <div>PROFILE SCREEN</div> },
    ],
    { initialEntries: [path] },
  )
  render(<RouterProvider router={router} />)
  return router
}

beforeEach(() => {
  sessionStorage.clear()
  window.econumoConfig = { APP_MODE: 'desktop' }
})

afterEach(() => {
  window.econumoConfig = {}
})

it.each(['/login', '/register'])('sends %s to the profile screen in the desktop window', (path) => {
  sessionStorage.setItem('econumo.desktopKey', 'k')
  renderAt(path)
  expect(screen.getByText('PROFILE SCREEN')).toBeInTheDocument()
})

it('keeps the session-expired reason on the way', () => {
  sessionStorage.setItem('econumo.desktopKey', 'k')
  const router = renderAt('/login?reason=expired')
  expect(router.state.location.pathname).toBe('/profiles')
  expect(router.state.location.search).toBe('?reason=expired')
})

it('keeps the deletion reason on the way', () => {
  sessionStorage.setItem('econumo.desktopKey', 'k')
  const router = renderAt('/login?reason=deletion-scheduled')
  expect(router.state.location.pathname).toBe('/profiles')
  expect(router.state.location.search).toBe('?reason=deletion-scheduled')
})

it('keeps the sign-in page for a browser tab without the desktop key', () => {
  renderAt('/login')
  expect(screen.getByText('LOGIN FORM')).toBeInTheDocument()
})
