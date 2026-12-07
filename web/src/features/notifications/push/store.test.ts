import { backendHost, clearBackendHost, selfHosted } from '@/lib/config'
import { endpointHash, forgetPushState, isPushOffered, markPushOffered, readPushState, writePushState } from './store'

beforeEach(() => {
  localStorage.clear()
  window.econumoConfig = {}
})

test('round-trips a state and isolates users', () => {
  const s = { remembered: { deviceId: 'd1', endpointHash: 'h' }, pending: { opId: 'o', startedAt: 1 }, pendingRemoval: 'd0' }
  writePushState('u1', s)
  expect(readPushState('u1')).toEqual(s)
  expect(readPushState('u2')).toEqual({})
})

test('forget removes only that user', () => {
  writePushState('u1', { pendingRemoval: 'a' })
  writePushState('u2', { pendingRemoval: 'b' })
  forgetPushState('u1')
  expect(readPushState('u1')).toEqual({})
  expect(readPushState('u2')).toEqual({ pendingRemoval: 'b' })
})

test('the key does not follow the API host', () => {
  window.econumoConfig = { ALLOW_CUSTOM_API: true }
  writePushState('u1', { pendingRemoval: 'a' })
  selfHosted(true)
  backendHost('https://other.example')
  expect(readPushState('u1')).toEqual({ pendingRemoval: 'a' })
  clearBackendHost()
  expect(readPushState('u1')).toEqual({ pendingRemoval: 'a' })
  expect(localStorage.getItem('econumo.push.' + location.origin + '.u1')).not.toBeNull()
})

test('a corrupt value reads as empty', () => {
  localStorage.setItem('econumo.push.' + location.origin + '.u1', '{nope')
  expect(readPushState('u1')).toEqual({})
})

test('offered flag', () => {
  expect(isPushOffered()).toBe(false)
  markPushOffered()
  expect(isPushOffered()).toBe(true)
})

test('endpointHash is SHA-256 hex', async () => {
  expect(await endpointHash('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
})
