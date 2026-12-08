import { act, renderHook } from '@testing-library/react'
import { useTrackedForm } from './useTrackedForm'

interface State {
  amount: string
  derived: string
  labelIds: string[]
}

const setup = () => {
  const onEdit = vi.fn()
  const { result } = renderHook(() => useTrackedForm<State>(() => ({ amount: '1', derived: '1', labelIds: [] }), onEdit))
  return { result, onEdit }
}

it('an edit reports only the named fields that changed', () => {
  const { result, onEdit } = setup()
  act(() => result.current.edit({ amount: '2', derived: '4' }, ['amount']))
  expect(onEdit.mock.calls).toEqual([['amount']])
  expect(result.current.form).toEqual({ amount: '2', derived: '4', labelIds: [] })

  act(() => result.current.edit({ amount: '2' }, ['amount']))
  expect(onEdit).toHaveBeenCalledTimes(1)
})

it('a patch reports nothing', () => {
  const { result, onEdit } = setup()
  act(() => result.current.patch({ amount: '9' }))
  expect(onEdit).not.toHaveBeenCalled()
  expect(result.current.form.amount).toBe('9')
})

it('current reads an update before the re-render, and an updater sees it', () => {
  const { result, onEdit } = setup()
  act(() => {
    result.current.patch({ labelIds: ['a'] })
    expect(result.current.current().labelIds).toEqual(['a'])
    result.current.edit((prev) => ({ labelIds: [...prev.labelIds, 'b'] }), ['labelIds'])
  })
  expect(result.current.form.labelIds).toEqual(['a', 'b'])
  expect(onEdit.mock.calls).toEqual([['labelIds']])
})
