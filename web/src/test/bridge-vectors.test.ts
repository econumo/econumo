// Encrypted answers of docs/econumo-bridges.md, shared with internal/test/bridgevectors.
import { readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { Aes256Gcm, CipherSuite, DhkemX25519HkdfSha256, HkdfSha256 } from '@hpke/core'
import { describe, expect, test } from 'vitest'

interface VectorCase {
  name: string
  service: string
  connection_id: string
  session: string
  ask: string
  answers: string
  sealed_by_go: string
  sealed_by_web: string
}

interface Vectors {
  private_key: string
  answer_key: string
  cases: VectorCase[]
}

const PATH = resolve(process.cwd(), '../docs/econumo-bridges-vectors.json')
const ENC_LENGTH = 32

const vectors = JSON.parse(readFileSync(PATH, 'utf8')) as Vectors
const suite = new CipherSuite({ kem: new DhkemX25519HkdfSha256(), kdf: new HkdfSha256(), aead: new Aes256Gcm() })

const decode = (text: string) => new Uint8Array(Buffer.from(text, 'base64url'))

const info = (c: VectorCase) =>
  new TextEncoder().encode(['econumo-bridge answers', c.service, c.connection_id, c.session, c.ask].join('\n'))

function pad(text: string): Uint8Array<ArrayBuffer> {
  const bytes = new TextEncoder().encode(text)
  const out = new Uint8Array(Math.ceil(bytes.length / 256) * 256).fill(0x20)
  out.set(bytes)
  return out
}

async function seal(c: VectorCase): Promise<string> {
  const recipientPublicKey = await suite.kem.importKey('raw', decode(vectors.answer_key).buffer, true)
  const { enc, ct } = await suite.seal({ recipientPublicKey, info: info(c) }, pad(c.answers))
  return Buffer.concat([new Uint8Array(enc), new Uint8Array(ct)]).toString('base64url')
}

async function open(c: VectorCase, sealed: string): Promise<Uint8Array> {
  const recipientKey = await suite.kem.importKey('raw', decode(vectors.private_key).buffer, false)
  const raw = decode(sealed)
  const plain = await suite.open({ recipientKey, enc: raw.slice(0, ENC_LENGTH), info: info(c) }, raw.slice(ENC_LENGTH))
  return new Uint8Array(plain)
}

if (process.env.UPDATE_GOLDEN === '1') {
  for (const c of vectors.cases) {
    c.sealed_by_web = await seal(c)
  }
  writeFileSync(PATH, JSON.stringify(vectors, null, 2) + '\n')
}

describe.each(vectors.cases)('$name', (c) => {
  test.each(['sealed_by_go', 'sealed_by_web'] as const)('%s opens to the same text', async (by) => {
    const plain = await open(c, c[by])
    expect(plain).toEqual(pad(c.answers))
    expect(JSON.parse(new TextDecoder().decode(plain))).toEqual(JSON.parse(c.answers))
  })

  test.each(['service', 'connection_id', 'session', 'ask'] as const)('does not open with another %s', async (field) => {
    await expect(open({ ...c, [field]: c[field] + '1' }, c.sealed_by_go)).rejects.toThrow()
  })
})
