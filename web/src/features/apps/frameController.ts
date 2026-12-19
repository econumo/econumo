import type { IssueAppCodeDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import { authorityEpoch } from './appKeys'
import { appRefusalOf, type AppRefusal } from './errors'
import { dropSerial } from './listState'
import {
  acceptAppMessage, CODE_REQUEST_TIMEOUT_MS, FRAME_FIRST_READY_LIMIT_MS, FRAME_PAINT_WAIT_MS, FRAME_READY_TIMEOUT_MS,
  type AppTheme, type InitPayload, type ShellMessage,
} from './protocol'
import type { CodeAttempt, DeliveryCandidate } from './savedTypes'

export interface TransportBinding {
  readonly frameId: string
  readonly appId: string
  readonly origin: string
  readonly source: Window
  readonly token: string
  readonly userId: string
  readonly backend: string
}

export type InitResult = { payload: Omit<InitPayload, 'online'>; candidate: DeliveryCandidate | null } | 'abort'

export interface FrameControllerDeps {
  post(message: ShellMessage): void
  frameWindow(): MessageEventSource | null
  // Null while the token, the effective user or the backend differ from the
  // binding, or the app lock is closed.
  transportBinding(): TransportBinding | null
  issueCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto>
  initPayload(): Promise<InitResult>
  onInitPosted(candidate: DeliveryCandidate | null): void
  onInitAborted(): void
  initStillValid(): 'ok' | 'saved-null' | 'abort'
  offlineMode(): boolean
  isOnline(): boolean
  onCode(approval: string, attempt: CodeAttempt): Promise<'post' | 'refuse'>
  codeStillValid(approval: string): boolean
  onCodePosted(approval: string, receivedAt: number): void
  // The live grant, for the messages the transport binding alone does not admit.
  grantHolds(): boolean
  onSave(data: string): void
  onWithdraw(): void
  onDrop(): void
  onRoute(path: string, replace: boolean): void
  onNavigate(to: string): void
  onLauncher(text: string): void
  onFirstReady(): void
  // The frame may be shown: at the first init, or for an app that announced `painted`, at its
  // `painted` or FRAME_PAINT_WAIT_MS after that init. Once per controller.
  onReveal(): void
  onRefusal(refusal: AppRefusal): void
  onTimeout(): void
  // The app says it cannot run; the controller has stopped answering it.
  onFailed(): void
}

export interface FrameController {
  readonly generation: number
  handleMessage(event: Pick<MessageEvent, 'data' | 'origin' | 'source'>): void
  frameLoaded(): void
  sendTheme(theme: AppTheme): void
  sendLanguage(language: string): void
  sendRoute(path: string): void
  setOnline(online: boolean): void
  noteDrop(): void
  dispose(): void
}

// Module-wide so that StrictMode's two mounts never share a generation.
let nextGeneration = 0

// What a renewal may fail with and still keep the frame: the app's own wait for
// the code ends the challenge.
const TRANSIENT: ReadonlySet<AppRefusal> = new Set(['busy', 'too_many', 'invalid', 'rate_limited', 'failed'])

export function sameTransport(a: TransportBinding | null, b: TransportBinding | null): boolean {
  if (a === null || b === null) {
    return false
  }
  return a.frameId === b.frameId && a.appId === b.appId && a.origin === b.origin && a.source === b.source
    && a.token === b.token && a.userId === b.userId && a.backend === b.backend
}

interface Outstanding {
  id: number
  challenge: string
  timer: ReturnType<typeof setTimeout>
}

export function createFrameController(binding: TransportBinding, deps: FrameControllerDeps): FrameController {
  let disposed = false
  let generation = 0
  let ready = false
  let readyHere = false
  let initDone = false
  let initCall = 0
  let pendingInit = 0
  let firstLoadSeen = false
  let answered = new Set<string>()
  let firstReadyFired = false
  let timer: ReturnType<typeof setTimeout> | null = null
  let anyMessageStopsTimer = false
  let firstReadyTimer: ReturnType<typeof setTimeout> | null = null
  let initTimer: ReturnType<typeof setTimeout> | null = null
  let lastOnline: boolean | null = null
  let readyPaints = false
  let revealed = false
  let paintTimer: ReturnType<typeof setTimeout> | null = null
  let attemptSeq = 0
  let outstanding: Outstanding | null = null
  let codePosted = false
  // The drop serial when the latest code was posted; null once noteDrop clears it.
  let codeDrop: number | null = null

  function stopTimer(): void {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function stopInitTimer(): void {
    if (initTimer !== null) {
      clearTimeout(initTimer)
      initTimer = null
    }
  }

  function stopFirstReadyTimer(): void {
    if (firstReadyTimer !== null) {
      clearTimeout(firstReadyTimer)
      firstReadyTimer = null
    }
  }

  function stopPaintTimer(): void {
    if (paintTimer !== null) {
      clearTimeout(paintTimer)
      paintTimer = null
    }
  }

  function reveal(): void {
    if (revealed || disposed) {
      return
    }
    revealed = true
    stopPaintTimer()
    deps.onReveal()
  }

  // A document that did not announce `painted` (also one that replaced an announcing one) is
  // shown at its init; the wait for an announced one runs from the first init and never restarts.
  function afterInit(): void {
    if (revealed) {
      return
    }
    if (!readyPaints) {
      reveal()
    } else if (paintTimer === null) {
      paintTimer = setTimeout(reveal, FRAME_PAINT_WAIT_MS)
    }
  }

  function retire(): void {
    if (outstanding !== null) {
      clearTimeout(outstanding.timer)
      answered.add(outstanding.challenge)
      outstanding = null
    }
  }

  function stop(): void {
    disposed = true
    stopPaintTimer()
    stopTimer()
    stopFirstReadyTimer()
    stopInitTimer()
    retire()
  }

  function timedOut(): void {
    if (disposed) {
      return
    }
    stop()
    deps.onTimeout()
  }

  function startGeneration(readySeen: boolean, initCarried: boolean): void {
    generation = ++nextGeneration
    ready = readySeen
    readyHere = false
    initDone = initCarried
    pendingInit = 0
    stopInitTimer()
    retire()
    answered = new Set()
    // A ready carried over a load may have come from the document the load
    // replaced; only a message after the load shows the new one is alive.
    anyMessageStopsTimer = readySeen
    stopTimer()
    timer = setTimeout(timedOut, FRAME_READY_TIMEOUT_MS)
  }

  function bound(): boolean {
    return !disposed && sameTransport(deps.transportBinding(), binding)
  }

  function sameFrame(gen: number, win: MessageEventSource | null): boolean {
    return gen === generation && win !== null && deps.frameWindow() === win && bound()
  }

  function startInit(win: MessageEventSource): void {
    const gen = generation
    const call = ++initCall
    pendingInit = call
    // ready stopped the ready timers; an init that never comes fails as no ready would.
    stopInitTimer()
    initTimer = setTimeout(timedOut, FRAME_READY_TIMEOUT_MS)
    const current = () => !disposed && pendingInit === call && gen === generation && deps.frameWindow() === win
    deps.initPayload().then(
      (result) => {
        if (!current()) {
          return
        }
        pendingInit = 0
        stopInitTimer()
        if (result === 'abort') {
          abortInit()
          return
        }
        if (!bound()) {
          return
        }
        const check = deps.initStillValid()
        if (check === 'abort') {
          abortInit()
          return
        }
        const keep = check === 'ok'
        const online = deps.isOnline()
        deps.post({ econumo: 1, type: 'init', ...result.payload, saved: keep ? result.payload.saved : null, online })
        lastOnline = online
        initDone = true
        deps.onInitPosted(keep ? result.candidate : null)
        if (!firstReadyFired) {
          firstReadyFired = true
          deps.onFirstReady()
        }
        afterInit()
      },
      () => {
        if (current()) {
          timedOut()
        }
      },
    )
  }

  function abortInit(): void {
    stop()
    deps.onInitAborted()
  }

  function onReady(win: MessageEventSource, paints: boolean): void {
    // Also a ready while init waits: it may come from a document that replaced the one that asked.
    readyPaints = paints
    // The reference client repeats its ready once while it waits for init.
    if (ready && pendingInit !== 0) {
      readyHere = true
      return
    }
    // A second ready from the same window is a new document in the frame:
    // whatever the old one asked for must not reach it.
    if (ready) {
      startGeneration(false, false)
    }
    ready = true
    readyHere = true
    stopTimer()
    stopFirstReadyTimer()
    startInit(win)
  }

  function onAuthorize(challenge: string, win: MessageEventSource): void {
    if (!initDone || outstanding !== null || answered.has(challenge)) {
      return
    }
    if (!deps.isOnline()) {
      answered.add(challenge)
      deps.post({ econumo: 1, type: 'code', codeChallenge: challenge, error: 'offline' })
      return
    }
    const id = ++attemptSeq
    const gen = generation
    const serial = dropSerial()
    const deadline = Date.now() + CODE_REQUEST_TIMEOUT_MS
    const renewal = codePosted
    // A renewal that times out is retired without a reply: the app's own wait
    // ends it. A first code that never comes fails the frame, as a late failure would.
    const timedOutAttempt = () => {
      if (outstanding?.id !== id) {
        return
      }
      retire()
      if (!renewal && bound()) {
        deps.onRefusal('failed')
      }
    }
    outstanding = { id, challenge, timer: setTimeout(timedOutAttempt, CODE_REQUEST_TIMEOUT_MS) }
    const current = () => outstanding?.id === id && serial === dropSerial() && sameFrame(gen, win)
    const attempt: CodeAttempt = {
      deadline,
      epoch: authorityEpoch(binding.appId),
      stillValid: () => current() && Date.now() < deadline,
    }
    deps.issueCode({ id: binding.appId, codeChallenge: challenge, origin: binding.origin }).then(
      async (result) => {
        const receivedAt = Date.now()
        if (!current()) {
          return
        }
        let verdict: 'post' | 'refuse'
        try {
          verdict = await deps.onCode(result.approval, attempt)
        } catch {
          verdict = 'refuse'
        }
        if (!current()) {
          return
        }
        if (verdict !== 'post' || Date.now() >= deadline || !deps.codeStillValid(result.approval)) {
          retire()
          // A first code refused here would leave the app waiting for its own timeout: it fails
          // now, with Try again, as a first code that never comes does. A renewal keeps the frame.
          if (!renewal && bound()) {
            deps.onRefusal('failed')
          }
          return
        }
        deps.post({ econumo: 1, type: 'code', codeChallenge: challenge, code: result.code })
        retire()
        codePosted = true
        codeDrop = serial
        try {
          deps.onCodePosted(result.approval, receivedAt)
        } catch {
          // the code is out; what the host records about it is best effort
        }
      },
      (err: unknown) => {
        if (!current()) {
          return
        }
        retire()
        const refusal = appRefusalOf(err)
        if (renewal && TRANSIENT.has(refusal)) {
          return
        }
        if (refusal === 'not_approved' || refusal === 'manifest_changed') {
          deps.post({ econumo: 1, type: 'code', codeChallenge: challenge, error: 'not_approved' })
        }
        deps.onRefusal(refusal)
      },
    )
  }

  function onSave(data: string | null): void {
    if (!initDone) {
      return
    }
    if (data === null) {
      // Any frame that ever got a code may withdraw, offline and after a drop too.
      if (codePosted) {
        deps.onWithdraw()
      }
      return
    }
    if (codeDrop !== null && codeDrop === dropSerial() && deps.isOnline()) {
      deps.onSave(data)
    }
  }

  function postAfterInit(message: ShellMessage): void {
    if (!initDone || !bound()) {
      return
    }
    deps.post(message)
  }

  firstReadyTimer = setTimeout(timedOut, deps.offlineMode() ? FRAME_READY_TIMEOUT_MS : FRAME_FIRST_READY_LIMIT_MS)
  startGeneration(false, false)

  return {
    get generation() {
      return generation
    },
    handleMessage(event) {
      if (disposed) {
        return
      }
      const win = deps.frameWindow()
      const message = acceptAppMessage(event, { origin: binding.origin, source: win })
      if (message === null || win === null || win !== binding.source || !bound()) {
        return
      }
      if (anyMessageStopsTimer) {
        stopTimer()
      }
      switch (message.type) {
        case 'ready':
          onReady(win, message.paints)
          return
        case 'painted':
          if (initDone) {
            reveal()
          }
          return
        case 'failed':
          stop()
          deps.onFailed()
          return
        case 'authorize':
          onAuthorize(message.codeChallenge, win)
          return
        case 'save':
          onSave(message.data)
          return
      }
      if (!deps.grantHolds()) {
        return
      }
      switch (message.type) {
        case 'route':
          deps.onRoute(message.path, message.replace)
          return
        case 'navigate':
          deps.onNavigate(message.to)
          return
        case 'launcher':
          deps.onLauncher(message.text)
      }
    },
    frameLoaded() {
      if (disposed) {
        return
      }
      const first = !firstLoadSeen
      firstLoadSeen = true
      if (first && !readyHere && outstanding === null) {
        return
      }
      // A load may be a new document, even the first one seen: a document can
      // say ready and authorize, then navigate before its own load fires.
      // Whatever was asked for before the load is dropped. A ready received
      // just before it still counts, so a document that announced itself early
      // may authorize without a new ready; an authorize sent before the load
      // loses its answer, and the reference client asks again.
      const carried = readyHere
      const initWaiting = carried && pendingInit !== 0
      startGeneration(carried, carried && initDone)
      // The client may send no further ready, so the carried one gets its init
      // for this generation.
      const win = deps.frameWindow()
      if (initWaiting && win !== null) {
        startInit(win)
      }
    },
    sendTheme(theme) {
      postAfterInit({ econumo: 1, type: 'theme', theme })
    },
    sendLanguage(language) {
      postAfterInit({ econumo: 1, type: 'language', language })
    },
    sendRoute(path) {
      postAfterInit({ econumo: 1, type: 'route', path })
    },
    setOnline(online) {
      if (!initDone || online === lastOnline || !bound()) {
        return
      }
      lastOnline = online
      deps.post({ econumo: 1, type: 'online', online })
    },
    noteDrop() {
      if (disposed) {
        return
      }
      codeDrop = null
      if (outstanding !== null) {
        const { challenge } = outstanding
        retire()
        if (bound()) {
          deps.post({ econumo: 1, type: 'code', codeChallenge: challenge, error: 'offline' })
        }
      }
      deps.onDrop()
    },
    dispose() {
      stop()
    },
  }
}
