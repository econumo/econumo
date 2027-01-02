// Encrypted answers of docs/econumo-bridges.md: only the bridge can read them.
const PAD_TO = 256

export interface AnswerContext {
  service: string
  connectionId: string
  session: string
  ask: string
}

export function toBase64Url(bytes: Uint8Array): string {
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function fromBase64Url(text: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(text.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0))
}

/** The spaces hide how long a password is. */
export function paddedAnswers(json: string): Uint8Array<ArrayBuffer> {
  const bytes = new TextEncoder().encode(json)
  const out = new Uint8Array(Math.ceil(bytes.length / PAD_TO) * PAD_TO).fill(0x20)
  out.set(bytes)
  return out
}

export function answerInfo(c: AnswerContext): Uint8Array<ArrayBuffer> {
  return new TextEncoder().encode(['econumo-bridge answers', c.service, c.connectionId, c.session, c.ask].join('\n'))
}

export async function sealAnswers(key: string, context: AnswerContext, answers: Record<string, string>): Promise<string> {
  const { Aes256Gcm, CipherSuite, DhkemX25519HkdfSha256, HkdfSha256 } = await import('@hpke/core')
  const suite = new CipherSuite({ kem: new DhkemX25519HkdfSha256(), kdf: new HkdfSha256(), aead: new Aes256Gcm() })
  const recipientPublicKey = await suite.kem.importKey('raw', fromBase64Url(key).buffer, true)
  const { enc, ct } = await suite.seal({ recipientPublicKey, info: answerInfo(context) }, paddedAnswers(JSON.stringify(answers)))
  const out = new Uint8Array(enc.byteLength + ct.byteLength)
  out.set(new Uint8Array(enc))
  out.set(new Uint8Array(ct), enc.byteLength)
  return toBase64Url(out)
}
