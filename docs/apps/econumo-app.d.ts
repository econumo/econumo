export interface EconumoInit {
  issuer: string
  clientId: string
  userId: string
  surface: 'page' | 'settings'
  path: string
  language: string
  theme: 'light' | 'dark'
  timezone: string
}

export interface EconumoAuthorization {
  issuer: string
  clientId: string
  code: string
  verifier: string
  redirectUri: string
}

export interface EconumoTokens {
  access_token: string
  refresh_token: string
  expires_in: number
  token_type: string
  scope: string
}

export interface EconumoFrame {
  /**
   * Resolves on the first acceptable init from the shell. Rejects with
   * Error('not_in_econumo') at once outside a frame, and after 10 seconds without one.
   */
  init: Promise<EconumoInit>
  /**
   * Waits for init, then asks for a code; without one in timeoutMs (default 5000) it
   * asks once more with a new verifier, keeping the first attempt open, and resolves
   * with the verifier of whichever attempt is answered. Rejects with
   * Error('not_approved'), Error('timeout') or init's error. Concurrent calls share
   * one promise; calling again later is safe.
   */
  authorize(opts?: { timeoutMs?: number }): Promise<EconumoAuthorization>
  route(path: string, opts?: { replace?: boolean }): void
  navigate(to: string): void
  launcher(text: string): void
  on(type: 'route' | 'theme' | 'language', fn: (value: string) => void): () => void
}

export interface EconumoFrameOptions {
  window?: Window
  /** When set, an init naming any other issuer is ignored. */
  trustedIssuers?: string[]
  /** One more origin init is accepted from besides the issuer's own (a development shell, say). */
  shellOrigin?: string
}

export function connectEconumoFrame(opts?: EconumoFrameOptions): EconumoFrame
export function isCanonicalIssuer(issuer: string): boolean
export function exchangeCode(auth: EconumoAuthorization, opts?: { fetch?: typeof fetch; clientSecret?: string }): Promise<EconumoTokens>
export function refreshTokens(
  args: { issuer: string; clientId: string; refreshToken: string },
  opts?: { fetch?: typeof fetch; clientSecret?: string },
): Promise<EconumoTokens>
