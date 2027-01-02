import { act, render, screen } from '@testing-library/react'
import { ResponsiveDialog, dialogActionsClass } from './ResponsiveDialog'

function mockMatchMedia(matches: boolean) {
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches,
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
}

it('renders title and children as a dialog on desktop', () => {
  mockMatchMedia(false)
  render(
    <ResponsiveDialog open onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(screen.getByRole('dialog')).toBeInTheDocument()
  expect(screen.getByText('My title')).toBeInTheDocument()
  expect(screen.getByText('body text')).toBeInTheDocument()
})

it('renders as a drawer on mobile', () => {
  mockMatchMedia(true)
  render(
    <ResponsiveDialog open onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(screen.getByText('body text')).toBeInTheDocument()
})

it('fullScreen on mobile renders a full-viewport fading page, not a bottom sheet', () => {
  mockMatchMedia(true)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(baseElement.querySelector('[data-slot="drawer-content"]')).toBeNull()
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('h-dvh')
  expect(content?.className).toContain('rounded-none')
  // edge-to-edge viewport: the header clears the status bar
  expect(content?.querySelector('[data-slot="dialog-header"]')?.className).toContain('safe-area-inset-top')
})

it('fullScreen="always" is a full-viewport page on desktop too', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen="always" onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('h-dvh')
  expect(content?.className).toContain('sm:max-w-none')
})

it('plain fullScreen stays a centred dialog on desktop', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(baseElement.querySelector('[data-slot="dialog-content"]')?.className).not.toContain('h-dvh')
})

it('scrollBody caps the desktop dialog at the viewport and scrolls only its body', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open scrollBody onOpenChange={() => {}} title="My title" footer={<button type="button">Save</button>}>
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')!
  expect(content.className).toContain('max-h-[calc(100dvh-2rem)]')
  const body = content.querySelector('[data-slot="dialog-body"]')!
  expect(body.className).toContain('overflow-y-auto')
  expect(body).toHaveTextContent('body text')
  expect(body).not.toContainElement(screen.getByRole('button', { name: 'Save' }))
})

it('without scrollBody a default dialog keeps its body unwrapped', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(baseElement.querySelector('[data-slot="dialog-body"]')).toBeNull()
})

it('bottom-reaching content clears the home indicator: body inset without a footer, footer inset with one', () => {
  mockMatchMedia(true)
  const { baseElement, rerender } = render(
    <ResponsiveDialog open onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const body = () => screen.getByText('body text').parentElement
  expect(body()?.className).toContain('safe-area-inset-bottom')
  rerender(
    <ResponsiveDialog open onOpenChange={() => {}} title="My title" footer={<button>ok</button>}>
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(body()?.className).not.toContain('safe-area-inset-bottom')
  expect(baseElement.textContent).toContain('ok')
  expect(screen.getByRole('button', { name: 'ok' }).parentElement?.className).toContain('safe-area-inset-bottom')
})

it('size="wide" widens the desktop dialog instead of the default narrow width', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open size="wide" onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('sm:max-w-2xl')
  expect(content?.className).not.toContain('sm:max-w-sm')
})

it('fullScreen on mobile fits the visible area above the on-screen keyboard', () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  try {
    const { baseElement } = render(
      <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="My title" footer={<button>ok</button>}>
        <p>body text</p>
      </ResponsiveDialog>,
    )
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    expect(content()?.style.height).toBe('')
    // never inherits Radix's pointer-events: none on <body>, or iOS's ^ / v keys
    // skip every field below the one focused as the page opens
    expect(content()?.style.pointerEvents).toBe('auto')
    act(() => {
      vv.height = 450
      vv.offsetTop = 120
      vv.dispatchEvent(new Event('resize'))
    })
    // iOS panned the layout viewport: the page follows it instead of sliding off the top
    expect(content()?.style.top).toBe('120px')
    expect(content()?.style.height).toBe('450px')
    // the keyboard hides the home indicator, so the footer drops its inset
    expect(screen.getByText('ok').parentElement?.className).not.toContain('safe-area-inset-bottom')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('a fullScreen page holds still while a sheet is open over it', () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 450, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  const page = (sheetOpen: boolean) => (
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
      <ResponsiveDialog open={sheetOpen} onOpenChange={() => {}} title="Sheet">
        <p>sheet</p>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
  try {
    const { baseElement, rerender } = render(page(false))
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    expect(content()?.style.height).toBe('450px')

    rerender(page(true))
    // the sheet's own keyboard does not resize the page; iOS's pan for it is
    // followed, so the same part of the page stays behind the sheet
    act(() => {
      vv.height = 400
      vv.offsetTop = 300
      vv.dispatchEvent(new Event('resize'))
    })
    expect(content()?.style.height).toBe('450px')
    expect(content()?.style.top).toBe('300px')

    // the keyboard hidden inside the sheet: the page is full height again
    // already, so closing the sheet later changes nothing
    act(() => {
      vv.height = 800
      vv.offsetTop = 0
      vv.dispatchEvent(new Event('resize'))
    })
    expect(content()?.style.height).toBe('')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('fullScreen on mobile scrolls the focused field back into view when the page shrinks for the keyboard', async () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  try {
    const { baseElement } = render(
      <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
        <textarea aria-label="Notes" />
      </ResponsiveDialog>,
    )
    const body = baseElement.querySelector<HTMLElement>('[data-slot="dialog-body"]')!
    const notes = screen.getByRole('textbox', { name: 'Notes' })
    notes.focus()
    // tapped on the full-height page it was in view; above the keyboard the form ends at 300
    body.getBoundingClientRect = () => ({ top: 100, bottom: 300 }) as DOMRect
    notes.getBoundingClientRect = () => ({ top: 400, bottom: 460 }) as DOMRect
    act(() => {
      vv.height = 450
      vv.dispatchEvent(new Event('resize'))
    })
    await act(() => new Promise((resolve) => setTimeout(resolve, 150)))
    // 460 - 300 plus the 8px gap
    expect(body.scrollTop).toBe(168)
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('a fullScreen page stays held after a sheet closes until its keyboard is down', () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  const page = (sheetOpen: boolean) => (
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
      <ResponsiveDialog open={sheetOpen} onOpenChange={() => {}} title="Sheet">
        <p>sheet</p>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
  const keyboard = (height: number, offsetTop = 0) =>
    act(() => {
      vv.height = height
      vv.offsetTop = offsetTop
      vv.dispatchEvent(new Event('resize'))
    })
  try {
    const { baseElement, rerender } = render(page(true))
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    keyboard(400, 300)
    rerender(page(false))
    // the closed sheet's keyboard is still going away, panned for its search
    keyboard(420, 200)
    expect(content()?.style.height).toBe('')
    keyboard(800)
    expect(content()?.style.height).toBe('')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('a held page keeps its size but follows the pan of a sheet\'s taller keyboard', () => {
  mockMatchMedia(true)
  // the amount's number keyboard: iOS panned 21px
  const vv = Object.assign(new EventTarget(), { height: 442, offsetTop: 21 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 812 })
  const page = (sheetOpen: boolean) => (
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
      <ResponsiveDialog open={sheetOpen} onOpenChange={() => {}} title="Sheet">
        <p>sheet</p>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
  try {
    const { baseElement, rerender } = render(page(false))
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    expect(content()?.style.top).toBe('21px')
    rerender(page(true))
    // the sheet's search raises the taller text keyboard: iOS pans to 365 (measured)
    act(() => {
      vv.height = 416
      vv.offsetTop = 365
      vv.dispatchEvent(new Event('resize'))
    })
    expect(content()?.style.height).toBe('442px')
    expect(content()?.style.top).toBe('365px')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('a sheet closed with its keyboard already down leaves the page free to fit the next keyboard', () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 450, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  const page = (sheetOpen: boolean) => (
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
      <ResponsiveDialog open={sheetOpen} onOpenChange={() => {}} title="Sheet">
        <p>sheet</p>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
  const keyboard = (height: number) =>
    act(() => {
      vv.height = height
      vv.dispatchEvent(new Event('resize'))
    })
  try {
    // fitted to a page field's keyboard, then a sheet opens and its keyboard is hidden
    const { baseElement, rerender } = render(page(false))
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    expect(content()?.style.height).toBe('450px')
    rerender(page(true))
    keyboard(800)
    rerender(page(false))
    // a page field raises a keyboard of another height: the page fits it, not the stale 450
    keyboard(380)
    expect(content()?.style.height).toBe('380px')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('focus a closing sheet hands back to a button keeps the page held; a text field releases it', () => {
  mockMatchMedia(true)
  const vv = Object.assign(new EventTarget(), { height: 800, offsetTop: 0 })
  const original = Object.getOwnPropertyDescriptor(window, 'visualViewport')
  Object.defineProperty(window, 'visualViewport', { configurable: true, value: vv })
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 })
  const page = (sheetOpen: boolean) => (
    <ResponsiveDialog open fullScreen onOpenChange={() => {}} title="Page">
      <button type="button">Currency</button>
      <textarea aria-label="Notes" />
      <ResponsiveDialog open={sheetOpen} onOpenChange={() => {}} title="Sheet">
        <p>sheet</p>
      </ResponsiveDialog>
    </ResponsiveDialog>
  )
  const keyboard = (height: number, offsetTop = 0) =>
    act(() => {
      vv.height = height
      vv.offsetTop = offsetTop
      vv.dispatchEvent(new Event('resize'))
    })
  try {
    const { baseElement, rerender } = render(page(true))
    const content = () => baseElement.querySelector<HTMLElement>('[data-slot="dialog-content"]')
    keyboard(400, 300)
    rerender(page(false))
    act(() => screen.getByRole('button', { name: 'Currency' }).focus())
    keyboard(420, 200)
    expect(content()?.style.height).toBe('')

    act(() => screen.getByRole('textbox', { name: 'Notes' }).focus())
    keyboard(430)
    expect(content()?.style.height).toBe('430px')
  } finally {
    if (original) {
      Object.defineProperty(window, 'visualViewport', original)
    } else {
      delete (window as { visualViewport?: unknown }).visualViewport
    }
  }
})

it('size="large" is a centred dialog covering most of a desktop screen, scrolling inside', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen size="large" onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('sm:max-w-[90vw]')
  expect(content?.className).toContain('h-[90vh]')
  expect(content?.className).not.toContain('h-dvh')
  expect(baseElement.querySelector('[data-slot="dialog-body"]')?.className).toContain('overflow-y-auto')
})

it('size="column" is a centred dialog as wide as a reading column, 90% of the height, scrolling inside', () => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen size="column" onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('sm:max-w-[min(90vw,52rem)]')
  expect(content?.className).toContain('h-[90vh]')
  expect(content?.className).not.toContain('max-w-[90vw]')
  expect(baseElement.querySelector('[data-slot="dialog-body"]')?.className).toContain('overflow-y-auto')
})

it.each(['large', 'column'] as const)('size="%s" clips its header to the dialog\'s rounded corners', (size) => {
  mockMatchMedia(false)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen size={size} onOpenChange={() => {}} title="My title" subheader={<div>tabs</div>}>
      <p>body text</p>
    </ResponsiveDialog>,
  )
  const content = baseElement.querySelector('[data-slot="dialog-content"]')
  expect(content?.className).toContain('rounded-xl')
  expect(content?.className).toContain('overflow-hidden')
  // the body still scrolls inside, so focus rings sit within it
  expect(baseElement.querySelector('[data-slot="dialog-body"]')?.className).toContain('overflow-y-auto')
})

it('size="large" with fullScreen stays a full page on a phone', () => {
  mockMatchMedia(true)
  const { baseElement } = render(
    <ResponsiveDialog open fullScreen size="large" onOpenChange={() => {}} title="My title">
      <p>body text</p>
    </ResponsiveDialog>,
  )
  expect(baseElement.querySelector('[data-slot="dialog-content"]')?.className).toContain('h-dvh')
})

it('the action row lets a long label wrap instead of fixing the button height', () => {
  const classes = dialogActionsClass.split(' ')
  expect(classes).toContain('[&_[data-slot=button]]:min-h-11')
  expect(classes).toContain('[&_[data-slot=button]]:h-auto')
  expect(classes).toContain('[&_[data-slot=button]]:whitespace-normal')
})
