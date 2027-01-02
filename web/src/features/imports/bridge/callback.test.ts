import { listenForCallback, offerCallback, returnsTo } from './callback'

const STATE = 'Zk3aaaaaaaaaaaaaaaaaaaaaaa'
const LINK = `https://login.lakeside.example/authorize?client_id=1&state=${STATE}`
const back = (state = STATE) => `https://econumo.example.com/import/bridge-callback?code=demo&state=${state}`

describe('returnsTo', () => {
  it.each([
    ['the same state', back(), true],
    ['the same state after a #', `https://econumo.example.com/import/bridge-callback#code=demo&state=${STATE}`, true],
    ['spaces around a pasted address', `  ${back()}\n`, true],
    ['another state', back('other'), false],
    ['no state', 'https://econumo.example.com/import/bridge-callback?code=demo', false],
    ['not an address', 'demo', false],
    ["the bank's own sign-in address", LINK, false],
  ])('%s', (_name, address, want) => {
    expect(returnsTo(LINK, address)).toBe(want)
  })

  it('takes nothing for a link without a state', () => {
    expect(returnsTo('https://login.lakeside.example/', 'https://econumo.example.com/import/bridge-callback?code=demo')).toBe(false)
  })
})

it('an open sign-in takes its own address, once, and the page learns it', async () => {
  const taken = vi.fn()
  const stop = listenForCallback(LINK, taken)
  onTestFinished(stop)
  await expect(offerCallback(back(), 1000)).resolves.toBe(true)
  expect(taken.mock.calls).toEqual([[back()]])
  await expect(offerCallback(back(), 100)).resolves.toBe(false)
  expect(taken).toHaveBeenCalledTimes(1)
})

it('an address of another sign-in is not taken', async () => {
  const taken = vi.fn()
  onTestFinished(listenForCallback(LINK, taken))
  await expect(offerCallback(back('other'), 100)).resolves.toBe(false)
  expect(taken).not.toHaveBeenCalled()
})

it('without an open sign-in nobody takes it', async () => {
  await expect(offerCallback(back(), 100)).resolves.toBe(false)
})
