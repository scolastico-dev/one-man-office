import { DISCONNECTED_TEXT, TerminalInput } from './terminalInput'

/** `held`: connected, but another location holds the terminal; nothing is shown or sent until it is taken over. */
export type ConnectionState = 'connecting' | 'live' | 'held' | 'disconnected' | 'ended'

export interface SocketDeps {
  WebSocket?: typeof WebSocket
  location?: Pick<Location, 'protocol' | 'host'>
  fetch?: typeof fetch
}

/**
 * Opens the websocket at `path` on the page's own host. The login token
 * travels only as the subprotocol `omo-token.<token>` next to `omo`; the
 * address never carries it. `location` names the page for the server's rule
 * of one location per terminal.
 */
export function openTerminalSocket(path: string, token: string | null, deps: SocketDeps = {}, location?: string): WebSocket {
  const loc = deps.location ?? window.location
  const Socket = deps.WebSocket ?? WebSocket
  const query = location ? `${path.includes('?') ? '&' : '?'}location=${encodeURIComponent(location)}` : ''
  const url = `${loc.protocol === 'https:' ? 'wss:' : 'ws:'}//${loc.host}${path}${query}`
  const protocols = token ? ['omo', `omo-token.${token}`] : ['omo']
  const socket = new Socket(url, protocols)
  socket.binaryType = 'arraybuffer'
  return socket
}

export interface ConnectionOptions {
  path: string
  /** The login token to offer, read again on every connection. */
  getToken(): string | null
  /** This page's location (`terminalLocation()`); the server lets one location hold a terminal at a time. Omitted: not restricted. */
  location?: string
  /**
   * The first connection takes control at once when the very first frame says
   * another location holds the terminal (nothing was live here yet). Never for a
   * later connection, and never once a replay began.
   */
  takeOverIfHeldOnAttach?: boolean
  /**
   * Output of the terminal. `replay` is true for the history the server
   * replays on every new connection, up to its end-of-replay frame.
   */
  onData(data: Uint8Array, replay: boolean): void
  /**
   * A connection opened; its replay of the whole history follows. What the
   * screen shows from an earlier connection must go first, or the history
   * would be shown twice.
   */
  onReplayStart(): void
  /** `retryMs` is set while a reconnect is scheduled. */
  onState(state: ConnectionState, retryMs?: number): void
  /** A refusal of input, in words. */
  onError(text: string): void
  /** Back-off between automatic reconnects; when used up the connection stays disconnected. */
  delays?: readonly number[]
  deps?: SocketDeps
}

export interface TerminalConnection {
  /** Sends typed or pasted text to the process. */
  send(text: string): void
  /**
   * Sends ordered paste parts and their final Enter, as a single unit that omo's own
   * lines cannot get into. The server cleans each part and adds the bracketed-paste
   * markers when the program asked for them, as of the moment it writes it. Resolves once the process took
   * it; rejects, with the connection kept as it is, when it did not. Never
   * waits for a connection: without an open one it rejects at once.
   */
  sendMessage(parts: string[]): Promise<void>
  /** Tells the process the new size; remembered and sent again on every new connection. */
  resize(rows: number, cols: number): void
  /** Asks the server for control of a terminal another location holds (state `held`). */
  takeOver(): void
  /** Connects again right now while `disconnected`, with the back-off from its start. */
  reconnect(): void
  /** Closes the socket and stops every timer. */
  dispose(): void
}

/** How long a message may wait for its acknowledgement (the Enter follows the text after a short pause). */
export const MESSAGE_TIMEOUT_MS = 30_000
const NOT_CONFIRMED = 'The terminal did not confirm the message; it may not have arrived.'

export const RECONNECT_DELAYS: readonly number[] = [1000, 2000, 4000, 8000, 16000]

/**
 * One terminal's connection: connect, replay, resize, input pacing, and
 * reconnect with back-off while the terminal still exists. A close with code
 * 1000, or a handshake the server answers with 404, means the process ended.
 * Input queued on a dead connection is never replayed into a new one.
 */
export function createTerminalConnection(o: ConnectionOptions): TerminalConnection {
  const delays = o.delays ?? RECONNECT_DELAYS
  let socket: WebSocket | null = null
  let input: TerminalInput | null = null
  let size: { rows: number; cols: number } | null = null
  let failures = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  let finished = false
  let nextMessage = 1
  let armed = o.takeOverIfHeldOnAttach === true
  const messages = new Map<number, { resolve(): void; reject(e: Error): void; timer: ReturnType<typeof setTimeout> }>()

  function settleMessages(reason: string): void {
    for (const [id, m] of messages) {
      clearTimeout(m.timer)
      m.reject(new Error(reason))
      messages.delete(id)
    }
  }

  function state(s: ConnectionState, retryMs?: number): void {
    if (!disposed) o.onState(s, retryMs)
  }

  function connect(): void {
    if (disposed || finished) return
    clearTimeout(timer)
    state('connecting')
    let opened = false
    let replaying = true
    // Only the first connection may take over by itself, and only on its first frame.
    let firstFrame = armed
    armed = false
    let s: WebSocket
    try {
      s = openTerminalSocket(o.path, o.getToken(), o.deps, o.location)
    } catch {
      // The reason is left out on purpose: it may quote what was offered.
      failures = delays.length
      state('disconnected')
      return
    }
    socket = s
    const mine = new TerminalInput(s, o.onError)
    input = mine
    s.onopen = () => {
      if (disposed || socket !== s) return
      opened = true
      failures = 0
      o.onReplayStart()
      state('live')
      if (size) sendSize(s, size)
      mine.flush()
    }
    s.onmessage = (ev: MessageEvent) => {
      if (disposed || socket !== s) return
      const wasFirst = firstFrame
      firstFrame = false
      if (typeof ev.data === 'string') {
        try {
          const type = (JSON.parse(ev.data) as { type?: unknown }).type
          if (type === 'held' && wasFirst) {
            s.send(JSON.stringify({ type: 'takeover' }))
            return
          }
          if (type === 'input-ack') mine.acknowledge()
          else if (type === 'replay-end') replaying = false
          else if (type === 'held') state('held')
          else if (type === 'control') {
            // Control came here: the history follows, and the size set while held was ignored.
            replaying = true
            o.onReplayStart()
            state('live')
            if (size) sendSize(s, size)
          }
          else if (type === 'message-ack') {
            const ack = JSON.parse(ev.data) as { id?: unknown; error?: unknown }
            const m = typeof ack.id === 'number' ? messages.get(ack.id) : undefined
            if (m && typeof ack.id === 'number') {
              messages.delete(ack.id)
              clearTimeout(m.timer)
              if (typeof ack.error === 'string' && ack.error !== '') m.reject(new Error(ack.error))
              else m.resolve()
            }
          }
        } catch {
          // Not a frame this client knows.
        }
        return
      }
      if (ev.data instanceof ArrayBuffer) o.onData(new Uint8Array(ev.data), replaying)
    }
    s.onclose = (ev: CloseEvent) => {
      mine.close()
      if (socket === s) settleMessages(NOT_CONFIRMED)
      if (disposed || socket !== s) return
      socket = null
      if (ev.code === 1000) {
        finish()
        return
      }
      if (opened) lost()
      else void refused()
    }
  }

  function finish(): void {
    finished = true
    state('ended')
  }

  /** The connection dropped or could not be made: try again after the next back-off, or give up. */
  function lost(): void {
    if (disposed || finished || socket) return
    if (failures >= delays.length) {
      state('disconnected')
      return
    }
    const wait = delays[failures++] ?? 0
    state('disconnected', wait)
    timer = setTimeout(connect, wait)
  }

  /** A handshake that never opened: the terminal is gone when the server says 404. */
  async function refused(): Promise<void> {
    let status = 0
    try {
      const f = o.deps?.fetch ?? fetch
      const token = o.getToken()
      const res = await f(o.path, { headers: token ? { Authorization: `Bearer ${token}` } : {}, cache: 'no-store' })
      status = res.status
      void res.body?.cancel()
    } catch {
      // Offline or refused: treated like any other failed attempt.
    }
    if (disposed || finished) return
    if (status === 404) finish()
    else lost()
  }

  function sendSize(s: WebSocket, z: { rows: number; cols: number }): void {
    if (s.readyState === 1) s.send(JSON.stringify({ rows: z.rows, cols: z.cols }))
  }

  connect()

  return {
    send(text) {
      if (disposed) return
      if (!input || finished) {
        o.onError(DISCONNECTED_TEXT)
        return
      }
      input.send(text)
    },
    sendMessage(parts) {
      if (disposed || !socket || socket.readyState !== 1 || finished) return Promise.reject(new Error(DISCONNECTED_TEXT))
      const s = socket
      const id = nextMessage++
      return new Promise<void>((resolve, reject) => {
        const timer = setTimeout(() => {
          messages.delete(id)
          reject(new Error(NOT_CONFIRMED))
        }, MESSAGE_TIMEOUT_MS)
        messages.set(id, { resolve, reject, timer })
        try {
          s.send(JSON.stringify({ type: 'message', id, parts, keys: '\r' }))
        } catch {
          clearTimeout(timer)
          messages.delete(id)
          reject(new Error(DISCONNECTED_TEXT))
        }
      })
    },
    resize(rows, cols) {
      size = { rows, cols }
      if (socket) sendSize(socket, size)
    },
    takeOver() {
      if (disposed || finished || !socket || socket.readyState !== 1) return
      socket.send(JSON.stringify({ type: 'takeover' }))
    },
    reconnect() {
      if (disposed || finished || socket) return
      failures = 0
      connect()
    },
    dispose() {
      disposed = true
      settleMessages(NOT_CONFIRMED)
      clearTimeout(timer)
      input?.close()
      const s = socket
      socket = null
      if (s) {
        s.onopen = s.onmessage = s.onclose = null
        try {
          s.close()
        } catch {
          // Already closed.
        }
      }
    },
  }
}
