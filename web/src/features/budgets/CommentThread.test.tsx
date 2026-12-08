import { render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { setToken } from '@/lib/storage'
import { toast } from 'sonner'
import { coreHandlers } from '@/test/fixtures'
import type { BudgetCommentDto } from '@/api/dto/budget'
import { CommentMarker, CommentThread, formatCommentTime, type CommentThreadProps } from './CommentThread'

const ada = { id: 'u1', avatar: 'face:emerald', name: 'Ada' }
const bob = { id: 'u2', avatar: 'pets:sky', name: 'Bob' }

const commentByAda: BudgetCommentDto = {
  id: 'c1',
  elementId: 'e1',
  period: '2026-01-01',
  comment: 'First note',
  author: ada,
  createdAt: '2026-01-01 10:00:00',
  updatedAt: '2026-01-01 10:00:00',
}

const commentByBob: BudgetCommentDto = {
  id: 'c2',
  elementId: 'e1',
  period: '2026-01-01',
  comment: 'Second note',
  author: bob,
  createdAt: '2026-01-02 10:00:00',
  updatedAt: '2026-01-02 11:00:00',
}

function renderThread(overrides: Partial<CommentThreadProps> = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const props: CommentThreadProps = {
    budgetId: 'b1',
    elementId: 'e1',
    period: '2026-01-01',
    comments: [],
    currentUserId: 'u1',
    canModerate: false,
    readOnly: false,
    truncated: false,
    ...overrides,
  }
  const view = render(
    <QueryClientProvider client={queryClient}>
      <CommentThread {...props} />
    </QueryClientProvider>,
  )
  const rerenderWith = (next: Partial<CommentThreadProps>) => {
    const merged = { ...props, ...next }
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <CommentThread {...merged} />
      </QueryClientProvider>,
    )
  }
  return { props, rerender: rerenderWith }
}

beforeEach(() => {
  localStorage.clear()
  server.use(...coreHandlers())
  window.matchMedia = vi.fn().mockImplementation((q: string) => ({
    matches: false, media: q, addEventListener: vi.fn(), removeEventListener: vi.fn(),
  }))
})

it('renders every comment with its author name and local date, oldest first', () => {
  renderThread({ comments: [commentByBob, commentByAda] })
  expect(screen.getByRole('list', { name: '2 comments' })).toBeInTheDocument()
  const items = screen.getAllByRole('listitem')
  expect(items).toHaveLength(2)
  expect(within(items[0]).getByText('Ada')).toBeInTheDocument()
  expect(within(items[0]).getByText('First note')).toBeInTheDocument()
  expect(within(items[1]).getByText('Bob')).toBeInTheDocument()
  expect(within(items[1]).getByText('Second note')).toBeInTheDocument()
})

it('shows (edited) only when updatedAt !== createdAt', () => {
  renderThread({ comments: [commentByAda, commentByBob] })
  const items = screen.getAllByRole('listitem')
  expect(within(items[0]).queryByText('(edited)')).toBeNull()
  expect(within(items[1]).getByText('(edited)')).toBeInTheDocument()
})

it('own comment offers Edit and Delete; another author\'s offers neither when canModerate is false', () => {
  renderThread({ comments: [commentByAda, commentByBob], currentUserId: 'u1', canModerate: false })
  const items = screen.getAllByRole('listitem')
  expect(within(items[0]).getByRole('button', { name: 'Edit' })).toBeInTheDocument()
  expect(within(items[0]).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
  expect(within(items[1]).queryByRole('button', { name: 'Edit' })).toBeNull()
  expect(within(items[1]).queryByRole('button', { name: 'Delete' })).toBeNull()
})

// jsdom has no CSS: the classes are the honest check that the icons hide until the
// comment is hovered or focused, and only on devices that can hover at all
it('edit and delete are icon buttons revealed on hover or focus where a mouse exists', () => {
  renderThread({ comments: [commentByAda], currentUserId: 'u1', canModerate: false })
  const item = screen.getByRole('listitem')
  expect(item).toHaveClass('group/comment')
  const actions = within(item).getByRole('button', { name: 'Edit' }).parentElement!
  expect(actions).toHaveClass('[@media(hover:hover)]:opacity-0', 'group-hover/comment:opacity-100', 'group-has-[:focus-visible]/comment:opacity-100')
  expect(within(item).getByRole('button', { name: 'Delete' }).querySelector('svg')).not.toBeNull()
})

it('another author\'s comment offers Delete but not Edit when canModerate is true', () => {
  renderThread({ comments: [commentByAda, commentByBob], currentUserId: 'u1', canModerate: true })
  const items = screen.getAllByRole('listitem')
  expect(within(items[1]).queryByRole('button', { name: 'Edit' })).toBeNull()
  expect(within(items[1]).getByRole('button', { name: 'Delete' })).toBeInTheDocument()
})

it('the composer posts on click and on Cmd/Ctrl+Enter, and is disabled while blank', async () => {
  const bodies: Record<string, unknown>[] = []
  server.use(
    http.post('*/api/v1/budget/create-comment', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      return HttpResponse.json({
        success: true,
        message: '',
        data: { item: { ...commentByAda, id: `posted-${bodies.length}`, comment: (bodies.at(-1)!.comment as string) } },
      })
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  const post = screen.getByRole('button', { name: 'Post' })
  expect(post).toBeDisabled()

  await user.type(composer, 'Via click')
  expect(post).not.toBeDisabled()
  await user.click(post)
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(bodies[0].comment).toBe('Via click')
  expect(bodies[0].elementId).toBe('e1')
  expect(bodies[0].period).toBe('2026-01-01')

  await user.type(composer, 'Via keyboard')
  await user.keyboard('{Control>}{Enter}{/Control}')
  await waitFor(() => expect(bodies).toHaveLength(2))
  expect(bodies[1].comment).toBe('Via keyboard')
})

it('the counter shows n/500 and the post button disables past 500 characters', async () => {
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  const post = screen.getByRole('button', { name: 'Post' })

  await user.type(composer, 'hello')
  expect(screen.getByText('5/500')).toBeInTheDocument()
  expect(post).not.toBeDisabled()

  // '😀' is 2 UTF-16 code units but 1 rune: .length and [...value].length
  // disagree here, so this pair is what actually pins rune counting — a
  // regression to .length would still pass with an ASCII fixture.
  const emoji = '😀'
  await user.clear(composer)
  await user.paste(emoji.repeat(500))
  expect(screen.getByText('500/500')).toBeInTheDocument()
  expect(post).not.toBeDisabled()

  await user.clear(composer)
  await user.paste(emoji.repeat(501))
  expect(screen.getByText('501/500')).toBeInTheDocument()
  expect(post).toBeDisabled()
})

it('readOnly hides the composer and every menu, and shows the read-only hint', () => {
  renderThread({ comments: [commentByAda, commentByBob], currentUserId: 'u1', canModerate: true, readOnly: true })
  expect(screen.queryByPlaceholderText('Add a note')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Post' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()
  expect(screen.getByText('Comments here can be read but not changed.')).toBeInTheDocument()
})

it('shows the truncated notice only when the fetch behind comments hit the server cap', () => {
  renderThread({ comments: [commentByAda], truncated: true })
  expect(screen.getByText('Showing the latest 2000 comments.')).toBeInTheDocument()
})

it('shows no truncated notice when the fetch was not capped', () => {
  renderThread({ comments: [commentByAda], truncated: false })
  expect(screen.queryByText('Showing the latest 2000 comments.')).toBeNull()
})

it('a failed post leaves the typed comment in the composer instead of silently dropping it', async () => {
  let postCount = 0
  server.use(
    http.post('*/api/v1/budget/create-comment', () => {
      postCount += 1
      return HttpResponse.json({ success: false, message: 'Invalid data.', code: 400, errors: {} }, { status: 400 })
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')

  await user.type(composer, 'Do not lose this')
  await user.click(screen.getByRole('button', { name: 'Post' }))

  await waitFor(() => expect(postCount).toBe(1))
  // the failed create's optimistic row is rolled back, so the only surviving
  // trace of the note must be the still-populated composer, not an emptied one
  expect(screen.getByText('No comments yet.')).toBeInTheDocument()
  expect(composer).toHaveValue('Do not lose this')
})

it('a second post while the first is in flight sends nothing', async () => {
  const bodies: Record<string, unknown>[] = []
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/budget/create-comment', async ({ request }) => {
      bodies.push((await request.json()) as Record<string, unknown>)
      await new Promise<void>((resolve) => {
        release = resolve
      })
      return HttpResponse.json({ success: true, message: '', data: { item: { ...commentByAda, comment: 'Once' } } })
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  const post = screen.getByRole('button', { name: 'Post' })

  await user.type(composer, 'Once')
  await user.dblClick(post)
  await user.keyboard('{Control>}{Enter}{/Control}')
  await waitFor(() => expect(bodies).toHaveLength(1))
  expect(post).toBeDisabled()

  release()
  await waitFor(() => expect(composer).toHaveValue(''))
  expect(bodies).toHaveLength(1)
})

it('a post landing after the composer was edited keeps the newer text', async () => {
  let release: () => void = () => {}
  server.use(
    http.post('*/api/v1/budget/create-comment', async () => {
      await new Promise<void>((resolve) => {
        release = resolve
      })
      return HttpResponse.json({ success: true, message: '', data: { item: { ...commentByAda, comment: 'First' } } })
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  const post = screen.getByRole('button', { name: 'Post' })

  await user.type(composer, 'First')
  await user.click(post)
  await waitFor(() => expect(post).toBeDisabled())
  await user.clear(composer)
  await user.type(composer, 'Second')

  release()
  await waitFor(() => expect(post).not.toBeDisabled())
  expect(composer).toHaveValue('Second')
})

it('retrying a failed post of the same comment resends its key, with no body id', async () => {
  const posts: { key: string | null; body: Record<string, unknown> }[] = []
  server.use(
    http.post('*/api/v1/budget/create-comment', async ({ request }) => {
      posts.push({ key: request.headers.get('Idempotency-Key'), body: (await request.json()) as Record<string, unknown> })
      return HttpResponse.json({ success: false, message: 'Invalid data.', code: 400, errors: {} }, { status: 400 })
    }),
  )
  const user = userEvent.setup()
  const { rerender } = renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  const post = screen.getByRole('button', { name: 'Post' })

  await user.type(composer, 'Retry me')
  await user.click(post)
  await waitFor(() => expect(posts).toHaveLength(1))
  await waitFor(() => expect(post).not.toBeDisabled())
  await user.click(post)
  await waitFor(() => expect(posts).toHaveLength(2))
  expect(posts[0].key).toEqual(expect.any(String))
  expect(posts[1].key).toBe(posts[0].key)
  expect(posts.every((p) => !('id' in p.body))).toBe(true)

  // editing the draft makes it a different comment, with a fresh key
  await waitFor(() => expect(post).not.toBeDisabled())
  await user.type(composer, '!')
  await user.click(post)
  await waitFor(() => expect(posts).toHaveLength(3))
  expect(posts[2].key).not.toBe(posts[0].key)

  // the same text on another cell is another comment too
  rerender({ period: '2026-02-01' })
  await waitFor(() => expect(post).not.toBeDisabled())
  await user.click(post)
  await waitFor(() => expect(posts).toHaveLength(4))
  expect(posts[3].body.comment).toBe(posts[2].body.comment)
  expect(posts[3].key).not.toBe(posts[2].key)
})

it('a replay settles the composer like a save, with no error shown', async () => {
  const keys: (string | null)[] = []
  server.use(
    http.post('*/api/v1/budget/create-comment', ({ request }) => {
      keys.push(request.headers.get('Idempotency-Key'))
      return HttpResponse.json({ success: false, message: 'This request was already completed.', code: 409, errors: {} }, { status: 409 })
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  await user.type(composer, 'Landed already')
  await user.click(screen.getByRole('button', { name: 'Post' }))
  await waitFor(() => expect(composer).toHaveValue(''))
  expect(keys).toHaveLength(1)
  expect(screen.queryByText('This request was already completed.')).not.toBeInTheDocument()

  // the key went with the settled comment: the same text again is a new comment
  await user.type(composer, 'Landed already')
  await user.click(screen.getByRole('button', { name: 'Post' }))
  await waitFor(() => expect(keys).toHaveLength(2))
  expect(keys[1]).not.toBe(keys[0])
})

it('a retry after a lost answer is not sent once another account has signed in', async () => {
  setToken('eco_ses_a', 'u1')
  const keys: (string | null)[] = []
  server.use(
    http.post('*/api/v1/budget/create-comment', ({ request }) => {
      keys.push(request.headers.get('Idempotency-Key'))
      return HttpResponse.error()
    }),
  )
  const user = userEvent.setup()
  renderThread({ comments: [] })
  const composer = screen.getByPlaceholderText('Add a note')
  await user.type(composer, 'Lost answer')
  await user.click(screen.getByRole('button', { name: 'Post' }))
  await waitFor(() => expect(keys).toHaveLength(1))
  await waitFor(() => expect(screen.getByRole('button', { name: 'Post' })).toBeEnabled())
  setToken('eco_ses_b', 'u2')
  const toastError = vi.spyOn(toast, 'error')
  await user.click(screen.getByRole('button', { name: 'Post' }))
  expect(toastError).toHaveBeenCalledWith("Another account has signed in, so this form can't be saved here.")
  expect(keys).toHaveLength(1)
  toastError.mockRestore()
})

it('a comment still waiting for its create offers Edit and Delete only once it has its server id', () => {
  const waiting = { ...commentByAda, id: 'pending:k1', pending: true as const }
  renderThread({ comments: [waiting], currentUserId: 'u1', canModerate: true })
  const item = screen.getByRole('listitem')
  expect(within(item).getByRole('button', { name: 'Edit' })).toBeDisabled()
  expect(within(item).getByRole('button', { name: 'Delete' })).toBeDisabled()
})

it('drops an in-flight edit box and delete confirm when readOnly turns on mid-mount', async () => {
  const user = userEvent.setup()
  const { rerender } = renderThread({ comments: [commentByAda, commentByBob], currentUserId: 'u1', canModerate: true, readOnly: false })
  const items = screen.getAllByRole('listitem')

  await user.click(within(items[0]).getByRole('button', { name: 'Edit' }))
  expect(within(items[0]).getByRole('textbox', { name: 'Comment' })).toBeInTheDocument()

  await user.click(within(items[1]).getByRole('button', { name: 'Delete' }))
  expect(screen.getByText('Delete this comment?')).toBeInTheDocument()

  rerender({ readOnly: true })

  expect(within(items[0]).queryByRole('textbox', { name: 'Comment' })).toBeNull()
  expect(within(items[0]).queryByRole('button', { name: 'Save' })).toBeNull()
  expect(screen.queryByText('Delete this comment?')).toBeNull()
})

it('the marker reports the cell it sits in as the anchor', async () => {
  const user = userEvent.setup()
  const onOpen = vi.fn()
  render(
    <div data-comment-anchor="" data-testid="cell">
      <CommentMarker count={2} onOpen={onOpen} />
    </div>,
  )
  await user.click(screen.getByTestId('comment-marker'))
  expect(onOpen).toHaveBeenCalledWith(screen.getByTestId('cell'))
})

// until a mouse hovers the enclosing `group/line` (outset) or `group/cell` (Tailwind emits that variant
// until a mouse hovers the enclosing `group/cell` (Tailwind emits that variant
// under `@media (hover: hover)` only, so touch screens never reveal it)
it('with no comments, the marker is a hover-only "Add comment" corner that opens the thread', async () => {
  const user = userEvent.setup()
  const onOpen = vi.fn()
  render(
    <div data-comment-anchor="" data-testid="cell" className="group/cell">
      <CommentMarker count={0} placement="outset" onOpen={onOpen} />
    </div>,
  )
  expect(screen.queryByTestId('comment-marker')).toBeNull()
  const add = screen.getByTestId('comment-marker-add')
  expect(add).toHaveAccessibleName('Add comment')
  expect(add).toHaveClass('invisible', 'group-hover/line:visible', 'h-[10px]', 'w-[13px]', '-right-[11px]', '-top-[7px]')
  await user.click(add)
  expect(onOpen).toHaveBeenCalledWith(screen.getByTestId('cell'))
})

it('a marker with comments is always visible', () => {
  render(<CommentMarker count={2} onOpen={vi.fn()} />)
  expect(screen.getByTestId('comment-marker')).not.toHaveClass('invisible')
})

describe('formatCommentTime', () => {
  // the wire value is UTC; build the expectation from the same instant so the
  // test holds in any timezone the suite runs in
  const at = '2026-09-29 18:42:24'
  const instant = new Date(Date.UTC(2026, 8, 29, 18, 42, 24))
  const short = { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' } as const

  it('drops the seconds and the year within the current year', () => {
    const text = formatCommentTime(at, 'en', new Date(2026, 11, 31))
    expect(text).toBe(instant.toLocaleString('en', short))
    expect(text).not.toContain('2026')
  })

  it('names the year for an earlier year', () => {
    expect(formatCommentTime(at, 'en', new Date(2027, 5, 1))).toBe(
      instant.toLocaleString('en', { ...short, year: 'numeric' }),
    )
  })
})
