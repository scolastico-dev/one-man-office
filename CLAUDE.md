# one-man-office agent guide

Fast technical orientation for agents modifying `one-man-office` (`omo`). Read [README.md](./README.md) for what the product is and how to start it.

## What exists today

`omo` is one global server per user (per `OMO_HOME`). It keeps tickets in SQLite, enforces the board's data rules, and serves one HTTP API with an event stream, on a TCP port for the browser and on a local Unix socket (Windows named pipe) for `omo ai`. The server runs the agent engine (`internal/engine`) and serves the board, a Vue app built from `web/` and embedded in the binary.

The board shows a ticket's comments, diff, agents and tasks, a sidebar with the CEO, the agents and user terminals, and a notification bell. The settings are edited in the browser (see Settings below). Usage scripts with smart assignment, skill sets, plugins and export are part of the server (see Extensions below), and so is an MCP endpoint (`/mcp`, packages `mcpserver`, `mcprelay`, `mcpauth`, `mcpbridge`, `mcpclients`). The user manual is the `wiki/` folder; `README.md` is a short overview that links into it.

The supported targets are Linux, macOS and Windows on amd64 and arm64. `go.mod` is authoritative for the Go version. Builds are pure Go with `CGO_ENABLED=0`.

## Start here

```bash
make build         # bin/omo
make check         # gofmt check, go vet, unused code (staticcheck, when installed), full test suite
make test          # tests only
make cross         # core and relay binaries for all supported OS/architectures
make web-check     # type-check and unit-test the board app
make e2e           # build omo and run the browser tests
make stress-check  # Linux stress harness checks (Python 3, Go, Node/npm)
make stress        # Linux: full 20 Go race + 10 throttled browser attempts (Python 3)
make notices       # bin/THIRD_PARTY_NOTICES: licences of the Go modules and the bundled npm packages
```

`make build` and `make cross` build the board first and need Node.js 24 and npm; `make build NO_WEB=1` builds without it (the binary then serves a notice page). `go build ./...` and `go test ./...` never need Node.

Focused runs: `go test ./internal/board -count=1`. The smoke test in `cmd/omo` builds the binary and runs a real server (`go test ./cmd/omo -count=1`); it is skipped with `-short`.

## Architecture

```text
cmd/omo
  -> internal/cli         Cobra commands: omo, -d, stop, config, autostart, update, ai, mcp
       -> internal/service     run lock, detached start, authenticated stop, login autostart
       -> internal/server      HTTP API, auth, socket, event stream, the embedded board (web/)
            -> internal/engine      starts and supervises agents, merges, exports, cleans up
            -> internal/board       all ticket rules and persistence
            -> internal/settings    settings folders (YAML) and their change notifications
            -> internal/db          SQLite, migrations, event log
       -> internal/apiclient   socket client used by `omo ai`
```

Package map (`internal/`):

| Package | Role |
|---|---|
| `api` | wire types, error codes and event kinds shared by server and clients |
| `board` | tickets, transitions, ranks, review stages, dependencies, comments (bodies up to `MaxCommentBody`, 64 KiB), the ticket thread (`thread.go`), mentions and the seen marker, read scope, agent sessions; the engine-facing methods (`BeginWork`, `CompleteMerge`, `MergeConflict`, `FinishExport`, `SetProjectExport`, `ExportFailed`, `SetBranch`, `SetAttention`) are pure data transitions; `CompleteExport` serves the board tests and the browser tests' seed tool |
| `db` | `Open` applies migrations by `PRAGMA user_version`; one connection only; `AppendEvent` works inside a transaction |
| `globalhome` | the `OMO_HOME` layout, layout marker, refusal of an older omo's folder, atomic private file writes |
| `images` | uploaded images: `Sniff` (PNG, JPEG, GIF, WebP by content, at most `MaxSide` pixels a side; SVG refused), `NewID`/`ValidID` (UUIDs; the only file names), `CleanName`, `Markdown` (`![name](omo-image:<id>)`), `Store` (the `images` folder: atomic 0600 writes, reads through `homefile`, `Present`, `Remove`, `Stray`), `Refs`, `Annotate` (the local path after each reference, for what agents read) and `ForExport`; limits `MaxBytes` 10 MiB, `MaxPerTicket` 100, `MaxTotalBytes` 2 GiB of stored images |
| `memory` (in `board`, `api`, `settings`, `server`, `aicmd`) | omo's memory store. Settings group `memory` (`api.MemorySettings`, `settings/memory.go`: `mode` `provider`\|`omo`\|`off`, default `provider`; `max_global` and `max_per_project`, default 20, 1 to 1000; field errors `memory.<key>`). `board/memory.go`: `SaveMemory`, `Memory`, `Memories(MemoryFilter{Project, Search})`, `RemoveMemory`, tables `memories` and `memory_projects` (schema version 16; no row in `memory_projects` is a global memory), events `memory.added`/`memory.removed` (`api.MemoryEventData`: id, title, scope, never the text). The board reads the mode and the limits from `Policy.Memory` on every call and refuses every operation (409, "the memory module is not set to omo") while the mode is not `omo`; the system actor is refused. A save is refused (409) while the global memories are at `max_global` or any named project has `max_per_project` memories (a memory of several projects counts for each; the message says to remove a memory that is no longer needed first); lowering a limit deletes nothing. A project id must be one omo knows (enabled or not). Routes in `server/memory.go`: `GET /api/memories[?project=<id>\|global&q=<text>]`, `GET /api/memories/{id}`, `POST /api/memories`, `DELETE /api/memories/{id}` (`agentRead`/`agentWrite`; `/api/memories` is in `guardedPrefixes`). Commands `omo ai memory save\|show\|list\|remove` (`aicmd/memory.go`, tools `memory_save` ...). The default prompts `memory-omo` and `memory-off` (message prompts in `prompts.Names`, data `prompts.Data.MemoryMode`/`Memories`) are rendered by `Engine.memoryBlock` (`engine/ready.go`) and joined to the role's instructions like a skill set at every start of every agent, nothing in mode `provider`; the list of `memory-omo` holds the global memories plus those of the ticket's projects (the CEO: those of every known project), read at start. The browser page is `web/src/features/settings/memories/` (`MemoriesPage.vue`: mode and limits through `useGeneralForm(['memory'])`; `MemoryList.vue`, in mode `omo` only: reads `GET /api/memories` in full, narrows it in the browser by project and words, follows `memory.added`/`memory.removed` and every snapshot) |
| `homefile` | the only way to read or append to a file in the omo home (`Open`, `Read`, `Append`): no link at the last element, regular files only, no wait on a named pipe, a size limit per kind of file (`Max*`); `guard_test.go` fails on another read, or an `os.OpenFile` with `O_APPEND`, in the packages that use home files |
| `homezip` | settings export and import as a zip: `Exported` (the allowlist of home files, one comment each) and `NotExported` (everything else at the top of the home, with the reason); `TestAllowlistMatchesSettingsStore`, `TestLayoutClassified` and the server's `TestUsedHomeIsClassified` fail on a home file in neither list. `Home.Export` (manifest, files, a `VACUUM INTO` snapshot of the database on request), `Stage` (checks a zip completely into `run/import/<id>`: paths, links, sizes, manifest not newer, each file through `settings.Store.CheckFiles`, `server.yaml` through `serverconfig.Load`, the database), `Apply` (temporary names, copies of replaced files in `backups/<time>-import/`, renames under `settings.Store.Replace`, rollback on failure; the database waits as `omo.db.import`), `SwapPendingDatabase` (at the server's start, before `db.Open`). Routes (userOnly, `server/backup.go`): `GET /api/settings/export[?database=true]`, `POST /api/settings/import` (raw zip), `POST /api/settings/import/apply`. CLI `omo config export\|import` |
| `buildinfo` | the repository address and the commit or release page of a version string (`GET /api/server` `version_url`) |
| `serverconfig` | start options (`server.yaml`) and the persistent login token |
| `settings` | `settings.yaml`, `projects/`, `profiles/`, `roles/`, `prompts/`; strict YAML, last valid content stays on a broken hand edit; a revision per file and guarded writes (`...If` methods, `UpdateGeneral`); a 2 s poll picks up hand edits and reports them with their source |
| `branchname` | the branch name template (`branches.template`): `Check`, `Expand`, `Valid`, `Slug`, `Machine` (host and user name), `Example` (the ticket of the settings preview); pure |
| `discover` | the walk that finds Git repositories under a workspace folder: breadth first, bounded in depth, folders visited, time per folder and overall; ignore patterns; never follows a link |
| `agentsetup` | the catalog of the agent programs omo knows (Claude Code `fable`/`opus`/`sonnet`/`haiku`, Codex `astra`/`sol`/`luna`, Antigravity `opus`/`carbon`/`neon`/`orchestrator`/`sonnet`/`hydrogen` (two quota groups: each model lists its group's weekly window; the model id carries the default effort, `high`), Gemini `carbon`/`argon`/`hydrogen`/`flash`; the strongest of each is not selectable and goes to the CEO), `Detect`, which plans profiles and role assignments from the programs found on `PATH` (it skips a program that has a profile and never changes profiles on disk), and `AddMissingModels` ("Add missing models": the catalog models a profile lacks, by name); it never runs a program |
| `folderlist` | the folder listing behind the folder picker: folder names only, bounded, links marked, names with hidden characters escaped |
| `server` | routes, token/basic auth, Host and Origin checks, socket identity, event broker. Settings routes are registered through one table (`access.go`, `registerRoutes`) whose rows carry the access rule. Beyond tickets: `diff.go` (`/api/tickets/{n}/diff`, `/diff/file`; `/diff/file?context=<0..1048576|all>` reads one file of git's own list again with that much context, never cut: a patch over 1 MiB is refused with 422, so the web shows hidden lines through the same parser and rendering path (`features/diff/expand.ts`, `useDiff` `expand`/`expansionOf`, kept per file while its patch is unchanged); each project says how far its local base branch is behind and ahead of its remote-tracking branch, and `?base=remote` compares with that branch, never fetching; the Diff tab says when the base is behind and offers that comparison per ticket and project for the browser session, `features/diff/useDiff.ts`), `thread.go` (`/api/tickets/{n}/thread`, `/api/notifications`, `/api/sessions/{id}/log`), `images.go` (`POST /api/tickets/{n}/images` takes the raw bytes as `application/octet-stream` with the percent-encoded name in `Omo-Image-Name`, from the user and from agents that may comment on the ticket (route rule `agentWrite`), checked before the body is read; `GET /api/tickets/{n}/images`, `GET /api/images/{id}` and `/content` follow the read scope of the image's own ticket; `DELETE /api/images/{id}` is the user's; `POST /api/terminal-images` (userOnly, raw upload like the ticket upload, same sniffing and 10 MiB limit, 2 GiB for the folder) stores an image dropped or pasted into a terminal in `images/terminal/` with no record and answers `api.TerminalImage` `{path, name, content_type, size}`, the absolute path the browser pastes; the bytes go out with their sniffed type, `nosniff`, an inline made-up file name, their own CSP and private immutable caching; `sweepImages` expires images hourly, and deletes terminal images `keep_days_after_done` days after their upload by file time, `images.Store.RemoveOlder`), `terminals.go` (`/api/terminals` and its websocket; `POST` takes a project or ticket, or `{home: true}` for a shell in the OS home folder, titled "Home", with no project or ticket, 422 when combined with either). The terminal, notification and log routes are for the user only; an agent session gets 403 |
| `proxy` | streaming reverse-proxy transport for trusted Web UI forwards; shared TLS pools, credential filtering and redirect/cookie rewriting; browser auth/routing belongs to `server` |
| `relayhost`, `relayproto` | outbound encrypted relay lifecycle, durable private identity/device trust, one-slot pairing and revocable callback capabilities; `server/relay.go`, human `omo relay` commands and [host integration interfaces](wiki/relay.md#consumer-interfaces); no new inbound listener |
| `relayserver` | standalone `cmd/omo-relay`; default client-id/optional-password admission or `-pairing-mode oidc -oidc-config <file>`; public provider discovery, browser code/PKCE sign-in, private one-use native handoffs and expiring relay-instance credentials. `Server.Authenticate` validates admission and returns a stable issuer/subject HostID; OIDC sockets and notification GETs enforce that route and credential expiry. Human `omo relay connect [--provider ID]` discovers mode, completes the native handoff and saves private admission before enabling; endpoint key/PIN trust remains separate. [Configuration and wire contract](wiki/relay.md#oidc-provider-sign-in) |
| `transport` | socket / named pipe endpoints and dialers |
| `service` | lifecycle of the one server process |
| `apiclient`, `cli` | `omo ai` and the human commands; `apiclient.NewWithTransport` with `HandlerTransport` serves a client's requests in process through a handler (the socket handler) |
| `aicmd` | the one definition of every `omo ai` command (path, help, input struct with `arg`/`flag`/`text` tags for the command line and `json`/`jsonschema` tags for MCP, which agent sessions see it as an MCP tool or that it is the command line's only, `Run` over an `apiclient.Client` answering text and the route's JSON); `cli` builds `omo ai` from it. `ticket update --base-branch PROJECT=BRANCH` (repeatable; MCP `ticket_update.base_branches`: an array of the same strings) sets only the named projects' bases through the board's existing placement rules. Guards: `TestCobraTreeMatchesCommands` (cli), `TestEveryCommandIsAToolOrCommandLineOnly`, `TestInputsAreValid` (aicmd), `TestRoleFilterMatchesRoutes` (server) |
| `engine` | runs inside the server: a pure planner (`plan`) turns one `board.EngineSnapshot` into actions (end sessions, start agents, merge, clean up) on every board change, process exit and 30-second health tick; starts, failure counting (three failures of one agent slot flag the ticket), notifications, `omo ai ready`/`wait`, merges, export, cleanup, hand-in guard, health checks, graceful stop and recovery at start; new work waits for `limits.tasks` / `limits.stories`, counted from the board on every pass (a ticket holds its slot from In Progress until Done, whatever its agents do; `omo ai wait` frees nothing; the CEO never counts) |
| `agents` | agent processes in terminals (`PTYRunner`), their environment, start-prompt delivery, notifications, the registry; ends leftovers of a crashed run |
| `prompts` | the default role and message prompts (`defaults/*.md`, text/template), rendered with `Render`; `Check`, `Preview` and `RenderBounded` (limits on template size, output size and time) are used for prompts a user edits |
| `gitops` | git without touching the user's checkout: merge commits built with `merge-tree`/`commit-tree`, branches advanced by `merge --ff-only` or a checked `update-ref`, worktree helpers, bounded diffs (`diff.go`; `BranchDiff` takes the base as a full ref, `BranchRef(name)` or `RemoteBase.Ref`). omo hands git a branch as its full ref (`refs/heads/<name>`), never as a bare name, which git would resolve to `$GIT_DIR/<name>`, `refs/<name>` or a tag first; the one exception is `git worktree add <dir> <name>`, which checks `refs/heads/<name>` first. `RevParse` and every commit lookup refuse a `refs/heads/<name>` revision whose name carries revision syntax (`main~3`), so a stored name never resolves to another commit; a base branch a user or agent sets must be a local branch of the project's repository (`board.Environment.BranchExists`). `BranchFileContext`/`WorktreeFileContext` give a single file with more context (`ErrTooLarge` past `MaxSingleFilePatch`). Git runs in an agent's worktree only through `resolve.go` (`inWorktree`), which takes the git directory from the project repository's records and sets `GIT_DIR`, `GIT_WORK_TREE` and `GIT_CEILING_DIRECTORIES`, because the worktree's own `.git` file is writable by the agent. `(*Git).command` is the only place that starts git (`guard_test.go` fails otherwise) and refuses a command that could find a repository inside the worktrees folder. `gitfile.go` checks that a worktree's `.git` is the file git wrote (`ErrForeignGitFile`) |
| `fakeagent` | scripted stand-in for an agent CLI, run as the test binary (`OMO_FAKEAGENT=1`); used by the engine, server and end-to-end tests |
| `e2e` | end-to-end tests only: a real server and engine, the fake agent as real processes, real repositories |
| `webterm` | web terminal core; the engine serves agent terminals and user shells through it |
| `userterm` | the user's shells in the board: `DefaultShell` (the account's login shell from `/etc/passwd`, `getent` or `dscl`, then `$SHELL`, then `/bin/sh`; tests of other packages replace the account lookup with `SetAccountShell`), the setting `ui.terminal_shell` (`Options.Configured`, `ResolveShell`; a shell that cannot be found refuses the terminal with `ConfiguredShellError`, never another shell), a manager that opens a shell in a project folder or a ticket's worktree (16 running at most), keeps its output for replay, and holds the ticket's worktree until the last shell in it ends. The environment of a shell has no `OMO_AGENT_ID`. A ticket shell is refused unless the folder is the worktree omo made and its `.git` is the gitfile git wrote |
| `session` | terminal processes, transcripts, environment merging |
| `processtree` | shared contained launch: Windows roots start suspended, join a kill-on-close job, then resume; also owns the Windows ConPTY backend. Plugins, MCP stdio/header commands, Git and environment hooks use this boundary; its structure guard audits direct starts. Unix keeps pre-exec process groups and PTY sessions |
| `childenv` | the base environment of every program omo starts (agents, CEO, export jobs, git, plugin programs, usage helpers, user shells): omo's own without the variables that tie a program to the IDE or terminal session omo was started from (`TERM_PROGRAM`, `VSCODE_*`, `CLAUDE_CODE_SSE_PORT`, `TMUX`, ...); the agent and profile environments are laid over it. `guard_test.go` fails on `os.Environ` elsewhere and on a started program without its own `Env` |
| `agentcli`, `claudetrust`, `names`, `filelock` | per-CLI launch preparation (`agentcli.Supported`: claude, codex, agy, gemini; Codex and Antigravity trust the worktree through launch arguments, Gemini through a variable), folder trust for Claude, agent names, file locks; guard tests fail when a supported program lacks a catalog entry, a start adapter, settings validation or a choice in the web's profile form |
| `textsafe` | the characters omo never shows or prints as they are (controls, bidirectional and invisible characters); `web/src/components/ui/visibleText.ts` escapes the same set, both tested against `internal/textsafe/testdata/hidden.json` |
| `luabox` | the only way omo runs Lua (`archtest` fails on a Lua state anywhere else): a sandbox without shell, file or loader functions, with limits on time, memory, output and array size, a bounded HTTP helper (https anywhere, http to localhost only, same-host redirects, 8 calls) and a redactor that replaces secrets by `[redacted]` and escapes hidden characters |
| `usage` | usage scripts: `Run` (a fresh `luabox` per run with the helpers `read_file` (through `homefile`), `env`, `keychain`, `codex_refresh`, `agy_usage` (runs the profile's `agy -p /usage --output-format json` with what `env` sees; `RunOptions.AgyUsage` replaces it in tests), `rate_limited`), `Check`, the shipped `claude`, `codex` and `agy` scripts (`defaults/`), the pure `Evaluate` (a model is `ok`, `soft`, `hard`, `unmetered` or `unknown`; `ModelUsage.note` is set only when none of a model's listed windows was reported (a missing window of a partly reported list is ignored)) and the `Tracker` that runs each account's script on a timer and keeps `run/usage.json` |
| `skillsets` | one shared read-only checkout per skill set in `<home>/skills/<name>`, fetched only through `gitops.FetchSource`; `Text` is the one filter (`ForRole`, the set's `paths` through `Find`) that gives skill sets to every role's prompt |
| `forge` | reads a project's remote (`Parse`), builds the `gh`, `glab` or `tea` command line for an export job (every value single-quoted; omo never runs these tools) and checks a reported pull request address against the pushed remote (`CheckAddress`) |
| `plugins` | the plugin runtime: one global scope, one queue and goroutine per plugin, command and Lua hooks on `luabox`, manual actions, log, per-plugin store (`internal/db`); `omo.agents`/`omo.send_to_agent` reach the running agents through `Options.Agents` (the server's `pluginAgents`, by terminal id, delivering with `Engine.Notify`, the engine's own notification path) |
| `pluginmanager` | installs, updates and removes plugin trees below `<home>/plugins` from a git source (fetched through `gitops.FetchSource`, validated before the swap, the earlier tree kept on failure; `Check` refuses a bad name, source, subpath or ref before anything is fetched); `catalog.go` reads omo's plugin list (`FetchCatalog`, `ParseCatalog`, `TagOf`, `Acknowledged`, `CatalogFromEnv`) |
| `codexauth`, `selfupdate` | Codex login refresh (used by the `codex_refresh` helper), self-update |
| `plugins/` (top level, no Go code) | omo's plugin list (`index.yaml`) and the official plugins (`pushover`, `discord`, `pause-notice`, `pull-base`, `push-merged`, `vscode`); the release workflow copies the folder to the `release` branch, from which they are installed like any git source; `archtest` fails on a Go file there |
| `archtest` | structure guards: `TestPackageBoundaries` (the test-support packages `fakeagent`, `fakemcp`, `gittest`, `testpath`, `testport`, `childenvtest` are imported only by tests and the `web/e2e` helper programs; only `cmd/omo` imports `cli`, only `cli` imports `server` and `oldhome`, only `server` imports `engine`; `api`, `textsafe`, `homefile` and `childenv` import no omo package), `TestRemovedPackagesStayRemoved` (no package of the earlier office-based design comes back), Lua states only in `luabox`, no Go code in `plugins/`, no `omo/` branch prefix rule |
| `mcpserver` | omo's MCP endpoint (`/mcp`): the `omo ai` commands as board tools for agent sessions and the tools of the relayed servers, for the identity bound to each request |
| `mcprelay` | the relayed upstream MCP servers: stdio processes (per agent session or shared), HTTP and SSE connections, sign-in (headers, a header command, OAuth), tools under omo's names (`<server>__<tool>`), calls with timeouts, cancellation and progress, a result over 4 MiB refused; logs in `logs/mcp/` through `homefile.Append`; `fakemcp` is the scripted server of the tests |
| `mcpauth` | clients of `/mcp` that are not agent sessions: personal access tokens and omo's OAuth 2.1 server (metadata, registration, consent through the web app, PKCE, rotating refresh tokens); omo's own sign-ins at upstream servers; inbound secrets stored as SHA-256 hashes |
| `mcpclients` | omo's entry in the agent programs' user-level MCP configuration (claude, codex, agy) and the take-over of their servers, only through the programs' own `mcp add`/`mcp remove`, after a copy in `backups/` |
| `mcpbridge` | `omo mcp stdio`: forwards MCP over standard input and output to `/mcp` on the socket, with the session of `OMO_AGENT_ID` |
| `secreturl` | addresses that may carry secrets (a key in the query, a password): `Display` is the only form omo shows or logs; `Forms`/`Values` feed the redactors |
| `oldhome` | the upgrade from omo 0.11 and older: `Find` lists the old home, offices and worktrees, `Remove` deletes exactly that, `DisableUpdateCheck`; used only by `cli` |
| `gittest`, `testpath` | test support: `gittest.Isolate` keeps tests away from the developer's git configuration; `testpath.Without` hands a started omo a `PATH` without the real agent programs |

Default role prompts reserve supervisor mentions and questions for clarifications and decisions the agent cannot make itself; progress needs no supervisor message, and useful notes may be comments without mentions. Questions only the user can answer go directly to the user (`omo ai ask N --to user` or an `@user` comment), without a CEO or PM relay. The CEO resolves internal coordination, such as dependencies between tickets and contracts between them; the PM coordinates within its story. The blocked-wait reminder and shared CLI/MCP ask help teach the same routing. This includes the CEO on user-supervised tickets. `TestRolePromptsReserveSupervisorNotificationsForQuestions` guards all four roles; omo's own notifications are independent of this prompt rule.

CEO maintenance: shared commands `omo ai project create PATH [--name NAME]`,
`project add PATH [--name NAME]`, `project rescan` and `config reload`
(`aicmd/maintenance.go`, client `apiclient/maintenance.go`) use the
`POST /api/maintenance/repository|project|rescan|reload` routes
(`server/maintenance.go`, access rule `ceoMaintenance`: user and CEO only).
Existing settings routes retain their access rules. The CEO prompt requires
explicit user request or approval for each maintenance operation. Creation
uses `gitops.InitRepository` in a new local folder outside omo's home and other
repositories: no templates, remote or initial commit, existing parent required,
partial work retained on failure. Registration and discovery reuse the settings
store and scanner. Reload uses `Store.Reload`, waits for settings events and
returns `api.SettingsReload` with ignored-file errors; `server.yaml` still needs
a restart. Tests: server `TestMaintenance*`, shared role/route and settings
access guards, CLI `TestAIMaintenance`, prompt `TestCEOChangesSettingsOnTheUsersWord`.

## Frontend (`web/`)

The board is a Vue 3 + TypeScript single-page app (Vite, Tailwind CSS v4, vue-router, markdown-it). `web/` is also the Go package `web`, which embeds `web/dist`; `internal/server/spa.go` serves `/assets/*` with immutable caching and `index.html` for every other non-API path. Packages are pinned exactly; install with `npm --prefix web ci`.

```text
web/src/api/        wire types (types.test.ts compares them with internal/api), client, event stream reader
web/src/auth/       login token: taken from the address fragment, kept in localStorage
web/src/store/      the board store: snapshot, then the event stream only; optimistic moves
web/src/board/      move rules, ordering, badges, filters (pure logic)
web/src/features/   board, ticket panel and its tabs, comments, diff, sidebar, terminal, notifications, top bar, create, projects, onboarding, settings
web/src/locations.ts  ticketLocation, ticketPageLocation, ticketHere, boardLocation, settingsLocation and terminalWindowLocation: the only way to build a ticket, board, settings or terminal-window address
web/src/components/ui/  shared components; web/src/styles/tokens.css holds every colour and size
web/e2e/            Playwright tests against the real bin/omo; web/e2e/seed is the seeding tool
```

- `make web` builds `web/dist`; `make web-check` runs `npm --prefix web run typecheck` and `npm --prefix web run test` (Vitest); one file: `npm --prefix web run test -- <path>`.
- Source guards enumerate at collection and check each source in a separate path-named case, so tree size does not consume one test timeout. Shared declarations/inventories finish synchronously during collection; `web/src/testing/guardSources.test.ts` pins the completion/timing walkers' coverage and bad-source rejection.
- Column headings and mobile tabs show full ticket totals. `TicketList.done_total` counts matching, readable Done tickets before paging in the snapshot transaction; `boardState` keeps that total current from `ticket.moved` events, independently of page/search merges. `useBoardColumns` uses it without filters and keeps visible-count/total when filtered.
- `LiveBoard` keeps the mobile column through `BoardView`'s `activeColumn` model, so returning from a ticket page restores the last selected column after the columns remount.
- `make e2e` builds omo and runs the browser tests (Chromium; `npx --prefix web playwright install chromium` once). One spec: `npx --prefix web playwright test e2e/<name>.spec.ts`. Each test starts its own omo on a temporary home and a free port, paused.
- Development: run omo, then `npm --prefix web run dev` (port 5173) and open `http://localhost:5173/#<token>`; `/api` and `/plugin-assets` are proxied to `OMO_DEV_TARGET` (default `http://127.0.0.1:8090`).
- Which columns accept a drag is computed in the browser (`web/src/board/moveRules.ts`) and checked against `internal/board/testdata/user_drag_targets.json`, which the Go test `TestUserDragTargetsGolden` generates from the real board. A change to the transition rules regenerates it in the same commit: `go test ./internal/board -run TestUserDragTargetsGolden -update-drag-golden -count=1`.
- The seeding tool (`web/e2e/seed`, built by the e2e global setup) writes states the API cannot reach (tickets in progress or review) into a fresh temporary home before omo starts. They are board records only: seeded branches do not exist in the repository, and omo ends seeded agent sessions when it starts.
- Terminals use xterm.js (`web/src/features/terminal/`). `LazyTerminal.ts` loads it as its own chunk, so the entry chunk holds no xterm code; every consumer imports `LazyTerminal`. A websocket offers the subprotocols `omo` and `omo-token.<token>`; the token is never in an address. With `ui.terminal_right_click_paste` (off by default) a right click pastes the clipboard (`guardContextPaste` in `terminalPaste.ts`, cleaned like any paste) instead of opening the context menu, except while the terminal is locked (read-only agent terminal, held, ended) or the browser cannot read the clipboard. Pasted and dropped text is cleaned first (`terminalPaste.ts`: control characters and escape sequences are removed, so `ESC[201~` cannot end bracketed paste early). Dropped files, and pasted files without text, are images for the program: `TerminalView` uploads them (`uploadTerminalImage`) and pastes the paths (`terminalImages.ts`: `isImageFile`, `shellQuote`, `pastedPaths`); other files get a note. The clipboard (`terminalClipboard.ts`): OSC 52 is only ever a set (`parseOsc52`: base64, UTF-8, 1 MiB; a `?` query is never answered), taken within 5 s of the user's key or pointer press in that view and never while history replays; `writeClipboard` tries `execCommand('copy')` (any address, needs a gesture) then `navigator.clipboard` (secure contexts); a refused copy waits as "Copy selection" in the screen's corner and goes on the next key or pointer press. `clipboardKey` maps Ctrl+C with a selection (copy, then clear), Ctrl+Shift+C, Ctrl+Insert (copy) and Ctrl+V, Ctrl+Shift+V, Shift+Insert (the browser's paste); not on a Mac. Only `TerminalView.vue` makes an emulator (`TerminalView.test.ts` fails otherwise), so every view behaves the same. A terminal link whose text is not its address asks for confirmation before it opens.
- The ticket has two views over the same parts. The panel (`TicketPanel.vue`, over the board, `/<n>`) and the page (`features/ticket/page/TicketPage.vue`, `/ticket/<n>`, route `ticket-page`, lazy, shown in the board's place with the top bar's "Back to board") share `useTicketView.ts`, `TicketHeader`, `TicketDescription`, `TicketTabs` (`overview` mode for the page: tabs at the top with a first tab Overview, content filling the height) and the tab components. A tab that lays itself out differently reads `useTicketLayout()` from `ticketLayout.ts` (the page provides `'page'`): the Diff tab shows `DiffBrowser` (folder tree at the left, one file at a time; `useDiff`, `DiffFrame` and `DiffFileView` are shared with the panel's stacked `DiffView`) and the Agents tab gives its terminal `fill`. Keys `p` (panel and page, one for the other) and `b` (page to board) live in `viewKeys.ts` and stay out of fields, searches and terminals (`typing`). `ticketHere(n, here, keys)` is the one place that picks the view a ticket link opens (a page from a page, otherwise the panel); every `TicketLink` carries the page address as its `href`. The page's details column state is in local storage under `omo.ticketPage`. `locations.guard.test.ts` also fails on a hand-written `/ticket/…`. The setting `ui.open_tickets_as_page` (general settings, off by default, `UISettings`) decides which view a plain click opens from outside a ticket view: the one rule is `ticketHere(n, here, keys, asPage)` in `locations.ts` (from a page: a page; from a panel: a panel; elsewhere the panel, or the page with the setting), and every click handler pushes `openTicketLocation(store, …)` (`features/ticket/openTicket.ts`, reads the board store's general settings); `locations.guard.test.ts` refuses a push of a location function or a call of `ticketHere` outside them.
- Agent terminals (`targetOfSrc(src).kind === 'agent'`, the CEO's too) are read-only by default and have a message box below them. Read-only (`terminalWritable.ts`, kept per terminal id in session storage; the toggle `[data-terminal-mode]` sits next to the pop-out button) blocks only what types: the emulator's key handler returns false, text events (`keypress`, `beforeinput`, `input`, composition) are stopped in the capture phase, paste and dropped files are refused. It never uses xterm's `disableStdin`, which would also drop the mouse reports and the wheel-to-arrow keys of full-screen programs; those pass through `onData` as ever. User shells stay writable and have no box. `TerminalDraft.vue` is the box (Enter sends, Shift+Enter newline; Send stretches with the field as it grows and shrinks; shown unless the process ended or `readonly`); `draftStore.ts` keeps each terminal's draft (text with `[image N]` markers and attachments at character offsets) in local storage under `omo.terminalDrafts` and builds ordered paste parts (`messageOf`: cleaned text and quoted image paths in marker order); selected replacements and deletions remove whole markers and their images, collapsed insertions inside a marker snap after it, and uploads reserve their paste position before awaiting the server; `terminalUploads.ts` is the one image check and upload shared with `TerminalView`. A message goes out through `TerminalConnection.sendMessage`: one websocket text frame `{type:'message', id, parts, keys:'\r'}` (each part is plain text or a quoted image path; legacy `text` frames still work; a frame with an id that is not positive is dropped) answered by `{type:'message-ack', id, error?}` (30 s: no answer rejects; no open connection rejects at once; nothing is queued for a later connection). Server side `webterm.Terminal` queues it in the input queue behind earlier input, cleans each part (`cleanMessage`: control characters out, line breaks as CR) and wraps each in its own bracketed-paste markers when its mode tracker says the program has 2004 on at the moment of writing (never decided by the browser's emulator, whose state lags a reconnect), and writes it through the process's `Messenger.SendMessage` (the agents' `terminalAdapter` → `Session.SendPartsAndKeys`, under the session's input lock like omo's own notification lines, and it counts as typing for the notification hold-back), so notifications, prompts, direct typing and other viewers cannot split the message; for Claude, `agentcli.PasteReady` recognizes standalone image-path pastes and waits for a new image chip (or the path echoed after a failed read) before the next part or Enter, within one 20 s image-wait budget; device-query replies may pass between complete pastes while waiting so the output pump stays responsive; an unconfirmed image stops the message before submission; a single left click on a read-only agent screen focuses its draft after xterm handles the click, writable screens keep xterm focus, and drags and the scrollbar retain their behavior; a failed message is answered and the connection stays. The fake agent's `OMO_FAKE_BRACKETED_PASTE=1` (`pasteComposer`) reads a paste as one line (breaks shown as `⏎`); `omoOptions.agentEnv` passes it in browser tests, which switch an agent terminal to writable first with `makeWritable` (`e2e/support/terminal.ts`) before typing into it.
- One place holds a terminal (server side, `webterm.WithLocationRule`; setting `ui.terminal_multiple_locations`, off by default): a websocket names its page with the query `location` (`terminalLocation.ts`, a random id per page load; one without a valid one is never restricted). The first location to attach holds the terminal; another one is attached as held: it gets `{"type":"held"}`, no output, and its input, messages and size are ignored. `{"type":"takeover"}` makes that connection the holder: it gets `{"type":"control"}` and the whole replay as on a new attach, and the old holder gets `held`. A reconnect of the holding location replaces its old connection; a held connection follows a process that ended (its history shows). The setting is read on every attach. The web: `ConnectionState` `held`, `TerminalView` shows `[data-terminal-held]` with "Take over control" (`connection.takeOver()`), takes no input while held. "Bring it back" arms the page that clicked it (`popouts.consumeBroughtBack`, cleared after the flush): that view's first connection (`takeOverIfHeldOnAttach`) answers a `held` that is its very first frame with a takeover, because the popped-out window's connection may still be closing; never a later connection, and never a `held` after a replay began. The in-window rule of `viewers.ts` stays: it decides which view of a window holds the page's one connection.

A terminal can open in a window of its own: route `/terminal/:kind(agent|user)/:id` (`TerminalWindow.vue`, lazy, shown by `App.vue` in place of the board; the CEO uses its agent terminal id). `TerminalView` has the pop-out button (props `popout`, `windowKind`, `autofocus`, slots `lead`, `trail`; hidden for an ended terminal, in the window itself and below 768 px). `popout.ts` keeps the windows apart: one BroadcastChannel `omo.terminal-windows` ("here" on load and every 2 s, "gone" on `pagehide`; a window silent for 6 s counts as gone) and `window.open` with a fixed name per terminal; while a window holds a terminal, `LazyTerminal` shows `TerminalOut` (the placeholder with "Bring it back") and the main window holds no socket. The login token never goes in the address: a window reads it like any tab, or with blocked storage asks its opener over `postMessage` (`windowToken.ts`). Its size is remembered under `omo.terminalWindow.size.<kind>`.
- A window omo reserves or opens blank (a forward's tab in `openForward.ts`, a terminal's pop-out in `popout.ts`) gets a loading page with a spinner through `components/ui/loadingScreen.ts` (`showLoadingScreen`: built with DOM calls, never `document.open()`, which would give the tab the opener's address and break the `about:blank` reservation checks; marker `data-omo-loading` makes it idempotent; colours and font are the board's tokens read from the opener). The omo ui's own windows start with `ui/src-tauri/src/loading-screen.js`, the same page with colours written out. The page stays until the navigation to the real content commits.
- Searched choices: `components/ui/SearchPicker.vue` (a button opening a combobox over a list, `searchPick.ts` for the matching) is used for the board's project filter and the Terminals tab's "New terminal" (with "Home folder" first); `features/create/ProjectPicker.vue` gets a filter field above about 8 projects.
- The sidebar (`features/sidebar/`) has the CEO, Agents and Terminals tabs plus plugin-owned tabs (`omo.addSidebarTab`, `features/plugins/PluginSidebarTab.vue`); below 768 px it is a sheet opened from the top bar. It never starts a CEO unless the user activates the CEO tab or its Start button. The tab stops the CEO (`POST /api/ceo/stop`, `engine.StopCEO`): the newest CEO session ending with `end_kind = user` is the stopped state (`engine.CEOStopped`, `GET /api/ceo` → `{stopped}`), so it holds across restarts; while stopped, a choice of the tab and agents' mentions (`apply`, `startDeferredCEO`) start nothing, and only the user starts it (Start, new session, the user's own `@ceo`). Its model picker (`CeoModel.vue`, `ceoModel.ts`) writes the CEO role's model list (`PUT /api/roles/ceo` with the one chosen model, assignment kept) and offers "Restart now" while the running CEO uses another model. A ticket panel (`TicketPanel.vue`) on a wide window covers only the board's area (it lives in the shell's `main`, which is positioned) and is not modal: the sidebar and the top bar stay usable, the focus is not trapped, Escape closes it only with the focus inside, and only the columns under it are `inert` (`LiveBoard`); below 768 px it is a modal full-screen dialog as before. Within a window one view of a terminal is live, the one opened last (`terminal/viewers.ts`); another view of the same terminal shows `TerminalOut` with "This terminal is shown in …" and "Show it here", and gets it back when the live view goes.
- Plugin gates (`ticket.gate`, see Plugins in the wiki): `board/gates.ts` (`heldGates`, `holdSummary`, `holdNotice`, `gateTarget`, pure) words a ticket's gate; `badgeFor` shows it ("held by <plugin>", or "waiting for a plugin") before waiting-for-ticket badges, and `dragTargets` refuses the column a held move goes to with those words. `boardState.applyEvent` replaces the ticket from `ticket.held|released|refused|overridden|hold_cancelled` like `ticket.updated`. `useMoves` turns the gate events and a move that ends held into the card's notice; `features/ticket/gateNotes.ts` (`useGateNotes`, started by `LiveBoard` and the panel) remembers the last refusal per ticket in memory until the next gate event. `TicketGate.vue` (in `TicketActions`, so panel and page) lists each plugin's state, reason and choices (a choice runs `runPluginHook` from `pluginActions.ts`, the same path as a plugin's ticket action) and `gateActions.ts` registers Continue anyway… and Cancel move… (both ask first; `overrideGate`, `cancelGateMove`). `e2e/plugin-gates.spec.ts` runs it against a real gating plugin.
- Notifications (`features/notifications/`): the bell lists what waits for the user and mentions. Desktop notifications are off until the user switches them on in that browser.
- Ticket, ticket-page, board, settings and terminal-window addresses are built only with the functions of `web/src/locations.ts` (`ticketLocation`, `ticketPageLocation`, `boardLocation`, `settingsLocation`, `terminalWindowLocation`). All keep the board's filters; `tab` and `comment` belong to one ticket, so only the ticket functions carry them (the keys given), never the board, settings or another ticket; `locations.guard.test.ts` fails on a hand-built one.
- Parts that are fetched when first shown (the settings view and its pages, the terminal, some sidebar tabs, the folder picker) go through `lazyComponent` or `lazyRoute` in `components/ui/chunkFailure.ts`, so a failed fetch (omo updated while the tab stayed open) shows a message with Reload; `lazy.guard.test.ts` fails on a dynamic import outside them. The entry chunk holds no settings page code.
- The document never scrolls in the board's frame or a terminal's window; panes inside scroll. Every rule with `height: 100dvh` (outside modal dialogs) is `position: relative` and `overflow: clip`, so nothing inside, not even an absolutely placed screen-reader label in a scrolled list, can make the page taller than the window; rows are brought into view with `revealInBox` (`components/ui/scrollBox.ts`), which scrolls only the nearest scroll box, never with `scrollIntoView`. `scroll.guard.test.ts` checks both; `e2e/page-scroll.spec.ts` walks the full-height views.
- On a 401 the app shows the lock screen over the board, which stays mounted (hidden and inert), so unsaved settings edits survive an unlock. Terminals unmount while it is locked.
- Text from agents and other people (comments, diffs, file and branch names, terminal output) is shown through Vue interpolation and `visibleText`; only `features/ticket/markdown.ts` produces HTML.
- Images (`features/images/`): `markdown.ts` lets `omo-image:<uuid>` through as an image target only and renders what its `images` lookup says (a `blob:` object URL, or the alt text with a note). `inlineImages.ts` (`useInlineImages(text)`) reads each referenced image's record, then its bytes with the API client (`getBlob`; the token stays in the header), makes the object URL and revokes it when the text drops the image, on `image.deleted`/`image.expired` and with the view; `DescriptionView` and `CommentItem` use it, and a click opens `ImageLightbox` (`UiDialog`). `imageUploads.ts` and `ImageAttach.vue` ("Add image…", paste, drop) upload through `ApiClient.upload` into the comment composer and the description editor. The page's CSP allows `img-src 'self' blob:`. `visibleText` and `internal/textsafe` use the same set of hidden characters.
- Browser tests make nothing while a spec file loads. Fake agent programs for a test's PATH are `omoOptions.programs` (`{files, git, inheritPath}`, made in `<home>/programs`, `omo.programs`), more repositories go next to the `repo` fixture (`dirname(repo)`), other files in `omo.home`; `fixtureLifetime.guard.test.ts` fails on a module-load allocation (direct, through a helper or in a `describe`), on `tmpdir()`/`process.pid` in a spec, and when `playwright test --list` leaves files behind.
- Browser tests can run real agents: `test.use({ omoOptions: { agents: { developer: script('ready', 'print|hi', 'hang') } } })` gives each role a script for the fake agent, built by the e2e global setup into `web/e2e/.bin/fakeagent`. `web/e2e/support/agents.ts` and `terminal.ts` have the helpers; end such a test with `expectNoAgentProcesses(omo)`.
- The editor and lifecycle plugin specs run on every platform with no conditional. The editor archive's bundled Node is the native `web/e2e/nodeshim` (it runs the test run's Node, named by the `node-target` file next to it; no POSIX shell), the throw-away certificate comes from `web/e2e/testcert` (no openssl), and a test that sets `omoOptions.tlsCA` starts omo from `web/e2e/omoca`: `cli.Explain(cli.Root(version).Execute())` as `cmd/omo`, with only that CA in Go's fallback roots and `x509usefallbackroots=1` (Go reads `SSL_CERT_FILE` on Linux only; certificate checks stay on, `omoca`'s test proves another CA is refused). Only `cmd/omo` and `web/e2e/omoca` may import `internal/cli`. Native Windows and macOS runs of these specs have not been made. Test code never compares paths as text with a hard-coded `/` (`isBelow` in `web/e2e/support/within.ts`; `pathContainment.guard.test.ts`), and never answers "none left" on a platform it cannot inspect (`platformGates.guard.test.ts`): fake agents, fake MCP servers and user shells record their own process ids (`OMO_FAKE_PID_DIR`, `FAKEMCP_PID_DIR`, the shell's startup file) and `recordedProcesses` (`support/process.ts`) asks the operating system about each. Go tests observe a wait as an event (synctest, a pause hook such as `repo-lock-wait`), never as the end of a short interval: `internal/testguard/quietwindow_test.go` fails on a short `time.After`/`time.NewTimer` and on a short `time.Sleep` that does not end a polling loop.
- Browser tests can relay a real MCP server: the scripted fake MCP server (`internal/mcprelay/fakemcp`) is built by the e2e global setup into `web/e2e/.bin/fakemcp` (`FAKE_MCP_BINARY`); it runs only with `FAKEMCP_SERVER=1` in the server's `env`. `web/e2e/mcp-relay.spec.ts` shows how to store one and call `/mcp` with a personal token.
- Every modal dialog is opened and closed through `components/ui/modalLayer.ts` (`showModal`, `closeDialog`; `modalLayer.test.ts` fails on a dialog opened or closed another way), which knows the topmost one: the `Toaster` renders inside it while one is open, because a modal dialog makes everything outside it inert, so a toast's action stays reachable.
- Dialogs that a ticket action opens (Start anyway, a plugin's answer, Open terminal) go through `components/ui/mountDialog.ts` and the `DialogOutlet` in `TicketActions`, so they close with the ticket panel and step aside under the lock screen; `dialogs.guard.test.ts` fails on a separate `createApp`. Usage state comes from `features/usage/usageVerdict.ts`, which mirrors the server's `Evaluate` for one window.
- Controls that share a row are equally tall: `tokens.css` has `--omo-control-h` (40 px: `.omo-btn`, icon buttons, `input.omo-input`, `select.omo-input`, `Toggle`) and `--omo-control-h-sm` (32 px: `.omo-btn--sm`, `.omo-input--sm`, `Toggle` with `size`), and `.omo-compact` (top bar, sidebar head) puts every control inside on the small height. Take a row's or heading's minimum height from these tokens, never from a spacing multiple. `controlHeights.guard.test.ts` fails on a control rule that sets its own height, and `e2e/control-heights.spec.ts` (with `support/rows.ts`) walks the views, their editors, dialogs, image rows and lightbox at 1440 and 390 px and fails on two controls of one row that differ by more than 1 px; a place where it is meant takes `data-height-free="<why>"`.
- Wheels. Chromium's compositor scrolls the box under a trusted wheel itself; when it cannot pick that box on its own it asks the main thread for the target (`FindScrollTargetOnMainThread`), and the wheel's scroll update can then be dropped (nothing scrolls, nothing to wait for; a few percent of wheels under load, also at CPU rate 1). Which boxes need the main thread is not derivable from their style (the same `pre` is fine on a bare page and needs it in the app), so it is found by trace, per box, in a populated state. `web/e2e/support/wheelTrace.ts` (`traceWheels`, `wheelTraceProblems`; unit tests in `src/testing/wheelTrace.test.ts`) records Chromium's `input` trace around a wheel and fails when a wheel hit a main-thread hit test, or the trace is empty, cut short (a span that began and never ended), or lacks the wheel's acknowledgement, the gesture begin, the compositor's updates or the end; it adds no page listener (a wheel listener hides the race). `web/e2e/support/wheelAudit.ts` (`auditWheels`, `scrollBoxesTakingWheelsBadly`; `e2e/wheel-audit.spec.ts` proves the helper on a nested fixture) turns one traced wheel over every scroll box of a scope, off text fields: before each wheel every scroll offset is back where it was, the point is worked out again and checked, and a box below the fold is scrolled into view. Where it runs: `page-scroll.spec.ts` (the walk through the board, ticket page, panel, diff, settings sections, two audit tests per size next to the one that keeps the document still), `wheel-popups.spec.ts` (bell list, project searches, folder picker, description history) and `wheel-states.spec.ts` (populated states: rendered Markdown with a code block and a wide table, a prompt's preview and default text, a script's default text and test log, the MCP copy blocks, a plugin's log, an ended agent's log, the batch removal list). A new scroll box is added to one of them; `scroll.guard.test.ts` fails until a rule that makes a scroll box either has `will-change: scroll-position` or `transform` (what fixed each of the boxes that failed: the board's column body, the ticket panel's scroll box, the image lightbox, the searched pickers' list, the code block of a description, a prompt's preview and default text, a script's default text and test log, the copy blocks, the plan and import file lists, and `.omo-logtext`) or is listed with the audit that cleared it. The wheel specs (`board-wheel`, `ticket-wheel`, `settings-wheel`, `page-scroll`) trace every trusted wheel. Left out, for what the platform does: a text field's own inner scroller always needs the main thread (no style changes that), and many text fields on a page (the Environment settings page, a focused prompt editor) make Chromium ask the main thread about the whole page, so `settings-wheel.spec.ts` checks the wheel there for the page scrolling (`platformMainThread`); a terminal's wheel is xterm.js's own listener. Main-thread stalls of 3, 30 and 300 ms change the outcome of neither the old nor the fixed page, so no delay is injected at the race; the trace of the old page shows the main-thread hit test on every wheel over a column, which is the deterministic proof.
- Only `web/src/api/log.ts` may call `console`; tests fail on literal colours, text below 12 px and border radii outside the tokens.

## Settings

Everything under `/settings/<section>` in the browser (Projects, Agents, Roles, Usage, Prompts, Skill sets, MCP, LSP, Environment, Limits, Review, Plugins, General, Backup) edits the files in `OMO_HOME`; hand edits and the pages see each other. Code is in `web/src/features/settings/`: `SettingsView` (section list and page; below 768 px the list and a page replace each other), `SettingsPage` (title, broken-file notices, Save bar, leave guard), `useSettingsResource` (load, draft, revision, save, conflict handling; one file or one set of keys per resource), `useLeaveGuard` and `askFirst` (the "Leave without saving?" question). A refusal is shown with the server's message under the field named in `details.field`, else in a box on the page.

The open entry of a list page (plugins, MCP servers, skill sets, usage scripts, agent profiles) shows its form in the list's `detail` slot, inside that entry's row; an entry not stored yet gets a last row of its own (`order`), so the form stays in the same row when it is saved (`detailBelowEntry.test.ts`, `SkillSetsPage.test.ts`).

Routes, all in `registerRoutes` tables (`internal/server/settings.go`, `setup.go`, `discovery.go`): `/api/settings` (GET, PUT whole, PATCH by key; `POST /api/settings/branch-preview`), `/api/profiles` (+ `/{name}/catalog-models`, which adds the catalog models a profile lacks), `/api/roles`, `/api/prompts` (+ `/preview`), `/api/projects` (+ `/scan`, `/rescan`, and `POST /batch` with `{ids, action: remove|disable|enable}`, answered per id: `{results: [{id, done, error?}]}`; 422 for a bad action, no or more than 1000 ids or a repeated id), `/api/folders`, `/api/agent-setup/detect`, `/api/settings/agent-env/check`. Who may call: only the user may call all of them, except `GET /api/projects` and `GET /api/models`, which agents may call (models: only the selectable ones). Every other settings route answers an agent session 403, because prompts, environments, profile commands and arguments are code that runs as the user. A route cannot be added without a rule (`userOnly`, `agentRead` for GET, `agentWrite` for a write agents may make within the board's rules: the image upload and the removal of a project from a ticket): `registerRoutes` panics on a row without one, and `TestNoGuardedRouteOutsideTable`, `TestSettingsRouteTableAccess` (which walks every row, the image rows with paths inside each role's scope), `TestImageRoutesInTable` and `TestAgentReadsNoCodeExecutionSettings` pin it. Dedicated maintenance routes use `ceoMaintenance` for the user and CEO, without opening other settings routes.

Branch names: the general setting `branches.template` (default `omo/{slug}`; Settings, General, "Branch name template") names a new ticket branch. `internal/branchname` owns the rules (and `Fold`, `Same`, `Below`, `In`: every decision whether a branch name is taken, protected, recorded, checked out or a ticket's own compares names case-folded on every system, because macOS and Windows keep `Fix` and `fix` in one file; `internal/gitops/branchcompare_guard_test.go` fails on an exact comparison in `gitops` and `engine` not marked `exact:`): placeholders `{slug}` (the title slug, `ticket` when empty), `{number}`, `{type}`, `{project}`, `{host}`, `{user}` (all slugged), anything else literal; `Check` (used by settings validation on load and on PUT/PATCH, field `branches.template`) refuses an empty template, an unknown placeholder (named), one without `{slug}` or `{number}`, and literal text that breaks git's ref rules, is not printable ASCII, starts with `refs/`, gives `head` or a name ending in `_head` (any case) or can exceed `MaxName` (200); `Expand` checks the final name again. `POST /api/settings/branch-preview` (`{template}` → `{branch, error}`, userOnly) answers the name for an example ticket by those rules; the General page shows it while the user types. `engine.BranchName(tmpl, vars, exists)` adds `-2`... to a taken name; `starter.cut` picks the name and creates the branch inside `gitops.Git.AddWorktreeNewBranch`, under the repository lock. Taken: a local or remote-tracking branch of that name or below it (`name/...`), a branch recorded on any ticket of any project in the same repository (same common git directory, `gitops.SameRepository`; a project omo cannot resolve counts; `Board.RecordedBranches`, `engine.recordedBranches`), the base branch, the checkout's branch, main, master and each remote's default branch (`gitops.ProtectedBranches`); a branch that is a folder of the name (`a` for `a/b`) stops the start with a message (`gitops.PathConflictError`). `AddWorktreeNewBranch` checks the name again (`git check-ref-format`, not existing) before git runs, creates the branch with a create-only `git update-ref refs/heads/<name> <base> ""` (a branch someone made meanwhile makes it fail and is left alone) and then checks it out with `worktree add <dir> <name>`; `NewBranchError.Created` is true only when that ref update succeeded, and only then is the branch removed (compare-and-swap at the base). Nothing parses a branch name, and no rule depends on its shape: `engine.checkOwnBranch` is the one check before omo pushes (export) or deletes (cleanup, cancel) a ticket's branch: it must be the branch recorded for that ticket and project alone across the projects of the repository, not its base and not a protected branch; `gitops.PushCommit` also refuses main and master, the remote's default branch, and a remote branch of that name at a commit omo did not push there (`ErrForeignBranch`). A recorded branch is never renamed.

Merge modes: `merge` or `squash` (the engine knows no others). `merge_defaults: {story, task, story_task}` in `settings.yaml` (all `merge`; field errors `merge_defaults.<kind>`) and a project's `merge: {story, task, story_task}` (`""` is "use the global default"; field errors `merge.<kind>`). The project answer carries `merge` and `effective_merge`. The engine reads `settings.MergeModeFor(project, type, inStory)`; a squashed ticket gets the title "<title>" (a merge commit "Merge: <title>"; no commit message or pull request text holds a ticket number) and its squash commit is recorded in `run/engine-pins.json` under `squashed`.

Recorded diffs. When a ticket is merged or pushed for export, each project with a branch records the two commits its diff runs between (`ticket_projects.start_commit`, `end_commit`, `range_round`, schema version 6; `board.RecordCommits`): the merge base of the reviewed commit with the branch it goes into as that branch is then (the base the Diff tab compared with: the base branch, or the story's branch for a task of a story) and the reviewed commit. The merge records them per target while it builds the merge (`merger.record`; a retry keeps the start of a target that already holds the work), the export when it pushes a project (`prepareExport`) or leaves it out (`settleExport`). `board.setColumn`, the only writer of a ticket's column (`TestOnlySetColumnWritesTheColumn`), refuses Done as completed or exported (409) while a project with a branch lacks them for the current review round (`checkRecorded`), so no way to Done can skip them; a cancelled ticket and a task without a project record none. The commits are kept alive by refs of omo's own, `refs/omo/tickets/<n>/<commit id>` (`gitops.KeepCommits`, created once the target holds the work or the push went out, synced when a project is removed from the ticket; tickets are never deleted): outside `refs/heads`, `refs/tags` and `refs/remotes`, so branch listings, name and ownership checks and the unreferenced-commit check ignore them, and never pushed (an export pushes one refspec). They survive a squash, the branch's deletion and `git gc --prune=now`. `api.TicketProject.start_commit`/`end_commit` answer them while awaiting an exported merge and for a done ticket (not cancelled), `omo ai ticket show` prints `diff commits (<project>): <start>..<end>`, the Branch field shows them shortened and says "Deleted after the merge" for the branch omo forgot. The diff routes serve a done ticket from them (`gitops.RangeDiff`, `RangeFileDiff`, `RangeFileContext`; `api.ProjectDiff.recorded`, no uncommitted changes, no remote base); commits the repository lacks give the state `commits_gone`, a missing project `project_unavailable`; a done ticket without them (done before omo recorded them) says so in its message or `branch_gone` state.

Profiles: `DELETE /api/profiles/{name}` answers 409 `in_use` with `details.roles` while roles list its models; `?detach=true` takes them out of those roles first and answers `{detached: [{role, models}]}` (the Agents page asks a second time naming the roles). Open tickets on one of its models refuse both, without `details.roles`.

Revisions: `GET` answers carry a `revision` (16 hex characters of the file's SHA-256; `"0"` when the file does not exist). A write from the browser sends it as `If-Match: "<revision>"`; the store re-reads the file under its locks and answers 409 `stale_settings` when it changed on disk, also inside the poll interval. `If-Match: "0"` on a profile means create only. No header means no check (the CLI and API clients). A hand edit found while writing is loaded and announced with `source: "disk"` in `settings.changed`; the pages show "Changed on disk" for it.

Language-server configuration: `api/lsp.go` exports `LSPSettings`, `LSPServer`
and `LSPFileSelector`; `General.LSP` lives in `settings.yaml` and the existing
user-only settings GET/PUT/PATCH flow. Defaults: `servers: []`,
`debounce: 500ms` (0s–1m). How issues reach an agent is `Profile.LSPDelivery`
(`lsp_delivery` in the profile file: `""` automatic, `chat` always chat even
with an active MCP listener, `mcp` never typed, validated in `settings/profiles.go`;
the engine reads it from the session's profile by name when it tells a report, so
changes apply at once; the old `lsp.force_chat` key in `settings.yaml` still loads
(`decodeGeneralLegacy`, `settings/legacy.go`): listed programs set `lsp_delivery: chat` on
their profiles that have none, and the file is rewritten without the key, also for
imports); the LSP page lists every profile with a select that PUTs
the profile (`LspProfileOverview.vue`) and keeps no setting of its own. The guided
setup is `internal/lspsetup` (catalog of common languages, `Detect` only looks names
up) behind the user-only `POST /api/settings/lsp/detect`, shown by `LspSetup.vue`. Named stdio registrations have explicit
enablement, command/args/literal env, ordered `{pattern, language_id}` selectors,
and opaque JSON objects `initialization_options`/`configuration`. The cwd is
always the managed worktree root; there is no install or cwd option. First
matching selector wins: case-sensitive `path.Match`, slashless against the
basename at any depth, otherwise against the slash-separated worktree-relative
path; no **, backslash, colon or empty/dot/parent components. Validation and
deep copies are in `settings/lsp.go`; the same settings revision, last-valid
state, event and backup/import machinery applies. PATCH still rejects null
settings but permits null inside the opaque JSON objects. `internal/lsp` implements the worktree runtime: engine startup validates
recorded Git worktrees, attaches sessions (all PM worktrees), and releases
servers/pollers on failed starts, session ends and shutdown. `Engine.LSP()`
exposes `Manager.Worktrees`, `Snapshot`, `Ignore` and `Subscribe` for delivery;
`Report` carries worktree, eligible sessions and stable `Issue` identities with
relative files and zero-based UTF-16 locations. Push, document/workspace pull,
refresh and registered dependency watchers feed baseline/diff/debounce state.
Ignored issues remain inspectable but leave pending/future batches. New
attachments receive no replay. Oversized/unreadable selected files are logged
and skipped individually; pull RPC errors retry without stopping the server.
Group cleanup runs once across startup failure, cancellation and natural exit.
The lazy `lsp/LspPage.vue` uses `useGeneralForm(['lsp'])`
and the shared SettingsPage save/discard, leave guard, revision conflicts and
hand-edit notices. `LspServerEditor` edits registrations and ordered selectors;
`LspJsonField` keeps invalid JSON text local and blocks Save until it is fixed,
discarded or its registration is removed.
Delivery (`engine/lspnotify.go`): the engine subscribes to the manager and a
queue goroutine tells each `Report.Sessions` entry once, over its confirmed MCP
notification stream (`Options.Listeners`, the server's `mcpserver.Listeners`)
unless the session's profile has `lsp_delivery: chat` (with `mcp` nothing is typed), and otherwise through
`Engine.Notify` (chat / `omo ai wait`). `Listeners.Notify` is true only when an
established stream took the write; a stream is registered at its `GET /mcp`
with `Accept: text/event-stream` as an agent identity (`mcpserver/listen.go`),
sends a probe notification (one-time token) after its opening line and counts
as confirmed only once the agent returned that token through `omo ai lsp
confirm TOKEN` / tool `lsp_confirm` (`aicmd/lsp.go`, `POST /api/lsp/confirm`,
`Listeners.Confirm`, route rule `agentWrite`); it is gone on disconnect, write
failure or a 5 s write timeout, and a new stream is probed again (stale tokens
confirm nothing). Notifications are JSON-RPC
`notifications/message` (logger `omo`, level `error`). The stdio bridge
(`mcpbridge/listen.go`) holds that stream for its session only after its
client sent `logging/setLevel` (a protocol version without it never listens), and forwards each notification with
`ServerSession.Log`. Using tools, `Seen`, injection or capabilities never
confirms a listener. `omo ai lsp ignore ID` / tool `lsp_ignore` (`aicmd/lsp.go`,
`POST /api/lsp/ignore`, route rule `agentWrite`, `Engine.IgnoreLSPIssue`)
suppresses an issue of the caller's own worktrees (developer, reviewer, PM).
Checks: engine `TestLSP`, mcpserver `TestListener`, mcpbridge
`TestBridgeForwardsNotifications`, server `TestLSPIgnore`/`TestMCPNotificationStream`.
Full schema and bounds: [Language servers](wiki/settings.md#language-servers).
Focused checks: settings `TestLSP`, server `TestLSPSettings` plus existing
settings/revision/null/access tests, homezip `TestRoundTrip`, web API contract
and TypeScript checks, plus focused LspPage, settings navigation and resource
tests. Runtime: `go test ./internal/lsp`, engine `TestLSP`,
and existing engine lifecycle checks; fake stdio processes only.

Settings writes enforce each section's read limit on the final encoded bytes
in `Store.writeFile`, before disk or active state changes. YAML expansion and
combined registrations can exceed a file's bound despite passing individual
field limits; `TestSettingsWriterRespectsEverySectionReadLimit` guards every
section and `TestLSPRejectsOversizedYAMLBeforeChangingSettings` guards both
general write entry points.

Reading files: every read of a file in the home goes through `internal/homefile` (see the package map), with a limit per kind of file (settings and project files 1 MiB, prompts 256 KiB, `server.yaml` 64 KiB, the token 4 KiB). A link, a named pipe, a device or a file over its limit is refused, so a bad file in the home cannot hang the poll or fill memory. Windows read handles share deletion as well as reads/writes, so an in-flight reader can coexist with a file replacement; opened-file identity and reparse-point checks still apply. Directory renames still require child handles to close on Windows: plugin runtime loads, public asset reads and installation-record reads share a tree read lock with the installer, which holds the write lock from activation through settings commit or rollback. Fetching and staging happen outside that lock.

Workspace folders (`workspace_roots` in `settings.yaml`: `path`, `max_depth` 1 to 16 with default 4, `ignore`) are searched by one scanner goroutine in `internal/server/discovery.go`: at start, every `rescan_interval`, when the roots change and on "Rescan". A folder that contains a `.git` directory is a repository and becomes a project (named after its path below the root, enabled); folders inside a repository are not searched. Skipped: links, folders that match an ignore pattern (default `node_modules` and `.*`), the omo home and its `worktrees` folder, and folders beyond the depth or the visit, time and per-folder limits (the report says what was cut). A found project can be switched off but not removed while its folder lies under a root; an ignore pattern is the way out. `POST /api/projects/rescan` answers the report; `projects.scanned` is its event.

First start: when `settings.yaml` does not exist and `profiles/` holds no file, the real `omo` (not tests) looks for `claude`, `codex`, `agy` and `gemini` on `PATH` (`detectAgentsAtFirstStart` in `internal/cli/server.go`, pinned by `TestFirstStartDetectionSwitch`) and writes one profile for each program found, plus role assignments for roles with no models. The profiles start the program with its flag that skips permission prompts (`--dangerously-skip-permissions` for Claude Code, `--dangerously-bypass-approvals-and-sandbox` for Codex, `--dangerously-skip-permissions` for Antigravity, `--yolo` for Gemini; Google now recommends its Antigravity CLI `agy` in place of Gemini CLI, and omo supports both); only the bare command name is stored and `PATH` is searched at each agent start. The Agents page has "Detect agent programs" for the same on a later day, and says what it wrote. A model with `selectable: false` (Claude `fable`, for the CEO) is only kept out of what agents may choose for tickets; a role can use it. The browser test harness writes a comment-only `settings.yaml` after the first start of its temporary home, so a CLI on the test machine never becomes a profile.

Review defaults. `review_defaults` and `when_approved_defaults` have three keys: `story`, `task` (tasks without a story) and `story_task` (tasks in a story; `when_approved_defaults.story_task` must be `merge`). A fresh home: `agent_then_human`, `agent_then_human`, `agent`. The browser picks the entry with `defaultKind` (`features/ticket/fieldRules.ts`); `src/defaults.guard.test.ts` fails on any other index.

Removing a project from a ticket that has a branch there (never its last one: a ticket with a branch does not become one without a project): `POST /api/tickets/{n}/remove-project` (`{project, discard}`; route rule `agentWrite`, in the route table) → `engine.RemoveProject`: `board.ClaimProjectRemoval` checks who (the user; the CEO on tickets it created or supervises), when (Planning, Ready For Dev, or Review at stage human), that the ticket keeps a project, that no task of a story that is not done uses it and that no agent of the ticket is starting or running in that project or its worktree, and claims the ticket (`busy`); the engine then ends the agents that wait there, removes the worktree (clean, or forced with `discard`; a user terminal's hold refuses) and deletes the branch only through `checkOwnBranch` at the commit it is at (a branch it does not own is kept and the comment says why). Commits the base lacks or uncommitted changes refuse the removal with `conflict` and `api.ProjectWork` details unless `discard`. A missing project's record goes and its folders stay. `board.RemoveProject` drops the row, its review verdicts and its part of an export-failure attention flag, ends the claim and comments who removed what; `pinStore.forgetProject` (and `prune`, for any project no longer on its ticket) drops its pins. `omo ai ticket remove-project N PROJECT [--discard]`; the web offers "Remove from ticket" under Branches (`features/ticket/removeProject.ts`, `RemoveProjectDialog.vue`). Removing a project in the settings stays refused (`in_use`) while open tickets use it, and the refusal says how to take it off them.

Tasks without a project. A task has one project or none (`board.checkCreate`, `update.projects`); a story still needs one outside Planning. The review of a task without a project is keyed by `board.NoProjectKey` (`""`): `EngineTicket.ReviewKeys()` (and `reviewKeysOf` inside the board) lists the projects or that one key, and the verdict storage, `loadRound`, `endRound`, the planner's `needs`/`allowed`/`keptAgent` and the starter's `wanted` go through it, so one reviewer per round judges the ticket itself and no code path special-cases the empty list. `board.passReview` is the one place an approval moves on: to merging or exporting, or, for a task without a project, straight to Done/completed with the move's own action (`hand_in` with review skipped, `verdict`, `approve`); `when_approved` (create and PATCH, also an own value left when the project goes), `base_branches` and an approval with `export` or `merge` are refused for it with a message. Its working folder is `engine.WorkdirDir(Layout.Workdirs, n)` (`OMO_HOME/workdirs/<n>`), made by `starter.workdir` at the developer's first start and recorded in `tickets.workdir` (schema version 5, `board.SetWorkdir`; `api.TicketSummary.workdir`); it is made again (empty) when gone, a folder there that omo did not record fails the start, and the reviewer works in it too. A recorded folder locks projects and story like a branch. It stays after Done and cancel; `POST /api/tickets/{n}/remove-workdir` (userOnly, `engine.RemoveWorkdir`, `board.CheckWorkdirRemoval`/`ForgetWorkdir`; `omo ai ticket remove-workdir N`) removes it once the ticket is done, refused while a user shell holds it or an agent of the ticket still ends. A ticket shell of such a task opens in the folder, also when done (`workdirShell` in `server/terminals.go`), without the git checks of a worktree. `gitops.SetAgentFolders` gets the worktrees and the working folders. Prompts: `prompts.Data.NoProject`, `Workdir`, `Repositories` (every enabled project present on disk; templates may `range` over `.Repositories` as over `.Projects`); the default developer, reviewer and restart prompts have a variant, the PM and CEO prompts say when to create such a task. Web: `withoutProject(t)` in `features/ticket/fieldRules.ts`; `ProjectPicker` `none-option`/`v-model:none` (an explicit "No project", never an empty pick); `WorkdirField`, `RemoveWorkdirDialog`; no Diff tab; the board filter's `NO_PROJECT` (`project=-`, never a project id). The planner simulation generates such tasks, and `user_drag_targets.json` has their drags.

Review rounds (`internal/board/review.go`, `internal/engine/carry.go`). Approvals are kept per ticket and project with the commit pinned at hand-in (pins key `approved`); in a later round a project whose pinned commit is still the approved one, and a story's project whose branch is contained in its base, get an approving verdict without a reviewer (`board.CarryVerdicts`, one system comment per round); a rejection deletes the record. A round ends only when every project has a verdict; one system comment then lists approvals and quotes each rejection. Agent lifetime (`planner.allowed`, `keptAgent` in `internal/engine/plan.go`): the working agent (developer of a task, pm of a story) lives from In Progress until Done, parked during the review; a reviewer stays parked after its verdict and ends when the next round's reviewer of its project starts (`endEarlierReviewers`, reason "a new review round of #N began") or a newer-round reviewer of its project is live, or the ticket is done. A kept agent's crash is not counted, its timed-out waits never carry the investigate line, it is not restarted after a restart of omo, and parked sessions never count against the slot limit (the random-world simulation checks all of this). `@reviewer` reaches the newest live reviewer of each project, `@reviewer:<project id>` (`board.ReviewerTargets`) one project's; a question cannot be addressed to the developer or reviewer (`comments.question_to` CHECK). A reviewer parked without a verdict and without an open question is reminded once after `health.silent_after` and fails step `agent` after the same time again. The comment box (`web/src/features/comments/mentions.ts` `mentionOptions`) offers `@reviewer:<project id>` for each project of a ticket with more than one project, besides `@reviewer` (named with no agent then; the entries carry the project's name and the live reviewer of that project); `markdown.ts` renders `@reviewer:<id>` (the board's id characters, a final `.` ends the sentence) as one mention with `data-project`, naming the agent only after the first project mentioned; `e2e/reviewer-mention.spec.ts` runs it on a two-project story.

Images. `images` table (schema version 4, the current schema is 16; `board/images.go`): id (the file's UUID), ticket, author role and session, original name, sniffed type, size, created, expired. Who may add an image is who may comment (`canComment`); who may read one is who may read its own ticket, whichever ticket references it; only the user deletes (file first, then the record). Events `image.added`, `image.deleted`, `image.expired` carry ticket, id, name and size only. `images.keep_days_after_done` (general settings, default 60, 0 keeps for ever, 0–3650) is applied by the server's hourly sweep: a ticket done (or cancelled) and an upload both older than that lose the file and the record is marked expired; files in `images/` without a record are counted in the log and left alone. `omo ai image add N FILE` uploads; `omo ai ticket show` and `omo ai comments` follow each reference with `(local file: <path>)`, `(image expired)` or `(image missing)` through `aicmd`'s `imageNotes` (not in the `--json` answer). The export's material and pull request text name images "[image: <name>, not exported]". The fake agent's `image|TICKET|NAME[|TEXT]` op uploads a generated PNG and comments its reference.

Long text on the CLI: `omo ai comment`, `ask` and `done` read standard input for a lone `-` in place of the words (and `--body-file -`, `--comment-file -`, `--failed -`); a text that is empty or only `-` is refused (`checkText`).

Environment values are plain values: the settings and profile answers return them as stored, and the pages show and edit them. `agent_env` (settings) expands variable references and backtick commands when an agent starts, and "Check" on the Environment page runs those commands (10 s each, 30 s overall) and reports `set`, `empty` or `failed` without the value; profile and model `env` are literal. Values never appear in an error message, an event or the log (`TestNoValueInAnyRefusal`, `TestValuesNotInEventsOrLog`).

The Roles page's **Add model** dropdown uses `roleForm.addOptions` for all four
roles: labels show `profile/model - description` (name only without a description),
followed by the existing notice for models agents may not choose for tickets.
Option values remain model IDs.

## Extensions

Usage, skill sets and plugins have routes in the same `registerRoutes` tables (`internal/server/usage.go`, `skillsets.go`, `plugins.go`), all `userOnly`, and `/api/usage`, `/api/skillsets` and `/api/plugins` are in `guardedPrefixes`. `TestExtensionRoutesRefuseAgents` and `TestExtensionRoutesAllRegistered` (`extensions_access_test.go`) list every row. Export has no route of its own: it is `POST /api/tickets/{n}/approve` with `{"export": true}` (a project's or the ticket's "when approved" setting can also choose it).

| Route | Does |
|---|---|
| `GET /api/usage`, `POST /api/usage/refresh` | the readings and the state of every model; run every script now |
| `GET /api/usage/scripts`, `GET\|PUT\|DELETE /api/usage/scripts/{name}`, `POST .../test` | script files (`usage/<name>.lua`, `If-Match` required, `"0"` creates); a delete restores the shipped default or removes the script (409 `in_use` while a profile names it); `test` runs a draft as a chosen profile and saves nothing |
| `POST /api/tickets/{n}/start-anyway` | starts a ticket that waits for usage on its own model |
| `GET /api/skillsets`, `PUT\|DELETE /api/skillsets/{name}`, `POST .../update` | skill set files (`skillsets/<name>.yaml`) and the checkouts |
| `GET\|POST /api/plugins`, `PUT\|DELETE /api/plugins/{name}`, `POST .../update`, `GET .../log`, `POST .../actions/{action}` | plugin settings (`plugins/<name>.yaml`), install, update, remove, log and manual actions |
| `GET /api/plugins/{name}/tasks`, `POST .../tasks/{task}/stop` | list and stop supervised background processes (user only) |
| `GET /api/plugins/catalog` | omo's plugin list and the additional lists of `plugin_lists` (`api.PluginCatalog`; `?refresh=true` reads them now) |

Role assignment modes are `round_robin`, `random`, `failover`, `smart` and `super_smart`. Defaults (`api.DefaultAssignment`): PM/developer `super_smart`, reviewer `random`, CEO `failover`; settings normalization and agent detection share this rule. `super_smart` uses smart's selection and fallbacks, scoring the deciding usage window by remaining percentage × (1 + reset weight / time until reset), with a 1s minimum denominator and no bonus for missing/elapsed resets. The per-role optional `super_smart_reset_weight` duration defaults to 24h when omitted; 0s disables the bonus, negative values are refused on API writes and disk loads. Settings → Roles exposes it for super smart; other modes ignore and preserve it, as does the CEO sidebar model picker. Explicit assignments stay unchanged.

Usage. `settings.Store` holds the scripts and `General.Usage` (soft 90, hard 98, refresh 5 m, per-window overrides); a profile write is refused when its `usage_script` does not exist. The tracker (`internal/usage`) is started by the server through `s.background`; `usage.changed` events carry the state and wake the engine. The engine reads one small interface (`engine.UsageView`): `pick` skips models that are `soft` or `hard`, a ticket's own model over the soft limit waits (`start_blocked = usage`, cleared by `StartAnyway`), and `usagestop.go` gives a working agent on a `hard` model the handoff prompt (`prompts.Data.StopReason`) and ends it with the reason "usage limit reached", which is no crash. Usage runs never run a command of the agent environment: `omo.env` takes literal entries only; only `codex_refresh` expands the full agent environment. After a failed run the windows of the last successful run keep counting for `MaxStaleAfterFailure` (30 minutes from the end of the first failed run, `UsageReading.stale_since`), then the account's models are `unknown`; the browser's `features/usage/usageVerdict.ts` mirrors `Evaluate` for the meters and shows such readings as old. A run that ends in `omo.rate_limited(retry_after)` (`RateLimitError`; the shipped scripts call it on HTTP 429) waits Retry-After (1 minute to 1 hour), else 2, 4, 8 … minutes up to the refresh interval. A model with an empty `usage_windows` list counts every window except `extra_usage`, which counts only when listed. The Usage page's helper list (`usageForms.ts` `HELPERS`) is checked against the helpers Go registers (`usageHelpers.guard.test.ts`). A window may carry a `label` (`usage.Window.Label`, `api.UsageWindow.label`, "" for none): `cleanLabel` (`internal/usage/label.go`) makes it one line (characters `textsafe.IsHidden` names become spaces) of at most `MaxLabel` 60 characters, a label holding a secret of the run is refused like a name, and `cleanWindows`/`keptWindows` clean it again. `TestWindowFieldsReachTheWire` keeps `usage.Window` and `api.UsageWindow` in step. Names stay the keys of `usage_windows` and the per-window limits; the web reads labels through `features/usage/windowLabel.ts` (`windowTitle` for the sidebar meter, with the name as tooltip; `windowWithName` "label (name)" in the Usage page's test result, `labelsOf`/`nameWithLabel` in its limits table, `reportedWords` in the model editor's hint). The shipped `claude` script reads the answer's `limits` list (`session`, `weekly_all`, `weekly_scoped` with `scope.model.display_name` → `<model>_weekly`, a surface-only scope → `surface_<surface>_weekly`, unknown kinds skipped with a log line) and falls back to `five_hour`/`seven_day`/`seven_day_<model>` without it; `extra_usage` is the paid credit budget, labelled with its amounts. Recorded answers: `testdata/claude-usage.json` (older shape) and `testdata/claude-usage-limits.json` (with `limits`); `TestClaudeLimitsCountForTheCatalogModels` checks that only `claude/fable` counts `fable_weekly`. `api.ModelUsage.window_label` is the label of the window `Evaluate` chose ("" for none; the Go list in `api_test.go` and the TypeScript type keep the fields in step); `usageStopText` (`internal/engine/usagestop.go`) writes the label, else the name, and the web's `modelWindowWords` (`windowLabel.ts`: "Weekly, Fable at 99 %", empty without a label) is used by the sidebar's kept-off lines (name in `data-usage-window-name`) and `usageWait.ts`. The shipped `codex` script classifies each window of a rate limit by `limit_window_seconds` (`kind`: 1 to 12 h `session`, 604800 s ±10 % `weekly`, else `window_<hours>h`; no length: primary `session`, secondary `weekly`), reports the windows of additional limits as `<limit>_<name>` (`limit_name(name, suffix)` cuts the name so the key stays within 40 characters), reads `reset_at` as Unix seconds or an RFC 3339 string (anything else is logged, not an error) and fails only when no window is usable; fixtures `testdata/codex-usage-other-windows.json` and `codex-usage-reset-times.json`. The shipped `agy` script reads `command.data.groups[].buckets[]` of `agy -p /usage --output-format json` (through `omo.agy_usage`, no model turn): one window per bucket named by its `id` (`gemini-weekly`, `3p-weekly`), labelled "<group>, <period>", used = (1 − `remaining_fraction`) × 100, `reset_time` as given; the group's member list (display names only) goes to the log, so the catalog's agy models name their group's window in `usage_windows`; a 429 or `RESOURCE_EXHAUSTED` answer ends in `omo.rate_limited`; fixture `testdata/agy-usage.json` (a recorded answer); `TestAgyWindowsCountForTheirGroups`. Per-window limits (`General.Usage.Windows`) are keyed by a window name (every script) or `<script>/<window>` (`validateUsage` in `internal/settings/general.go`; field errors keep the key as written); `usage.Thresholds(script, window, th)` takes each value from the scoped key, then the bare name, then the general value, and `Evaluate` passes the reading's script; `usageVerdict.ts` `windowThresholds(window, usage, script)` mirrors it. The limits table picks the key from a select (`windowChoices`, `overrideKeyWords`, `OTHER_WINDOW` in `usageForms.ts`) fed by the live readings and the models' `usage_windows`.

Plugin manifest contract: `plugins/plugins.go` accepts one JSON object up to
64 KiB, at most 64 hooks, optional semantic version up to 64 bytes, and strict
known fields/events with explicit replacement guidance for removed names.
Timer configuration accepts duration text or numeric seconds, at least 1m;
commands have at most 64 parts of 4096 bytes each. `plugins/declarations.go` validates strict nested
`buttons: [{label, place: ticket|sidebar|project, action, per_worktree?}]`,
`frontend: {script, assets?}` and `config_fields: [{key, label,
type: select|boolean|string|number, choices?: [{value, label}]}]`; defaults stay
in `default_config`, unlisted JSON keys survive. At most 64 buttons/fields,
100 choices, labels 200 visible characters, keys/choice values 64 characters.
Button actions must exist and match scope; place/action pairs and config keys
are unique. Select defaults must be listed, other declared defaults must match
type (numbers finite). `omo_started` (`EventOmoStarted`) runs once per enabled lifecycle after the
API/socket are serving, and on install/enable; configuration saves and unrelated
reloads preserve it. `Server.PluginsReady` is the embedder readiness call. Old names remain refused with new guidance.
Queued hooks are serialized per plugin; manual hooks exclude only other manual
hooks and can overlap queued timer/startup hooks. Shared plugin state and cleanup
must account for that concurrency; the manual busy 409 is a pre-execution refusal.
`plugins/frontend.go` validates portable confined public paths (including
Windows device/drive paths), missing files and symlinks in `ReadManifest`, so
install staging and runtime use identical checks. Private/dot-prefixed files
are forbidden throughout public trees; script 1 MiB, total 64 MiB/10000 entries.
`PluginInfo` exposes `buttons`, `frontend`, `config_fields` (empty arrays/object,
never null) and `content_id`: SHA-256 of exact manifest bytes and sorted public
paths/content, recomputed on load, independent of installation directory/config.
It changes on frontend edits even without a version/commit change.
`PluginRun.project` optionally selects a registered project (with ticket: must
belong to it); manual payload includes selected `project: {id, kind, path, available, reason}` or null. Server `plugin_context.go` reuses terminal folder/gitfile checks and adds ordered `ticket.folders` without changing `ticket.projects` identifiers. A projectless task gets one `{project:"", kind:"working_directory", path, available, reason}` entry through `shellSpec`/`workdirShell`; the recorded exact task directory must exist without a link, with no Git checks. Projectless stories have no folders. Delayed historical events match current folders by ID and kind in snapshot order; unavailable paths are empty with a fixed reason. Generic context permits retained working directories after Done, like terminals; ticket-bound resources still require a live ticket. Selected unknown/disabled projects fail 404, mismatch 422, unavailable folder 409. Every event adds host OS/arch/path-separator/process-tree metadata, never session/environment identity. `TriggerAction`
returns `api.PluginRunResult`; `Trigger` retains its text-only interface.
`plugins/answers.go` handles command/Lua messages and optional `url` or
`forward_id`; messages alone are redacted/escaped/cut, URLs validated then
preserved exactly (HTTP(S), no credentials/auth tokens/known secrets, 8192 bytes),
forward ids lowercase 32-hex. Lua manual results retain the run's HTTP-aware
redactor until answer processing. Consumers must open forward results through
the authenticated proxy Open flow, never put board credentials in hook URLs.
Frontend serving: `server/plugin_assets.go` and `Manager.FrontendFile` expose
only enabled installed public script/assets under
`/plugin-assets/<name>/<content_id>/<declared-path>` (GET/HEAD, public bundled
files, no settings/data). Raw-path handling precedes ServeMux cleaning; every
read repeats portable path/ancestor/regular-file/homefile bounds and verifies
the requested file against its load-time size/SHA-256 plus the small manifest
digest; public reads never rewalk/hash unrelated files. No-store preserves disable
and update checks; CSP stays script-src self. `web/src/features/plugins/`
loads classic entries once per enabled code lifetime on every authenticated
board document except OAuth consent. Entries capture `document.currentScript.omo` and call
`omo.initialize(setup)`; the script property is deleted after load/error. The bound facade provides lifetime-guarded
button/panel/sidebar-tab registration, detached route context/subscriptions, own manual
hooks, asset URLs and authenticated forward navigation; signal and cleanup
end stale asynchronous initialization. Errors isolate the plugin and offer
Retry; lock suspends actions/listeners and changed route context is delivered
once after unlock. Identical context updates are ignored. Frontend labels use
200 UTF-16 code units (manifest labels count runes); entry load times out after
15s. Registration disposers cannot remove a later replacement of the same id.
Shared PluginControls renders ticket/sidebar/project buttons and text/image
panels; sidebar controls can target their own registered `tab` and buttons can
use `pick_project` for project search before invocation. `PluginTasks` lives in
`features/plugins/`, shared with settings; tabs opting into `tasks` list running
instances with Stop. The VS Code plugin uses its own tab for its project picker
and tasks, leaving the CEO tab clear. The CEO groups session/model controls on
one row above the terminal toolbar, whose read-only mode uses the shared Toggle.
A pending model change keeps a Restart now icon with its explanation as a
tooltip/accessibility description. Per-worktree controls send ticket+project for recorded worktrees or
send ticket alone for projectless tasks with a recorded working directory, or
explicitly explain missing records, with no repository fallback. Live server
checks report stale/replaced folders unavailable even if a recorded-path button
was enabled. Legacy ticket
hooks remain unless a declaration replaces them; settings retain global hooks.
All action-result sinks use pluginNavigation/openForward to reserve a detached
tab synchronously, wait through plugin-controlled polling, and acquire proxy
Open only for a final forward result. They never retry a lost action and close
unused blank tabs; disabling/updating prevents late navigation. Config editor
primitive controls share the JSON draft, unknown keys, If-Match and conflict
handling; missing booleans are unchecked. PluginTasks uses task/forward APIs and events,
reconnect/snapshot refresh, shared useNow, bounded visible output and Stop.
Sidebar running instances with an attached forward show its name and authenticated Open;
matching requires the same plugin, stable task ID and ticket binding. The VS
Code plugin labels forwards with the selected project ID (or No project), with
the task's ticket number shown separately in the instance list.
Focused checks: Go TestPluginAssets, Vue features/plugins/proxy/pluginNavigation,
settings/plugins and ticket/pluginActions, and e2e/plugin-frontend.spec.ts
(actual entry/image/own-hook execution under unchanged CSP). Full schema: [Plugins](wiki/plugins.md).

Official browser editor: all editor policy is in `plugins/vscode/` (Lua,
frontend and a JS launcher executed by the verified artifact's bundled Node;
no editor-specific core package). Pins: code-server 4.145.2, OpenVSCode 1.109.5;
`desktop-secrets.cjs` reads the selected native default profile's SQLite secrets
read-only and decrypts Electron safeStorage with OS helpers. Product nameShort
selects Secret Service application/macOS service+account; KWallet uses Chromium
Keys/Safe Storage and its network wallet, honoring explicit argv.json versions.
Typed `dbus-send` calls keep KWallet discovery/open/read/non-forced release on
one daemon, including fallback; do not use an unversioned KF wallet client.
`secret-provider.cjs` supplies a capability-protected loopback POST route via
launcher preload and encrypted private SQLite persistence. `browser-secrets.cjs`
is injected into both pinned renderers through session overlays before extension
activation. Both renderers also get `browser-clipboard.cjs` prepended: a missing or refused `navigator.clipboard` falls back to the copy command (write) and a paste field (read), so the editor never reports an unreadable clipboard in a non-secure page or the omo ui (`tests/browser-clipboard.test.cjs`). Imported fingerprints preserve browser edits/sign-outs; no desktop
secret writes. Unknown publisher layouts fail closed. `--secrets` publisher
probes assert synthetic GitHub account discovery and extension secrets after
restart; native macOS/Windows/KWallet remain fixture-covered.
OpenVSCode root/subdomain launches omit `--server-base-path`: explicit `/`
becomes an empty publisher client base and breaks WebSocket URLs. Path-mode
launches preserve the exact non-root prefix, including its trailing slash.
platform URLs/SHA-256 live in editor.lua. Microsoft remains a visible unavailable
choice pending affirmative licence permission; no checkbox/old saved consent can
enable it and no Microsoft artifact is fetched. Hidden manual open/status hooks
use authoritative selected ticket/project folders (including projectless task
working directories), refuse finished tickets before installation, and use async artifact start/status,
canonical folder/editor/version instance keys, stable task/forward identities,
readiness and three bounded bind attempts. The frontend polls using its facade,
returns only the final forward ID to the gesture-reserved tab and does not retry
lost action responses; only the precise pre-execution busy 409 is retried within
the original cancellable deadline. A new execution rechecks artifact integrity; existing
instances keep their editor after setting changes. One running editor is allowed
per canonical folder: only matching editor/version and ticket/global binding
reuse it; a changed selection/binding refuses with an instruction to Stop the
existing editor first. Different folders remain independent. Attached monotonic forward
idle watches default to 30 minutes. Timer maintenance snapshots resources before
checking a 120-second manual-hook grace, never deletes instance/request records,
and only reaps its original resource snapshot. Manual opens prune stale records;
startup leaves them inert and never restarts editors. Unique per-run task names
and idempotent removals prevent stale cleanup from affecting replacement runs.
Host HOME/USERPROFILE and configuration/data/cache roots remain available to
normal tools. Shared per-editor profiles/extensions survive folder/version
changes; explicit flags/portable paths and a pinned code-server path-provider
preload confine editor-managed persistent state. Session directories retain
server/log/cache data until manually removed after Stop. Short private task
temporary-directory leases own IPC/tmp; the editor alone receives a private
XDG_RUNTIME_DIR, and initial terminal settings restore its host value for tools.
Open reuses a window: the VS Code editors are registered with `focus_existing_window`
(`proxy_forwards`, schema 15, returned by `POST /api/proxy/forwards/{id}/open`;
a plugin answer may also carry it, strict bool in `plugins/answers.go`);
`openForward.ts` and `pluginNavigation.ts` turn it into `focus_key` (forward id, else the url) of the `omo-ui:open` request,
`omo_ui_core::browser_open_request` decodes it (`BrowserOpen`) and `windows.rs`
(`FocusWindows`) focuses the live window of that key and destroys the blank one.
Default off; Android ignores it.
Hidden hook metadata (`hidden?: boolean`, manual only,
strict false/true, no null/nonmanual presence) suppresses implicit ticket/settings
controls, including the sample, while explicit declarations and own facade calls
remain valid. It is presentation, not authorization.
Verification: `lua5.1 plugins/vscode/tests/hooks.lua` and
`node --test plugins/vscode/tests/*.test.cjs` are no-download fixtures; opt-in
`node plugins/vscode/tests/probe.cjs code-server|openvscode [--subdomain] [--cross-site]` runs
actual publisher artifacts through isolated temporary omo/proxy/Chromium, including
first-use tab, reuse, concurrent folders, shared profile retention, temporary-host
Git through integrated terminals, connected-beyond-idle/reconnect and independent
cleanup. Never run the
Microsoft mode or accept its terms in a probe. Linux amd64 publisher probes are
proven; macOS/Windows/arm64 are fixture/metadata-only. Full details and runtime
prerequisites: [plugin README](plugins/vscode/README.md).
Publisher probes pin canonical workspaces and attached stable task/forward IDs,
use monotonic waits, and retain sanitized `lifecycle.jsonl`, idle exit reasons,
disconnect-to-exit durations and Linux PID/start-time descendant cleanup plus
browser/server shutdown evidence. Reload/immediate-close remains part of the
full idle assertion; explicit-Stop smoke is reported separately.

Focused plugin integration: after `make build`, run
`npm --prefix web run e2e -- e2e/plugin-editor.spec.ts e2e/plugin-lifecycle.spec.ts e2e/plugin-frontend.spec.ts --workers=2`.
The coherent sample uses only public declarations/facade/Lua helpers and real
child processes to test routes, startup/config/enable lifetimes, task output/Stop,
update/removal/reconnect and joint task/forward cleanup. Editor checks keep the
shipped orchestration/launcher with a local TLS archive and protocol stand-in;
only installed-fixture URL/digest/idle policy changes. Both editor contracts run
through actual plugin clicks on path and cross-site subdomain proxies, including
remote board-host selection, assets/WS, verified first-use progress/cache,
last-disconnect/reconnect and descendant cleanup. They run on Linux with OpenSSL
and Chromium; they are not evidence of a publisher build on another platform.
The plugin README keeps the separate real-editor smoke recipe and limitations.

Plugin dependencies and MCP actions: `plugins/mcpactions.go`, `plugins/declarations.go`, `server/plugin_mcp.go`, `server/plugin_requires.go`, `mcpserver` (`Options.Actions`). `requires: [names]` (at most 16; the old object form is refused with a message) is checked on every load (`Manager.usablePlugins`, the least fixpoint of enabled plugins with a readable manifest whose requirements are usable too; `unmetRequirement`): a plugin that requires an unusable plugin, directly or through a chain or cycle, is `invalid` and runs nothing, MCP actions included. Install, update and a PUT that reinstalls pass `pluginmanager.InstallWith`/`InstallKeepingWith` a check that runs on the staged manifest before the tree lock is taken and before anything is replaced (`server.requireRun`): a required plugin without settings is installed from omo's own list (the same acknowledgement rule, nested requirements to depth 8, installed before the plugin that needs it activates), existing ones are followed through their own requirements; one the list does not name refuses the install with a 422 on the field `requires`, leaves the installed tree as it was and removes (`rollback`) the plugins that call installed. `mcp_actions: [{name, description, action, input_schema?, audience?, audience_config?}]` (at most 32; `action` names a global manual hook; the schema is `type: object`, at most 16 KiB, default `{"type":"object"}`; audience `external` (default), `omo` or `all`, replaced by the configuration value of `audience_config` when valid) become the tools `plugin.<plugin>.<name>` (`plugins.ToolPrefix`, `SplitToolName`). `Manager.MCPActions` lists them for loaded plugins with the resolved audience; `Manager.CallMCPAction` checks the arguments against the schema and runs the manual hook through `triggerAction` with `event.data.arguments` and `event.data.caller` (`{kind: external|omo, via}`, never a session). `pluginMCPActions` (server) offers an action only to its audience (`audienceFits`: `omo` is `mcpserver.ClassAgent`, `external` every other class) and `mcpserver` lists and routes the `plugin.` prefix before the relay's `__` rule; a call of an unlisted tool is "unknown tool". `omo.call_plugin(plugin, action, arguments)` runs a global manual hook of a plugin in the caller's `requires` (`event.data.caller = {kind: "plugin", plugin}`) and answers its message; it shares the manual-hook busy rule. The official `plugins/pushover` has the hidden manual hook `send` (arguments `message`, `title`, `url`, `priority` -2..1; its own hourly counter under `max_per_hour`; answers "Sent." or "Not sent: ..."), `plugins/pushover-mcp` requires it and adds the action `notify` with `audience_config: audience` (default `external`). Tests: plugins `TestMCPAction*`/`TestRequiredPlugin*`/`TestCallPlugin*`, mcpserver `TestPluginActions*`, server `TestInstallBringsTheRequiredPlugin`/`TestInstallRefusedWhen*`/`TestDisablingARequiredPlugin*`/`TestAudienceDecides*`, pluginmanager `TestPushoverMCP*`. Documented in [Plugins](wiki/plugins.md#requiring-plugins).

Plugin gates: a hook with event `gate` (`move` `release` = Planning to Ready For Dev, `start` = Ready For Dev to In Progress; optional `failure` `go_ahead`|`hold`; one per move and plugin; `plugins/gates.go`) holds a ticket's move until the plugin gives its go-ahead. The board (`board/gate.go`) owns the state, in `ticket_gate_moves` (a request id that never repeats, the move, who asked, `before`) and `ticket_gates` (one row per plugin, with its failure policy as stored when asked: `pending`, `held` with reason and choices, `passed`; schema 12), and knows only which plugins gate a move (`Board.SetGates`, `Gates.GatePlugins`). `approve` (Move/Approve of Planning) asks `gateRelease`: with gating plugins it records the request and leaves the ticket in Planning; when every plugin passed, `completeRelease` makes the move as the actor who asked (`proceedIfPassed`; guard `columnWriters`). The engine asks the start through `Board.RequestStartGates` right before a gated start (`startWaitsForGates`); `EngineTicket.StartGate` (`open`/`passed`) keeps `startable` from starting a ticket whose gate is open, and BeginWork's `setColumn` clears the rows (every column change does). `start_blocked: "gate"` is derived in the summary, never stored (the engine's `SetStartBlocked` does not accept it). Answers come in through `Board.GateAnswer` (bound to the request id, so a late answer of an earlier request is refused) (`GateGoAhead`, `GateHold`, `GateRefuse`; a refused or cancelled start goes back to Planning with the actions `gate_refuse`/`gate_cancel`, so the engine does not ask again for ever), `GateRelease`/`GateCancel` (a plugin's later go-ahead or cancel, from `omo.gate_release/gate_cancel` or `omo ai ticket gate-release/gate-cancel`, routes `POST /api/tickets/{n}/gate/release|cancel|override`, all `userOnly`) and `GateOverride` (the user's continue anyway); each commits `ticket.held|released|refused|overridden|hold_cancelled` with the change. No board transaction spans a hook run: `server/gates.go` (`runGates`, `askOpenGates`, `askGate`) reads `Board.OpenGates` on every board or plugin change and at start (a pending gate whose hook could not report is asked again), runs `plugins.Manager.RunGate` (one gate at a time per plugin; `ErrNoGate` for a plugin that is not loaded and enabled, `ErrClosed` for a run cut short by a reload) and records the answer; a crash, time-out, invalid answer or a plugin that is disabled, removed or no longer gates the move counts as go ahead with a note on the ticket and a line in the plugin's log (`finishGate`, `givenUp`), unless the hook's `failure` is `hold`. `gateEventData` builds the hook's event (`move`, `ticket` with `folders`, `type`, `in_story`, `projects` with `base_branch` and the project's own `folder`). `Manager.GatePlugins`, `RunGate` and `LogLine`, and the `GateDesk` option are the runtime's side; `aicmd` prints the gate in `ticket show` and marks held tickets in `ticket list` (`gateMarks`). Tests: `board/gate_test.go`, `plugins/gates_test.go`, `server/gates_test.go` (sample plugin with real Lua gates), `engine/plan_test.go`. Documented in [Plugins](wiki/plugins.md#gates).

Plugin tasks: `plugins/tasks.go`, `tasks_lua.go`, `startup.go` and
`server/plugin_tasks.go`. Lua `omo.task_start{ name, command, args?, cwd?, env?,
ticket?, temp_dir? }` returns a task or nil/error; `omo.task_list()` lists own records;
`omo.task_stop(name)` stops the latest run, idempotently while retained.
`omo.task_temp_dir()` returns `{id,path}` for a helper-owned short OS temporary
directory (Unix 0700 `/tmp/omo-*`, independent of inherited TMPDIR). `temp_dir`
consumes the same-runtime single-use opaque lease ID before validation/spawn;
failed starts release it, successful starts bind cleanup to the stable task ID
after tree reaping on every exit/Stop/lifecycle path. Unattached allocations are
bounded 16/runtime and expire after 60s or runtime cancellation. Running tasks and
their directories survive configuration-only refresh. No arbitrary deletion API.
`Manager.StartTask`, `Tasks`, `StopTask`, `StopTaskID` and `StopTicketTasks` are
server adapters. Task IDs identify runs independently of reusable names.
`Options.TaskExited(plugin, api.PluginTask)` is invoked once outside locks after
reaping and before Stop returns (must not wait for its own task or call Close);
`TaskTicketLive(ctx, ticket)` validates open tickets before/after registration;
`TasksChanged(plugin)` is a nonblocking start/exit invalidation callback;
`TaskOutputChanged(plugin)` separately reports changed visible tails. Records carry
id/name/ticket/start/end/state/reason/error and bounded redacted combined output;
32 running/callback-pending and 64 retained completed terminal records per plugin, 100 lines of 1024 runes,
raw lines over 64 KiB discarded whole. Partial lines wait until exit. Task
creation uses cleaned command environments, refuses all OMO_* overrides, and
has no implicit shell or command-side task endpoint. Existing redaction rules
apply to config/override/HTTP secrets and credential-like inherited environment
values, using a cloned redactor so HOME/PATH/usernames and the calling hook stay
useful. Hidden characters are visibly escaped.
User-only `GET /api/plugins/{name}/tasks` returns `{tasks:[]}`;
`POST .../tasks/{task}/stop` takes `{}`, returns 204, uses a local name and gives
not_found for unknown/wrong owners. `plugin.tasks_changed` (`{name}`) invalidates
snapshots within one second for lifecycle changes; changed complete output
tails invalidate at most once/plugin/ten seconds (six events/minute), with no
partial/identical-tail events. Refetch on reconnect/resync too. The reliable
event-log follower stops Done/cancel/cascade tasks before droppable hook Dispatch.
Disable/remove/shutdown and natural parent exits clean whole ordinary process
trees; Unix process groups and Windows suspended launch into kill-on-close jobs.
Load preserves unchanged runtimes; config changes retain tasks/startup state;
code/install-identity replacement stops tasks with plugin_replaced without
repeating delivered startup. Removal clears history. Nothing is persisted or
resurrected, and startup has its own queue slot. Full helper/API and lifecycle
contract: [Plugins](wiki/plugins.md).

Plugin artifacts: `plugins/artifacts.go`, `artifact_archive.go`,
`artifacts_lua.go`; manager adapters `StartArtifact(ctx, plugin, ArtifactStart)`
and `ArtifactStatus(plugin, key)` share the task lifecycle boundaries. Lua
`omo.artifact_start{key,url,sha256?,format,strip_components?,retry?}` returns
promptly; `omo.artifact_status(key)` polls owner-scoped snapshots with
id/key/state/phase/bytes/total_bytes/verification/path?/error?. A path appears
only after verified atomic publication or asynchronous full-tree cache checking.
States: running/ready/failed/cancelled; running phases:
checking/downloading/verifying/extracting. Same-key active identity deduplicates;
changed identity conflicts until terminal. Failed/cancelled identity needs an
explicit retry=true. Empty checksum is explicitly unverified; supplied SHA-256
is checked before extraction. `omo.runtime_info()` exposes Go `{os,arch}` without
an external runtime. No second server or unrestricted filesystem API.
HTTPS only, five redirects (cross-host allowed), 30-minute overall deadline;
512 MiB compressed, 2 GiB expanded, 512 MiB/file, 50000 archive/tree entries,
four active/64 retained keys per plugin. `boundedzip.NewReader` preflights actual
central-directory records (32 MiB, including bounded single-disk ZIP64) before
standard-library allocations; settings imports and self-update share it, and an
AST guard forbids bypassing it. Redirecting artifact/list/client-metadata/release
fetchers discard Referer to keep source query credentials private.
Strict portable path/type/link checks,
os.Root writes, homefile reads; private 0600/0700 modes, deferred contained file
links (Unix symlinks; Windows materialization with documented Node semantics).
Caches live below plugins/.data/<plugin>/.artifacts-v1/<key> with immutable
random generations, matching completion/reference metadata and full-tree hashes
including contents/types/permissions/link targets. Source URLs are never stored
or returned. Start always rechecks disk before reuse; status is a snapshot,
not a fresh integrity check. Old generations remain for user maintenance.
Only completed cache data persists; lifecycle stop cancels/reaps jobs and removes
private staging, with config refresh preserving jobs. Tests use local TLS
fixtures and launch a fixture executable through task_start. Full exact schema,
limits and Windows fallback: [Plugins](wiki/plugins.md#artifact-installs).

Plugin list. `plugins/index.yaml` (top level of the repository) lists plugins with `name`, `tag` (`official`, `recommended`, `community`), a one-line `description` and their place: an official plugin only `path` (its folder in the list's own repository, installed from the repository and branch the list was read from), any other `source`, optional `ref` and `path`. The release workflow copies the `plugins` folder to the `release` branch; omo reads the list from there (`pluginmanager.DefaultCatalog`: `buildinfo.Repository` + `.git`, branch `release`), or from `OMO_PLUGIN_CATALOG=<source>[#<ref>]`, which `server.Run` reads (`Options.PluginCatalog`; tests set it directly, the zero value is no list). The server fetches it through `gitops.FetchSource` into `<home>/plugins/.catalog` (removed after the read) when `GET /api/plugins/catalog` asks, keeps it 10 minutes (a failure 1 minute) and answers `available: false` with the reason when it cannot be read. `ParseCatalog` is strict: 64 KiB, one YAML document, known keys only, at most 200 plugins, names by the plugin-name rule and unique in any case, addresses through `gitops.ValidSourceURL`, folders through the install's subpath rule, descriptions one line of at most 200 characters without hidden characters; one bad entry refuses the list. Tags are decided by the server (`checkPluginSource`): the tag of the listed plugin with exactly that source, folder and ref, else (also while the list cannot be read) community; `POST /api/plugins`, a `PUT` that changes source, folder or ref, and an update whose settings differ from the install record (`.omo-install.json`) need `acknowledge` covering the tag (`api.PluginInstall`, `api.PluginUpdate`; community covers recommended), else 422 with `details` `api.PluginConfirmation{field: "acknowledge", tag}`. The web (`features/settings/plugins/PluginCatalog.vue`, `pluginTrust.ts`, `confirmInstall.ts`, `TrustDialog.vue`) asks first through the page's `mountDialog` scope (`PLUGIN_DIALOGS`), and asks again with the server's tag when it is stronger. `TestShippedCatalog` checks the repository's list and its official plugins; browser tests read a stand-in list from `pluginListPath(home)` (`makePluginList`), never the network. Additional lists: `settings.yaml` `plugin_lists` (http/https addresses of list files, checked by `validatePluginLists`: at most 16, a host, no user info or fragment, no repeats); `pluginmanager.FetchList` fetches one with `net/http` (15 s, 64 KiB, 5 redirects to http/https only, User-Agent `omo-plugin-list`; errors never repeat the address or the answer) and `ParseList` reads it in the same format with a source required per entry, bad entries left out with a note; `GET /api/plugins/catalog` fetches them beside omo's own list (`readLists`, same 10 min / 1 min caching, `?refresh=true` for all) and answers omo's plugins then the lists' (`pluginmanager.Combine`: a name or source/folder/ref omo's list or an earlier list has is dropped with a note) with `CatalogPlugin.list`/`origin` and `PluginCatalog.lists` (`api.PluginListState` per list: `available`, `message`, `notes`). `pluginmanager.TrustTag` is the one place that decides a listed plugin's tag (community for every entry of an additional list) and `Catalog.TagOf` uses it, so the install routes never take a tag from an additional list; the web mirrors it in `trustTagOf` (`pluginTrust.ts`, `pluginTrust.guard.test.ts` fails on another read of a listed plugin's tag); `TestAdditionalListNeverGrantsTrust` guards the server. The page: `PluginCatalog.vue` (rows in `CatalogRow.vue`, each additional list under its address with its error, Retry and notes) and `PluginLists.vue` (the `plugin_lists` editor with its own Save bar); `e2e/plugin-lists.spec.ts` serves its lists from a local http server.

Skill sets and plugins. A skill set's block (the role's text and the list of skills its `paths` select) is appended to the role's instructions as a template value, never parsed, only for the roles in its `roles` (empty: every role); export jobs use the role key `export`. Every agent program gets the same prompt; omo installs nothing into the programs' own skill folders. `TestSkillSetsReachAgentsOnlyThroughText` fails when skill sets are read for agents outside `skillsets.Text`. The plugin manager and the skill set manager fetch only through `gitops.FetchSource` and `gitops.ValidSourceURL` (https, ssh, scp-like or an absolute path; no `file://`, `git://`, `http://` or `x::` transports); read files of a checkout only with `homefile.Read`. Plugin events come from the event log (`db.EventsSince` from a start point taken at server start), so a plugin never blocks the board and never sees events from before a restart. Plugin programs reach the socket without a session, so they act as the user.

Export. An export goes project by project (`internal/engine/export.go`): a project whose branch is contained in its base branch is left out (pins key `left_out`, one comment), every other one is pushed and gets its job; a failed push, a job's `done --failed` or three crashes fail that project only (pins key `export_failed`). The per-project state is on the wire as `TicketProject.export_state` (`""`, `exporting`, `exported`, `failed`, `left_out`) and `export_error` (with `failed`: one line, 200 characters, credentials removed); stored in `ticket_projects.export_state` and `.export_error` (schema version 3, migrated when a new binary first opens the database). `exported` derives from `export_url` and `exporting` from the stage. The engine writes pins and board together (`keepExportFailure`, `keepLeftOut`, `board.SetProjectExport`; `exportstate_guard_test.go`). A retry clears `failed` and keeps `left_out`; any column move clears both except the closing move to Done/exported; a rejection clears everything. The web reads them in `features/ticket/exportState.ts`. Once no project is pending: all others exported, Review at stage `awaiting_merge` (`board.FinishExport`; every project left out: Done/completed, "Nothing to export"); some failed, Review at stage human with attention "Export of <project> failed: <reason>" joined by "; ", the exported projects keep `export_url`, exporting again handles only projects without one and "Merge locally instead" merges only those and then waits in `awaiting_merge` for projects already exported. `internal/engine/exportjob.go` pushes before the job starts: `gitops.RemoteFor` names the remote, `gitops.PushCommit` pushes the commit pinned at hand-in (`run/engine-pins.json` keeps the pin and a record of what was pushed, its target baseline and review round) from a private empty bare repository that borrows the project's objects, so nothing else of the project's configuration applies. The export agent runs in `run/export/<n>-<project>/` and writes the pull request's text for this repository (`internal/engine/exporttext.go`): omo puts `material.md` there (ticket title and description, a story's task titles, `gitops.Summarize` of the pushed commit against the base: first-parent commits and changed files with line counts, bounded; the other projects with their `export_url` if any, left-out ones marked; the folders it may read) and its own text in `pr-title.txt`/`pr-body.md` (`forge.TitleFile`/`BodyFile`: the ticket title; the description, plus this project's commit subjects without omo numbers and "Part of a change that also touches: …" when there are siblings or no description), with `pr-source.json` saying whose text it is. The agent writes `title.txt` and `body.md` and runs `omo ai export-text` (`POST /api/ai/export-text`, export jobs only, `engine.ExportText`, answers `api.ExportText`): each file that is present, non-empty, within the limits (title one line, 200 characters; body 60 KiB), and names no omo ticket of the ticket, its story or its tasks (`namedNumber`) replaces omo's text; otherwise omo's stays and the reasons are answered. The forge commands (`forge.For`: `Line` creates, `Edit` updates the pull request that exists for the branch, `INDEX` for tea's number) read only those two files (`--body-file`, or `"$(cat file)"` as one argument), never text put on the command line by omo. The engine never runs them. When the job reports its address, `announceExport` (in `CheckHandIn`) comments the link, the title sent and whose text it is. A reported address passes `forge.CheckAddress` against the recorded remote (https, same host, no user info, a path inside the repository; a folder remote accepts none). The prompt values of an export job are `.Export` (`prompts.ExportData`, with `EditCommand`). End-to-end tests put fake `gh`, `glab` and `tea` first on PATH (`internal/e2e/main_test.go`); the fake agent has `export-text`, `sh-block|N` (runs the prompt's Nth shell block), `append` and the placeholders `$OUTPUT` and `$OTHERS`.

Export merge checks. Successful exports stay Review/`awaiting_merge`, retaining agents, worktrees and task slots until Done. Schema version 9 widens the review-stage constraint and adds per-project `export_remote`, `export_branch`, `export_base`, `export_commit` and `export_target_commit` (`board.RecordExportWatch`); existing Done exports remain unchanged. Remote addresses exposed by the board are display values (`board.ExportRemoteDisplay`); transport uses the recorded push destination and SSH URI login (without passwords), recovering credentials from matching current config. Before pushing, `prepareExport` snapshots the remote target with `gitops.FetchTarget`; its baseline, the reviewed commit and diff start are retained by ticket refs. The engine's `exportmerge.go` groups waiting projects by common repository, recorded remote address and target branch, fetches once per group and never reuses a stale result after a failed fetch. Fetches run in a private bare repository with the user's credential settings and no project hooks/config, write only objects and `refs/omo/export-target/` in the project repository, preserve FETCH_HEAD/index/checkout/local and tracking branches, and share the existing repository lock. `gitops.ExportContained` rejects an empty exported patch; ancestry or a three-way merge based on the recorded diff start must leave the fetched target tree unchanged. Content proofs, including `SquashApplied` for branch cleanup, run in a private bare repository with highest-precedence attributes selecting Git's built-in text merge and renormalization disabled, so custom merge policies cannot discard the source and falsely prove containment. This handles merge, fast-forward, rebase and squash merges after unrelated target advances. If the saved commit is inconclusive, `changedExportContained` also checks the current local tip of the recorded `export_branch`, using the newest commit on the fetched target's first-parent chain reachable from that tip as the patch base. This excludes upstream-only changes from a rebase, including one that discards the entire feature patch. This covers rebases with conflict resolutions and follow-up edits, including squash merges, without changing the saved export or diff records. A missing local branch keeps the saved-commit check; edits made only in another clone need the updated local branch for the fallback. A target unchanged since export, or content already included at export, is never new merge evidence. Later overlapping rewrites, conflicts and reverts can conservatively leave a squash/rebase waiting; user confirmation remains available. No forge status API is called. `export_check_interval` (Settings → Limits, `10m`, `0` off, otherwise at least `1m`) controls rounds; none run without waiting exports or while paused. Manual `POST /api/tickets/{n}/check-export` (userOnly, `{}` → 202 `{checking:true}`) and user CLI `omo ai ticket check-export N` request the same coalesced round even when the interval is off. Three consecutive failures flag the ticket; healthy checks clear only merge-check flags. The attention update is stage/round guarded, and `board.CompleteExportMerge` checks stage/round/project commits atomically before Done/exported, unblocking dependents and enabling normal cleanup. Rejection drops watch data; a later export replaces it. Manual Done/MarkMerged confirms completion, and legacy Done exports retain MarkMerged.

Export follow-up work. `POST /api/tickets/{n}/follow-up` (`{comment, role: developer|reviewer}`, userOnly) and user CLI `omo ai ticket follow-up N --role ... --comment-file FILE|-` assign a task to a previously exported ticket awaiting merge or human review. `board.RequestFollowUp` retains `last_export_commit`/`last_export_url`, clears the active export watch and URLs, and routes developer work to In Progress or reviewer verification to a fresh Review/agent round. Schema 13 adds those historical project fields plus `review_commit`, and ticket flags `followup_review`/`reexport_pending`. The engine records `review_commit` alongside the hand-in pins; the web uses it to warn about a changed exported branch and labels the human approval/export actions Re-export. Re-export intent persists through normal review policy, including an initial manual export on a ticket otherwise set to merge. Explicit reviewer follow-up suppresses carried approvals and scopes the default reviewer prompt to the user's verification task; human or agent_then_human policy still returns it to human review. `prepareExport` uses `gitops.PushReviewedUpdate` only for an approved later round at its recorded destination/branch, with the prior push as its exact lease: non-fast-forward updates are allowed only over that known commit, and missing, foreign, protected or concurrently changed remote branches are refused. The saved export watch/diff is refreshed after the successful push. Other exports retain `PushCommit`'s non-fast-forward refusal. The changed-branch fallback additionally retains a nonempty observed patch range in the push record (`observed_commit`/`observed_start`) and ticket refs, guarded against later pushes; this preserves pre-landing evidence through restart and a subsequent fast-forward without treating upstream-only changes as work. Unobserved historical fast-forwards can remain inconclusive; managed re-export provides the exact pushed commit.

Limit of the model: the socket and the files in `OMO_HOME` are not a security boundary against agents. An agent runs as the same user, can leave out its session header on the socket and can write the settings files directly, and omo gives terminals anyway. The route rule above keeps an agent that goes through the API honest; it does not stop one that does not.

## Web UI forward registry

Web UI forward registry: `api/proxy.go`, `board/proxy.go` and
`server/proxy_forwards.go`; persisted in `proxy_forwards` (schema version 9; plugin ownership added in version 10).
`GET /api/proxy/forwards[?ticket=N]` returns `{forwards: []}`;
`POST /api/proxy/forwards` takes `{ticket, host, port, scheme, name, start_path,
strip_prefix, verify_tls, hide_browser_controls}` and returns the record (201);
`DELETE /api/proxy/forwards/{id}` returns 204. Omitted/null ticket is global;
defaults are `127.0.0.1`, `http`, `/`, false, false. Board owns validation and
permissions: user manages every forward, agents mutate only their own
nonzero `Actor.Ticket`, reads follow ticket scope (globals visible with
unrestricted reads). `ProxyForward` is the scoped id lookup;
`LiveProxyForward(ctx, System, id)` is the server-internal live routing lookup.
The optional `hide_browser_controls` registration flag defaults false and is
returned on each record and Open result. Records have a random lowercase DNS-safe `id`, `base_path=/proxy/<id>/` and
`address` including the start path/query; HTTP adds the advertised server origin
to the board's relative address, or the preferred subdomain address when
configured. IPv6 hosts are stored without brackets.
`proxy.forward_added` and `proxy.forward_removed` carry the public record with
a relative address. Every Done transition removes ticket forwards and emits
removals within `setColumn`'s transaction, including cancellation cascades;
globals survive. Closed tickets refuse new forwards. No target is probed or
started. Shared `aicmd/proxy.go` supplies `omo ai proxy add|list|remove` and MCP
tools; omitted CLI/MCP ticket uses the agent's own ticket (user add: global,
user list: all). Add prints the address, required app base path and process
reminder. Browser routing and Open/sign-in are implemented separately in
`server/proxy_routes.go` and `proxy_auth.go`. The browser uses shared
`features/proxy/ForwardList.vue` / `ForwardForm.vue` in the Forwards tab of
tasks and stories in both ticket views, and in the topbar overall dialog;
authoritative live reads follow forward events,
reconnect and resync. `openForward.ts` reserves one detached new tab during the
user gesture, calls Open with normal API auth, and navigates the returned
opaque URL unchanged. It closes failed blank reservations and reports errors;
it never constructs proxy hosts or places board credentials in destinations.
See [Web UI forwards](wiki/proxy.md).

Plugin forward bridge: `plugins/forwards.go`, `forwards_lua.go`, server
`plugin_forwards.go` and `proxy_activity.go`. Bound Lua helpers are
`forward_add{...CreateProxyForward, task_id?}`, `forward_list()`,
`forward_remove(id)`, `forward_attach(id, stable_task_id)` and
`forward_idle_watch(id, idle_seconds)`. Public create JSON has no ownership
fields; system-only board adapters assign `ProxyForward.plugin`/`task_id`
(schema 10 `proxy_forwards.plugin_owner`, `task_id`), share ordinary validation,
and emit add/remove plus `proxy.forward_updated` on attachment. Task and forward
ticket bindings match exactly. Attachment/exit serialize on a resource lock and
recheck running stable identity; `Options.TaskExited` removes every attached
forward before Stop returns. `Options.Unloaded` releases unattached resources
after hook cancellation and in-flight helper completion, outside manager locks;
config refresh preserves them. Startup removes all stale plugin-owned forwards
before Load; generic persistent user forwards survive. Startup cleanup failure
refuses server initialization.

Lua forward records include `activity: {active_requests, active_websockets,
ever_connected, no_client_since, revision}`. Only authenticated requests reach
the tracker. Requests count through handler completion; WS count starts on
successful downstream hijack after upstream acceptance and ends with the full
ReverseProxy handler, including errors/cancellation/close. Both routing modes
share it. The generic transport ends WebSocket tunnels on the first TCP EOF
or copy error, closing both ends rather than waiting for a half-closed peer's
write side; other upgrade protocols retain ordinary half-close behavior.
No-client time starts at registration, clears on WS admission, resets
only on last disconnect; HTTP/SSE/health polls never reset it. Monotonic times
and revision and live-registry checks guard precise idle timers against reconnect/removal; stop commits
closing admission under that same lock before waiting for the task callback.
`forward_idle_watch` takes 0.01..604800 finite seconds, requires an attached live
task, replaces its forward's policy without resetting the interval, and stops
with reason `idle`. No hardcoded editor policy/default. Observed closure depends
on protocol/network detection. Removing a watched forward stops its stable task
with `forward_removed` (even with active WS or pending expiry); unwatched/generic
removal preserves the process. `removeForwardRecord` commits deletion and captures
the watched identity under the registry lock, then awaits `StopTaskID` outside it.
Reliable removal-event delivery covers direct board deletion and transactional
Done/cancel/cascade (`ticket_done`); expiry's missing-record check covers the
pre-event window. Task/lifecycle callbacks use plain forget, avoiding self-join,
and stable IDs keep repeated cleanup from stopping a reused name. Exit/unload
cancels timers; existing streams retain generic proxy behavior until their
upstream task shutdown; independent streams cannot resurrect removed state. The free
IPv4 `127.0.0.1` port helper `free_loopback_port()` returns a closed-listener
candidate, never a reservation; plugins must bound bind-collision retries.
Addresses contain no credentials; frontend still opens via user-only Open.
Exact types and lifecycle/timing contracts: [Plugins](wiki/plugins.md).

## Global home (`OMO_HOME`, default `~/.local/omo`, `%APPDATA%/omo` on Windows)

```text
layout.json  server.yaml  token  settings.yaml  omo.db
relay/state.json  private relay identity, admission secret, paired trust and receipt metadata (not exported)
projects/<id>.yaml  profiles/<name>.yaml  roles/<role>.yaml  prompts/<name>.md
run/            run.lock, runtime.json, omo.log, omo.sock, autostart.json (0700)
worktrees/<project>/<ticket>   agent worktrees      ceo/   the CEO agent's folder
workdirs/<ticket>   working folders of tasks without a project (kept after Done until the user removes them)
logs/           agent transcripts (<ticket>-<name>-<random>.log)
images/<uuid>.<ext>   uploaded images (the record and the original name are in omo.db)
images/terminal/<uuid>.<ext>   images dropped into terminals (no record; deleted keep_days_after_done days after upload)
usage/<name>.lua  skillsets/<name>.yaml  plugins/<name>.yaml (+ plugins/<name>/ the installed plugin)
skills/<name>   skill set checkouts   run/usage.json  run/engine-pins.json  run/export/
mcpservers/<name>.yaml  relayed MCP servers   logs/mcp/  their logs   backups/  files an import or an MCP registration replaced
```

`server.yaml` also contains `relay_url` and `relay_enabled` (false by default). Human `omo relay connect|disconnect` persists state/configuration and applies immediately; ordinary config edits apply on restart. Relay administration requires local socket human provenance; board.User alone is insufficient. See [Outbound relay host](wiki/relay.md).

`server.yaml` keys: `host` (default `127.0.0.1`), `port` (8090), `auth` (`token`, `basic` or `none`), `basic_auth` (`user:password`), `origin_check` (default on), `allowed_hosts` (extra Host/Origin names), `proxy_base_host` (empty by default; enables forward subdomains), `proxy_label_prefix` and `proxy_label_suffix` (empty; compose a single label around the 32-hex-character id), `public_url` (the advertised address: absolute `http(s)://host[:port]`, no path, query, fragment or credentials; printed first at the start, `ServerInfo.address`, base of ticket links in plugin payloads; the Host check accepts exactly its host and port, the Origin check its https scheme too; listening stays on `host`/`port`). Edit them with `omo config list|get|set|unset`. The login token is generated once, stored in `token` and reused on every start; `omo config rotate-token` replaces it and a running server keeps the old one until its next start.

Agents act through the socket with the header `X-Omo-Session: <session id>` (`omo ai` sends `OMO_AGENT_ID`). No header means the user. A header naming an unknown or ended session is rejected with 401, never downgraded to the user.

## Native UI application

`ui/` is the Tauri 2 local/direct/relay shell; only `ui/setup/` is bundled, never
`web/dist`. The Rust workspace separates `core` (configuration/auth validation,
native HTTP, capabilities and notification cursor/dedup persistence) from
`src-tauri` (setup-only command ACL, OS credentials, remote WebViews, native
notifications and platform keyboard/auth settings). Run `npm ci`, `npm run dev`,
`npm run build` and `npm run check` from `ui/`; that directory's Cargo config
also supplies the Android Wry auth extension. Desktop local mode discovers the
normal runtime/install (including limited GUI PATH), verifies release checksums
on a missing install, and starts through hidden `omo ui-local start` JSON.
`service.StartOrAttach` serializes detached launches and reports ownership only
for its newly ready child. `local.rs` captures the random control capability;
`desktop.rs` serializes native operations and applies owned-only tray/close/Exit
behavior (`stop_with_window`, default false). Attached/direct servers never gain
ownership; replacement instances cannot be stopped by an earlier capability.
After control failure, native lifecycle probes the normal run.lock before
retiring stale crash metadata; a still-held lock preserves ownership on error.
Android offers direct/relay modes, refuses local mode and uses the `ui/notifications` native plugin:
WorkManager periodic GET polling (15 minutes or later) or a user-started dataSync
foreground service with an ongoing notification and five-second polls. Android
15+ dataSync runtime limits apply; timeout stops the service and reports status.
Authenticated Android polling requires remembered credentials. Work configuration
is Keystore encrypted; jobs/intents carry no credentials. Both modes use the
Rust delivery journal through JNI, without a WebView or Tauri event loop. The
checked-in Gradle target uses SDK 36 / NDK 29 / JDK 21; do not regenerate it with
android:init. Focused platform tests: from ui/src-tauri/gen/android after a build,
./gradlew --no-daemon :tauri-plugin-omo-notifications:testDebugUnitTest. Robolectric runs offline on jars Gradle resolves (`build.gradle.kts`, one entry per SDK a test names; guarded in `ui/tests/release.test.mjs`).
Root buildscript/project repositories and buildSrc's plugin/dependency repositories
prefer Google's Maven Central mirror before Central; keep these scopes aligned
so plugin-portal redirects do not reintroduce shared-runner HTTP 429 failures.
Remote pages have no native command capabilities. The board's browser notifier
honors `__OMO_NATIVE_UI__.notifications`; the shell injects it only into its
configured board documents while native polling is enabled. Tests: core Rust,
Node bridge tests, affected board notification tests, focused service/CLI tests,
and the opt-in isolated Linux connection and local lifecycle probes.
Build/extension details and verified platform limits:
[omo ui](wiki/ui.md).

`ui/core/src/relay` is the native version-1 relay library (RustCrypto final
FIPS-203 ML-KEM-768, strict Go-compatible codecs, mutual proof, encrypted records,
notification crypto). `RelayClient::open` creates/loads a private identity;
saved profiles use `restore` to fail on missing secrets. Explicit `begin_pair`
saves the commitment, consumed reveal and candidate root before dependent sends;
`Pairing::accepted` and fresh `reconnect` check encrypted acceptance/ready against
saved key, epoch and original attempt id. No automatic ceremony/root replacement.
`SecretStore` owns atomic durable private snapshots; `omo_ui::RelaySecrets`
adapts OS credentials, and headless Android storage can implement the same trait.
`RelaySession::split` has a globally ordered cloneable sender and one receiver;
its control closes the socket, erases keys and releases reconnect ownership before
reporting completion. Bounded queues require consumers to enforce stream credits.
`StreamMux` adds bounded streams with read-consumption credit, fair writes,
ordered FIN and reciprocal-reset cancellation. `BoardTransport::start` supplies
the desktop/Android private loopback board endpoint, ephemeral native Basic
credentials and status subscriptions; it retries saved-trust authentication
with fresh session keys after loss, never replaying requests or terminal input.
`close` joins the listener, accepted connections and its own authentication work.
Only headers needed for virtual Host/Origin/close and bridge authentication
change; HTTP bodies, assets, SSE and WebSocket frames remain opaque.
`RelayConnection` owns explicit pairing or saved-trust reconnect, public
`RelayView` state and the bridge, joining its socket/transport on `close`.
Config's additive `host_id` and `relay_allow_loopback_http` preserve saved
direct/local profiles. `src-tauri/relay.rs` uses OS `RelaySecrets`, restores the
saved route on startup and opens the board after authenticated acceptance/Ready.
Native `relay/auth.rs` consumes provider discovery and the private browser handoff;
setup receives presentation/provider ids and a resolved route only. `relay_provider`
is additive public metadata; private OIDC credentials/principal remain in
`RelaySecrets` and the reduced encrypted notification capability. Sign-in opens
the system browser and leaves PIN/full-key acceptance mandatory. Reauthentication
restores the same identity and trust; expiry/401 reports `sign_in_required`.
Focused OIDC/real-board/JNI coverage: `node ui/scripts/relay-probe.mjs --oidc --notifications`.
Setup displays the proved PIN/exact accept command; full raw key stays under
Advanced. New ceremonies are explicit and receive fresh identities/randomness.
Desktop host titles have an immutable Host content prefix; setup-only ACL plus
`trusted_setup_document` keep remote documents out of native commands. Android
`TrustedChrome` surrounds separate setup/host WebViews with native labels, colors
and a Connection button; `RemoteBoard` has no Tauri command interface. Relay
notifications use `RelayNotifier` and a separate `RelayDelivery` receipt journal,
never the bridge/direct `/api/ui/notifications` cursor. Native GETs authenticate
fresh outstanding request IDs and decrypt against the saved host/device/epoch/root.
An authenticated batch atomically saves deduplicated comment IDs, pending OS
notices and its receipt before another GET can acknowledge it. Only a matching
authenticated acknowledgment retires the receipt; lost/invalid/204/error replies
retain it. Authenticated `invalid_ack` clears only that stale receipt. Desktop
persists a private streamed connection journal under an OS file lock (including
across desktop processes); exact decimal-string ID ranges compact history
without dropping gaps or imposing the public configuration size limit.
Android JNI uses synchronous Keystore-
encrypted journal callbacks and a reduced saved notification capability (no
pairing seed), without Tauri/WebView/UI socket. Both Android scheduling modes
retain their OS behavior. Pending delivery survives restart, and activation waits
for the matching relay board endpoint after a cold Android launch.
Focused checks: core cargo tests, Node bridge tests,
`node ui/scripts/relay-probe.mjs` for real Go relay/host acceptance/recovery/restart,
`node ui/scripts/relay-probe.mjs --board` for real embedded board/API, chunked
upload, SSE/terminal streams and automatic host/relay recovery without re-pairing,
`node ui/scripts/relay-probe.mjs --device` for this computer's ports against the real core
through the relay (manual, agents, approval, off),
`node ui/scripts/relay-probe.mjs --notifications` for real GET mention batches,
receipt loss/restart/invalid_ack and headless JVM calls into the actual JNI source,
focused Android notification JVM tests, and Android arm64/Windows GNU shell
compilation. Device OS scheduling/Keystore/taps and native desktop relay toasts
remain runtime validation limits. See [native relay library](wiki/ui.md#native-relay-library).
Desktop **Connection… → Apps** reads the authenticated forward registry after
`ui.forwards.tunnel.v1` negotiation. **Open preview** uses a real HTTP `.omo`
origin (name plus stable forward ID) at the app root, with start_path only for
initial navigation. Tauri per-WebView SOCKS routing pins that host:80 to the
existing `ForwardConnector`; no system DNS/hosts or direct upstream connections.
Root assets, streaming and application WS use the same transport. **Expose on
this computer** binds `127.0.0.1` at a validated user-selected port; refresh shows
local errors/status even when registry reads fail, and **End exposure** releases
it. Setup-only native commands: get_forwards, preview_forward, expose_forward,
stop_forward; Android rejects them and advertises no tunnel support for the Connection screen (over the relay Android still reaches apps: `server.proxyOpenResult.tunnel_url`, the `omo-ui:open` key `tunnel`, `ForwardListener::apps` started in `relay.rs` `open_board`, `AppProxy.kt` proxy override for `*.omo`, `LinkPolicy.isApp`; `relay_board.rs` tests it against the real Go relay). Old servers
keep the board with desktop forwarding unavailable. Preview documents receive
no board bridge/credentials or setup permissions; native shortcuts/clipboard and
related popups remain enabled. Last-preview close, reconnect, disconnect and
exit join listeners and tunnels; owned-server tray hiding retains the connection.
`ui/core/src/forward_listener.rs` owns bounded loopback/SOCKS workers;
`ui/src-tauri/src/forwards.rs` owns connection resources. Windows uses a separate profile
per preview family and waits for BrowserProcessExited before deleting it;
macos-proxy uses WKWebsiteDataStore and sets the app's minimum macOS to 14.
Focused checks: `npm run check` in ui, native builds, and
`dbus-run-session -- python3 ui/tests/forwards_smoke.py --fixture <standalone-server-test-binary>`.
The probe checks Linux native origins/assets/SSE/WS, credential/command isolation,
keybinds/clipboard, final-view close, ports and active-stream reconnect/disconnect/exit
lifecycle. `cargo test -p omo-ui --lib --locked` checks the compiled native ACL
(including related-child labels) and cleanup continuing after errors. Related
WebKit child IPC response delivery was not established; see wiki/ui.md.
Windows cross-compilation
and Android checks do not establish runtime behavior; macOS needs a native runner.

Native **Connection… → Proxy browser** opens arbitrary HTTP/HTTPS addresses
through the core, with the same preview toolbar and lifecycle. Capability
`ui.browser.tunnel.v1` enables `open_proxy_browser({address})` only in bundled
setup; the web board has no entry point. Android uses `android_browser.rs` and
`ProxyBrowserActivity` in a non-exported separate process/data directory so its
all-address proxy never changes the board WebView proxy. `ProxyBrowserOwnerService`
is bound from the browser process, preserving owner priority; browser Binder death
retires the Rust listener, and owner death closes the browser. Navigation waits for
proxy setup, removes implicit loopback bypass, and carries no board credentials. `ForwardListener::browser`
uses SOCKS CONNECT for domain/IPv4/IPv6 destinations; `ForwardConnector::connect_browser`
opens `/api/ui/browser/tunnel?target=<host:port>`. This user-only native endpoint
rejects Origin headers, resolves DNS and dials TCP on core, then streams bounded
binary messages without inserting auth into target traffic. HTTPS stays end-to-end.
`preview_navigation_allowed` admits arbitrary web origins only for this mode;
normal previews retain origin scope. Windows supplies explicit SOCKS arguments
and `<-loopback>` to prevent local bypass. Relay connections use their authenticated
private board transport. Focused coverage: `TestUIBrowserTunnel`, core chrome/forward
tests, setup Node tests and compiled native ACL tests. See [proxy browser](wiki/ui.md#proxy-browser).

Native app and external-page windows show a separate bundled browser toolbar with
Address, Back, Forward, Reload and Go. `browser.rs` owns sibling toolbar WebViews
and the window registry; lifecycle code uses `windows::get`/`all` because Tauri's
single-WebView lookup excludes windows with toolbar siblings. Toolbar navigation
uses the existing link policy, and app documents gain no command permissions.
`browser-location.js` reports same-document history changes. Board documents and
proxy bootstrap grants keep the toolbar hidden. `hide_browser_controls` defaults
false, persists on forwards (schema 14), and is also accepted on plugin page
results. The VS Code plugin sets it true. Registry Open carries it separately
from the opaque destination URL; native blank reservations consume the
`omo-ui:open` envelope before navigation. Related app windows inherit the flag. Android `BrowserPageHistory` associates
preferences with WebView history entries, preserving both flag values across
Back/Forward, repeated addresses and board notification navigation.

Links in the ui: `ui/core/src/links.rs` (`LinkPolicy`, `normalize_hosts`, `outside_target`, saved hosts) decides what a ui window shows itself (the board's host and below on the board's port, plus the user's hosts, wildcards with `*`); every other http(s) link goes to the normal browser (`src-tauri/src/links.rs`, `navigation_allowed` only refuses, `new_window_allowed`/`open_outside` open the browser, and `outside-links.js` turns a trusted foreign link click into a window request; Android `RemoteBoard.kt` + `LinkPolicy.kt`). Each window builder sets `on_navigation` and `on_new_window` through it; `ui/tests/links.guard.test.mjs` fails on one that does not. Settings: `set_link_hosts`, the Links section of `ui/setup/`. See [omo ui](wiki/ui.md#links-that-are-not-omos).

## Native UI protocol

`internal/api/ui.go` defines additive UI wire types and flags. `POST /api/ui/capabilities`
exchanges each side's `features` list; unknown/absent client flags are harmless and
no list is persisted. Server flags: `ui.capabilities.v1`, `ui.notifications.poll.v1`,
`ui.forwards.tunnel.v1`, `ui.browser.tunnel.v1`, `ui.device.v1`.
`GET /api/ui/notifications?cursor=<decimal-event-id>&limit=<0..200>` scans committed
events in a board read transaction (`board/ui.go`), returning
`{notifications:[{id,kind,title,body,destination}],next_cursor,has_more}`. These routes
are registered as `userOnly` in `server/ui.go` and use existing auth/Host/Origin
checks; native HTTP clients omit Origin, with no CORS exception. Each UI retains
its own cursor; the bell routes and mentions seen marker stay independent.
The scan limit counts events, so an empty page can have `has_more=true`.
Notification IDs are stable event IDs; comment payloads and category transitions
between committed ticket summaries generate mentions, questions, attention and
review notices on demand, without a new queue or delivery state. Invalid syntax
is 400; unavailable history is 409 with `reset_cursor` and `latest_cursor`.
The existing SQLite AUTOINCREMENT sequence preserves recovery information even
when all events have been removed. The exact protocol, examples, initial
baselining and retry rules are in [Native UI API](wiki/ui-api.md).

Desktop forward transport: `GET /api/ui/forwards/{id}/tunnel` is another
`userOnly` route (`server/ui_tunnel.go`), reserved as a board WebSocket before
browser forward fallbacks. Required subprotocol `ui.forwards.tunnel.v1` carries
root HTTP/1.1 as binary messages up to 64 KiB, with arbitrary boundaries and no
half-close. A pipe gives the inner HTTP server ordinary deadline semantics;
output drains before HTTP close ends the outer socket. Registry checks on every
request precede the existing root proxy/activity path. Inner Host must be a
loopback authority (`127.0.0.1`, `localhost`, `[::1]`, optional valid TCP port) or
the selected forward's exact `<label>-<id>.omo` HTTP host (implicit/explicit 80);
unrelated/malformed authorities get 421 before upstream work, including on
keepalive and app upgrades (HTTP parser errors may return 400). The shared wire
fixture pins the Go/Rust virtual label contract. Preview path validation runs
only for that action; query backslashes remain data and no row's preview error
discards the registry or blocks local exposure. SSE and nested app WS
stream through bounded buffers. Outer handshake auth never enters app traffic.
`ui/core/src/tunnel.rs` exports desktop-only `ForwardConnector::new(&Config,
&str)`, async `connect(&str)` and `ForwardTunnel` (Tokio AsyncRead/AsyncWrite).
`BoardClient::capabilities(android)` returns independent optional notification
and forward support; Android excludes the connector and tunnel advertisement.
Shared Go/Rust wire fixture: `internal/api/testdata/forward_tunnel_v1.json`.
Focused checks: server `TestUIForwardTunnel`, existing UI/auth/proxy tests and
`cargo test -p omo-ui-core` from `ui/`. Wire and lifecycle details: [Native UI API](wiki/ui-api.md).

Desktop side of the device channel (`ui/core/src/ports.rs`, `device.rs`, `ui/src-tauri/src/device.rs`):
`Config.ports` (`{mode: off|manual|agents, targets}`, off by default and for configs saved
before it; `Config::validate` resets it for local mode and Android and normalizes the
targets) is the per-connection setting. `Policy` (setting plus per-connection approvals,
which count in agents mode only and are never announced as named targets) decides every
dial; `DeviceChannel` announces the name and setting, answers `connect` requests after the
policy check (`refused` with a reason, else dial, then the stream socket), asks an `Approver`
for `approve` (60 s, withdrawn by a new snapshot), closes streams the new setting no longer
allows at once, closes port streams while ports are off and reconnects by itself. The shell
opens it only for an external host on desktop whose capabilities include `ui.device.v1`
(`Connection.device`, closed in `forwards::close_connection`, so on disconnect, reconfiguration,
host switch and exit); the relay uses its private board endpoint like the forwards. Setup-only
commands `set_ports`, `set_terminal` and `answer_device_approval`; the question is shown by the bundled
Connection screen (`#device-approvals`). Android never offers, stores or opens it (the
commands refuse). `approve` carries `owner` (the asking agent's name or `user`). Tests: core
`ports` unit tests, `core/tests/device.rs` (scripted host), `device_live.rs` (real core through
the relay, `relay-probe.mjs --device`), `ui/tests/setup.test.mjs`.

`Config.terminal` is a separate per-connection grant, false by default and for old configs;
validation clears it for local mode and Android, and Android serialization omits it. Only
bundled Connection setup accepts `set_terminal`, after a modal security warning and explicit
confirmation naming the host; Cancel/Escape never grant access. Both port and terminal setters
carry the displayed connection id and recheck it under the native operation/session locks,
so a queued grant cannot enable a replacement host. Native entry points reject Android and local
mode. The device channel stays open when either ports or terminal access is on.
`device_terminal.rs` and `device_terminal/{unix,windows}.rs` run the user's shell with the
requested folder and size, queue `terminal_opened` before output and drain output before
`terminal_exit`. Input/output are base64 control messages with 32768-byte raw chunks and
bounded queues; failed/overflowed input ends the channel, so the core observes the loss.
Every open checks the UI's current grant. Revocation cancels pending starts and joins all
process, reader and writer workers. Disconnect/reconfiguration/host switch/app exit use the
same connection cleanup; channel loss kills sessions before reconnecting. Unix uses openpty,
the account shell, a controlling session and frozen descendant/process-group termination
before reaping (the core web terminal's force-stop boundary, not containment of deliberately
reparented processes). Windows uses ConPTY and a suspended root assigned to a kill-on-close
Job before resume. Android has no PTY implementation. `relay-probe.mjs --device` also builds
the real CLI and exercises terminal open/send/read/close and exec as the fixture's live agent,
with terminal-only sharing, off refusal and revocation. Cross-compilation does not establish
Windows/macOS runtime behavior.

Reverse device transport: `ui.device.v1` is advertised by capability exchange.
`GET /api/ui/device` (subprotocol `ui.device.v1`) and
`GET /api/ui/device/{device}/streams/{stream}` (`ui.device.stream.v1`) are
`userOnly`, reserved board sockets under the normal Host/Origin/auth gates.
`server/device_ports.go` owns the ephemeral registry, settings reconciliation,
approvals and loopback listeners; `server/ui_device.go` owns control/stream
handlers and bounded pumps. `GET /api/devices` (`agentRead`) and
`POST /api/devices/ports/open|close` (`agentWrite`) are shared by CLI/MCP commands
in `aicmd/device.go`. Manual exposes exactly named targets; agents mode also
permits dynamic loopback targets and approval-gated network targets. Off,
removal and disconnect synchronously revoke listeners/connections. Agent opens
probe a stream before returning an address; approvals expire after 60 seconds,
connect requests after 20 seconds. Agents also use a shell on the UI computer
(`server/device_terminal.go`, `aicmd/device_terminal.go`; routes `GET /api/devices/terminal`
and `POST /api/devices/terminal/open|send|read|close`, `POST /api/devices/exec`, all
`agentRead`/`agentWrite`): sessions travel as `terminal_*` control messages on the
device channel, the UI answers `terminal_opened` before a session counts as running,
the server refuses while the device's terminal is off and sends nothing, turning it
off or closing the channel ends the sessions, a session belongs to the agent session
that opened it and ends with it, unread output is bounded, and sessions are not in
the board's terminal list. Tests: server `TestDeviceTerminal*`, aicmd
`TestDeviceTerminal*`.
Wire types live in `api/ui.go`; the web board does not read them. Contract:
[Native UI API](wiki/ui-api.md#ui-device-channel-desktop). Focused tests:
`go test ./internal/server -run TestUIDevice` and `go test ./internal/aicmd -run TestDevice`.

## Invariants

- A change is committed to SQLite before it is acknowledged, and every committed change appends an `events` row. The event stream tails that table, so clients get every event once, or an explicit `resync`.
- The board owns every rule. Routes only map requests onto board calls and add no rules of their own. User and agent actions record intent (for example approving sets `review_stage = merging`); only the engine performs git work and then calls the engine-facing methods.
- Inside `board` a transaction callback queries only through its `tx`, never `b.db` (single connection, would deadlock). Never hold a board transaction across slow work.
- Nothing omo-related is written into a project folder, `.git/info/exclude` is never written, and omo never edits the user's git config. Worktrees live in `OMO_HOME/worktrees`. The only git command omo runs in an existing user's folder that changes it is `git merge --ff-only`, after a read-only check that nothing is in the way (an export reads the remote settings there and pushes from a private repository that borrows the objects); omo never runs `merge --abort`, `reset` or `checkout` there. omo itself pushes only the reviewed commit of an exported ticket (`gitops.PushCommit` for ordinary pushes and `PushReviewedUpdate` for a reviewed re-export, only to the ticket's own recorded branch and never onto a remote branch omo did not push there; ordinary pushes refuse non-fast-forwards; reviewed re-exports may replace the last recorded push after a rebase, and both carry `--force-with-lease` with what `ls-remote` saw, so a remote branch created or moved in between makes it fail); the export agent opens the pull request and does not push.
- No board transaction spans a git operation, a process start or a wait: the engine calls the board between git steps. Agents never see session ids; the engine acts as `board.System`.
- Producers return empty slices and objects, never nil, so clients see `[]` and `{}`.
- Display text never determines semantic state. `tickets.attention_owner` (schema 11) identifies the producer of an attention flag; planner and health checks replace or clear only their own flags. Export failure membership comes from `ticket_projects.export_state`, and removal renders the remaining rows. `agent_sessions.end_kind` / `api.AgentSession.end_kind` carries `stopped`, `finished`, `crashed`, `usage`, `shutdown`, `user`, or `""` while running or for a historical unknown; `end_reason` is display only. `archtest/displaystate_test.go` guards runtime end-message reads and attention parsing. The schema migration alone recognizes exact legacy user-stop and complete planner/export messages; unmatched or shortened old flags stay unowned (see Updating in `wiki/running.md`). Creation errors attach `api.FieldDetail` at the check that knows the field; the web places them from details or error codes.
- Every non-GET `/api` request needs `Content-Type: application/json`; JSON bodies are decoded strictly (unknown keys are errors). The one exception is the image upload, which needs `application/octet-stream` (`rawUpload` in `server/errors.go`); like JSON, no cross-site form can send it without a preflight.
- Unix-only process or socket code needs its Windows counterpart in a `_windows.go` file.

## Tests

Inside a Go test binary `db.Open` turns SQLite's per-commit disk flush off (`synchronous=OFF`, `db.syncPragma`, `testing.Testing()`); omo itself keeps the default and flushes every commit. `make check` is the required local gate and matches CI; it runs every stage even when an earlier one failed and names the failed stages at the end, so one run reports all problems (CI steps and jobs do the same: none is skipped because another failed): `gofmt -l` must report nothing, `go vet ./...` must pass, `staticcheck -checks U1000 ./...` must report nothing where staticcheck is installed (CI skips it), `go test ./... -timeout 900s` must pass.

Engine and end-to-end tests run agents as the scripted fake agent (`internal/fakeagent`): the test binary's `TestMain` calls `fakeagent.Main()` when `fakeagent.Enabled()`, and a profile with CLI `custom` runs `fakeagent.Command()` with `fakeagent.Env(script)`. `internal/e2e` builds the server from its parts (`server.New` with a runner, `ListenSocket`, the handlers served, `StartEngine`) and asserts on the board and the repositories; it is skipped on Windows. No test calls a real model.

Test helper processes that run the test binary again (such as the helpers in `internal/agents`) must not block with a bare `select {}`: built with `CGO_ENABLED=0` (as `make` does) the runtime ends such a process as a deadlock. Use a sleep loop.

Tests isolate state: `t.Setenv("OMO_HOME", t.TempDir())`, and `XDG_CONFIG_HOME` (login autostart) into a temp dir. Before starting the omo binary, invoking its CLI or calling `server.Run`, a test environment drops **every** inherited `OMO_` variable (case-insensitively) before adding its own; an inherited socket override bypasses an isolated home. `childenvtest.SetOmo` and `CheckOmo` guard the smoke, CLI and helper environments; the browser harness uses the same samples. They never touch `~/.local/omo`, a real autostart location, real projects or a running omo, and never depend on the developer's git config. Wait for a stored event or state instead of sleeping. A test that starts a server stops it on every path, including failure.

Stress testing: `scripts/stress/run.py` (Linux/Python 3) pins descendants to two
allowed CPUs, oversubscribes workers, removes inherited `OMO_` values before
children start, and isolates HOME/XDG/git state. `make stress` defaults to full
20 Go race/shuffle and 10 throttled browser attempts. It builds browser sources,
records commit/tree/content provenance and every result in unique `bin/stress/`
folders, preserves failure artifacts, and fails on any failed/incomplete attempt.
`make stress-check` checks accounting, isolation and descendant cleanup. The Go
AST guard in `internal/testguard` rejects short real elapsed upper ceilings;
`web/src/timing.guard.test.ts` rejects fixed Playwright waits without matching
comments/examples. See [contributor guidance](wiki/contributing.md#tests-that-stay-deterministic-under-load)
and [calibration evidence](wiki/stress-calibration.md). Subsets are diagnostic,
never acceptance counts. Chromium throttling gates new pages and popup external
resources; initial inline popup scripts cannot be guaranteed throttled.

## CI and releases

- `.github/actions/setup/action.yml` is the shared Go/Node/npm/shell/board/Playwright preparation. Callers opt into the tools and builds they need.
- `.github/workflows/pull-request.yml` classifies both names of changed files (`scripts/ci/changes.mjs`) and calls reusable checks/builds. Documentation no test reads (`wiki/`, `.github/assets/`, `CLAUDE.md`, `AGENTS.md`) skips checks; board-only changes still run the full Linux Go, board and browser suites but skip Windows. Native packaging is omitted only for known independent board, plugin, relay-executable and container paths. Unknown, empty or truncated lists run everything.
- `.github/workflows/checks.yml` owns `make check`, `make stress-check`, CI helper tests, `make web-check`, all four browser shards and the Windows package/test groups. `archtest.TestWindowsTestGroupsCoverEveryPackageOnce` keeps those groups complete. `containers.yml` builds and tests core and relay on native Linux amd64/arm64, saving the tested images as artifacts.
- `.github/workflows/build-binaries.yml` cross-builds both `omo` and `omo-relay` for six platforms and packages each executable with its licences/notices. `scripts/ci/package.mjs` preserves the existing core archive contract.
- `.github/workflows/nightly.yml` calls `cycle.yml` when the default branch changed in the previous 24 hours (or when dispatched). `.github/workflows/release.yml` calls the same cycle for a published release tag. The cycle runs every check and every shipped build, then a success gate allows final asset collection/checksums and image publishing. UI jobs have no direct release publishing. `archtest/cycles_test.go` guards failure propagation across these dependencies.
- `.github/workflows/ui-desktop.yml` / `ui-android.yml` build native packages for PRs and both cycles. Desktop installers are unsigned. Stable Android uses the persistent installation key from five `OMO_UI_ANDROID_*` secrets and verifies its SHA256 certificate; nightly/PR APKs use the debug key. All packages become workflow artifacts before the final cycle collection. Exact artifacts, commands and key setup: [omo ui](wiki/ui.md#release-installers-and-ci).
- `scripts/ci/version.mjs` maps stable tags to core/relay tag + normalized UI SemVer; nightly commits to `nightly-<sha>` + `0.0.0-nightly.<sha>`; PRs to `pr-<number>-<sha>` + `0.0.0-pr.<number>.<sha>`. A numeric-only SHA gains a `g` prefix in UI SemVer. There is no fixed PR build version.
- `.github/workflows/publish-container.yml` loads the tested core/relay image artifacts, pushes both architectures and assembles their manifests. `ghcr.io/scolastico-dev/one-man-office` and `ghcr.io/scolastico-dev/one-man-office-relay` receive `nightly` or stable version + `latest` tags only after the cycle gate.
- Release assets include a shared `SHA256SUMS` over both Go programs and all seven native UI installers/APK. Nightly stores the same bundle as a workflow artifact. `release.yml` syncs the release tag's plugin-only tree to the `release` branch after the complete cycle; manual dispatch with `ref` only checks and syncs that plugin tree.
- `.github/workflows/stress.yml` remains a manual constrained campaign with unchanged full-suite attempts and reporting, using the shared setup action.

Release assets must keep these names, because the installers and `omo update` depend on them: `omo-{linux,darwin}-{amd64,arm64}.tar.gz`, `omo-windows-{amd64,arm64}.zip`, `SHA256SUMS`. Each archive holds the binary with `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES`; the image has them in `/usr/share/doc/omo/`. `THIRD_PARTY_NOTICES` comes from `make notices` (`tools/notices`): the Go standard library and every module linked on any release platform, from the module cache, then the npm packages whose code is in the bundle, which the web build writes to `web/third-party-notices.txt` (`vite.config.ts` `thirdPartyNotices`); a module or package without a licence file fails it. The bundle keeps the dependencies' licence comments. The Makefile injects the version with `-ldflags`; do not add a second version source.

The container entrypoint (`docker/omo/entrypoint.sh`) runs `omo config set host 0.0.0.0` and then `omo`; the image exposes port 8090.

## Change checklist

1. Read the owning package and its tests; check `git status` and preserve unrelated work.
2. Add or update the narrowest useful test, run it, then run `make check`.
3. Run `git diff --check` and inspect the final diff.
4. Update the `wiki/` pages (and `README.md` when its short overview changes) and this guide when user-visible behavior, commands, the home layout or release assets change.
5. Document only current behavior; git history is the record of old behavior.

## Web UI forward transport

`internal/proxy` is the reusable data plane; it registers no browser route and
performs no authentication. Create one `proxy.NewTransport()` for the server,
reuse `Handler(api.ProxyForward, proxy.PathMode|proxy.SubdomainMode)` after the
router authenticates and selects a live forward on every request, and call
`CloseIdleConnections()` on shutdown. Two shared connection pools separate TLS
verification policies; target connections bypass environment HTTP proxies.
Path mode checks the literal `/proxy/<id>` prefix and strips it only when the
record requests it; subdomain mode leaves the request path unchanged.
`X-Forwarded-Prefix` is sent only for path mode with `strip_prefix=true`, naming
what was removed; it is absent when the path prefix is retained or in subdomain
mode. Conventional client-IP headers (`X-Real-IP`, `True-Client-IP`, provider IP
headers and related legacy variants) are removed alongside client forwarding
headers; `X-Forwarded-For` is derived from the accepted connection's RemoteAddr.

The router supplies `proxy.WithRequestContext(r, proxy.RequestContext{...})`:
`PublicScheme`/`PublicHost` are the accepted public request origin (never arbitrary
forwarding headers), `BoardURL` is the board's accepted origin for the error-page
link, and `RemoveAuthorization` is true only for positively identified omo
credentials, including omo Basic auth. App Authorization otherwise survives.
`OnError func(error)` optionally reports upstream connection/TLS failures to the
router's logger; a cancelled client request produces neither a failure callback
nor an unavailable page. The page explains both connect and TLS failures.
All generated proxy HTML (including router denial/missing pages and sign-in)
uses `Referrer-Policy: no-referrer` and `Cache-Control: no-store`, so board
links avoid the app Referer fallback. The unavailable page adds the board
origin's root slash without reencoding its query and keeps template escaping.
The reserved cookie names are `proxy.SessionCookie` (`omo_proxy_session`) and
`proxy.ForwardCookie` (`omo_proxy_forward`); neither is sent upstream or accepted
from upstream Set-Cookie. `X-Omo-*`, `Omo-*`, client forwarding headers,
`omo-token.*` WebSocket protocols and the defensive `proxy.GrantQuery`
(`__omo_proxy_grant`) query key are removed. Other Cookie headers and application
credentials remain. Responses stream through `httputil.ReverseProxy`, including
upgrades, without board security/cache headers. Target redirects and cookie
paths/scopes are rewritten; connection failures get an escaped HTML page.
Absolute and protocol-relative target redirects are classified by host and port
regardless of URL userinfo; target userinfo is discarded before rewriting to the
path forward or accepted public subdomain origin. External redirect userinfo is
preserved with the external destination.
Path-mode redirects with a path are resolved at the upstream request URL before
being mapped into the forward. Escaped relative paths are joined to the upstream
directory before literal and encoded dot segments are normalized together, so a
literal parent segment cannot consume an encoded dot segment prematurely.
Non-dot path escapes (including encoded slashes), duplicate slashes and
query/fragment escapes are preserved. Literal backslashes in redirect paths use the
browser's separator interpretation; malformed path-mode Location values are
dropped, as are authority-less HTTP(S) references such as `http:/x` and
`http:../../x` that browsers can resolve onto the board origin. The rest of the
response is preserved. Request path bytes are never
normalized. Grant-query filtering recognizes both `&` and legacy `;` separators
without reencoding unrelated query bytes.
`__Host-` application cookies keep `Path=/`, which browsers require for those
names; this is shared root scope, consistent with trusted apps, rather than a
cookie isolation boundary. Other applicable cookie paths receive the prefix.

Path-mode apps share the board's origin, including its localStorage; this
transport provides credential filtering, not isolation from trusted app code.
Upstream `Service-Worker-Allowed` and `Clear-Site-Data` remain intact, including
persistent origin effects; omo itself installs no service worker. Removing a
forward or completing/cancelling its ticket blocks new requests, but does not
forcibly close existing WebSocket/SSE/streaming connections.


## Web UI browser routing and sign-in

`BrowserHandler` validates Host, then classifies proxy traffic before the
board's Origin/auth/JSON checks, CSP/cache headers and mux. Explicit paths
`/proxy/<id>/...` select a live forward; `/proxy/<id>` redirects with 307 to
its trailing slash, preserving the query. Open supplies the record's
`start_path` and query. A same-origin Referer under `/proxy/<id>/` redirects
root paths (including `/api` and `/assets`) under that forward with 307,
retaining method, body and query. With no Referer, application WebSockets
select `proxy.ForwardCookie`. The registered board sockets
`GET /api/agents/{id}/terminal` and `GET /api/terminals/{id}/socket` always
stay on the board, even with a proxy Referer; other `/api` WebSockets remain
available to apps. Normal board HTTP/event streams keep their existing
Origin/auth/security behavior. App Origin, CORS and WebSocket policy is the
upstream's; proxy authentication always runs first.

`POST /api/proxy/forwards/{id}/open` is a `userOnly` board API route with normal
JSON/auth checks; optional body is an empty object. It returns `{url: string, hide_browser_controls?: boolean}`.
Token mode returns `/_omo/proxy/bootstrap#<grant>` on the preferred forward
origin: a configured subdomain, otherwise the canonical public_url origin or
accepted request origin when public_url is unset. The printed
omo.localhost address is a local access hint and must not replace a remote
browser's host. Its external, embedded `proxy_bootstrap.js` clears the fragment with
`history.replaceState` before POSTing `{grant}` to `/_omo/proxy/exchange`, then
uses `location.replace` on the returned server-owned start URL. These internal
endpoints are reserved before fallbacks and use board Origin/security headers.
The exact bootstrap GET/HEAD document accepts top-level `navigate`/`document`
requests without Origin across sites, so a real Open click from a board outside
the proxy domain works. It is an inert shell: no grant/session/cookie mutation.
Host admission and script/exchange/other-path/board Origin and JSON checks remain;
this is not a cross-site fetch/frame/API exception. Regression coverage includes
all path/subdomain/public_url combinations and actual Chromium clicked reserved
tabs, fragment clearing, one-use exchange and WebSockets.
The board bearer token is never used as a proxy cookie or put in these URLs.
The grant binds its forward, start URL and exchange origin (case/default ports
canonicalized), is 256 bits of crypto randomness, lasts **60 seconds**, and is
consumed atomically once. Client-supplied return URLs are refused. Removed
forwards cannot be exchanged or routed. Failed live checks revoke an unissued
session. State expires on use and in a one-minute background sweep; the sweep
also drops grants for vanished forwards. Each map is capped at **4096** entries.

Proxy sessions last **12 hours** without sliding expiry and are shared across
forwards; live-forward checks remain mandatory on every request. Restarting omo
invalidates grants and sessions. `omo_proxy_session` and `omo_proxy_forward`
are host-only in path mode, or `Domain=<proxy_base_host>` on the configured base
and forward subdomains; `Path=/`, `HttpOnly`, `SameSite=Lax`, `Max-Age=43200`.
An authenticated Open on a board outside that domain also issues a host-local
proxy session, keeping its `/proxy/<id>/` URLs usable. Secure is set
for actual TLS or the matching HTTPS `public_url`. Do not infer deployment
scheme or port from arbitrary X-Forwarded headers. Open/exchange and explicit
document navigation update the last-forward cookie. Forged, expired or duplicate
session cookies fail closed. Basic mode challenges/checks the board credentials
on every proxy request; none adds no sign-in. Both support direct addresses and
Open. Only positively identified omo Authorization is stripped; an omo token in
WebSocket protocols must not cause application Authorization to be removed.

Reusable server helpers for proxy routing: `proxyOpenDestination` builds the
server-owned `proxyDestination{ForwardID, Origin, URL}`; `authorizeProxy` is the
common auth gate; `setProxyCookie` centralizes cookie flags/scope;
`proxyOrigin`/`proxyBoardURL` supply accepted public context; `serveProxyForward`
calls the shared transport **after** auth and a live lookup. The server owns one
transport and closes idle connections at shutdown. Subdomain routing reuses
this auth gate and the same one-use exchange.

Focused checks: `go test ./internal/server -run TestProxy -count=1` and
`node --test web/scripts/proxy-bootstrap.test.mjs`. The latter needs web npm
dependencies and Playwright Chromium; it uses a standalone Node HTTP server,
never omo's CLI/socket/home, and checks actual fragment clearing, referrers and
back/forward history under CSP. Streaming and WebSocket BrowserHandler tests use
real local upstreams. Trusted path-mode apps share the board's origin and
localStorage; filtering transport credentials does not isolate trusted app code.

## Optional Web UI subdomains

`proxy_base_host` is a bare DNS hostname (at least two labels, no scheme, port,
path, IP literal, trailing dot or wildcard); empty disables the mode.
`proxy_label_prefix` + the 32-hex-character id + `proxy_label_suffix` must be
one DNS label: ASCII letters/digits/hyphens, alphanumeric ends, at most 63 bytes.
The full hostname is at most 253 bytes. Set lowercases all three options; hand
edits match case-insensitively. Prefix/suffix can be staged while disabled.
An explicitly listed board alias in `allowed_hosts` or `public_url` must not
match a composed forward host, which would be ambiguous. Other exact board
aliases retain their existing behavior, including below the base. The base
itself remains the board.
Only the exact composed host on the listener port or configured public_url port
is accepted; unknown well-formed ids return the missing-forward page.

Open, registration and list addresses prefer the subdomain with unprefixed
`start_path` and query. `base_path` remains `/proxy/<id>/` in every record.
Without public_url, browser addresses use the accepted request origin's
scheme/port; socket registration/list uses the advertised listener address.
With public_url, Open uses its canonical scheme/port, including HTTPS/default
ports behind TLS termination. Client forwarding headers never select these.
Subdomain requests keep path/query bytes; the reusable transport rewrites target
Location/cookies without a path prefix. Same-origin app WebSocket Origin is
translated to the target's origin after Host rewriting; foreign origins stay
subject to upstream checks. Board Origin checks are unchanged; only internal
bootstrap/exchange gets the exact configured subdomain-origin exception.

Configure wildcard DNS (and matching reverse proxy host routing/certificate for
HTTPS) for `*.<proxy_base_host>` to omo's existing port. `*.localhost` resolves
locally in browsers, including shared Domain cookies on `apps.localhost`.
Focused coverage: `go test ./internal/serverconfig ./internal/cli ./internal/server ./internal/proxy`
and `node --test web/scripts/proxy-subdomain.test.mjs`. The standalone browser
fixture uses httptest handlers only, never an omo process, CLI/socket or engine;
it checks actual Chromium domain/Secure cookie acceptance, two forward hosts,
HTTP/HTTPS, unrelated-board path mode, target redirects/cookies and Host refusal.
The driver starts that helper only through `web/scripts/fixtureProcess.mjs`
(`fixtureEnv`, `startFixture`): an allowlisted environment that keeps every
configured temporary root (`TMPDIR`, `TMP`, `TEMP`, `GOTMPDIR`; Windows names in
any case) so the Go build and the helper's folders stay below the root the
runner owns, activation (`PROXY_BROWSER_FIXTURE=1`) given by the driver alone,
and every start failure (no program, early exit, unreadable fixtures line) or
test failure ends the helper's process group before it is reported.
`web/src/testing/fixtureProcess.test.ts` (in `make web-check`) pins this and
fails on a driver that starts a child process itself. The helper is not run
through `go test`: `startFixture` builds the server package's test binary once
(`go test -c`, awaited, into a folder of its own under the configured temporary
root) and starts that binary directly, so the child it holds is the process that
owns the servers and ending it ends them on every platform; on Windows only that
awaited build, which starts compilers itself, is ended with `taskkill /T /F`.
Stop, every start failure (build, spawn, bad or split fixtures line, early exit)
and an interrupt of the driver (SIGINT/SIGTERM, handled asynchronously) wait for
the process to be closed, then remove the folder, and report a failed kill
(also from `stop`, which still removes the folder and releases the handlers)
instead of treating it as "already gone". The synchronous `exit` hook is only a
best effort: Node cannot wait there, so on Windows, where a running `.exe`
cannot be deleted, a crash of the driver can leave the folder behind (reported
on stderr). `startFixture` refuses a launcher (`go`, `npm`, `npx`, a shell) as
its `command`.
The tests of its cleanup inject through `end.kill(child, {tree})`, which replaces the whole
platform step and so runs the same branch on every platform; `killGroup`/`killTree`
replace one platform's step, and `endProcess`/`startFixture` throw when one is given without an
explicit `platform`. The interrupt sequence runs
on every platform through an emitted `SIGINT` in the driver; only the delivery of a real
signal is skipped on Windows, which has none to deliver. `fixtureProcess.test.ts` scans every web test file (unit tests, browser specs, driver tests) and
fails on any skip (`skipIf`, `runIf`, `skip`, `fixme`, `todo`), whatever its condition, that is not in its inventory with a reason.
`web/src/processOwnership.guard.test.ts` lists every tooling launcher under
`web/` with its lifecycle and fails on a new one; it also checks the specs and
unit tests (only the guard itself and the two tests of the helper and runner
are exempt, each with a reason): they may start programs only synchronously
(`execFileSync`, `spawnSync`). It fails on a launcher of a launcher started as a
long-lived child and on a shell option. The e2e
`run` (`web/e2e/support/run.ts`) rejects a program past its limit only once the
process is closed. omo's own agent containment on Windows is product work, not
covered here.

## VS Code plugin profiles and launch

`plugins/vscode/launch.cjs` passes `--disable-workspace-trust` to both pinned
publishers. Without a local desktop profile, fresh settings initialize
`workbench.colorTheme=Default Dark Modern` and `chat.disableAIFeatures=true`,
preserving existing JSONC verbatim.
code-server enables its supported `--enable-remote-storage` for on-disk
workbench state. `profile.cjs` detects standard desktop default profiles and
shares the selected extension inventory. `profile-bridge.cjs` mirrors user-scoped
settings/keybindings/tasks/snippets through the actual browser user-data provider
into the desktop User folder or private persistent preferences.
`preference-sync.cjs` serializes clients through a native SQLite transaction,
merges disjoint JSONC setting edits and preserves conflicts privately; native
storage databases are outside its file allowlist. jsonc-parser 3.3.1 is vendored
with its MIT licence. `preference-history.cjs` records code-server's native
preference payloads through its inherited Node preload, preserving fs.write's
promisify metadata and covering `.vsctmp` disk-provider saves. OpenVSCode's
private renderer overlay prepends `browser-history.cjs` to
`out/vs/code/browser/workbench/workbench.js`: preference put/delete history is
committed in the same IndexedDB transaction in `vscode-web-db` /
`vscode-userdata-store`. The bridge verifies a fresh recording challenge before
mutating browser preferences, archives intervening versions privately, then
acknowledges only those records. Publisher updates must recheck these internals.
Native-profile clients issue their own provider operation on a shared version
change, even when another client already wrote the bytes, to refresh each UI.
The shared `nativeFiles` adapter atomically displaces and archives the actual
desktop file before writes/deletions, then publishes/restores with exclusive
creation. A desktop save during the final async read or after displacement is
left live or preserved privately. Failed archive/restore retains and reports an
`.omo-displaced-<uuid>` sibling; native staging/recovery files are not snippets.
Archives publish from complete staging files and verify existing copies before
reuse, retaining a new complete copy beside interrupted or edited archives.
Native archives retain inode references as well as byte copies, protecting
in-place saves through descriptors opened before displacement, even after the
commit returns. If the inode cannot be linked into private archives, keep and
report its native recovery sibling instead; do not clean it up as a temporary.
`--preference-races --smoke --profile-sharing` exercises all four file categories
and both mutation paths against the real pinned publishers without sleeps.
The pinned OpenVSCode bootstrap overrides builtin paths,
so a FileAccess preload uses a private publisher-root overlay; artifacts stay
unchanged. The opt-in publisher probe asserts the served trust option
and never accepts a trust prompt. Routine coverage: `node --test
plugins/vscode/tests/*.test.cjs`, `lua5.1 plugins/vscode/tests/hooks.lua`, and
`go test ./internal/plugins ./internal/pluginmanager`.

## Web UI workflow verification

Developer/reviewer/PM defaults teach register → configure returned base →
start separately → name the forward in hand-in, within each role's existing
filesystem rules. Path mode keeps the prefix unless `strip_prefix`; subdomain
mode uses `/`. A task forward expires when that task completes, including
merge into a story; it is not a persistent story preview. The shared CLI/MCP
add output describes both app bases; schemas/options remain in `aicmd`.

`go test ./internal/server -run '^TestProxyAgentWorkflow$' -count=1` composes
shared aicmd add/list/remove, own-ticket defaults, real browser Open/exchange,
base-aware app/assets, WebSocket echo, SSE before close and removal in
keep/strip/forced-subdomain modes. It uses temporary homes and httptest
listeners, no CLI process/socket/engine. `web/e2e/proxy.spec.ts` checks actual
new-tab board controls, browser cookies/history, cleanup and root-asset
Referer fallback, including board security/auth isolation. Reuse the existing
transport, registry cleanup and standalone bootstrap/subdomain browser tests.

Deployment caveats: localhost resolves on the browser machine, so remote
clients need real wildcard DNS. Domain cookies require a usable base that is
not a public suffix. App Domain cookies may cover the base; trusted app JS
can plant duplicate reserved cookies, which fail closed. There is no cookie
isolation promise. Set canonical `public_url` for Back to board links and
consistent token storage. Behind HTTPS termination, a base used for board
access also needs `public_url` or `allowed_hosts` for existing board Origin
checks. External proxies must preserve Host, support upgrades/long-lived
streams, avoid response buffering for SSE and request buffering where upload
streaming matters. Path mode and subdomain app bases are different: routing
coexists, but a target may need reconfiguration to serve both.
