// Reference client for Econumo embedded apps. Plain ES module, no dependencies.
// Copy it into your app; docs/apps.md explains the protocol it speaks.

const READY_RETRY_MS = 2000
const CODE_TIMEOUT_MS = 5000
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
  if ((data.surface !== 'page' && data.surface !== 'settings') || (data.theme !== 'light' && data.theme !== 'dark')) {
    return null
  }
  const { issuer, clientId, userId, surface, path, language, theme, timezone } = data
  return { issuer, clientId, userId, surface, path, language, theme, timezone }
}

/**
 * Connects the app's document to the Econumo shell around it.
 * @param {{ window?: Window, trustedIssuers?: string[], shellOrigin?: string }} [opts]
 * @returns {import('./econumo-app').EconumoFrame}
 */
export function connectEconumoFrame(opts = {}) {
  const win = opts.window ?? window
  const listeners = { route: new Set(), theme: new Set(), language: new Set() }
  let shellOrigin = null
  let readyTimer = null
  let attempt = null
  let pending = null
  let resolveInit
  const init = new Promise((resolve) => {
    resolveInit = resolve
  })

  const send = (message) => {
    if (shellOrigin !== null) {
      win.parent.postMessage({ econumo: 1, ...message }, shellOrigin)
    }
  }
  // ready carries nothing, so it may go out before the shell's origin is known.
  const sendReady = () => win.parent.postMessage({ econumo: 1, type: 'ready' }, '*')

  function acceptInit(data, origin) {
    const info = readInit(data)
    if (info === null || !isCanonicalIssuer(info.issuer)) {
      return
    }
    if (opts.trustedIssuers && !opts.trustedIssuers.includes(info.issuer)) {
      return
    }
    // Any page that frames the app is its parent and can post an init; only
    // the instance itself (or the one origin the app was told about) counts.
    if (origin !== (opts.shellOrigin ?? info.issuer)) {
      return
    }
    shellOrigin = origin
    clearTimeout(readyTimer)
    resolveInit(info)
  }

  function onCode(data) {
    if (attempt === null || data.codeChallenge !== attempt.challenge) {
      return
    }
    if (typeof data.code === 'string' && data.code !== '') {
      attempt.done(data.code)
    } else if (data.error === 'not_approved') {
      attempt.fail('not_approved')
    }
  }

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
    }
  })

  // The shell starts over on every load of the frame and drops what was asked
  // before it, so the first ready waits for this document's own load.
  const start = () => {
    sendReady()
    readyTimer = setTimeout(() => {
      if (shellOrigin === null) {
        sendReady()
      }
    }, READY_RETRY_MS)
  }
  if (win.document.readyState === 'complete') {
    start()
  } else {
    win.addEventListener('load', start, { once: true })
  }

  async function attemptOnce(info, timeoutMs) {
    const { verifier, challenge } = await pkcePair()
    return new Promise((resolve, reject) => {
      const finish = () => {
        clearTimeout(timer)
        attempt = null
      }
      const timer = setTimeout(() => {
        attempt = null
        resolve(null)
      }, timeoutMs)
      attempt = {
        challenge,
        done(code) {
          finish()
          resolve({ issuer: info.issuer, clientId: info.clientId, code, verifier, redirectUri: win.location.origin })
        },
        fail(reason) {
          finish()
          reject(new Error(reason))
        },
      }
      send({ type: 'authorize', codeChallenge: challenge })
    })
  }

  return {
    init,
    authorize(o = {}) {
      if (pending !== null) {
        return pending
      }
      const timeoutMs = o.timeoutMs ?? CODE_TIMEOUT_MS
      pending = (async () => {
        const info = await init
        // A code request lost to a reload of the frame is never answered; the
        // second try needs a new challenge, the shell answers each one once.
        for (let i = 0; i < 2; i++) {
          const auth = await attemptOnce(info, timeoutMs)
          if (auth !== null) {
            return auth
          }
        }
        throw new Error('timeout')
      })().finally(() => {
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
  return json
}

/**
 * Exchanges a code from authorize() for tokens. In a browser, call it from the
 * app's own page; on a server, pass the client secret if the app has one.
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
 * Trades a refresh token for new tokens. The refresh token rotates: keep the
 * new one, and never send an old one again (a replay revokes the connection).
 * @param {{ issuer: string, clientId: string, refreshToken: string }} args
 * @param {{ fetch?: typeof fetch, clientSecret?: string }} [opts]
 * @returns {Promise<import('./econumo-app').EconumoTokens>}
 */
export function refreshTokens(args, opts = {}) {
  return tokenRequest(args.issuer, {
    grant_type: 'refresh_token',
    refresh_token: args.refreshToken,
    client_id: args.clientId,
  }, opts)
}
