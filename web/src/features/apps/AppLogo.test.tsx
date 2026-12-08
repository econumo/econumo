import { fireEvent, render } from '@testing-library/react'
import { AppLogo } from './AppLogo'

const PNG = 'data:image/png;base64,QUJD'

test('renders a safe data URL logo as an img with empty alt', () => {
  const { container } = render(<AppLogo app={{ logo: PNG, icon: 'note' }} className="size-12" />)
  const img = container.querySelector('img')
  expect(img).not.toBeNull()
  expect(img).toHaveAttribute('src', PNG)
  expect(img).toHaveAttribute('alt', '')
  expect(img).toHaveAttribute('draggable', 'false')
  expect(container.textContent).not.toContain('note')
})

test('falls back to the catalogue icon for an unsafe logo or a broken image', () => {
  const unsafe = render(<AppLogo app={{ logo: 'https://app.test/l.png', icon: 'note' }} />)
  expect(unsafe.container.querySelector('img')).toBeNull()
  expect(unsafe.container).toHaveTextContent('note')
  unsafe.unmount()

  const html = render(<AppLogo app={{ logo: 'data:text/html;base64,PGI+', icon: '' }} />)
  expect(html.container.querySelector('img')).toBeNull()
  expect(html.container).toHaveTextContent('apps')
  html.unmount()

  const broken = render(<AppLogo app={{ logo: PNG, icon: 'note' }} />)
  fireEvent.error(broken.container.querySelector('img')!)
  expect(broken.container.querySelector('img')).toBeNull()
  expect(broken.container).toHaveTextContent('note')

  broken.rerender(<AppLogo app={{ logo: 'data:image/png;base64,REVG', icon: 'note' }} />)
  expect(broken.container.querySelector('img')).toHaveAttribute('src', 'data:image/png;base64,REVG')
})

test('has a bounded default size when the caller passes no class', () => {
  const { container } = render(<AppLogo app={{ logo: PNG, icon: 'note' }} />)
  expect(container.firstElementChild).toHaveClass('size-8')
  const sized = render(<AppLogo app={{ logo: PNG, icon: 'note' }} className="size-12" />)
  expect(sized.container.firstElementChild).toHaveClass('size-12')
  expect(sized.container.firstElementChild).not.toHaveClass('size-8')
})
