// Credential encryption for pull-import sources (SimpleFIN access URLs).
//
// Credentials are encrypted at rest under a passphrase the server never
// learns: the server stores only ciphertext and a passphrase-wrapped data
// key, and the unwrapped data key is kept non-extractable in IndexedDB, so a
// script on the page can use it but not read its bytes. The server still
// sees the plaintext access URL for the duration of a sync request (it does
// the bank fetch).
//
// Formats are frozen: another client must be able to unlock what this one
// wrote.
//   kdf:            {"alg":"PBKDF2-SHA256","salt":<b64 16B>,"iterations":600000}
//   wrappedDataKey: v1:<b64 iv 12B>:<b64 AES-GCM(raw 32B data key)>
//   credential:     v1:<b64 iv 12B>:<b64 AES-GCM(utf8 plaintext)>
//   privateKey:     v1:<b64 iv 12B>:<b64 AES-GCM(raw 32B X25519 private key)>
//   connection:     v1.<b64url HPKE(X25519, HKDF-SHA256, AES-256-GCM): enc, ciphertext>
//
// The key pair is for the connections of docs/econumo-bridges.md: the server
// locks one with the public half, and only a device with the data key opens it.

import { STORE_IMPORT_KEYS, dbRequest, dbTransaction } from '@/lib/db'

export interface WrappedKey {
  wrappedDataKey: string
  kdf: string
}

export interface KeyPair {
  /** base64url */
  publicKey: string
  privateKeyCiphertext: string
}

export const KDF_ITERATIONS = 600_000
// for a new passphrase; one chosen earlier may be shorter
export const MIN_PASSPHRASE_LENGTH = 12
// Floors for the kdf the SERVER hands back: it is untrusted input here, and a
// tampered row must fail loudly instead of deriving a weak key.
const MIN_KDF_ITERATIONS = 100_000
const SALT_BYTES = 16
const IV_BYTES = 12
const KDF_ALG = 'PBKDF2-SHA256'
const RECORD = 'dataKey'
const VERSION_TAG = 'v1'

export class WrongPassphraseError extends Error {
  constructor() {
    super('Wrong passphrase')
    this.name = 'WrongPassphraseError'
  }
}

export class KeyLockedError extends Error {
  constructor() {
    super('Credential key is locked')
    this.name = 'KeyLockedError'
  }
}

interface KdfParams {
  alg: string
  salt: string
  iterations: number
}

const b64 = (bytes: ArrayBuffer | Uint8Array): string => btoa(String.fromCharCode(...new Uint8Array(bytes)))
const unb64 = (s: string): Uint8Array => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))

function encode(iv: Uint8Array, ct: ArrayBuffer): string {
  return `${VERSION_TAG}:${b64(iv)}:${b64(ct)}`
}

function decode(value: string, what: string): { iv: Uint8Array; ct: Uint8Array } {
  const parts = value.split(':')
  if (parts.length !== 3 || parts[0] !== VERSION_TAG) {
    throw new Error(`Malformed ${what}`)
  }
  let iv: Uint8Array
  let ct: Uint8Array
  try {
    iv = unb64(parts[1])
    ct = unb64(parts[2])
  } catch {
    throw new Error(`Malformed ${what}`)
  }
  if (iv.length !== IV_BYTES) {
    throw new Error(`Malformed ${what}`)
  }
  return { iv, ct }
}

function kdfParams(raw: string): KdfParams {
  let params: KdfParams
  try {
    params = JSON.parse(raw) as KdfParams
  } catch {
    throw new Error('Malformed key parameters')
  }
  if (params?.alg !== KDF_ALG) {
    throw new Error(`Unsupported kdf ${params?.alg}`)
  }
  let salt: Uint8Array
  try {
    salt = unb64(params.salt)
  } catch {
    throw new Error('Malformed key salt')
  }
  if (salt.length !== SALT_BYTES) {
    throw new Error('Malformed key salt')
  }
  if (!Number.isInteger(params.iterations) || params.iterations < MIN_KDF_ITERATIONS) {
    throw new Error('Key iterations below the minimum')
  }
  return params
}

async function wrappingKey(passphrase: string, params: KdfParams): Promise<CryptoKey> {
  if (params.alg !== KDF_ALG) {
    throw new Error(`Unsupported kdf ${params.alg}`)
  }
  const material = await crypto.subtle.importKey('raw', new TextEncoder().encode(passphrase), 'PBKDF2', false, ['deriveKey'])
  return crypto.subtle.deriveKey(
    { name: 'PBKDF2', hash: 'SHA-256', salt: unb64(params.salt) as BufferSource, iterations: params.iterations },
    material,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  )
}

// The unwrapped key plus the wrapped form it was unlocked from. The tag is
// how a device notices its key was superseded elsewhere: a passphrase reset
// mints a new data key, and this device's stale copy would otherwise report
// itself as unlocked and fail on the first decrypt.
export interface StoredKey {
  key: CryptoKey
  tag: string
}

// Set synchronously before the delete: a sign-out or sign-in navigates away
// right after asking, and a slow IndexedDB may not have deleted the key by
// then, so the next read finishes the job instead of handing the key out.
const FORGET_PENDING = 'econumo.import-key-forget-pending'

function forgetPending(): boolean {
  try {
    return localStorage.getItem(FORGET_PENDING) === '1'
  } catch {
    return false
  }
}

function setForgetPending(pending: boolean): void {
  try {
    if (pending) {
      localStorage.setItem(FORGET_PENDING, '1')
    } else {
      localStorage.removeItem(FORGET_PENDING)
    }
  } catch {
    // no localStorage: the delete itself is all there is
  }
}

export async function loadStoredKey(): Promise<StoredKey | null> {
  if (forgetPending()) {
    await forgetKey()
    return null
  }
  const value = await dbRequest<StoredKey | CryptoKey | undefined>(STORE_IMPORT_KEYS, 'readonly', (s) => s.get(RECORD))
  // a plain-http page has no CryptoKey global; such a page shows no SimpleFIN form
  if (typeof CryptoKey !== 'undefined' && value instanceof CryptoKey) {
    return { key: value, tag: '' }  // untagged record from before tags existed: forces one re-unlock
  }
  return (value as StoredKey | undefined) ?? null
}

async function storeKey(key: CryptoKey, tag: string): Promise<void> {
  const record: StoredKey = { key, tag }
  // a forget that starts while this put runs keeps its own marker
  const pendingBefore = forgetPending()
  await dbRequest(STORE_IMPORT_KEYS, 'readwrite', (s) => s.put(record, RECORD))
  // only once the put has replaced whatever an unfinished forget left behind
  if (pendingBefore) {
    setForgetPending(false)
  }
}

// `stillRetired`: a sign-out's forget, which leaves the key (and the marker as it
// found it) to a session stored before the database opened.
export async function forgetKey(stillRetired: () => boolean = () => true): Promise<void> {
  const pendingBefore = forgetPending()
  setForgetPending(true)
  let skipped = false
  await dbTransaction([STORE_IMPORT_KEYS], 'readwrite', (t) => {
    if (stillRetired()) {
      t.objectStore(STORE_IMPORT_KEYS).delete(RECORD)
    } else {
      skipped = true
    }
  })
  // Skipped, a marker found set stays as it is now: a key stored meanwhile may have cleared it.
  if (!skipped || !pendingBefore) {
    setForgetPending(false)
  }
}

async function wrap(rawDataKey: ArrayBuffer, passphrase: string, params: KdfParams): Promise<WrappedKey> {
  const wk = await wrappingKey(passphrase, params)
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: iv as BufferSource }, wk, rawDataKey)
  return { wrappedDataKey: encode(iv, ct), kdf: JSON.stringify(params) }
}

async function unwrapRaw(passphrase: string, wrapped: WrappedKey): Promise<ArrayBuffer> {
  const params = kdfParams(wrapped.kdf)
  const wk = await wrappingKey(passphrase, params)
  const { iv, ct } = decode(wrapped.wrappedDataKey, 'wrapped key')
  try {
    return await crypto.subtle.decrypt({ name: 'AES-GCM', iv: iv as BufferSource }, wk, ct as BufferSource)
  } catch {
    // AES-GCM authentication failure is the only way a wrong passphrase shows up
    throw new WrongPassphraseError()
  }
}

function importDataKey(raw: ArrayBuffer): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', raw, { name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt'])
}

function freshParams(): KdfParams {
  return { alg: KDF_ALG, salt: b64(crypto.getRandomValues(new Uint8Array(16))), iterations: KDF_ITERATIONS }
}

async function hpke() {
  const { Aes256Gcm, CipherSuite, DhkemX25519HkdfSha256, HkdfSha256 } = await import('@hpke/core')
  return new CipherSuite({ kem: new DhkemX25519HkdfSha256(), kdf: new HkdfSha256(), aead: new Aes256Gcm() })
}

const b64url = (bytes: ArrayBuffer): string => b64(bytes).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
const unb64url = (s: string): Uint8Array => unb64(s.replace(/-/g, '+').replace(/_/g, '/'))

async function newKeyPair(dataKey: CryptoKey): Promise<KeyPair> {
  const { kem } = await hpke()
  const pair = await kem.generateKeyPair()
  const iv = crypto.getRandomValues(new Uint8Array(IV_BYTES))
  const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: iv as BufferSource }, dataKey, await kem.serializePrivateKey(pair.privateKey))
  return { publicKey: b64url(await kem.serializePublicKey(pair.publicKey)), privateKeyCiphertext: encode(iv, ct) }
}

/** A pair for a key made before there were pairs. */
export async function createKeyPair(wrappedDataKey: string): Promise<KeyPair> {
  return newKeyPair(await requireKey(wrappedDataKey))
}

/** Opens a stored bank connection; only this one's id fits its ciphertext. */
export async function openConnection(ciphertext: string, connectionId: string, key: { wrappedDataKey: string; privateKeyCiphertext: string }): Promise<string> {
  const dataKey = await requireKey(key.wrappedDataKey)
  const { iv, ct } = decode(key.privateKeyCiphertext, 'private key')
  const raw = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: iv as BufferSource }, dataKey, ct as BufferSource)
  if (!ciphertext.startsWith(`${VERSION_TAG}.`)) {
    throw new Error('Malformed connection')
  }
  const sealed = unb64url(ciphertext.slice(VERSION_TAG.length + 1))
  const suite = await hpke()
  const { encSize } = suite.kem
  const plain = await suite.open(
    { recipientKey: await suite.kem.importKey('raw', raw, false), enc: sealed.slice(0, encSize).buffer as ArrayBuffer, info: new TextEncoder().encode(`econumo bridge connection\n${connectionId}`) },
    sealed.slice(encSize).buffer as ArrayBuffer,
  )
  return new TextDecoder().decode(plain)
}

// The device keeps its current key until commit, so a key the server never acknowledged is
// never the one this device encrypts with.
export async function prepareKey(passphrase: string): Promise<{ wrapped: WrappedKey & Partial<KeyPair>; commit: () => Promise<void> }> {
  const raw = crypto.getRandomValues(new Uint8Array(32)).buffer
  const key = await importDataKey(raw)
  // a browser without X25519 can still lock a SimpleFIN access URL
  const pair = await newKeyPair(key).catch(() => undefined)
  const wrapped = { ...(await wrap(raw, passphrase, freshParams())), ...pair }
  return { wrapped, commit: () => storeKey(key, wrapped.wrappedDataKey) }
}

export async function createKey(passphrase: string): Promise<WrappedKey & Partial<KeyPair>> {
  const prepared = await prepareKey(passphrase)
  await prepared.commit()
  return prepared.wrapped
}

export async function unlockKey(passphrase: string, wrapped: WrappedKey): Promise<void> {
  const raw = await unwrapRaw(passphrase, wrapped)
  await storeKey(await importDataKey(raw), wrapped.wrappedDataKey)
}

// The data key itself never changes (existing ciphertexts stay valid); only
// the passphrase that wraps it does. Requires the old passphrase because the
// stored key is non-extractable — the raw bytes only exist unwrapped here.
export async function changePassphrase(oldPassphrase: string, wrapped: WrappedKey, newPassphrase: string): Promise<WrappedKey> {
  const raw = await unwrapRaw(oldPassphrase, wrapped)
  const rewrapped = await wrap(raw, newPassphrase, freshParams())
  await storeKey(await importDataKey(raw), rewrapped.wrappedDataKey)
  return rewrapped
}

/** `tag`: the wrapped form the key must be of */
async function requireKey(tag?: string): Promise<CryptoKey> {
  const stored = await loadStoredKey()
  if (!stored || (tag !== undefined && stored.tag !== tag)) {
    throw new KeyLockedError()
  }
  return stored.key
}

export async function encryptCredential(plaintext: string): Promise<string> {
  const key = await requireKey()
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const ct = await crypto.subtle.encrypt({ name: 'AES-GCM', iv: iv as BufferSource }, key, new TextEncoder().encode(plaintext))
  return encode(iv, ct)
}

export async function decryptCredential(ciphertext: string): Promise<string> {
  const { iv, ct } = decode(ciphertext, 'ciphertext')
  const key = await requireKey()
  const pt = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: iv as BufferSource }, key, ct as BufferSource)
  return new TextDecoder().decode(pt)
}
