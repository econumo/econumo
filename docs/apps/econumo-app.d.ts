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
  /** Resolves on the first valid init from the shell; never rejects. */
  init: Promise<EconumoInit>
  /**
   * Waits for init, then makes up to two attempts, each with its own verifier and
   * timeoutMs (default 5000) to get a code. Rejects with Error('not_approved') or
   * Error('timeout'). Concurrent calls share one promise; calling again later is safe.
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
  /** The shell's origin when it differs from the issuer; by default init is accepted only from the issuer's origin. */
  shellOrigin?: string
}

export function connectEconumoFrame(opts?: EconumoFrameOptions): EconumoFrame
export function isCanonicalIssuer(issuer: string): boolean
export function exchangeCode(auth: EconumoAuthorization, opts?: { fetch?: typeof fetch; clientSecret?: string }): Promise<EconumoTokens>
export function refreshTokens(
  args: { issuer: string; clientId: string; refreshToken: string },
  opts?: { fetch?: typeof fetch; clientSecret?: string },
): Promise<EconumoTokens>
