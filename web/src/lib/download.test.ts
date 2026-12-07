import { afterEach, expect, it, vi } from 'vitest'
import { downloadBlob } from './download'

afterEach(() => {
  vi.restoreAllMocks()
  vi.useRealTimers()
})

it('downloads through an anchor', () => {
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  downloadBlob(new Blob(['x']), 'x.csv')
  expect(click).toHaveBeenCalled()
})

it('keeps the object URL alive for a minute after the click', () => {
  vi.useFakeTimers()
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test')
  const revoke = vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {})
  downloadBlob(new Blob(['x']), 'x.csv')
  expect(revoke).not.toHaveBeenCalled()
  vi.advanceTimersByTime(59_999)
  expect(revoke).not.toHaveBeenCalled()
  vi.advanceTimersByTime(1)
  expect(revoke).toHaveBeenCalledWith('blob:test')
})
