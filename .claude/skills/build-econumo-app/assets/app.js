// Minimal browser-only Econumo app: handshake, tokens in memory, API calls,
// in-app routes and launcher text. Plain ES module, no dependencies besides
// econumo-app.js (the reference client) next to it.

import { connectEconumoFrame, exchangeCode, refreshTokens } from './econumo-app.js'

// The one Econumo origin this app serves. Must match the instance's
// ECONUMO_URL exactly (scheme, host, port; no path, no trailing slash).
const ECONUMO_ORIGIN = 'http://localhost:8181'

const EXPIRY_MARGIN_MS = 60_000

const frame = connectEconumoFrame({ trustedIssuers: [ECONUMO_ORIGIN] })

let info = null
// Tokens live in this document's memory only: never in storage, cookies or URLs.
let tokens = null
let renewing = null

function withExpiry(t) {
  return { ...t, expiresAt: Date.now() + t.expires_in * 1000 }
}

async function signIn() {
  tokens = null
  tokens = withExpiry(await exchangeCode(await frame.authorize()))
}

// One renewal at a time: two refreshes with the same refresh token would be a
// replay. A refresh that fails for any reason is never repeated with the same
// token (the server may already have rotated it); the app signs in again instead.
function renew() {
  if (renewing === null) {
    const stale = tokens
    renewing = (async () => {
      if (stale !== null) {
        try {
          tokens = withExpiry(await refreshTokens(stale, { clientId: info.clientId }))
          return
        } catch {
          // fall through to a fresh sign-in
        }
      }
      await signIn()
    })().finally(() => {
      renewing = null
    })
  }
  return renewing
}

export class ApiError extends Error {
  constructor(status, body) {
    super(body && typeof body.message === 'string' && body.message !== '' ? body.message : `http_${status}`)
    this.status = status
    this.body = body
  }
}

// Calls the Econumo API with the app's token and returns the envelope's data.
// GET for reads, POST with a JSON body for writes. A 401 renews the tokens once
// and retries once; a second 401 means the route is not allowed for this token
// or the app lost its approval, and is thrown to the caller.
export async function api(method, path, body) {
  for (let attempt = 0; ; attempt++) {
    if (tokens === null || Date.now() > tokens.expiresAt - EXPIRY_MARGIN_MS) {
      await renew()
    }
    const sent = tokens
    const headers = { Authorization: `Bearer ${sent.access_token}`, 'X-Timezone': info.timezone }
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json'
    }
    const res = await fetch(`${sent.issuer}${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
    })
    if (res.status === 401 && attempt === 0) {
      if (tokens === sent) {
        await renew()
      }
      continue
    }
    const json = await res.json().catch(() => null)
    if (!res.ok || json === null || json.success !== true) {
      throw new ApiError(res.status, json)
    }
    return json.data
  }
}

function render(path) {
  const view = document.querySelector('#view')
  view.textContent = path.startsWith('/settings') ? 'Settings' : `Page ${path}`
}

async function main() {
  try {
    info = await frame.init
  } catch {
    document.querySelector('#status').textContent = 'Open this app inside Econumo.'
    return
  }
  document.documentElement.dataset.theme = info.theme
  document.documentElement.lang = info.language
  frame.on('theme', (theme) => {
    document.documentElement.dataset.theme = theme
  })
  frame.on('language', (language) => {
    document.documentElement.lang = language
  })
  // Back/Forward in Econumo, or a link to another path of the app.
  frame.on('route', (path) => render(path))
  render(info.path)

  // In-app links: render without reloading the document (a reload repeats the
  // handshake and loses the tokens held in memory) and report the path.
  document.addEventListener('click', (event) => {
    const link = event.target instanceof Element ? event.target.closest('a[data-route]') : null
    if (link === null || info.surface !== 'page') {
      return
    }
    event.preventDefault()
    const path = link.getAttribute('href')
    render(path)
    frame.route(path)
  })

  try {
    const me = await api('GET', '/api/v1/user/get-user-data')
    // The identity is data.user.id from this answer, never init.userId.
    document.querySelector('#status').textContent = `Hello, ${me.user.name}`
    const accounts = await api('GET', '/api/v1/account/get-account-list')
    const list = document.querySelector('#accounts')
    list.replaceChildren(...accounts.items.map((a) => {
      const li = document.createElement('li')
      li.textContent = `${a.name}: ${a.balance} ${a.currency.code}`
      return li
    }))
    if (info.surface === 'page') {
      await frame.setLauncherText(tokens, `${accounts.items.length} accounts`)
    }
  } catch (err) {
    // not_approved: the shell is showing its approval screen; nothing to do.
    document.querySelector('#status').textContent = err.message === 'not_approved' ? '' : `Error: ${err.message}`
  }
}

void main()
