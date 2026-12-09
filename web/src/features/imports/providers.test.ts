import { claimSetupToken } from '@/api/imports'
import { SIMPLEFIN_BRIDGE_URL } from './simplefinBridge'
import {
  analyticsProvider,
  bridgeDescriptor,
  bridgeId,
  descriptorFor,
  isBridgeProvider,
  isPullProvider,
  simplefinDescriptor,
} from './providers'

beforeEach(() => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: true }
})

it('tells pull providers from the push one', () => {
  expect(isPullProvider('simplefin')).toBe(true)
  expect(isPullProvider('bridge:x')).toBe(true)
  expect(isPullProvider('apple-wallet')).toBe(false)
  expect(isPullProvider(undefined)).toBe(false)
  expect(isBridgeProvider('bridge:x')).toBe(true)
  expect(isBridgeProvider('simplefin')).toBe(false)
  expect(isBridgeProvider(undefined)).toBe(false)
  expect(bridgeId('bridge:monobank')).toBe('monobank')
})

it('names a bridge "bridge" in analytics, never by its own name', () => {
  expect(analyticsProvider('bridge:monobank')).toBe('bridge')
  expect(analyticsProvider('simplefin')).toBe('simplefin')
  expect(analyticsProvider('apple-wallet')).toBe('apple-wallet')
})

it('builds a bridge descriptor on the bridge routes', () => {
  const d = bridgeDescriptor({ provider: 'bridge:monobank', name: 'Monobank' })
  expect(d.provider).toBe('bridge:monobank')
  expect(d.name).toBe('Monobank')
  expect(d.page).toBe('/settings/bridges/monobank')
  expect(d.history).toBe('/settings/bridges/monobank/history')
  expect(d.run('r1')).toBe('/settings/bridges/monobank/history/r1')
  expect(d).not.toHaveProperty('site')
})

it('keeps SimpleFIN on its own routes', () => {
  expect(simplefinDescriptor.provider).toBe('simplefin')
  expect(simplefinDescriptor.name).toBe('SimpleFIN')
  expect(simplefinDescriptor.page).toBe('/settings/simplefin')
  expect(simplefinDescriptor.history).toBe('/settings/simplefin/history')
  expect(simplefinDescriptor.run('r1')).toBe('/settings/simplefin/history/r1')
  expect(simplefinDescriptor.site).toBe(SIMPLEFIN_BRIDGE_URL)
})

it('finds a descriptor only for an available provider', () => {
  expect(descriptorFor('simplefin', [])).toBe(simplefinDescriptor)
  expect(descriptorFor('bridge:gone', [])).toBeNull()
  expect(descriptorFor('apple-wallet', [{ provider: 'bridge:monobank', name: 'Monobank' }])).toBeNull()
  expect(descriptorFor('bridge:monobank', [{ provider: 'bridge:monobank', name: 'Monobank' }])?.page).toBe('/settings/bridges/monobank')
})

it('has no SimpleFIN descriptor while SimpleFIN is off', () => {
  window.econumoConfig = { IMPORT_SIMPLEFIN: false }
  expect(descriptorFor('simplefin', [])).toBeNull()
})

it('keeps a bridge named SimpleFIN apart from SimpleFIN', () => {
  const d = descriptorFor('bridge:simplefin', [{ provider: 'bridge:simplefin', name: 'SimpleFIN' }])
  expect(d).not.toBe(simplefinDescriptor)
  expect(d?.provider).toBe('bridge:simplefin')
  expect(d?.page).toBe('/settings/bridges/simplefin')
  expect(d?.site).toBeUndefined()
})

// Never called: a bare call would send a real request when the file is evaluated.
function checkProviderType() {
  // @ts-expect-error apple-wallet is a push provider and has no setup token
  void claimSetupToken('t', 'apple-wallet')
}
void checkProviderType
