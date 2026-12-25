import { setToken } from '@/lib/storage'
import { sessionMarks, type SessionMark } from './sessionMarks'

const mark = (over: Partial<SessionMark> = {}): SessionMark => ({ id: 'x1', provider: 'ebridge:hub:northwind', connectionId: 's1.0', key: 'connect', at: Date.now(), ...over })

beforeEach(() => {
  localStorage.clear()
  setToken('t', 'u1')
})

it('keeps a session for five minutes', () => {
  const kept = mark({ at: Date.now() - 4 * 60_000 })
  sessionMarks.put('s1', kept)
  expect(sessionMarks.get('s1')).toEqual(kept)
  sessionMarks.put('s1', mark({ at: Date.now() - 6 * 60_000 }))
  expect(sessionMarks.get('s1')).toBeNull()
  // written under a clock set forward
  sessionMarks.put('s1', mark({ at: Date.now() + 60_000 }))
  expect(sessionMarks.get('s1')).toBeNull()
})

it('another user never joins it', () => {
  sessionMarks.put('s1', mark())
  setToken('t2', 'u2')
  expect(sessionMarks.get('s1')).toBeNull()
  expect(sessionMarks.unfinished('ebridge:hub:northwind', [])).toBeNull()
})

it('finds the interrupted first sign-in at a service, never a source that has its own page', () => {
  sessionMarks.put('s1', mark())
  sessionMarks.put('s2', mark())
  expect(sessionMarks.unfinished('ebridge:hub:northwind', ['s1'])).toBe('s2')
  expect(sessionMarks.unfinished('ebridge:hub:northwind', ['s1', 's2'])).toBeNull()
  expect(sessionMarks.unfinished('ebridge:hub:lakeside', [])).toBeNull()
  sessionMarks.remove('s2')
  expect(sessionMarks.unfinished('ebridge:hub:northwind', ['s1'])).toBeNull()
})
