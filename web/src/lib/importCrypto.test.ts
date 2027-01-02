import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { Aes256Gcm, CipherSuite, DhkemX25519HkdfSha256, HkdfSha256 } from '@hpke/core'
import { IDBFactory } from 'fake-indexeddb'
import { resetDbForTests } from './db'
import { delayOpen } from '@/test/idbDelay'
import {
  KDF_ITERATIONS, KeyLockedError, WrongPassphraseError,
  changePassphrase, createKey, createKeyPair, decryptCredential, encryptCredential, forgetKey, loadStoredKey, openConnection, prepareKey, unlockKey,
} from './importCrypto'

beforeEach(() => {
  // a fresh IndexedDB per test; the module opens the db lazily on every call
  globalThis.indexedDB = new IDBFactory()
  resetDbForTests()
})

it('createKey stores a non-extractable key and returns a wrapped key with the documented kdf', async () => {
  const wrapped = await createKey('correct horse')
  expect(wrapped.wrappedDataKey).toMatch(/^v1:[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$/)
  const kdf = JSON.parse(wrapped.kdf)
  expect(kdf.alg).toBe('PBKDF2-SHA256')
  expect(kdf.iterations).toBe(KDF_ITERATIONS)
  expect(atob(kdf.salt)).toHaveLength(16)
  const stored = await loadStoredKey()
  expect(stored?.key.extractable).toBe(false)
  expect(stored?.key.usages.sort()).toEqual(['decrypt', 'encrypt'])
  expect(stored?.tag).toBe(wrapped.wrappedDataKey)
})

it('prepareKey leaves the stored key alone until commit', async () => {
  const current = await createKey('pw')
  const prepared = await prepareKey('new')
  expect(prepared.wrapped.wrappedDataKey).not.toBe(current.wrappedDataKey)
  expect((await loadStoredKey())?.tag).toBe(current.wrappedDataKey)
  await prepared.commit()
  expect((await loadStoredKey())?.tag).toBe(prepared.wrapped.wrappedDataKey)
  await forgetKey()
  await unlockKey('new', prepared.wrapped)
  expect((await loadStoredKey())?.tag).toBe(prepared.wrapped.wrappedDataKey)
})

it('the stored key is tagged with the wrapped form it came from, so a superseded key is detectable', async () => {
  const wrapped = await createKey('pw')
  const rewrapped = await changePassphrase('pw', wrapped, 'new')
  expect(rewrapped.wrappedDataKey).not.toBe(wrapped.wrappedDataKey)
  expect((await loadStoredKey())?.tag).toBe(rewrapped.wrappedDataKey)
  await forgetKey()
  await unlockKey('pw', wrapped)
  expect((await loadStoredKey())?.tag).toBe(wrapped.wrappedDataKey)
})

it('round-trips a credential and uses a fresh iv per call', async () => {
  await createKey('pw')
  const a = await encryptCredential('https://u:p@bridge.example/simplefin')
  const b = await encryptCredential('https://u:p@bridge.example/simplefin')
  expect(a).not.toBe(b)
  expect(await decryptCredential(a)).toBe('https://u:p@bridge.example/simplefin')
  expect(await decryptCredential(b)).toBe('https://u:p@bridge.example/simplefin')
})

it('unlockKey restores the same data key on a new device; the wrong passphrase is rejected', async () => {
  const wrapped = await createKey('pw')
  const ct = await encryptCredential('secret')
  await forgetKey()
  expect(await loadStoredKey()).toBeNull()
  await expect(encryptCredential('x')).rejects.toBeInstanceOf(KeyLockedError)
  await expect(unlockKey('nope', wrapped)).rejects.toBeInstanceOf(WrongPassphraseError)
  await unlockKey('pw', wrapped)
  expect(await decryptCredential(ct)).toBe('secret')
})

it('changePassphrase re-wraps the SAME data key, so old ciphertexts still decrypt', async () => {
  const wrapped = await createKey('old')
  const ct = await encryptCredential('secret')
  const rewrapped = await changePassphrase('old', wrapped, 'new')
  expect(rewrapped.wrappedDataKey).not.toBe(wrapped.wrappedDataKey)
  await forgetKey()
  await expect(unlockKey('old', rewrapped)).rejects.toBeInstanceOf(WrongPassphraseError)
  await unlockKey('new', rewrapped)
  expect(await decryptCredential(ct)).toBe('secret')
})

it('rejects a malformed ciphertext without touching the key', async () => {
  await createKey('pw')
  await expect(decryptCredential('garbage')).rejects.toThrow(/ciphertext/)
  await expect(decryptCredential('v2:a:b')).rejects.toThrow(/ciphertext/)
})

it('rejects a tampered iv and tampered key parameters', async () => {
  const wrapped = await createKey('pw')
  const ct = await encryptCredential('secret')
  // the 12-byte iv is part of the frozen format; anything else is tampering
  await expect(decryptCredential(`v1:${btoa('shortiv')}:${ct.split(':')[2]}`)).rejects.toThrow(/ciphertext/)

  const tampered = (over: Record<string, unknown>) =>
    ({ ...wrapped, kdf: JSON.stringify({ ...JSON.parse(wrapped.kdf), ...over }) })
  for (const over of [{ alg: 'PBKDF2-SHA1' }, { iterations: 1000 }, { salt: btoa('short') }]) {
    const err: unknown = await unlockKey('pw', tampered(over)).then(() => null, (e: unknown) => e)
    expect(err).toBeInstanceOf(Error)
    expect(err).not.toBeInstanceOf(WrongPassphraseError)
  }
  await expect(unlockKey('pw', { ...wrapped, kdf: 'not json' })).rejects.toThrow(/key parameters/)
})

it('a forget the page left before IndexedDB finished is completed by the next read', async () => {
  localStorage.clear()
  const wrapped = await createKey('correct horse')
  // what a sign-out leaves when it navigates away before the delete lands
  localStorage.setItem('econumo.import-key-forget-pending', '1')
  expect(await loadStoredKey()).toBeNull()
  expect(localStorage.getItem('econumo.import-key-forget-pending')).toBeNull()
  expect(await loadStoredKey()).toBeNull()
  // unlocking again stores a key the next read returns
  localStorage.setItem('econumo.import-key-forget-pending', '1')
  await unlockKey('correct horse', wrapped)
  expect(await loadStoredKey()).not.toBeNull()
})

describe('forgetKey for a sign-out', () => {
  it('a stillRetired that turns false before the database opens keeps the key and leaves no forget pending', async () => {
    const wrapped = await createKey('pw')
    resetDbForTests()
    let retired = true
    const restore = delayOpen(30)
    try {
      const forget = forgetKey(() => retired)
      retired = false
      await forget
    } finally {
      restore()
    }
    expect((await loadStoredKey())?.tag).toBe(wrapped.wrappedDataKey)
  })

  it('a forget that skips for a new session does not bring back a marker that session cleared', async () => {
    localStorage.clear()
    const prepared = await prepareKey('pw')
    resetDbForTests()
    // an earlier forget the page left unfinished
    localStorage.setItem('econumo.import-key-forget-pending', '1')
    const restore = delayOpen(30)
    try {
      // the new session's key lands first and clears the marker; the old sign-out's forget then skips
      const store = prepared.commit()
      const forget = forgetKey(() => false)
      await Promise.all([store, forget])
    } finally {
      restore()
    }
    expect(localStorage.getItem('econumo.import-key-forget-pending')).toBeNull()
    expect((await loadStoredKey())?.tag).toBe(prepared.wrapped.wrappedDataKey)
  })

  it('forgets while still retired', async () => {
    await createKey('pw')
    await forgetKey(() => true)
    expect(await loadStoredKey()).toBeNull()
  })
})

describe('the key pair for bank connections', () => {
  const suite = new CipherSuite({ kem: new DhkemX25519HkdfSha256(), kdf: new HkdfSha256(), aead: new Aes256Gcm() })
  const bytes = (text: string) => new Uint8Array(Buffer.from(text, 'base64url'))

  // what the server does with the public half
  async function lock(publicKey: string, connectionId: string, connection: string) {
    const recipientPublicKey = await suite.kem.importKey('raw', bytes(publicKey).buffer, true)
    const { enc, ct } = await suite.seal({ recipientPublicKey, info: new TextEncoder().encode(`econumo bridge connection\n${connectionId}`) }, new TextEncoder().encode(connection))
    return `v1.${Buffer.concat([Buffer.from(enc), Buffer.from(ct)]).toString('base64url')}`
  }

  it('a new key has one, and every device with the passphrase opens what it locks', async () => {
    const key = await createKey('correct horse')
    expect(bytes(key.publicKey ?? '')).toHaveLength(32)
    expect(key.privateKeyCiphertext).toMatch(/^v1:[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$/)
    const own = { wrappedDataKey: key.wrappedDataKey, privateKeyCiphertext: key.privateKeyCiphertext ?? '' }
    const locked = await lock(key.publicKey ?? '', 's1.0', 'c1 – Сіті')
    expect(await openConnection(locked, 's1.0', own)).toBe('c1 – Сіті')
    await expect(openConnection(locked, 's1.1', own)).rejects.toThrow()
    await forgetKey()
    await expect(openConnection(locked, 's1.0', own)).rejects.toBeInstanceOf(KeyLockedError)
    await unlockKey('correct horse', key)
    expect(await openConnection(locked, 's1.0', own)).toBe('c1 – Сіті')
  })

  it('an older key gets one, but only the key this device holds', async () => {
    const { wrappedDataKey } = await createKey('pw')
    await expect(createKeyPair('another')).rejects.toBeInstanceOf(KeyLockedError)
    const pair = await createKeyPair(wrappedDataKey)
    const locked = await lock(pair.publicKey, 's1.0', 'c1')
    expect(await openConnection(locked, 's1.0', { wrappedDataKey, privateKeyCiphertext: pair.privateKeyCiphertext })).toBe('c1')
  })

  it('opens what the server locked', async () => {
    const vector = JSON.parse(readFileSync(resolve(process.cwd(), '../internal/imports/testdata/bridge_connection.json'), 'utf8')) as Record<string, string>
    const { wrappedDataKey } = await createKey('pw')
    const stored = await loadStoredKey()
    const iv = crypto.getRandomValues(new Uint8Array(12))
    const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, stored!.key, bytes(vector.private_key))
    const privateKeyCiphertext = `v1:${btoa(String.fromCharCode(...iv))}:${btoa(String.fromCharCode(...new Uint8Array(ct)))}`
    expect(await openConnection(vector.ciphertext, vector.connection_id, { wrappedDataKey, privateKeyCiphertext })).toBe(vector.connection)
  })
})
