# Settings reference

The gear in the top bar opens **Settings**. Every page edits files in the omo
home (see [Where state lives](home-folder.md)); a hand edit shows up on an open
page within a few seconds, and a page with unsaved edits offers the new value
("Changed outside this page", **Use the new value** / **Keep mine**). A save is
refused with the reason under the field. Leaving a page with unsaved edits
asks first.

Everything here applies while omo runs; profile changes apply to agents
started after the save, and limits and CEO switches at the next scheduling
pass. Only the start options (host, port, sign-in, `public_url`) need a
restart; they are not on these pages but in `omo config` (see
[Running omo](running.md#start-options)).

Durations are written like `45s`, `15m`, `1h30m`.

- [Projects](#projects)
- [Agents](#agents)
- [Roles](#roles)
- [Usage](#usage)
- [Prompts](#prompts)
- [Skill sets](#skill-sets)
- [MCP](#mcp)
- [Language servers](#language-servers)
- [Environment](#environment)
- [Limits](#limits)
- [Review](#review)
- [Plugins](#plugins)
- [Memory](#memory)
- [General](#general)
- [Backup](#backup)
- [settings.yaml](#settingsyaml)

## Projects

*Workspace folders and the repositories found in them.* Files:
`settings.yaml` (`workspace_roots`), `projects/<id>.yaml`.

**Workspace folders**: omo searches each folder for git repositories and makes
every repository it finds an enabled project, at start, every **Rescan
interval** (Settings → Limits), when the folders change and on **Rescan**. It
does not look inside a repository, does not follow links, and skips the omo
home.

| Field | Meaning |
|---|---|
| **Folder N** (**Browse…**) | an absolute path or one starting with `~` |
| **Search depth** | how many folders deep to look, 1 to 16 (4) |
| **Ignore** | folder names (`node_modules`) or paths below the folder (`archive/*`); a new folder starts with `node_modules` and `.*` |

**Scan details** says per folder what was searched and what was cut by the
scan's time and size limits.

**Projects**: every project with its folder, branch and state. The switch
(**Use <name>**) turns a project off: it keeps its tickets but takes no new
ones. **Edit** renames it and sets its merge modes ("When a story is merged",
"When a task without a story is merged", "When a task is merged into its
story": **Use global default (…)**, **Merge commit** or **Squash into one
commit**; see [Merging](merging-and-export.md#merge-commit-or-squash)).
**Select…** acts on several projects at once (**Switch on**, **Switch off**,
**Remove…**). **Add project** adds one repository by hand. **Delete all missing
projects…** forgets projects whose folder is gone.

A project found in a workspace folder comes back after a removal: switch it
off, or add an ignore pattern. A project that open tickets use cannot be
removed. The branch column shows the branch the folder has checked out, which
new tickets take as their base.

## Agents

*Agent programs, their accounts and models.* Files: `profiles/<name>.yaml`.
**New profile…**, the profile editor, **Detect agent programs** and **Add
missing models** are described in [Agents](agents.md#profiles-and-models).

## Roles

*Which models each role works with.* Files: `roles/<role>.yaml` for `ceo`,
`pm`, `developer` and `reviewer`. Per role: **Models of the <role>** (an
ordered list; **Add model**) and **Assignment** (Round robin, Random,
Failover, Smart, Super smart). The **Add model** dropdown shows each model as
`profile/model - description`; a model without a description shows only its name.
See [Roles and assignment](agents.md#roles-and-assignment).

## Usage

*Usage scripts and the limits that keep agents off busy models.* **Limits**
(`settings.yaml` `usage`: **Soft limit, %** 90, **Hard limit, %** 98, **Refresh
every** 5m, **Limits per window**) and **Scripts** (`usage/<name>.lua`). See
[Usage](agents.md#usage).

## Prompts

*Your instructions and the prompts agents get.* Files: `prompts/<name>.md`; a
missing file is omo's default.

Per role (CEO, Product manager, Developer, Reviewer, Export):

- **Your instructions**: text inserted into the role's prompt as it is, for
  example your coding conventions or how to run the tests. This is the usual
  place to tell agents about your repositories.
- **omo's prompt for this role**: what omo tells the agent when it starts, a
  Go template over the ticket, the projects and the settings. Changing it is
  possible (**Preview**, **Show default**, **Reset to omo's default…**); the
  server checks it when you save.

**Messages**: the short texts omo types into running agents: Start, Restart,
Handoff, Wait timeout, Wait investigate, Stalled, Question reminder, and the
two memory prompts. Which of the memory prompts an agent gets depends on the
[memory mode](#memory): in mode `omo`, **Memory rules (omo)** tells it not to
use its provider's memory features or write memory files, to save memories
with `omo ai memory save` (`--global` or `--project`), to remove one that is
no longer needed when a save is refused at the limit, and lists the id, title
and scope of the memories that match it (the global ones and those of its
ticket's projects; a task without a project gets the global ones; the CEO gets
the global ones and those of every project) with `omo ai memory show ID` to
read one; in mode `off`, **Memory rules (off)** tells it to store no memories
with provider features and to edit only an existing `AGENTS.md` or
`CLAUDE.md` (or one a ticket asks for). Either text is added to the role's
instructions, after your own instructions and the skill sets, at every start
of every agent (CEO, product manager, developer, reviewer and export jobs),
also when you changed the role's prompt; the list is read at the start and not
updated in a running session. In mode `provider` nothing is added. The
templates use `MemoryMode` and `.Memories` (each with `ID`, `Title`, `Scope`).

Agents run as you and can read these files: nothing written here is a secret
from them.

## Skill sets

*Skill repositories agents are pointed at.* Files: `skillsets/<name>.yaml`. See
[Skill sets](skills.md).

## MCP

*Servers omo relays to agents, the agent programs it is registered in and
access for other programs.* Files: `mcpservers/<name>.yaml`, `settings.yaml`
`mcp`. See [MCP](mcp.md).

## Language servers

Open **Settings → LSP** to register and configure language servers. The page
edits the `lsp` group in `settings.yaml`, also available through the user-only
`GET`, `PUT` and `PATCH /api/settings` routes. Enabled registrations run in
the managed worktrees used by agents. No language server is installed automatically.

**Set up language servers** lists the common languages (Go, TypeScript and
JavaScript, Python, Rust, C and C++, Java, C#, PHP, Ruby, Lua, shell scripts,
YAML, JSON, HTML, CSS, Vue, Kotlin, Zig, Markdown) as checkboxes, each with
where its server program was found on `PATH` or the line that installs it.
**Autodetect** looks again and ticks the languages whose program was found and
that are not registered yet; you can tick or untick any language, then **Add
selected** adds a registration for each to the draft (switched on when the
program was found, switched off with the install line shown when it was not;
omo installs nothing). Looking runs no program: it only looks names up
(`POST /api/settings/lsp/detect`, user-only, nothing is stored). The catalog is
`internal/lspsetup`.

**Add custom language server** adds an initially disabled registration. Set its unique
name, **Command**, literal **Arguments** (one per row), **Environment overrides**
and **File selection** (pattern and language ID). **Move up** and **Move down**
change selector priority; the first matching selector wins. **Initialization
options (JSON)** and **Server configuration (JSON)** accept JSON objects,
including nested nulls. Invalid JSON is marked and blocks Save. **Remove language
server** removes a registration from the draft. Registrations run in managed
worktrees, with the worktree root as their working directory.

Under **Reporting issues**, set **Debounce** (`500ms` by default, `0s` to disable
the delay, at most `1m`). **How issues reach each agent profile** lists every
agent profile (custom ones too) with its choice: *Automatic* (MCP while the
agent listens, chat otherwise), *Always chat* (typed into the terminal even
while the agent listens for MCP notifications) or *Only MCP* (never typed; the
issues of a report that no confirmed stream takes are dropped until they
change). The choice is the profile's own `lsp_delivery` setting, also on the
**Agents** page: the LSP page keeps no setting of its own for it, a change there
writes that profile at once (no **Save**) and a change on the Agents page shows
there.

Changes take effect only after **Save**; **Discard** restores stored values.
The page asks before leaving with unsaved edits, places server field errors
beside their fields and reports hand edits. A conflicting edit offers **Use the
new value** or **Keep mine** before another save.

The default for existing and new installations is:

```yaml
lsp:
  servers: []
  debounce: 500ms
```

An example registration (the executable must already be available):

```yaml
lsp:
  debounce: 500ms
  servers:
    - name: go
      enabled: true
      command: gopls
      args: [serve]
      env: {}
      files:
        - pattern: '*.go'
          language_id: go
        - pattern: go.mod
          language_id: go.mod
      initialization_options: {}
      configuration:
        gopls:
          staticcheck: true
```

| Field | Contract |
|---|---|
| `servers` | Ordered list, at most 32 registrations; omitted means `[]`. |
| `servers[].name` | Required unique name matching `[a-z0-9][a-z0-9._-]{0,63}`. |
| `servers[].enabled` | `false` unless explicitly enabled. Disabled entries still need valid configuration. |
| `servers[].command` | Required executable name or path, at most 4096 bytes, without hidden characters. A bare name uses `PATH`; this is not a shell command. The working directory is always the managed worktree root; there is no `cwd` field. |
| `servers[].args` | Literal argv, default `[]`; at most 100 arguments of 4096 bytes each, no NUL. No shell expansion. |
| `servers[].env` | Literal environment overrides, default `{}`; at most 200 variables, each value at most 32 KiB, no NUL. No variable or backtick expansion. Names follow the ordinary environment setting rules. |
| `servers[].files` | Required list of 1–100 selectors, each with `pattern` and `language_id`; see below. |
| `servers[].initialization_options` | JSON object for the LSP `initialize` request's `initializationOptions`, default `{}`. |
| `servers[].configuration` | JSON object of server settings for LSP configuration requests and changes, default `{}`. |
| `debounce` | Quiet interval before reporting changed diagnostics, `500ms` by default; `0s` disables the delay, maximum `1m`. |

Each opaque JSON object may contain text, finite numbers, booleans, null,
lists and objects with text keys, nested at most 64 levels, and encode to at
most 64 KiB of JSON. Quote YAML dates/times to keep them strings. Commands,
arguments and environment values must be valid UTF-8. Values are stored and
returned as supplied, and never included in refusal messages or change events.

File selection is case-sensitive on every OS. Selectors are tried in listed
order; the first match supplies the file's `language_id` for that server. No
match excludes the file from that server; several servers may select the same
file. Language IDs are explicit, not inferred from extensions: nonempty text of
at most 64 bytes without whitespace or hidden characters.

Patterns use Go `path.Match` glob syntax: `*`, `?`, and character classes such
as `[ch]`, each matching within one path component. A pattern without `/`
matches the basename at any depth (`*.go` includes `main.go` and
`internal/app/main.go`). A pattern with `/` matches the complete path relative
to the worktree root, using `/` on every OS (`src/*.go` includes `src/main.go`
but excludes `src/nested/main.go`). Dot-prefixed names are treated like other
names. Patterns are at most 1024 bytes; `**`, backslashes, colons, absolute
paths and empty, `.` or `..` components are refused. Quote wildcard patterns
in YAML.

The group uses the existing strict settings store, revisions (`If-Match`),
hand-edit notifications, last-valid-state handling and backup/import flow.
`PATCH {"lsp":{"debounce":"1s"}}` keeps the registrations.
Patching `servers` replaces that whole list; server objects
inside a new list are complete replacements. Opaque options/configuration
objects allow nested null values; null settings fields are refused on PATCH.
The complete encoded `settings.yaml` must also fit the store's 1 MiB file
limit. A save that would exceed it is refused before changing the file or
active settings, even if each registration meets its own limits.

### Runtime and diagnostics

A server starts when its enabled registration selects a file in a worktree
used by an agent. Its working directory, LSP root and workspace folder are that
worktree. The engine validates the worktree against Git's records; it never
starts servers in a source checkout, an export folder, the CEO's directory or
a projectless working folder. Product managers monitor all their ticket's
managed worktrees. Sessions sharing a worktree share its runtime; separate
worktrees keep separate processes and diagnostic state.

The runtime polls every 250ms, notices file replacement and new directories,
and follows the server's open/close, full or incremental change and save
capabilities. Incremental replacements use UTF-16 positions. Registered LSP
file watchers also receive changes to matching dependency/configuration files,
including files outside the document selectors. Polling does not follow
symlinks or enter `.git`; selected files over 4 MiB or unreadable files are
logged and skipped while other documents keep synchronizing. Skipped files
are tried again on later polls. Server
initialization options and configuration come from the registration. Changes
to a registration restart it; disabling or removing it stops its process.
Start/protocol failures are logged, stop the failed child, and are retried when
the registration changes or a fresh worktree runtime starts.

Both pushed diagnostics and advertised document/workspace pull diagnostics are
supported, including diagnostic refresh requests and related-document reports.
Pull error replies during indexing keep the connection and current issues;
the next poll, edit or refresh retries the request.
Initial analysis establishes a baseline without nudges. After an observed file
change, only newly appearing issues are eligible for reports. Unchanged reports
do not restart the debounce clock, and clearing an issue removes it from a
queued batch. A session attached later receives future reports without replaying
earlier notifications. The current snapshot still includes baseline and
suppressed issues.

Ignoring an issue filters pending and future notifications for that issue in
the current worktree runtime. Other issues continue to report. It sends no
custom ignore request to the server and does not edit source files. Ignore
state ends when the last session leaves that worktree. Ending sessions, failed
agent starts and omo shutdown stop polling, kill server process trees and wait
for child cleanup.

For delivery adapters, `internal/lsp.New(Options)` constructs a manager and
`Engine.LSP()` returns the engine-owned one. `Attach(session, roots)` and
`Detach(session)` bind its lifetime; `Close()` waits for shutdown.
`Worktrees(session)` lists roots, `Snapshot(session)` returns `[]Issue`, and
`Ignore(session, issueID)` suppresses an issue only in that session's attached
worktrees. `Scan(ctx, root)` requests immediate disk synchronization (pushed
reports remain asynchronous). `Subscribe(func(Report))` returns an unsubscribe
function; callbacks must promptly queue delivery and must not call lifecycle
methods. `Options.Report` is an equivalent construction-time callback.
`Report` contains `Worktree`, eligible `Sessions` and `Issues`. Each `Issue`
has a stable worktree-scoped `ID`, server name, relative file, zero-based
UTF-16 range, severity, code, source and message. The runtime itself has no
MCP/chat transport; the engine is its delivery adapter (see
[How agents are told](#how-agents-are-told)) and uses the report's session
eligibility.

### How agents are told

Each report names the sessions that may receive it, and the engine tells each
of them once:

- **Confirmed MCP listener**: omo sends the report over that session's
  notification stream and does not also type it into the terminal. A session
  is a *confirmed listener* only while a stream is open **and the agent
  confirmed it**. An open stream alone is no proof: some programs only write
  notifications to a debug log. So omo sends a probe notification when a
  stream opens, containing a one-time token, and the agent returns it from its
  own session with `omo ai lsp confirm TOKEN` (MCP tool `lsp_confirm`). Only
  then does the stream count. A token of another session, a wrong token or the
  stale token of an earlier stream confirms nothing; every new stream
  (reconnect, omo restart, bridge reopen) is probed again. Using omo's MCP
  tools, listing them, being injected with omo's MCP entry or advertising a
  capability does not count either.
- **Everything else** (no stream, a stream whose probe is unanswered, a stream
  that was closed or failed, or a profile with `lsp_delivery: chat`): the report is typed into the terminal as one
  `omo:` line, or returned by `omo ai wait`, like every other notification.
  `lsp_delivery: chat` wins even while a stream is open; with `lsp_delivery: mcp` the report is
  never typed (it is dropped when no confirmed stream takes it). The setting is read from the
  session's profile when a report is told, so a change applies to running agents at once.

How a stream is opened:

- **Directly connected MCP agents** open the standalone notification stream of
  the Streamable HTTP transport: a `GET` of `/mcp` with
  `Accept: text/event-stream`, authenticated as the agent session (bearer
  session id, or the socket's `X-Omo-Session`). omo answers with an SSE stream
  that starts with a comment line, keeps it alive with comment lines every 15
  seconds and sends each report as a JSON-RPC `notifications/message` (logger
  `omo`, level `error`, the text in `data`). Closing the stream, or a write
  that fails or does not finish within 5 seconds, ends the listener, and the
  next report goes to chat.
- **Agents behind `omo mcp stdio`** (Claude Code and Codex as omo starts them)
  become listeners when their client sends `logging/setLevel`, the MCP request
  for asking for `notifications/message`. The bridge then holds the stream
  above for its session, passes each notification on to its client and opens
  the stream again after omo restarts. A client that never sends it, or that
  speaks a protocol version without `logging/setLevel`, or never answers the
  probe, is not a listener and keeps getting chat lines.

The text lists each issue as `file:line:column severity: message (id <id>)`
(positions are one-based as editors show them), at most about 750 characters
of issues per report with a count of the rest, and tells the agent to fix them
or silence a wrong one.

An agent silences a wrong report with `omo ai lsp ignore ID` or the MCP tool
`lsp_ignore` (developers, reviewers and product managers). The answer confirms
the file, position and worktree. The issue then leaves queued reports and is
not reported again in that worktree while it stays ignored; other issues, and
other worktrees, are unaffected. An id that names no issue of the caller's own
worktrees is refused (`not_found`). Ignoring never touches the language server
or the source; the issue stays visible to inspection.

## Environment

*Variables every agent starts with.* `settings.yaml` `agent_env`.

`$VAR` and `${VAR:-fallback}` take values from omo's environment; a
`` `command` `` runs when an agent starts and its output becomes the value, so
`` `pass show anthropic` `` keeps a key in your password manager. A value
written out is stored as typed in `settings.yaml`. Profile and model
environments override these. omo's own git uses them for merge commits.

**Check (runs your commands)** runs every command on this machine and says per
variable whether it ends up set, empty or failed, without the values.
**Restore shipped defaults…** puts back omo's defaults:

| Variable | Default |
|---|---|
| `GIT_AUTHOR_NAME` | `OMO - AI Orchestrator` |
| `GIT_AUTHOR_EMAIL` | `omo@scolasti.co` |
| `GIT_COMMITTER_NAME` | your `git config user.name`, unless set |
| `GIT_COMMITTER_EMAIL` | your `git config user.email`, unless set |
| `GIT_CONFIG_PARAMETERS` | `'commit.gpgSign=false'` and what was set before |

So agents' commits name omo as author and you as committer, and are not
signed.

## Limits

*Tasks and stories in work, health checks and time limits.* `settings.yaml`.

| Field | Key | Default | Meaning |
|---|---|---|---|
| **Tasks in work** | `limits.tasks` | 4 | 1 to 64; tasks inside a story count too ([Limits](concepts.md#limits)) |
| **Stories in work** | `limits.stories` | 2 | 1 to 64 |
| **Silent after** | `health.silent_after` | 15m | an agent without output this long is reminded; after the same time again it is flagged |
| **Question unanswered after** | `health.question_unanswered_after` | 30m | a question this old is flagged (a question to an agent is first reminded, and flagged after twice the time) |
| **Timeouts before investigating** | `waiting.timeouts_before_investigate` | 3 | after this many `omo ai wait` timeouts in a row the waiting agent is told to find out why nothing happens |
| **Handoff time limit at stop** | `stop.handoff_timeout` | 2m | how long `omo stop` (and a usage stop) waits for handoff comments; 5s to 1h |
| **Rescan interval** | `rescan_interval` | 10m | how often workspace folders are searched |
| **Export check interval** | `export_check_interval` | 10m | how often remote target branches are checked for exported work; `0` disables automatic checks, otherwise at least `1m`; **Check now** remains available on a waiting ticket |
| **Keep images after Done (days)** | `images.keep_days_after_done` | 60 | 0 keeps images for ever |

## Review

*Review and release defaults for new tickets.* For three kinds of ticket:
**Stories**, **Tasks without a story** and **Tasks in a story**, each with
**Review** (Skipped, Agent, Human, Agent, then human) and **When approved**
(Merge locally, Export as a pull request; tasks in a story always merge). A
ticket's own value overrides these.

| Kind | Review | When approved |
|---|---|---|
| Stories | Agent, then human | Merge locally |
| Tasks without a story | Agent, then human | Merge locally |
| Tasks in a story | Agent | Merge locally (fixed) |

**Tasks are released by**: **The product manager or the CEO** (default) or
**You** (`tasks.require_user_release`). See
[Approval and release](concepts.md#approval-and-release).

## Plugins

*Plugins that react to the board.* Files: `plugins/<name>.yaml` and
`plugins/<name>/`, `settings.yaml` `plugin_lists`. See [Plugins](plugins.md).

## Memory

*How agents keep memories.* Setting group `memory` in `settings.yaml`, edited
through the settings API (`GET`, `PUT`, `PATCH /api/settings`); a refusal names
the field (`memory.mode`, `memory.max_global`, `memory.max_per_project`).

The **Memories** page (`/settings/memories`) sets the mode (three choices, each
with a line on what it means) and the two limits, with the Save bar, the
leave guard and the "Changed on disk" notice of the other pages. While the
saved mode is `omo` it also lists the stored memories: title, scope (global or
the project names), who saved it and when; a click on an entry opens its body.
Above the list a project filter (all projects, global memories or one project)
and a search over title and body narrow it, and the counts show the global
memories against `max_global`, or the filtered project's against
`max_per_project`. The list follows `memory.added` and `memory.removed` and is
read again after a reconnect. Texts of agents are shown as text.

| Key | Default | Meaning |
|---|---|---|
| `mode` | `provider` | `provider`: agents use the memory features of their own program, omo does nothing special (nothing changes for existing homes). `omo`: memories live in omo's memory store and are saved with `omo ai memory save`. `off`: no memories. |
| `max_global` | 20 | How many global memories omo keeps (1 to 1000). |
| `max_per_project` | 20 | How many memories one project may have (1 to 1000); a memory of several projects counts for each of them. |

What agents are told about memories at every start depends on the mode (the
prompts **Memory rules (omo)** and **Memory rules (off)**, see
[Prompts](#prompts); nothing in mode `provider`).

In mode `omo`, agents save, show, list and remove memories (see
[Memories](cli.md#memories)). A save is refused while the limit of the
global memories, or of any project it names, is reached; the refusal says that
a memory that is no longer needed must be removed first. Lowering a limit
deletes nothing: it only refuses new memories until the count is below it. A
project id must name a project omo knows. Memories are stored in `omo.db`
(tables `memories` and `memory_projects`, schema version 16) and every save and
removal is an event (`memory.added`, `memory.removed`, with id, title and scope
but not the text) that the browser can follow. The memory routes
(`/api/memories`) answer 409 while the mode is not `omo`.

## General

*The CEO, merge defaults, this server and the theme.*

- **CEO**: **The CEO supervises the board** (on), **The CEO may approve
  stories** (off), **The CEO's tickets wait for your approval** (on). See
  [The CEO](concepts.md#the-ceo).
- **Tickets**: **Open tickets on their own page** (off).
- **Terminals**: **Shell** (empty: your default shell), **Remove a terminal automatically when its shell exits** (on by default); see
  [Your own shells](terminals.md#your-own-shells).
- **Accessibility**: **Screen reader mode for terminals** (off): screen
  readers get a text copy of terminal output.
- **Branches**: **Branch name template** (`omo/{slug}`); see
  [Branch names](merging-and-export.md#branch-names).
- **Merge defaults**: the three merge modes (all **Merge commit**).
- **This server**: version, the address omo advertises (`public_url`) and the
  home folder. Host, port and sign-in are changed with `omo config`.
- **Theme**: **Colours** System, Dark or Light, remembered in this browser.

Web UI forward subdomains use the server start options `proxy_base_host`,
`proxy_label_prefix` and `proxy_label_suffix`, changed with `omo config` and
applied on restart. They are separate from `settings.yaml` and the General
page. See [Web UI forwards](proxy.md#optional-subdomains) for DNS, accepted
patterns and [HTTPS deployment](proxy.md#behind-an-https-reverse-proxy).

## Backup

*Export the settings to a zip file and import them again.* See
[Backup and restore](backup.md).

## settings.yaml

The general settings file, for reference. A key that is missing takes its
default; a file that does not load is reported and the last valid settings
stay in use.

| Key | Default |
|---|---|
| `limits` | `tasks: 4`, `stories: 2` |
| `ceo` | `enabled: true`, `may_approve_stories: false`, `tickets_need_user_approval: true` |
| `tasks` | `require_user_release: false` |
| `review_defaults` | `story: agent_then_human`, `task: agent_then_human`, `story_task: agent` |
| `when_approved_defaults` | `story: merge`, `task: merge`, `story_task: merge` |
| `merge_defaults` | `story: merge`, `task: merge`, `story_task: merge` |
| `waiting` | `timeouts_before_investigate: 3` |
| `health` | `silent_after: 15m`, `question_unanswered_after: 30m` |
| `images` | `keep_days_after_done: 60` |
| `stop` | `handoff_timeout: 2m` |
| `workspace_roots` | `[]` (each: `path`, `max_depth`, `ignore`) |
| `rescan_interval` | `10m` |
| `agent_env` | the five `GIT_*` variables above |
| `usage` | `soft_percent: 90`, `hard_percent: 98`, `refresh_interval: 5m`, `windows: {}` |
| `ui` | `open_tickets_as_page: false`, `screen_reader_mode: false`, `terminal_shell: ""`, `terminal_multiple_locations: false`, `terminal_remove_on_exit: true`, `terminal_right_click_paste: false` |
| `branches` | `template: omo/{slug}` |
| `plugin_lists` | `[]` |
| `mcp` | `enabled: true`, `inject: {claude: true, codex: true}` |
| `lsp` | `servers: []`, `debounce: 500ms` |
| `memory` | `mode: provider`, `max_global: 20`, `max_per_project: 20` |
