import { waitFor } from '@testing-library/react'
import { QueryClient } from '@tanstack/react-query'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/msw'
import { fixtureUser } from '@/test/fixtures'
import { queryKeys } from '@/app/queryKeys'
import { handoffPending, markOnboardingStepDone, onboardingProgress, storedStepState, withStepState, writeStepState } from './onboardingProgress'

const userWith = (onboarding: string | null) => ({
  ...fixtureUser,
  options: onboarding === null
    ? fixtureUser.options.filter((o) => o.name !== 'onboarding')
    : fixtureUser.options.map((o) => (o.name === 'onboarding' ? { ...o, value: onboarding } : o)),
})

// what registration stores: onboarding=started
const registeredUser = () => userWith('started')

it('reads a plain key as done and a ! key as skipped', () => {
  expect(storedStepState('import,!plan', 'import')).toBe('done')
  expect(storedStepState('import,!plan', 'plan')).toBe('skipped')
  expect(storedStepState('import,!plan', 'accounts')).toBe('open')
  expect(storedStepState(null, 'accounts')).toBe('open')
})

it('withStepState replaces an earlier answer for the same key', () => {
  expect(withStepState('', 'plan', 'done')).toBe('plan')
  expect(withStepState('!plan,import', 'plan', 'done')).toBe('import,plan')
  expect(withStepState(null, 'import', 'skipped')).toBe('!import')
})

it('markOnboardingStepDone sends nothing once onboarding is complete or the step is answered', async () => {
  const posts: unknown[] = []
  server.use(http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
    posts.push(await request.json())
    return HttpResponse.json({ success: true, message: '', data: { user: userWith('plan') } })
  }))
  const queryClient = new QueryClient()
  queryClient.setQueryData(queryKeys.user, userWith('completed'))
  markOnboardingStepDone(queryClient, 'plan')
  queryClient.setQueryData(queryKeys.user, userWith(null))
  markOnboardingStepDone(queryClient, 'plan')
  queryClient.setQueryData(queryKeys.user, userWith('!plan'))
  markOnboardingStepDone(queryClient, 'plan')
  queryClient.setQueryData(queryKeys.user, registeredUser())
  markOnboardingStepDone(queryClient, 'plan')
  markOnboardingStepDone(queryClient, 'plan')
  await waitFor(() => expect(posts).toEqual([{ value: 'plan' }]))
})

it('onboardingProgress reads "started" as nothing answered and is null once complete', () => {
  expect(onboardingProgress(registeredUser() as never)).toBe('')
  expect(onboardingProgress(userWith('completed') as never)).toBeNull()
  expect(onboardingProgress(userWith(null) as never)).toBeNull()
  expect(onboardingProgress(userWith('plan') as never)).toBe('plan')
  expect(onboardingProgress(undefined)).toBeNull()
})

it('a registered user answering a step writes the step list into the onboarding option', async () => {
  const posts: unknown[] = []
  server.use(
    http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      const body = (await request.json()) as { value: string }
      posts.push(body)
      return HttpResponse.json({ success: true, message: '', data: { user: userWith(body.value) } })
    }),
    http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: userWith('!import') } })),
  )
  const queryClient = new QueryClient()
  queryClient.setQueryData(queryKeys.user, registeredUser())
  await writeStepState(queryClient, 'import', 'skipped')
  expect(posts).toEqual([{ value: '!import' }])
  expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('!import')
})

it('withStepState keeps the notifications entry in every form', () => {
  expect(withStepState('~notifications,categories', 'plan', 'done')).toBe('~notifications,categories,plan')
  expect(withStepState('!notifications,plan', 'plan', 'skipped')).toBe('!notifications,!plan')
  expect(withStepState('notifications', 'accounts', 'done')).toBe('notifications,accounts')
})

it('handoffPending reads only the ~notifications marker', () => {
  expect(handoffPending('~notifications,categories')).toBe(true)
  expect(handoffPending('categories,~notifications')).toBe(true)
  expect(handoffPending('notifications')).toBe(false)
  expect(handoffPending('!notifications')).toBe(false)
  expect(handoffPending('')).toBe(false)
  expect(handoffPending(null)).toBe(false)
  expect(storedStepState('~notifications', 'notifications')).toBe('open')
  expect(storedStepState('!notifications', 'notifications')).toBe('skipped')
  expect(storedStepState('notifications', 'notifications')).toBe('done')
})

describe('an update-onboarding body never carries the notifications entry', () => {
  it.each(['~notifications,categories', '!notifications,categories', 'notifications,categories'])('%s', async (stored) => {
    const posts: { value: string }[] = []
    let release!: () => void
    const held = new Promise<void>((r) => (release = r))
    server.use(
      http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
        const body = (await request.json()) as { value: string }
        posts.push(body)
        await held
        return HttpResponse.json({ success: true, message: '', data: { user: userWith(`${stored},plan`) } })
      }),
      http.get('*/api/v1/user/get-user-data', () => HttpResponse.json({ success: true, message: '', data: { user: userWith(`${stored},plan`) } })),
    )
    const queryClient = new QueryClient()
    queryClient.setQueryData(queryKeys.user, userWith(stored))
    const write = writeStepState(queryClient, 'plan', 'done')
    await waitFor(() => expect(posts).toHaveLength(1))
    expect(posts[0].value).toBe('categories,plan')
    // the cached value keeps the entry while the write is in flight, so the marker never flickers away
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe(`${stored},plan`)
    release()
    await write
  })

  it('writes nothing for the notifications step itself', async () => {
    const posts: unknown[] = []
    server.use(http.post('*/api/v1/user/update-onboarding', async ({ request }) => {
      posts.push(await request.json())
      return HttpResponse.json({ success: true, message: '', data: { user: userWith('notifications') } })
    }))
    const queryClient = new QueryClient()
    queryClient.setQueryData(queryKeys.user, registeredUser())
    await writeStepState(queryClient, 'notifications' as never, 'done')
    markOnboardingStepDone(queryClient, 'notifications' as never)
    await new Promise((r) => setTimeout(r, 20))
    expect(posts).toEqual([])
    expect(onboardingProgress(queryClient.getQueryData(queryKeys.user))).toBe('')
  })
})
