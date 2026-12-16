import type { IssueAppCodeDto, IssueAppCodeResultDto } from '@/api/dto/apps'
import type { Id } from '@/api/types'
import { appRefusalOf, type AppRefusal } from './errors'
import { acceptAppMessage, FRAME_FIRST_READY_LIMIT_MS, FRAME_READY_TIMEOUT_MS, type AppTheme, type InitPayload, type ShellMessage } from './protocol'

export interface FrameBinding {
  token: string
  userId: string
  backend: string
  appId: Id
  origin: string
}

export interface FrameControllerDeps {
  post(message: ShellMessage): void
  frameWindow(): MessageEventSource | null
  liveBinding(): FrameBinding | null
  issueCode(req: IssueAppCodeDto): Promise<IssueAppCodeResultDto>
  initPayload(): InitPayload
  onRoute(path: string, replace: boolean): void
  onNavigate(to: string): void
  onLauncher(text: string): void
  onFirstReady(): void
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
  dispose(): void
}

// Module-wide so that StrictMode's two mounts never share a generation.
let nextGeneration = 0

export function sameBinding(a: FrameBinding | null, b: FrameBinding | null): boolean {
  if (a === null || b === null) {
    return false
  }
  return a.token === b.token && a.userId === b.userId && a.backend === b.backend
    && a.appId === b.appId && a.origin === b.origin
}

export function createFrameController(binding: FrameBinding, deps: FrameControllerDeps): FrameController {
  let disposed = false
  let generation = 0
  let ready = false
  let readyHere = false
  let firstLoadSeen = false
  let inFlight = false
  let answered = new Set<string>()
  let firstReadyFired = false
  let timer: ReturnType<typeof setTimeout> | null = null
  let anyMessageStopsTimer = false
  let firstReadyTimer: ReturnType<typeof setTimeout> | null = null

  function stopTimer(): void {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function stopFirstReadyTimer(): void {
    if (firstReadyTimer !== null) {
      clearTimeout(firstReadyTimer)
      firstReadyTimer = null
    }
  }

  function stop(): void {
    disposed = true
    stopTimer()
    stopFirstReadyTimer()
  }

  function timedOut(): void {
    if (disposed) {
      return
    }
    stop()
    deps.onTimeout()
  }

  function startGeneration(readySeen: boolean): void {
    generation = ++nextGeneration
    ready = readySeen
    readyHere = false
    inFlight = false
    answered = new Set()
    // A ready carried over a load may have come from the document the load
    // replaced; only a message after the load shows the new one is alive.
    anyMessageStopsTimer = readySeen
    stopTimer()
    timer = setTimeout(timedOut, FRAME_READY_TIMEOUT_MS)
  }

  function stillBound(gen: number, win: MessageEventSource | null): boolean {
    return !disposed && gen === generation && win !== null && deps.frameWindow() === win
      && sameBinding(deps.liveBinding(), binding)
  }

  function onReady(): void {
    // A second ready from the same window is a new document in the frame:
    // whatever the old one asked for must not reach it.
    if (ready) {
      startGeneration(false)
    }
    ready = true
    readyHere = true
    stopTimer()
    stopFirstReadyTimer()
    deps.post({ econumo: 1, type: 'init', ...deps.initPayload() })
    if (!firstReadyFired) {
      firstReadyFired = true
      deps.onFirstReady()
    }
  }

  function onAuthorize(codeChallenge: string, win: MessageEventSource): void {
    if (!ready || inFlight || answered.has(codeChallenge)) {
      return
    }
    const gen = generation
    if (!stillBound(gen, win)) {
      return
    }
    inFlight = true
    deps.issueCode({ id: binding.appId, codeChallenge, origin: binding.origin }).then(
      (result) => {
        if (!stillBound(gen, win)) {
          return
        }
        inFlight = false
        answered.add(codeChallenge)
        deps.post({ econumo: 1, type: 'code', codeChallenge, code: result.code })
      },
      (err: unknown) => {
        if (!stillBound(gen, win)) {
          return
        }
        inFlight = false
        answered.add(codeChallenge)
        const refusal = appRefusalOf(err)
        if (refusal === 'not_approved' || refusal === 'manifest_changed') {
          deps.post({ econumo: 1, type: 'code', codeChallenge, error: 'not_approved' })
        }
        deps.onRefusal(refusal)
      },
    )
  }

  function postAfterInit(message: ShellMessage): void {
    if (disposed || !ready || !sameBinding(deps.liveBinding(), binding)) {
      return
    }
    deps.post(message)
  }

  // A frame that keeps reloading itself would restart the per-load timer forever.
  firstReadyTimer = setTimeout(timedOut, FRAME_FIRST_READY_LIMIT_MS)
  startGeneration(false)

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
      if (message === null || win === null || !sameBinding(deps.liveBinding(), binding)) {
        return
      }
      if (anyMessageStopsTimer) {
        stopTimer()
      }
      switch (message.type) {
        case 'ready':
          onReady()
          return
        case 'failed':
          stop()
          deps.onFailed()
          return
        case 'authorize':
          onAuthorize(message.codeChallenge, win)
          return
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
      if (first && !readyHere && !inFlight) {
        return
      }
      // A load may be a new document, even the first one seen: a document can
      // say ready and authorize, then navigate before its own load fires.
      // Whatever was asked for before the load is dropped. A ready received
      // just before it still counts, so a document that announced itself early
      // may authorize without a new ready; an authorize sent before the load
      // loses its answer, and the reference client asks again.
      startGeneration(readyHere)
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
    dispose() {
      stop()
    },
  }
}
