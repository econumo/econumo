export interface EconumoInit {
  issuer: string
  clientId: string
  userId: string
  path: string
  language: string
  theme: 'light' | 'dark'
  timezone: string
  /**
   * The permissions the user granted, as of when the frame started (read, users, write, import,
   * notifications, ai); empty when the shell sent none. The shell restarts the frame after the
   * user changes them in the app's settings popup.
   */
  permissions: string[]
  /**
   * Whether askAI (ask) and makeAIDecision (decisions) are expected to work: ai granted, the
   * server configured for that kind of call and the user's AI on, as of when the frame
   * started. A hint only: a later change of the user's AI or of the server does not restart
   * the frame, so the call's answer decides. Both false when the shell sent none.
   */
  ai: { ask: boolean; decisions: boolean }
  /** False while the shell cannot reach the server; true when an older shell sent none. */
  online: boolean
  /**
   * What the app last saved with save(): its string and when it was saved (RFC 3339 UTC), or
   * null when nothing is usable. Absent when the shell is older and takes no save.
   */
  saved?: { data: string; savedAt: string } | null
}

/** A reply schema for askAI; json must fit the structured-output subset (docs/apps.md, AI). */
export interface EconumoAISchema {
  name: string
  json: Record<string, unknown>
}

export interface EconumoAIQuestion {
  type: 'yesno' | 'choice'
  instructions: string
  /** yesno: exactly the keys true and false; choice: 2 to 50 option keys. */
  criteria: Record<string, string>
}

/**
 * One answer: yesno carries value (0 to 1) and confidence; choice carries the chosen option
 * key, confidence and, when the model gave them, probabilities; none (no usable answer)
 * carries nothing else.
 */
export type EconumoAIAnswer =
  | { type: 'yesno'; value: number; confidence: number }
  | { type: 'choice'; choice: string; confidence: number; probabilities?: Record<string, number> }
  | { type: 'none' }

/**
 * How an app call rejects when the server answers non-2xx: message is http_<status>,
 * description the envelope's message, code its messageCode (for example
 * authserver.app_ai_off), empty when the answer has none (a 429, a validation error,
 * set-app-launcher's refusals). errors is the envelope's field errors ({} when absent),
 * retryAfter the seconds of the Retry-After header (a 429), undefined without one.
 * A network failure rejects with fetch's own TypeError instead.
 */
export interface EconumoCallError extends Error {
  description: string
  code: string
  errors: Record<string, string[]>
  retryAfter?: number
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
   * Waits for init, then asks for a code once and resolves with its verifier. Rejects with
   * Error('not_approved'), Error('offline') (the shell cannot reach the server, or lost the
   * connection while waiting), Error('timeout') (no answer in timeoutMs, default 20000),
   * Error('pkce_unavailable') (no crypto.subtle: the page is not a secure context) or init's
   * error. Concurrent calls share one promise; calling again later is safe.
   */
  authorize(opts?: { timeoutMs?: number }): Promise<EconumoAuthorization>
  /**
   * Replaces the saved data with a string of at most 1 MB of UTF-8, or deletes it with null.
   * Returns false, posting nothing, when the shell sent no saved in init, or data is neither a
   * string within the limit nor null. true means it was validated and posted, never that it was
   * stored: the shell decides (docs/apps.md, Saved data).
   */
  save(data: string | null): boolean
  route(path: string, opts?: { replace?: boolean }): void
  navigate(to: string): void
  launcher(text: string): void
  /**
   * Tells the shell the app cannot run: its code could not load or start, or its server says
   * this build is too old. Econumo replaces the frame. A call before init is dropped (the
   * shell's origin is not known yet): load the app's code after `await frame.init`, or call
   * failed() once init has resolved.
   */
  failed(): void
  /**
   * Tells the shell the app has drawn what init gave it, so the frame can be shown. Only with
   * connectEconumoFrame({ paints: true }), which asks the shell to keep the frame hidden until
   * then (at most 3 seconds after init). Call it once, after the first render from init; it posts
   * after the next frame. A call before init, and any after the first, is dropped.
   */
  painted(): void
  /**
   * Waits for init, stores the text with set-app-launcher using the app's own access
   * token (every device, on the shell's next list refresh) and, once it is stored, posts
   * the launcher message (this tab, at once). Rejects with Error('issuer_mismatch'), sending nothing, when the
   * tokens were issued by another instance than the one framing the app now, and with
   * Error('http_<status>') (an EconumoCallError), posting nothing, when the server answers
   * non-2xx.
   */
  setLauncherText(tokens: Pick<EconumoTokens, 'issuer' | 'access_token'>, text: string): Promise<void>
  /**
   * Waits for init, then posts to ask-ai with the app's own access token and resolves with the
   * model's text (with a schema, the JSON document as a string). Rejects with
   * Error('issuer_mismatch'), sending nothing, as setLauncherText does; with an
   * EconumoCallError when the server answers non-2xx (code authserver.app_ai_* when coded);
   * with Error('bad_response') when a 200 does not carry text.
   */
  askAI(
    tokens: Pick<EconumoTokens, 'issuer' | 'access_token'>,
    request: { system?: string; prompt: string; schema?: EconumoAISchema },
  ): Promise<{ text: string }>
  /**
   * Waits for init, then posts to make-ai-decision with the app's own access token and resolves
   * with one answer per question id. Rejects as askAI does.
   */
  makeAIDecision(
    tokens: Pick<EconumoTokens, 'issuer' | 'access_token'>,
    request: { state?: Record<string, unknown>; questions: Record<string, EconumoAIQuestion> },
  ): Promise<{ answers: Record<string, EconumoAIAnswer> }>
  on(type: 'route' | 'theme' | 'language', fn: (value: string) => void): () => void
  /** Fires with the shell's connection state each time it changes after init. */
  on(type: 'online', fn: (online: boolean) => void): () => void
}

export interface EconumoFrameOptions {
  window?: Window
  /**
   * The app calls painted() once it has drawn its init: the shell keeps the frame hidden until
   * then, so the user never sees it empty. Left out, the frame shows as soon as init is sent.
   */
  paints?: boolean
  /**
   * The Econumo origins the app accepts an init from; any other issuer is ignored. 'any'
   * accepts every canonical issuer, for an app that serves many instances. Left out, every
   * canonical issuer is accepted and a console warning names this option.
   */
  trustedIssuers?: string[] | 'any'
  /** One more origin init is accepted from besides the issuer's own (a development shell, say). */
  shellOrigin?: string
  /** Used by setLauncherText, askAI and makeAIDecision; defaults to the global fetch. */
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
