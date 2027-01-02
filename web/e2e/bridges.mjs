// Connects every service of the fake bank (econumo/bridge-kit, bridges/example) in a real
// browser, syncs, goes on in a second browser with the passphrase, signs out, and then looks for
// what was typed in the log and the database.
//
//   ECONUMO_BIN=./econumo BRIDGE_BIN=./fakebank node web/e2e/bridges.mjs
//
// DATABASE_URL (postgres://…, an empty database) runs it on PostgreSQL; unset, on a new SQLite file.
import { spawn, execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { createWriteStream, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { chromium } from 'playwright-core'

const need = (name) => process.env[name] ? resolve(process.env[name]) : fail(`${name} is not set`)
function fail(message) {
  throw new Error(message)
}

const dir = mkdtempSync(join(tmpdir(), 'econumo-e2e-'))
const shots = process.env.E2E_SCREENSHOTS
const PORT = 18181
const BRIDGE_PORT = 18192
const BASE = `http://localhost:${PORT}`
const postgres = process.env.DATABASE_URL ?? ''
const env = {
  PATH: process.env.PATH,
  DATABASE_URL: postgres || `sqlite://${dir}/db.sqlite`,
  PORT: String(PORT),
  ECONUMO_URL: BASE,
  ECONUMO_CURRENCY_DSN: 'frankfurter://?base=USD&interval=0',
  ECONUMO_CHECK_UPDATES: 'false',
}
const USER = { name: 'Test', email: 'user@example.test', password: 'secret-secret' }
const PASSWORD = 'pä ss"wörd'
const SEARCH = 'zzmarker'
const PASSPHRASE = 'orchard lantern seven'

const children = []
function start(name, bin, childEnv, args = []) {
  const child = spawn(bin, args, { env: childEnv, cwd: dir })
  const log = createWriteStream(join(dir, `${name}.log`))
  child.stdout.pipe(log, { end: false })
  child.stderr.pipe(log, { end: false })
  children.push(child)
  return child
}
async function stopAll() {
  await Promise.all(children.map((child) => new Promise((done) => {
    if (child.exitCode !== null || child.signalCode !== null) return done()
    child.on('exit', done)
    child.kill('SIGTERM')
  })))
}
async function up(url) {
  for (let i = 0; i < 150; i++) {
    try {
      await fetch(url)
      return
    } catch {
      await new Promise((r) => setTimeout(r, 200))
    }
  }
  fail(`${url} did not come up`)
}

const started = Date.now()
const step = (text) => console.log(`${((Date.now() - started) / 1000).toFixed(1).padStart(6)}s  ${text}`)
function equal(got, want, what) {
  if (JSON.stringify(got) !== JSON.stringify(want)) {
    fail(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`)
  }
}

let token = ''
async function api(path, body) {
  const res = await fetch(`${BASE}/api/v1/${path}`, {
    method: body ? 'POST' : 'GET',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  })
  const answer = await res.json()
  return answer.success ? answer.data : fail(`${path}: ${answer.message}`)
}
const sourceOf = async (service) => (await api('import/get-source-list')).items.find((s) => s.provider === `ebridge:example:${service}`)
const runsOf = async (service) => (await api(`import/get-run-list?sourceId=${(await sourceOf(service)).id}`)).items

async function newRun(service, before, status) {
  for (let i = 0; i < 100; i++) {
    const runs = await runsOf(service)
    if (runs.length > before && runs[0].status !== 'running') {
      equal([runs.length, runs[0].status], [before + 1, status], `the runs of ${service} and the status of the last`)
      return
    }
    await new Promise((r) => setTimeout(r, 200))
  }
  fail(`no new run of ${service}`)
}

const PAGE = '/settings/institutions'
const dialog = (page) => page.getByRole('dialog')
const button = (page, name) => dialog(page).getByRole('button', { name, exact: true })
const next = (page) => button(page, 'Continue').click()

// folded once something is connected
async function search(page) {
  await page.goto(BASE + PAGE)
  const field = page.getByRole('textbox', { name: 'Type the name of your bank or institution' })
  const show = page.getByRole('button', { name: 'Show', exact: true })
  await field.or(show).waitFor()
  if (await show.isVisible()) {
    await show.click()
  }
  return field
}
async function choose(page, name) {
  await (await search(page)).fill(name)
  await page.getByRole('button', { name }).first().click()
}
async function connected(page, service) {
  await page.waitForURL(/\/settings\/institutions\/[0-9a-f-]{36}$/)
  await page.getByText('Nothing is imported from an ignored account.').waitFor()
  await page.getByRole('button', { name: 'Map to account Checking' }).waitFor()
  await page.getByRole('button', { name: 'Map to account Savings' }).waitFor()
  step(`${service}: connected`)
}
async function password(page) {
  await dialog(page).getByLabel('Login').fill('demo')
  await dialog(page).getByLabel('Password', { exact: true }).fill(PASSWORD)
  await next(page)
}
async function code(page) {
  await dialog(page).getByLabel('Code').fill('004217')
  await next(page)
}
async function map(page, account) {
  await page.getByRole('button', { name: 'Map to account Checking' }).click()
  await dialog(page).getByRole('combobox', { name: 'Account' }).click()
  await page.getByRole('option', { name: account }).click()
  await button(page, 'Map').click()
  await page.getByRole('button', { name: 'Remap Checking' }).waitFor()
}
async function sync(page) {
  await page.getByRole('button', { name: 'Sync now' }).click()
}

async function sms(page) {
  await choose(page, 'Fake Bank: SMS code')
  await dialog(page).getByLabel('Login').fill('demo')
  await dialog(page).getByLabel('Password', { exact: true }).fill('wrong')
  await next(page)
  await dialog(page).getByText('This was not accepted.').waitFor()
  equal(await dialog(page).getByLabel('Password', { exact: true }).inputValue(), 'wrong', 'a refused password is there to correct')
  await password(page)
  await dialog(page).getByLabel('Code').waitFor()
  await dialog(page).getByRole('button', { name: 'Send the code again' }).click()
  await code(page)
  await connected(page, 'fake-sms')

  await map(page, 'Euro one')
  await sync(page)
  await page.getByText(/\d+ imported, 0 matched/).first().waitFor()
  const [run] = await runsOf('fake-sms')
  equal(run.status, 'completed', 'the status of the run')
  step('fake-sms: synced')
  await page.goto(`${page.url()}/history`)
  await page.getByText('Import history').first().waitFor()
}

// the first connection: it asks for the passphrase of all of them
async function approval(page) {
  await choose(page, 'Fake Bank: approval in the app')
  await dialog(page).getByLabel('Passphrase', { exact: true }).fill(PASSPHRASE)
  await dialog(page).getByLabel('Repeat passphrase', { exact: true }).fill(PASSPHRASE)
  await next(page)
  await button(page, 'OK').click()
  await dialog(page).getByText('Waiting for an answer.').waitFor()
  await connected(page, 'fake-approval')
}

async function captcha(page) {
  await choose(page, 'Fake Bank: captcha')
  await dialog(page).getByRole('img', { name: 'Picture with the characters to type' }).waitFor()
  await dialog(page).getByLabel('Characters').fill('7K2M')
  await next(page)
  await dialog(page).getByRole('radio', { name: 'Personal' }).check()
  await next(page)
  await connected(page, 'fake-captcha')
  await map(page, 'Euro two')
}

// the bank's page does not exist, so this is what it would send the browser to
async function returnAddress(page) {
  const link = new URL(await dialog(page).getByRole('link', { name: 'Open login.fakebank.example' }).getAttribute('href'))
  const back = new URL(link.searchParams.get('redirect_uri'))
  back.searchParams.set('code', 'demo')
  back.searchParams.set('state', link.searchParams.get('state'))
  return back.href
}
async function oauth(page) {
  await choose(page, "Fake Bank: the bank's own page")
  const address = await returnAddress(page)
  const tab = await page.context().newPage()
  await tab.goto(address)
  await tab.getByText('You can close this page').waitFor()
  equal(new URL(tab.url()).search, '', 'what the address bar of the return page keeps')
  await tab.close()
  await connected(page, 'fake-oauth')

  await page.getByRole('button', { name: 'Sign out all devices' }).click()
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  const paste = dialog(page).getByLabel('Nothing happened?')
  await paste.fill(`${BASE}/import/bridge-callback?code=demo&state=another`)
  await dialog(page).getByText('This address does not belong to this sign-in.').waitFor()
  await paste.fill(await returnAddress(page))
  await page.getByRole('button', { name: 'Sync now' }).waitFor()
  step('fake-oauth: signed out, signed in again with a pasted address')
}

async function hub(page) {
  const field = await search(page)
  await field.fill(SEARCH)
  await page.getByText('Nothing found for this name.').waitFor()
  await page.getByRole('button', { name: /^F?\s*Fake Hub/ }).click()
  await dialog(page).getByRole('link', { name: 'See which banks Fake Hub supports' }).waitFor()
  await button(page, 'Cancel').click()
  await dialog(page).waitFor({ state: 'detached' })
  await field.fill('lakeside credit')
  await page.getByRole('button', { name: /^Lakeside Credit Union\s*via Fake Hub/ }).first().click()
  await next(page)
  await dialog(page).getByLabel('Token', { exact: true }).fill('demo-token')
  await next(page)
  await connected(page, 'fake-hub')
}

async function trouble(page) {
  await choose(page, 'Fake Bank: trouble')
  await password(page)
  await code(page)
  await connected(page, 'fake-trouble')
  await map(page, 'Euro three')
  await sync(page)
  await dialog(page).getByText('Fake Bank is slow today.').waitFor()
  await page.getByText(/Synced with problems/).first().waitFor({ timeout: 90_000 })
  await dialog(page).waitFor({ state: 'detached' })
  equal((await runsOf('fake-trouble'))[0].status, 'partial', 'the status of the slow sync')
  step('fake-trouble: slow first sync with a problem')
  // the bridge asks for a code again at every third sync
  const before = (await runsOf('fake-trouble')).length
  await sync(page)
  await newRun('fake-trouble', before, 'partial')
  await page.reload()
  await sync(page)
  await code(page)
  await newRun('fake-trouble', before + 1, 'partial')
  step('fake-trouble: third sync asked for a code')
}

async function sidebar(page) {
  const before = (await runsOf('fake-captcha')).length
  await page.goto(BASE + PAGE)
  await page.getByRole('link', { name: /^F?\s*Fake Bank: captcha/ }).waitFor()
  await page.getByRole('button', { name: 'sync', exact: true }).click()
  await newRun('fake-captcha', before, 'completed')
  step('sidebar sync')
}

async function login(page) {
  await page.goto(`${BASE}/login`)
  await page.locator('#login-email').fill(USER.email)
  await page.locator('#login-password').fill(USER.password)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.waitForURL((url) => url.pathname !== '/login')
  await page.waitForLoadState('networkidle')
}

const pageOf = async (service) => `${BASE}${PAGE}/${(await sourceOf(service)).id}`

async function secondDevice(first, page) {
  await login(page)
  await page.goto(await pageOf('fake-captcha'))
  const field = page.getByLabel('Your passphrase', { exact: true })
  await field.fill('not the passphrase')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByText('Wrong passphrase.').waitFor()
  await field.fill(PASSPHRASE)
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  const before = (await runsOf('fake-captcha')).length
  await sync(page)
  await newRun('fake-captcha', before, 'completed')
  step('second device: synced with nothing but the passphrase')

  await page.goto(await pageOf('fake-sms'))
  await page.getByRole('button', { name: 'Sign out all devices' }).click()
  await page.getByRole('button', { name: 'Sign out', exact: true }).click()
  await page.getByRole('button', { name: 'Sign in', exact: true }).waitFor()
  await first.goto(await pageOf('fake-sms'))
  await first.getByRole('button', { name: 'Sign in', exact: true }).waitFor()
  step('second device: signed out of fake-sms, on the first one too')
  for (let i = 0; !readFileSync(join(dir, 'bridge.log'), 'utf8').includes('connection ended'); i++) {
    if (i === 100) fail('the bridge was not told that the connection is over')
    await new Promise((done) => setTimeout(done, 1000))
  }
  step('fake-sms: the bridge ended the connection')
}

// every connection a browser opened, seen on its way to the bridge
const opened = new Set()
function watch(context) {
  context.on('request', (request) => {
    if (!request.url().endsWith('/import/call-bridge')) return
    const { connection } = request.postDataJSON()
    if (connection) opened.add(connection)
  })
}
const stored = (page) => page.evaluate(async () => {
  const ask = (request) => new Promise((done, failed) => {
    request.onsuccess = () => done(request.result)
    request.onerror = () => failed(request.error)
  })
  const found = [JSON.stringify(localStorage), JSON.stringify(sessionStorage)]
  for (const { name } of await indexedDB.databases()) {
    const db = await ask(indexedDB.open(name))
    for (const store of db.objectStoreNames) {
      found.push(JSON.stringify(await ask(db.transaction(store).objectStore(store).getAll())))
    }
    db.close()
  }
  return found.join('\n')
})

function leaks(secrets) {
  const places = [['the log of Econumo', readFileSync(join(dir, 'econumo.log'), 'utf8')], ['the log of the bridge', readFileSync(join(dir, 'bridge.log'), 'utf8')]]
  if (postgres) {
    const psql = (sql) => execFileSync('psql', [postgres, '-AtXc', sql], { encoding: 'utf8', maxBuffer: 1 << 28 })
    for (const copy of psql("select format('copy %I to stdout', tablename) from pg_tables where schemaname = 'public'").trim().split('\n')) {
      places.push([copy, psql(copy)])
    }
  } else {
    for (const file of readdirSync(dir).filter((f) => f.startsWith('db.sqlite'))) {
      places.push([file, readFileSync(join(dir, file), 'utf8')])
    }
  }
  // a search that cannot see the data would find nothing either
  if (!places.slice(2).some(([, text]) => text.includes(USER.email))) fail('the search does not see the database')
  if (!places[0][1].includes('call-bridge')) fail('the search does not see the log')
  for (const [where, text] of places) {
    for (const [what, pattern] of secrets) {
      if (pattern instanceof RegExp ? pattern.test(text) : text.includes(pattern)) fail(`${what} is in ${where}`)
    }
  }
}

let browser
const pages = []
try {
  const econumo = need('ECONUMO_BIN')
  const secret = randomBytes(32).toString('hex')
  start('bridge', need('BRIDGE_BIN'), { PATH: env.PATH, PORT: String(BRIDGE_PORT), BRIDGE_SECRET: secret, BRIDGE_KEY: randomBytes(32).toString('hex') })
  start('econumo', econumo, env, ['serve'])
  await Promise.all([up(`${BASE}/health`), up(`http://localhost:${BRIDGE_PORT}/`)])
  const cli = (args, input) => execFileSync(econumo, args, { env, cwd: dir, input, encoding: 'utf8' })
  cli(['user:create', USER.name, USER.email, USER.password])
  cli(['bridge:add', 'Example', `http://localhost:${BRIDGE_PORT}`], secret)
  step('Econumo and the fake bank are up')

  browser = await chromium.launch({ executablePath: process.env.CHROME_BIN || undefined, channel: process.env.CHROME_BIN ? undefined : 'chrome' })
  const device = async () => {
    const context = await browser.newContext({ locale: 'en-US', viewport: { width: 1280, height: 900 } })
    context.setDefaultTimeout(15_000)
    watch(context)
    return async () => {
      const page = await context.newPage()
      pages.push(page)
      return page
    }
  }
  const open = await device()
  const page = await open()
  await login(page)
  token = await page.evaluate(() => localStorage.getItem('token'))
  const euro = (await api('currency/get-currency-list')).items.find((c) => c.code === 'EUR')
  for (const name of ['Euro one', 'Euro two', 'Euro three']) {
    const [folder] = (await api('account/get-folder-list')).items
    await api('account/create-account', { name, currencyId: euro.id, balance: '0', icon: 'wallet', folderId: folder?.id ?? '' })
  }

  await approval(page)
  await Promise.all([
    trouble(await open()),
    sms(await open()),
    (async () => {
      for (const run of [captcha, oauth, hub]) await run(page)
    })(),
  ])
  await sidebar(page)

  const other = await (await device())()
  await secondDevice(page, other)

  if (opened.size === 0) fail('no connection was seen on its way to the bridge')
  for (const [where, kept] of [['the first browser', await stored(page)], ['the second browser', await stored(other)]]) {
    if ([PASSPHRASE, ...opened].some((secret) => kept.includes(secret))) fail(`a connection or the passphrase is kept in ${where}`)
  }
  await Promise.all(browser.contexts().map((context) => context.close()))
  await stopAll()
  leaks([
    ['the password', 'wörd'], ['the password', 'w%C3%B6rd'], ['the token', 'demo-token'], ['the code', /\b004217\b/], ['the captcha', /\b7K2M\b/],
    ['the return address', 'code=demo'], ['the text of a search', SEARCH], ['the passphrase', PASSPHRASE],
    ...[...opened].map((c) => ['a connection', c]),
  ])
  step('nothing typed is in the logs or the database')
} catch (err) {
  for (const [i, page] of pages.entries()) {
    if (shots && !page.isClosed()) await page.screenshot({ path: join(shots, `page-${i}.png`) }).catch(() => {})
  }
  console.error(err)
  await stopAll()
  for (const name of ['econumo', 'bridge']) {
    try {
      console.error(`--- ${name}.log\n${readFileSync(join(dir, `${name}.log`), 'utf8').split('\n').slice(-30).join('\n')}`)
    } catch {
      // it never started
    }
  }
  process.exitCode = 1
} finally {
  await browser?.close()
  await stopAll()
  rmSync(dir, { recursive: true, force: true })
}
