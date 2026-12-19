// Reference client for Econumo embedded apps. Plain ES module, no dependencies.
// Copy it into your app; docs/apps.md explains the protocol it speaks.

const READY_RETRY_MS = 2000
const CODE_TIMEOUT_MS = 20_000
const SAVE_MAX_BYTES = 1_048_576
const INIT_TIMEOUT_MS = 10_000
// painted() waits for the next frame, or this long when the browser runs no frame for the page.
const PAINT_FALLBACK_MS = 100
const LOOPBACK_HOSTS = ['localhost', '127.0.0.1', '[::1]']

/**
 * True for a bare origin Econumo can be an issuer at: https, or plain http on a
 * loopback host, with no path, query, user info or default port.
 * @param {string} issuer
 * @returns {boolean}
 */
export function isCanonicalIssuer(issuer) {
  if (typeof issuer !== 'string') {
    return false
  }
  let url
  try {
    url = new URL(issuer)
  } catch {
    return false
  }
  if (url.origin !== issuer) {
    return false
  }
  return url.protocol === 'https:' || (url.protocol === 'http:' && LOOPBACK_HOSTS.includes(url.hostname))
}

function isRecord(v) {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function base64url(bytes) {
  let s = ''
  for (const b of bytes) {
    s += String.fromCharCode(b)
  }
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

async function pkcePair() {
  const verifier = base64url(crypto.getRandomValues(new Uint8Array(32)))
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier))
  return { verifier, challenge: base64url(new Uint8Array(digest)) }
}

function readInit(data) {
  const strings = ['issuer', 'clientId', 'userId', 'path', 'language', 'timezone']
  if (!strings.every((k) => typeof data[k] === 'string') || data.clientId === '') {
    return null
  }
  if (data.theme !== 'light' && data.theme !== 'dark') {
    return null
  }
  const permissions = data.permissions === undefined ? [] : data.permissions
  if (!Array.isArray(permissions) || !permissions.every((p) => typeof p === 'string')) {
    return null
  }
  const { issuer, clientId, userId, path, language, theme, timezone } = data
  const info = {
    issuer, clientId, userId, path, language, theme, timezone,
    permissions: [...permissions],
    ai: readAi(data.ai),
    online: data.online !== false,
  }
  // An older shell sends no saved and takes no save, so absent stays absent;
  // anything malformed that a shell did send reads as nothing saved.
  if ('saved' in data) {
    const s = data.saved
    info.saved = isRecord(s) && typeof s.data === 'string' && typeof s.savedAt === 'string' ? { data: s.data, savedAt: s.savedAt } : null
  }
  return info
}

// A malformed ai does not make the init unacceptable: it reads as no AI.
function readAi(ai) {
  if (isRecord(ai) && typeof ai.ask === 'boolean' && typeof ai.decisions === 'boolean') {
    return { ask: ai.ask, decisions: ai.decisions }
  }
  return { ask: false, decisions: false }
}

/**
 * Connects the app's document to the Econumo shell around it. init rejects
 * with Error('not_in_econumo') at once outside a frame, and after 10 seconds
 * without an acceptable init.
 * @param {{ window?: Window, trustedIssuers?: string[] | 'any', shellOrigin?: string, fetch?: typeof fetch, paints?: boolean }} [opts]
 * @returns {import('./econumo-app').EconumoFrame}
 */
export function connectEconumoFrame(opts = {}) {
  const trusted = opts.trustedIssuers
  if (trusted !== undefined && trusted !== 'any' && !Array.isArray(trusted)) {
    throw new TypeError('econumo-app: trustedIssuers must be an array of Econumo origins or "any"')
  }
  if (trusted === undefined) {
    console.warn(
      'econumo-app: no trustedIssuers given, so any Econumo instance that frames this app is accepted. ' +
        'Pass trustedIssuers: [<your Econumo origin>], or trustedIssuers: "any" for an app that serves many instances.',
    )
  }
  const win = opts.window ?? window
  const listeners = { route: new Set(), theme: new Set(), language: new Set(), online: new Set() }
  let shellOrigin = null
  let initSettled = false
  let readyTimer = null
  let initTimer = null
  let current = null
  let canSave = false
  let pending = null
  let paintedSent = false
  let resolveInit
  let rejectInit
  const init = new Promise((resolve, reject) => {
    resolveInit = resolve
    rejectInit = reject
  })
  // An app that never reads init must not see an unhandled rejection.
  init.catch(() => {})

  const send = (message) => {
    if (shellOrigin !== null) {
      win.parent.postMessage({ econumo: 1, ...message }, shellOrigin)
    }
  }
  // ready carries nothing secret, so it may go out before the shell's origin is known. paints
  // tells the shell to keep the frame hidden until painted() says the app drew its init.
  const sendReady = () => win.parent.postMessage(opts.paints === true ? { econumo: 1, type: 'ready', paints: true } : { econumo: 1, type: 'ready' }, '*')

  function giveUpInit() {
    if (!initSettled) {
      initSettled = true
      clearTimeout(readyTimer)
      clearTimeout(initTimer)
      rejectInit(new Error('not_in_econumo'))
    }
  }

  function acceptInit(data, origin) {
    const info = readInit(data)
    if (initSettled || info === null || !isCanonicalIssuer(info.issuer)) {
      return
    }
    if (Array.isArray(trusted) && !trusted.includes(info.issuer)) {
      return
    }
    // Any page that frames the app is its parent and can post an init; only
    // the instance itself, or the one origin the app was told about, counts.
    if (origin !== info.issuer && origin !== opts.shellOrigin) {
      return
    }
    shellOrigin = origin
    canSave = 'saved' in info
    initSettled = true
    clearTimeout(readyTimer)
    clearTimeout(initTimer)
    resolveInit(info)
  }

  function onCode(data) {
    if (current === null || !current.verifiers.has(data.codeChallenge)) {
      return
    }
    if (typeof data.code === 'string' && data.code !== '') {
      current.done(data.codeChallenge, data.code)
    } else if (data.error === 'not_approved' || data.error === 'offline') {
      current.fail(data.error)
    }
  }

  if (win.parent === win) {
    giveUpInit()
  } else {
    initTimer = setTimeout(giveUpInit, INIT_TIMEOUT_MS)
    win.addEventListener('message', (event) => {
      const data = event.data
      if (event.source !== win.parent || !isRecord(data) || data.econumo !== 1) {
        return
      }
      if (shellOrigin === null) {
        if (data.type === 'init') {
          acceptInit(data, event.origin)
        }
        return
      }
      if (event.origin !== shellOrigin) {
        return
      }
      const emit = (type, value) => listeners[type].forEach((fn) => fn(value))
      if (data.type === 'code') {
        onCode(data)
      } else if (data.type === 'route' && typeof data.path === 'string') {
        emit('route', data.path)
      } else if (data.type === 'theme' && (data.theme === 'light' || data.theme === 'dark')) {
        emit('theme', data.theme)
      } else if (data.type === 'language' && typeof data.language === 'string') {
        emit('language', data.language)
      } else if (data.type === 'online' && typeof data.online === 'boolean') {
        if (!data.online && current !== null) {
          current.fail('offline')
        }
        emit('online', data.online)
      }
    })

    // The shell starts over on every load of the frame and drops what was
    // asked before it, so the first ready waits for this document's own load.
    const start = () => {
      if (initSettled) {
        return
      }
      sendReady()
      readyTimer = setTimeout(() => {
        if (!initSettled) {
          sendReady()
        }
      }, READY_RETRY_MS)
    }
    if (win.document.readyState === 'complete') {
      start()
    } else {
      win.addEventListener('load', start, { once: true })
    }
  }

  // A token goes only to the instance that issued it: an app framed by
  // another instance must not hand that instance this one's token.
  async function appCall(tokens, route, body) {
    const info = await init
    if (!isRecord(tokens) || tokens.issuer !== info.issuer || typeof tokens.access_token !== 'string') {
      throw new Error('issuer_mismatch')
    }
    const doFetch = opts.fetch ?? globalThis.fetch
    const res = await doFetch(`${info.issuer}/api/v1/apps/${route}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${tokens.access_token}` },
      body: JSON.stringify(body),
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
    })
    const json = await res.json().catch((err) => {
      if (err instanceof SyntaxError) return null
      throw err
    })
    if (!res.ok) {
      const err = new Error(`http_${res.status}`)
      err.description = isRecord(json) && typeof json.message === 'string' ? json.message : ''
      err.code = isRecord(json) && typeof json.messageCode === 'string' ? json.messageCode : ''
      err.errors = isRecord(json) && isRecord(json.errors) ? json.errors : {}
      const retryAfter = res.status === 429 ? (res.headers?.get('Retry-After') ?? '') : ''
      err.retryAfter = /^\d+$/.test(retryAfter) ? Number(retryAfter) : undefined
      throw err
    }
    return isRecord(json) ? json.data : undefined
  }

  // The shell answers each challenge once and forgets a request lost to a
  // reload of the frame, so one attempt is all there is: a second would only
  // add a code to the rate limit. Each code is bound to its own verifier,
  // which never leaves this document's memory.
  function requestCode(info, timeoutMs) {
    return new Promise((resolve, reject) => {
      let timer = null
      const self = {
        verifiers: new Map(),
        done(challenge, code) {
          const verifier = self.verifiers.get(challenge)
          settle()
          resolve({ issuer: info.issuer, clientId: info.clientId, code, verifier, redirectUri: win.location.origin })
        },
        fail(reason) {
          settle()
          reject(new Error(reason))
        },
      }
      const settle = () => {
        clearTimeout(timer)
        if (current === self) {
          current = null
        }
      }
      const attempt = async () => {
        let pair
        try {
          pair = await pkcePair()
        } catch {
          // crypto.subtle exists only in a secure context: not on a shell
          // reached over plain http on a non-loopback host.
          if (current === self) {
            self.fail('pkce_unavailable')
          }
          return
        }
        if (current !== self) {
          return
        }
        const { verifier, challenge } = pair
        self.verifiers.set(challenge, verifier)
        send({ type: 'authorize', codeChallenge: challenge })
        timer = setTimeout(() => self.fail('timeout'), timeoutMs)
      }
      current = self
      void attempt()
    })
  }

  return {
    init,
    authorize(o = {}) {
      if (pending !== null) {
        return pending
      }
      const timeoutMs = o.timeoutMs ?? CODE_TIMEOUT_MS
      pending = init.then((info) => requestCode(info, timeoutMs)).finally(() => {
        pending = null
      })
      return pending
    },
    route(path, o = {}) {
      send({ type: 'route', path, replace: o.replace === true })
    },
    navigate(to) {
      send({ type: 'navigate', to })
    },
    launcher(text) {
      send({ type: 'launcher', text })
    },
    failed() {
      send({ type: 'failed' })
    },
    painted() {
      if (paintedSent || shellOrigin === null) {
        return
      }
      paintedSent = true
      // After the next frame: what the app has just rendered is then on screen.
      let timer = null
      let posted = false
      const post = () => {
        if (posted) {
          return
        }
        posted = true
        clearTimeout(timer)
        send({ type: 'painted' })
      }
      timer = setTimeout(post, PAINT_FALLBACK_MS)
      if (typeof win.requestAnimationFrame === 'function') {
        win.requestAnimationFrame(() => setTimeout(post, 0))
      }
    },
    save(data) {
      if (!canSave || (data !== null && (typeof data !== 'string' || new TextEncoder().encode(data).length > SAVE_MAX_BYTES))) {
        return false
      }
      send({ type: 'save', data })
      return true
    },
    async setLauncherText(tokens, text) {
      await appCall(tokens, 'set-app-launcher', { text })
      send({ type: 'launcher', text })
    },
    async askAI(tokens, request) {
      const { system, prompt, schema } = request
      const data = await appCall(tokens, 'ask-ai', { system, prompt, schema })
      if (!isRecord(data) || typeof data.text !== 'string') {
        throw new Error('bad_response')
      }
      return { text: data.text }
    },
    async makeAIDecision(tokens, request) {
      const { state, questions } = request
      const data = await appCall(tokens, 'make-ai-decision', { state, questions })
      if (!isRecord(data) || !isRecord(data.answers)) {
        throw new Error('bad_response')
      }
      return { answers: data.answers }
    },
    on(type, fn) {
      listeners[type].add(fn)
      return () => listeners[type].delete(fn)
    },
  }
}

async function tokenRequest(issuer, fields, opts) {
  if (!isCanonicalIssuer(issuer)) {
    throw new Error('invalid_issuer')
  }
  const body = new URLSearchParams(fields)
  if (opts.clientSecret) {
    body.set('client_secret', opts.clientSecret)
  }
  const doFetch = opts.fetch ?? globalThis.fetch
  const res = await doFetch(`${issuer}/oauth/token`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: body.toString(),
    credentials: 'omit',
    redirect: 'error',
    cache: 'no-store',
  })
  const json = await res.json().catch(() => null)
  if (!res.ok || !isRecord(json) || typeof json.access_token !== 'string') {
    const err = new Error(isRecord(json) && typeof json.error === 'string' ? json.error : `http_${res.status}`)
    err.description = isRecord(json) && typeof json.error_description === 'string' ? json.error_description : ''
    throw err
  }
  return { ...json, issuer }
}

/**
 * Exchanges a code from authorize() for tokens. In a browser, call it from the
 * app's own page; on a server, pass the client secret if the app has one. The
 * result carries the issuer: keep tokens keyed by it and send them nowhere else.
 * @param {import('./econumo-app').EconumoAuthorization} auth
 * @param {{ fetch?: typeof fetch, clientSecret?: string }} [opts]
 * @returns {Promise<import('./econumo-app').EconumoTokens>}
 */
export function exchangeCode(auth, opts = {}) {
  return tokenRequest(auth.issuer, {
    grant_type: 'authorization_code',
    code: auth.code,
    redirect_uri: auth.redirectUri,
    client_id: auth.clientId,
    code_verifier: auth.verifier,
  }, opts)
}

/**
 * Trades the refresh token of tokens (from exchangeCode or an earlier
 * refreshTokens) for new tokens, at the issuer those tokens carry, so a refresh
 * token never reaches another instance. The refresh token rotates: keep the new
 * tokens, and never send an old one again (a replay revokes the connection).
 * @param {Pick<import('./econumo-app').EconumoTokens, 'issuer' | 'refresh_token'>} tokens
 * @param {{ clientId: string, fetch?: typeof fetch, clientSecret?: string }} opts
 * @returns {Promise<import('./econumo-app').EconumoTokens>}
 */
export function refreshTokens(tokens, opts) {
  return tokenRequest(tokens.issuer, {
    grant_type: 'refresh_token',
    refresh_token: tokens.refresh_token,
    client_id: opts.clientId,
  }, opts)
}
