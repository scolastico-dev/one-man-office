import { spawn, type ChildProcess } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import { tmpdir } from 'node:os'
import { delimiter, join, resolve } from 'node:path'
import { test as base, type TestInfo } from '@playwright/test'
import { initRepo } from './git'
import { cleanEnv, findGit, holdsAgentProgram, installGit, pathWithoutAgentPrograms } from './env'
import { cpuThrottleRate, installCPUThrottle } from './throttle'
import { findAddress, isPortCollision } from './startup'
import { run, type CliResult } from './run'
import { isBelow } from './within'
export { pathWithoutAgentPrograms, pluginListPath } from './env'

/** The port a developer's own omo uses; tests must never come near it. */
const DEFAULT_PORT = 8090
const READY_TIMEOUT_MS = 20_000
const STOP_TIMEOUT_MS = 10_000

export const WEB_DIR = resolve(import.meta.dirname, '..', '..')
export const REPO_DIR = resolve(WEB_DIR, '..')
export const BINARY = process.env.OMO_E2E_BIN ? resolve(process.env.OMO_E2E_BIN) : join(REPO_DIR, 'bin', process.platform === 'win32' ? 'omo.exe' : 'omo')
export const SEED_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'seed.exe' : 'seed')
export const FAKE_AGENT_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'fakeagent.exe' : 'fakeagent')
/** The scripted MCP server (stdio) a test lets omo relay; it runs only with FAKEMCP_SERVER=1 in its environment. */
export const FAKE_MCP_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'fakemcp.exe' : 'fakemcp')
/**
 * omo's own command line (internal/cli, as cmd/omo) that trusts one fixture certificate authority, named by
 * E2E_FIXTURE_CA_FILE, through Go's fallback roots on every platform. Used only for tests that set omoOptions.tlsCA.
 */
export const CA_OMO_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'omoca.exe' : 'omoca')
/** Native stand-in for the Node an editor artifact bundles (built by the e2e global setup). */
export const NODE_SHIM_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'nodeshim.exe' : 'nodeshim')
/** Writes a throw-away loopback certificate for the local HTTPS fixtures, so no openssl is needed. */
export const TEST_CERT_BINARY = join(WEB_DIR, 'e2e', '.bin', process.platform === 'win32' ? 'testcert.exe' : 'testcert')

/** The roles an agent script can be given. */
export type AgentRole = 'ceo' | 'pm' | 'developer' | 'reviewer' | 'export'
const AGENT_ROLES: readonly AgentRole[] = ['ceo', 'pm', 'developer', 'reviewer', 'export']
/** Environment variable that marks every process an agent of one test started (its value is the test's home). */
export const AGENT_MARK = 'OMO_E2E_MARK'

/** Credentials used when a test starts omo with `auth: 'basic'`. */
export const BASIC = { username: 'e2e', password: 'e2e-secret' } as const

export interface OmoOptions {
  /** Pause omo right after start (default true; a seeded home starts paused), so the engine starts no agent. */
  paused?: boolean
  /** `token` (default), `basic` (credentials in `BASIC`) or `none`. */
  auth?: 'token' | 'basic' | 'none'
  /**
   * A scenario for the seeding tool, run before the first start. The string
   * `{{repo}}` is replaced by the path of the test's git repository. A seeded
   * home gets no project of its own: the scenario lists the projects.
   */
  seed?: object
  /** Start without any project (a fresh home). */
  noProject?: boolean
  /**
   * Scripts (fake agent script syntax, see `script()` in `support/agents.ts`)
   * per role. When set, the server gets a profile `fake` whose command is the
   * fake agent, every role uses its model, and roles without a script run the
   * fake's built-in script. Then `paused` defaults to false, and the start-up
   * wait for ended sessions does not apply (a test waits on the board itself).
   */
  agents?: Partial<Record<AgentRole, string>>
  /** More environment for the fake agent (see `internal/fakeagent`, for example `OMO_FAKE_BRACKETED_PASTE: '1'`). */
  agentEnv?: Record<string, string>
  /**
   * `PATH` of the server and of every omo command of the test, in place of
   * the runner's own: a folder of the test's own fake programs, so what omo
   * finds there never depends on the programs installed on this machine.
   */
  path?: string
  /**
   * Fake programs the test's server finds first on its PATH, made in the
   * test's own home before the server starts and removed with it, so they
   * exist exactly as long as the server that looks for them (never at module
   * load, where a repeated or later group of the same file would find them
   * removed). `files` maps a program's name to its content (written
   * executable); `git` links the runner's git in (omo needs it to start);
   * `inheritPath` appends the runner's PATH without any real agent program.
   * `omo.programs` is the folder. Sets the PATH, so `path` is not given too.
   */
  programs?: { files: Readonly<Record<string, string>>; git?: boolean; inheritPath?: boolean }
  /**
   * A true first start: no settings file is written before the server
   * starts, so omo looks for agent programs on its PATH and writes profiles
   * for those it finds. Needs `path` (the test's own fake programs).
   */
  firstStart?: boolean
  /** The one CA (a PEM file) that this test's omo, started from CA_OMO_BINARY, trusts for its local HTTPS artifact fixture. */
  tlsCA?: string
}

export type { CliResult }

export interface Omo {
  /** Temporary directory used as OMO_HOME (and HOME, XDG_*). Removed after the test. */
  readonly home: string
  /** The folder of `omoOptions.programs` in the home, or "" when the test has none. */
  readonly programs: string
  readonly port: number
  /** `http://127.0.0.1:<port>`, for direct API calls. */
  readonly base: string
  /** The printed address with the login token, on host omo.localhost. */
  accessUrl: string
  token: string
  /** Id of the project "demo" (empty with `noProject` or a seed). */
  readonly project: string
  /** The value of `OMO_E2E_MARK` in the environment of every agent process of this test. */
  readonly agentMark: string
  /** Ticket numbers of the seed scenario by ref. */
  readonly refs: Readonly<Record<string, number>>
  /** An address of the app on host omo.localhost, without token: `omo.url('/12')`. */
  url(path?: string): string
  /** Calls the API with the credentials of the running mode; throws on status 400 or more with the server's message. */
  api<T = unknown>(method: string, path: string, body?: unknown): Promise<T>
  /** Creates a ticket (task by default, in the demo project) and returns its number. */
  createTicket(o?: { title?: string; type?: 'story' | 'task'; story?: number; projects?: string[] }): Promise<number>
  /** Moves a ticket the way another client would (`before`: number of the card it goes above). */
  moveTicket(n: number, column: string, before?: number): Promise<void>
  /** Runs the omo binary with any arguments against this home. */
  cli(args: string[]): Promise<CliResult>
  /** Runs `omo ai <args>` against this server. */
  ai(args: string[]): Promise<CliResult>
  /** Stops the server (and waits until it has exited). */
  stop(): Promise<void>
  /** Starts the server again on the same home and port; refreshes `token` and `accessUrl`. */
  start(): Promise<void>
  /** Runs the seeding tool; only while the server is stopped. */
  seed(scenario: object): Promise<Record<string, number>>
  /** Everything the server printed so far. */
  output(): string
}

/** A port that is free right now: listen on 0, read it, close. */
async function freePort(): Promise<number> {
  for (;;) {
    const port = await new Promise<number>((res, rej) => {
      const s = createServer()
      s.once('error', rej)
      s.listen(0, '127.0.0.1', () => {
        const p = (s.address() as { port: number }).port
        s.close(() => res(p))
      })
    })
    if (port !== DEFAULT_PORT) return port
  }
}

export class ServerError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message)
  }
}

/**
 * Creates a fresh isolated omo. Not started yet. The options are checked before
 * anything is made, and the home is removed again when anything before the
 * handle is returned throws, so a failed creation leaves nothing behind.
 */
export async function createOmo(opts: OmoOptions, repo: string, binary = opts.tlsCA === undefined ? BINARY : CA_OMO_BINARY): Promise<{ omo: Omo; dispose(): Promise<void> }> {
  if (!existsSync(binary)) {
    throw new Error(`the omo binary ${binary} does not exist; run "make build" first (or set OMO_E2E_BIN)`)
  }
  if (opts.programs !== undefined && opts.path !== undefined) throw new Error('give omoOptions.programs or omoOptions.path, not both')
  if (opts.programs?.git) findGit()
  const root = realpathSync(tmpdir())
  const home = realpathSync(mkdtempSync(join(root, 'omo-e2e-')))
  try {
    if (!isBelow(root, home)) throw new Error(`the test home ${home} is not below the temporary folder ${root}`)
    return await createOmoIn(home, opts, repo, binary)
  } catch (e) {
    rmSync(home, { recursive: true, force: true })
    throw e
  }
}

async function createOmoIn(home: string, opts: OmoOptions, repo: string, binary: string): Promise<{ omo: Omo; dispose(): Promise<void> }> {
  mkdirSync(join(home, 'omo'), { recursive: true })
  mkdirSync(join(home, 'agent-pids'), { recursive: true }) // fake agents record their process ids here
  const programs = opts.programs === undefined ? '' : join(home, 'programs')
  if (opts.programs !== undefined) {
    mkdirSync(programs)
    for (const [name, content] of Object.entries(opts.programs.files)) {
      writeFileSync(join(programs, name), content)
      chmodSync(join(programs, name), 0o755)
    }
    if (opts.programs.git) installGit(programs, findGit())
  }
  const ownPath = opts.programs === undefined ? opts.path : opts.programs.inheritPath ? [programs, pathWithoutAgentPrograms()].join(delimiter) : programs
  const env = cleanEnv(home, ownPath)
  if (opts.tlsCA !== undefined) env.E2E_FIXTURE_CA_FILE = opts.tlsCA
  const auth = opts.auth ?? 'token'

  let port = await freePort()
  let child: ChildProcess | undefined
  let log = ''
  let project = ''
  let refs: Record<string, number> = {}
  let first = true

  const assertIsolated = () => {
    const path = (process.platform === 'win32' ? env.Path : env.PATH) ?? ''
    if (ownPath === undefined && path.split(delimiter).some((dir) => holdsAgentProgram(dir))) {
      throw new Error('the test server can reach a real agent program through its PATH')
    }
    if (port === DEFAULT_PORT) throw new Error(`the test server must not use port ${DEFAULT_PORT}`)
    if (env.OMO_HOME === undefined || !isBelow(home, env.OMO_HOME)) throw new Error('OMO_HOME is outside the temporary home')
  }

  const cli = (args: string[]) => run(binary, args, env)
  const mustCli = async (args: string[]) => {
    const r = await cli(args)
    if (r.code !== 0) throw new Error(`omo ${args.join(' ')} failed (${r.code}): ${r.stdout}${r.stderr}`)
    return r
  }

  const omo: Omo = {
    home,
    programs,
    get port() {
      return port
    },
    get base() {
      return `http://127.0.0.1:${port}`
    },
    accessUrl: '',
    token: '',
    get project() {
      return project
    },
    get refs() {
      return refs
    },
    agentMark: home,
    url: (path = '/') => `http://omo.localhost:${port}${path.startsWith('/') ? path : `/${path}`}`,
    async api<T>(method: string, path: string, body?: unknown): Promise<T> {
      const headers: Record<string, string> = { 'Content-Type': 'application/json' }
      if (auth === 'basic') headers.Authorization = `Basic ${Buffer.from(`${BASIC.username}:${BASIC.password}`).toString('base64')}`
      else if (auth === 'token') headers.Authorization = `Bearer ${omo.token}`
      const res = await fetch(omo.base + path, { method, headers, ...(body === undefined ? {} : { body: JSON.stringify(body) }) })
      const text = await res.text()
      if (res.status >= 400) {
        let code = ''
        let message = text
        try {
          const e = (JSON.parse(text) as { error?: { code?: string; message?: string } }).error
          code = e?.code ?? ''
          message = e?.message ?? text
        } catch {
          // not JSON: keep the text
        }
        throw new ServerError(res.status, code, `${method} ${path}: ${res.status} ${message}`)
      }
      return (text === '' ? undefined : JSON.parse(text)) as T
    },
    async createTicket(o = {}) {
      const type = o.type ?? 'task'
      const projects = o.projects ?? (omo.project === '' ? [] : [omo.project])
      const t = await omo.api<{ number: number }>('POST', '/api/tickets', {
        type,
        title: o.title ?? `Ticket ${Math.random().toString(36).slice(2, 8)}`,
        ...(type === 'task' || projects.length > 0 ? { projects } : {}),
        ...(o.story === undefined ? {} : { story: o.story }),
      })
      return t.number
    },
    async moveTicket(n, column, before) {
      await omo.api('POST', `/api/tickets/${n}/move`, { column, before: before ?? null })
    },
    cli,
    ai: (args) => cli(['ai', ...args]),
    async stop() {
      const c = child
      if (c === undefined || c.exitCode !== null || c.signalCode !== null) {
        child = undefined
        return
      }
      const exited = new Promise<void>((res) => c.once('exit', () => res()))
      c.kill('SIGTERM')
      const timer = setTimeout(() => c.kill('SIGKILL'), STOP_TIMEOUT_MS)
      await exited
      clearTimeout(timer)
      child = undefined
    },
    async start() {
      assertIsolated()
      if (child !== undefined && child.exitCode === null && child.signalCode === null) throw new Error('the test server is already running')
      for (let attempt = 0; ; attempt++) {
        const failure = await spawnServer()
        if (failure === undefined) break
        // Another process may take the probed port before the first start; a restart keeps its port.
        const taken = isPortCollision(failure, port)
        if (!taken || !first || attempt >= 2) throw new Error(`omo did not start:\n${failure}`)
        port = await freePort()
        await mustCli(['config', 'set', 'port', String(port)])
      }
      const wasFirst = first
      first = false
      if (opts.agents !== undefined) await engineUp()
      if (wasFirst) await afterFirstStart()
      if (opts.agents === undefined) await sessionsEnded()
    },
    async seed(scenario) {
      if (child !== undefined && child.exitCode === null && child.signalCode === null) throw new Error('seed() works only while the server is stopped')
      assertIsolated()
      if (!existsSync(SEED_BINARY)) throw new Error(`the seeding tool ${SEED_BINARY} is missing; the e2e global setup builds it`)
      const json = JSON.stringify(scenario).replaceAll('{{repo}}', repo.replaceAll('\\', '\\\\'))
      const r = await run(SEED_BINARY, [], env, json)
      if (r.code !== 0) throw new Error(`seed failed (${r.code}): ${r.stdout}${r.stderr}`)
      const out = JSON.parse(r.stdout) as { refs: Record<string, number> }
      refs = { ...refs, ...out.refs }
      return out.refs
    },
    output: () => log,
  }

  /** Starts the child and waits for the printed address; returns its output when it exited instead. */
  async function spawnServer(): Promise<string | undefined> {
    log += `\n--- start on port ${port} ---\n`
    const c = spawn(binary, [], { env, stdio: ['ignore', 'pipe', 'pipe'] })
    child = c
    let buffer = ''
    const onData = (d: Buffer) => {
      log += d.toString()
      buffer += d.toString()
    }
    c.once('error', (e) => (buffer += `spawn failed: ${e.message}\n`))
    c.stdout?.on('data', onData)
    c.stderr?.on('data', onData)
    const deadline = Date.now() + READY_TIMEOUT_MS
    while (Date.now() < deadline) {
      const found = findAddress(buffer, port)
      if (found) {
        omo.token = found.token
        omo.accessUrl = omo.token === '' ? omo.url('/') : `http://omo.localhost:${port}/#${omo.token}`
        return undefined
      }
      if (c.exitCode !== null || c.signalCode !== null) {
        child = undefined
        return buffer || 'omo exited without output'
      }
      await new Promise((r) => setTimeout(r, 25))
    }
    await omo.stop()
    throw new Error(`omo printed no address within ${READY_TIMEOUT_MS} ms:\n${buffer}`)
  }

  /**
   * omo prints its address before its engine has ended the agent sessions
   * left from before the start (a seeded session included); no test runs an
   * agent, so wait until no ticket has a live session.
   */
  async function sessionsEnded() {
    const deadline = Date.now() + READY_TIMEOUT_MS
    for (;;) {
      const list = await omo.api<{ tickets: { agents: unknown[] }[] }>('GET', '/api/tickets')
      if (list.tickets.every((t) => t.agents.length === 0)) return
      if (Date.now() > deadline) throw new Error(`omo did not end the agent sessions of its earlier run within ${READY_TIMEOUT_MS} ms`)
      await new Promise((r) => setTimeout(r, 25))
    }
  }

  /** The scheduler route answers once the engine has started. */
  async function engineUp() {
    const deadline = Date.now() + READY_TIMEOUT_MS
    for (;;) {
      try {
        await omo.api('GET', '/api/scheduler')
        return
      } catch (e) {
        if (Date.now() > deadline) throw new Error(`the engine did not come up within ${READY_TIMEOUT_MS} ms: ${String(e)}`)
      }
      await new Promise((r) => setTimeout(r, 25))
    }
  }

  /** Points every role at a model whose command is the fake agent. Call while paused. */
  async function configureAgents(scripts: Partial<Record<AgentRole, string>>) {
    if (!existsSync(FAKE_AGENT_BINARY)) throw new Error(`the fake agent ${FAKE_AGENT_BINARY} is missing; the e2e global setup builds it`)
    const env: Record<string, string> = {
      OMO_FAKEAGENT: '1',
      [AGENT_MARK]: home,
      OMO_FAKE_PID_DIR: join(home, 'agent-pids'),
      GIT_AUTHOR_NAME: 'Agent',
      GIT_AUTHOR_EMAIL: 'agent@example.invalid',
      GIT_COMMITTER_NAME: 'omo',
      GIT_COMMITTER_EMAIL: 'omo@example.invalid',
    }
    Object.assign(env, opts.agentEnv ?? {})
    for (const role of AGENT_ROLES) {
      const text = scripts[role]
      if (text !== undefined) env[`OMO_FAKE_SCRIPT_${role.toUpperCase()}`] = text
    }
    await omo.api('PUT', '/api/profiles/fake', {
      cli: 'custom',
      command: FAKE_AGENT_BINARY,
      args: [],
      env,
      account_dir: '',
      usage_script: '',
      // The start prompt is not typed into the fake; its scripts ask the server for it.
      prompt_delivery: { inject: false },
      models: { default: { args: [], env: {}, usage_windows: [], selectable: true, description: 'scripted fake agent' } },
    })
    const models = await omo.api<{ id: string; profile: string }[]>('GET', '/api/models')
    const model = models.find((m) => m.profile === 'fake')
    if (model === undefined) throw new Error('the fake profile offers no model')
    // The export job runs as a developer session, so it has no role setting of its own.
    for (const role of AGENT_ROLES.filter((r) => r !== 'export')) {
      await omo.api('PUT', `/api/roles/${role}`, { models: [model.id], assignment: 'round_robin' })
    }
  }

  async function afterFirstStart() {
    const agents = opts.agents
    if (agents !== undefined || (opts.paused ?? true)) await omo.api('PUT', '/api/server/paused', { paused: true })
    if (!opts.noProject && opts.seed === undefined) {
      const p = await omo.api<{ id: string }>('POST', '/api/projects', { path: repo, name: 'demo' })
      project = p.id
    }
    if (agents !== undefined) {
      await configureAgents(agents)
      if (!(opts.paused ?? false)) await omo.api('PUT', '/api/server/paused', { paused: false })
    }
  }

  const dispose = async () => {
    await omo.stop()
    for (let i = 0; i < 5; i++) {
      try {
        rmSync(home, { recursive: true, force: true })
        return
      } catch {
        await new Promise((r) => setTimeout(r, 100 * (i + 1)))
      }
    }
  }

  // Configure the home, then seed; the test starts the server.
  try {
    await mustCli(['config', 'set', 'port', String(port)])
    // A home with a settings file is no first start: omo then does not look
    // for agent programs on this machine, so an agent CLI installed here
    // never shows up in a test. The same file names the terminals' shell, a
    // Bash, so the account's own shell (fish, say) does not start. (Written after the first command, which
    // creates the home; a file in an empty home before that is refused.)
    const settingsFile = join(home, 'omo', 'settings.yaml')
    if (opts.firstStart && ownPath === undefined) throw new Error('a first start needs a PATH of the test\'s own fake programs')
    if (!opts.firstStart && !existsSync(settingsFile)) writeFileSync(settingsFile, `# e2e: no agent detection at the first start\n${env.SHELL ? `ui:\n  terminal_shell: ${JSON.stringify(env.SHELL)}\n` : ''}`)
    if (auth === 'basic') {
      await mustCli(['config', 'set', 'basic_auth', `${BASIC.username}:${BASIC.password}`])
      await mustCli(['config', 'set', 'auth', 'basic'])
    } else if (auth === 'none') {
      await mustCli(['config', 'set', 'auth', 'none'])
    }
    if (opts.seed !== undefined) await omo.seed(opts.seed)
  } catch (e) {
    await dispose()
    throw e
  }
  return { omo, dispose }
}

export interface E2EFixtures {
  omoOptions: OmoOptions
  /** Chromium CPU slowdown; normal runs use 1. */
  cpuThrottleRate: number
  /** A git repository (branch main, one commit) in the test's temporary folder. */
  repo: string
  /** A fresh omo on its own home and port, started and, unless asked otherwise, paused. */
  omo: Omo
}

export const test = base.extend<E2EFixtures>({
  omoOptions: [{}, { option: true }],
  cpuThrottleRate: [cpuThrottleRate(process.env.E2E_CPU_THROTTLE_RATE), { option: true }],
  context: async ({ context, browserName, cpuThrottleRate: rate }, use) => {
    if (rate !== 1 && browserName !== 'chromium') throw new Error('E2E_CPU_THROTTLE_RATE requires Chromium')
    const dispose = await installCPUThrottle(context, rate)
    try {
      await use(context)
    } finally {
      await dispose()
    }
  },
  repo: async ({}, use) => {
    const root = mkdtempSync(join(realpathSync(tmpdir()), 'omo-e2e-repo-'))
    const dir = join(root, 'demo')
    initRepo(dir)
    try {
      await use(dir)
    } finally {
      rmSync(root, { recursive: true, force: true })
    }
  },
  omo: async ({ omoOptions, repo }, use, testInfo: TestInfo) => {
    // Stop and delete even when setup, the test or a timeout fails.
    let handle: Awaited<ReturnType<typeof createOmo>> | undefined
    try {
      handle = await createOmo(omoOptions, repo)
      await handle.omo.start()
      await use(handle.omo)
    } finally {
      if (handle !== undefined) {
        if (testInfo.status !== testInfo.expectedStatus) {
          await testInfo.attach('omo-output.txt', { body: handle.omo.output(), contentType: 'text/plain' })
        }
        await handle.dispose()
      }
    }
  },
})

export { expect } from '@playwright/test'
