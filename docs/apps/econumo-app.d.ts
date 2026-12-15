export interface EconumoInit {
  issuer: string
  clientId: string
  userId: string
  path: string
  language: string
  theme: 'light' | 'dark'
  timezone: string
  /**
   * The permissions the user granted, as of when the frame started (read, write, import,
   * notifications); empty when the shell sent none. The shell restarts the frame after the
   * user changes them in the app's settings popup.
   */
  permissions: string[]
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
  /** The issuer the tokens were issued by; send them to no other origin. */
  issuer: string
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
   * Error('not_approved'), Error('timeout'), Error('pkce_unavailable') (no
   * crypto.subtle: the page is not a secure context) or init's error. Concurrent calls
   * share one promise; calling again later is safe.
   */
  authorize(opts?: { timeoutMs?: number }): Promise<EconumoAuthorization>
  route(path: string, opts?: { replace?: boolean }): void
  navigate(to: string): void
  launcher(text: string): void
  /**
   * Waits for init, stores the text with set-app-launcher using the app's own access
   * token (every device, on the shell's next list refresh) and, once it is stored, posts
   * the launcher message (this tab, at once). Rejects with Error('issuer_mismatch'), sending nothing, when the
   * tokens were issued by another instance than the one framing the app now, and with
   * Error('http_<status>'), posting nothing, when the server refuses the text.
   */
  setLauncherText(tokens: Pick<EconumoTokens, 'issuer' | 'access_token'>, text: string): Promise<void>
  on(type: 'route' | 'theme' | 'language', fn: (value: string) => void): () => void
}

export interface EconumoFrameOptions {
  window?: Window
  /**
   * The Econumo origins the app accepts an init from; any other issuer is ignored. 'any'
   * accepts every canonical issuer, for an app that serves many instances. Left out, every
   * canonical issuer is accepted and a console warning names this option.
   */
  trustedIssuers?: string[] | 'any'
  /** One more origin init is accepted from besides the issuer's own (a development shell, say). */
  shellOrigin?: string
  /** Used by setLauncherText; defaults to the global fetch. */
  fetch?: typeof fetch
}

export function connectEconumoFrame(opts?: EconumoFrameOptions): EconumoFrame
export function isCanonicalIssuer(issuer: string): boolean
export function exchangeCode(auth: EconumoAuthorization, opts?: { fetch?: typeof fetch; clientSecret?: string }): Promise<EconumoTokens>
/** Refreshes at tokens.issuer; the new tokens carry the same issuer. */
export function refreshTokens(
  tokens: Pick<EconumoTokens, 'issuer' | 'refresh_token'>,
  opts: { clientId: string; fetch?: typeof fetch; clientSecret?: string },
): Promise<EconumoTokens>
