# Native UI API

Native UI clients load the board from their configured omo server. These
additive endpoints support capability discovery and system notification
polling without a second notification queue, plus desktop forward tunnels and a
reverse device channel over WebSockets. Shared Go wire types live in `internal/api/ui.go`. The board's `web/src/api/types.ts` mirrors
`UICapabilities`, `UINotification`, `UINotificationFeed` and
`UINotificationCursorReset`; `web/src/api/types.test.ts` guards field parity
with the Go API types. Notification IDs and all feed and recovery cursors
are strings in both languages.

## Authentication and access

All `/api/ui/...` endpoints are **user-only**, over the normal API transport.
The separate `/api/devices` agent routes are documented in the device section:

- Token mode: `Authorization: Bearer <login token>`.
- Basic mode: HTTP Basic authentication with the configured credentials.
- None mode: no credentials, as configured for the rest of the board.
- The local socket's ordinary user identity also works. Agent sessions,
  including the CEO, get `403 forbidden`.

Use the native HTTP backend with the configured board address and its real
Host header. Native requests omit `Origin` and `Sec-Fetch-Site`; no special
Origin or CORS exception is granted. Requests bearing a cross-site Origin
(including `tauri://localhost`) or `Sec-Fetch-Site: cross-site` are rejected
when Origin checking is enabled. Host validation still applies. Remote
addresses must satisfy the existing `public_url` / `allowed_hosts` rules.
Credentials belong in headers, never in a notification destination or URL.
API responses and the tunnel handshake return `Cache-Control: no-store`.
Forwarded application responses keep the application's own headers.

## Feature exchange

`POST /api/ui/capabilities`, `Content-Type: application/json`.

The UI sends its own supported features. For example, a client that can
poll and display system notifications sends:

```json
{"features":["ui.notifications.poll.v1","ui.notifications.system.v1"]}
```

The server returns its own list:

```json
{"features":["ui.capabilities.v1","ui.notifications.poll.v1","ui.forwards.tunnel.v1","ui.browser.tunnel.v1","ui.device.v1"]}
```

| Flag | Meaning |
|---|---|
| `ui.device.v1` | Desktop UI control channel and reverse TCP streams from core to the UI computer. |
| `ui.capabilities.v1` | This capability exchange contract is supported. |
| `ui.notifications.poll.v1` | The incremental GET feed below is supported. |
| `ui.browser.tunnel.v1` | Arbitrary TCP destinations for the native proxy browser; DNS and target connections belong to the core. |
| `ui.forwards.tunnel.v1` | Root HTTP byte-stream tunnel to an existing registered forward. Advertised by the server and desktop native clients; never by Android. |
| `ui.notifications.system.v1` | A client can display native system notifications; this is a client flag, not a server promise. |

Unknown flag strings are harmless. An omitted `features` field, `null`, or
an empty array means the client advertises no features. The server does
not persist client lists or require matching flags or versions; one UI's
exchange does not change another UI's behavior. Clients ignore unknown
response fields and flags, and enable optional behavior only when both
sides support the required feature. On older servers, `404 not_found` for
this endpoint means discovery is unavailable; the client may still open
the board and disable notification polling and forward tunnels. Request fields
other than `features` are rejected by the API's usual strict JSON decoder.

## Proxy-browser tunnel

`GET /api/ui/browser/tunnel?target=<host:port>` opens an authenticated WebSocket
with required subprotocol `ui.browser.tunnel.v1`. The target is one hostname,
IPv4 address or bracketed IPv6 address and a decimal TCP port from 1 to 65535.
Duplicate/missing targets and malformed authorities return 400. The normal
user-only authentication and Host gates apply; agent sessions and requests
with an Origin header are refused. This endpoint has no web-board control.

Core resolves the hostname and dials TCP before accepting the upgrade. A failed
connection returns 503. Each WebSocket carries one opaque bidirectional TCP
stream as binary messages of at most 64 KiB. Backpressure is bounded; TLS,
HTTP, application WebSockets and streaming bodies stay opaque. Outer credentials
never enter target traffic. Closing the tunnel or shutting down core closes the
target connection; no reconnect/replay or TCP half-close is provided.

Native `ForwardListener::browser` exposes a private loopback SOCKS5 listener.
It accepts CONNECT with domain, IPv4 and IPv6 destinations, sends the destination
to `ForwardConnector::connect_browser`, and reports success only after the core
connection succeeds. UDP and other SOCKS commands are refused. The native
WebView uses this proxy for HTTP and HTTPS, including localhost. Browser TLS
validation belongs to the native WebView, independently of the board's TLS.

## Registered-forward tunnel (desktop)

`GET /api/ui/forwards/{id}/tunnel` upgrades to a WebSocket with the required
subprotocol `ui.forwards.tunnel.v1`. Select the ID from the existing
`GET /api/proxy/forwards` registry. The server chooses the registered target;
the endpoint accepts no host, port or target URL. Authentication uses the
configured connection's token/Basic header, or no credentials in none mode.
Native clients omit Origin. The normal outer Host/Origin and user-only checks
apply before upgrade, including on external omo hosts. This board-owned socket
is reserved ahead of browser forward Referer/last-forward-cookie fallbacks.

### Wire contract

- One outer WebSocket represents one HTTP/1.1 connection, including sequential
  keepalive requests. Open independent tunnels for concurrent HTTP connections.
- Every application data message is **binary**, at most **65536 bytes**. Concatenate
  their payloads in order in each direction. Message boundaries have no meaning
  to HTTP and may bisect headers, bodies or application WebSocket frames.
  Empty binary messages contribute no bytes. Text messages and oversized messages
  fail the connection. Control ping/pong/close frames remain WebSocket controls.
  Compression is not negotiated.
- Send origin-form HTTP requests, e.g. `GET /assets/app.js HTTP/1.1` with the
  preview/local address in `Host`. Absolute request URLs and `CONNECT` are
  rejected with an inner HTTP 400. The app runs at `/` regardless of the forward's
  `base_path`, `strip_prefix` or `start_path`; consumers choose the initial path.
- Every inner request, including keepalive requests and application upgrades,
  must use a loopback authority (`127.0.0.1`, `localhost`, or `[::1]`, with an
  optional decimal port from 1 to 65535), or the selected forward's exact virtual
  `<label>-<id>.omo` HTTP host (port omitted or 80). DNS names match without
  regard to case. The label is the lowercased ASCII letters/digits of the app
  name, with runs of other bytes replaced by a hyphen, capped at 29 bytes with
  trailing hyphens removed; an empty label becomes `app`. Unrelated hosts,
  another forward's virtual host, and malformed authorities return inner 421
  before contacting the upstream. HTTP parser errors may return 400 before the
  handler. Matching a WebSocket Origin to an unrelated Host does not admit it.
- HTTP response status, headers, chunked bodies, trailers and streaming data
  use ordinary HTTP/1.1 encoding. Uploads and responses stream with bounded
  buffers and backpressure, without collecting entire bodies. An application
  WebSocket starts with its normal inner HTTP upgrade; after its 101, carry its
  WebSocket wire bytes through the same binary byte stream. This is a nested
  WebSocket, with app frames independent of outer framing.
- HTTP `Connection: close` drains the final response then sends a normal
  WebSocket close, so close-delimited HTTP bodies end with clean EOF.
  Closing/dropping either outer endpoint, a protocol/I/O error, cancellation or
  server shutdown ends both directions and cancels active upstream work. There
  is no TCP half-close or reconnect/resume within a tunnel. A new connection
  starts a new tunnel; callers decide whether an interrupted request is safe
  to retry.

Missing/removed forwards return outer HTTP 404 before upgrade. Missing required
subprotocol returns HTTP 400; malformed upgrades return HTTP 400 or 426, and
authentication/access failures retain 401/403. Every inner HTTP request rechecks registry liveness;
a forward removed after the handshake returns inner 404 on the next request.
Existing SSE/upgrade streams retain the shared proxy's behavior: removing the
record does not forcibly close them. An upstream connection or TLS failure is
an inner HTTP 502 with the existing “Web UI unreachable” explanation, leaving
the forward registered.

The tunnel reuses the root/subdomain proxy data plane: the registered upstream
TLS verification setting, direct target pools, redirect/cookie rewriting and
plugin request/WebSocket activity all apply. Redirects to the registered target
use the inner app Host at its root; same-origin app WebSocket Origin is translated
to the target. Foreign app origins stay subject to the upstream's checks.
The outer board Authorization and cookies are never copied into inner requests.
Defensive filtering also removes recognized omo Authorization, reserved omo
cookies/headers/grant queries and `omo-token.*` app subprotocols from inner traffic;
ordinary app credentials survive. The accepted outer peer supplies client-IP
metadata. Board CSP/cache headers are not added to app responses.

### Reusable Rust API

`omo-ui-core` exports these entry points:

| Entry point | Contract |
|---|---|
| `BoardClient::capabilities(&self, android: bool) -> Result<ServerCapabilities>` | Blocking native capability exchange, independent of notification preferences. `notification_polling`, `forward_tunnel` and `browser_tunnel` are optional booleans; Android always reports tunnel support as false. |
| `tunnel_supported(status: u16, body: &[u8]) -> Result<bool>` | Parse the server tunnel flag, ignoring unknown flags/fields. Missing flags or HTTP 404 return false; other HTTP errors or invalid JSON are errors. Enable only alongside the client's own supported flags. |
| `ForwardConnector::new(config: &Config, secret: &str) -> Result<ForwardConnector>` | Validate the configured board origin/auth and retain handshake credentials only in native memory. Clone for independent connections. Available only on desktop. |
| `ForwardConnector::connect(&self, forward_id: &str) -> Result<ForwardTunnel>` (async) | Connect through the configured board's ws/wss endpoint, require negotiated v1 and validate the lowercase 32-hex registry ID. Requires a Tokio runtime with I/O/time enabled. A 20-second handshake budget does not limit the established stream. |
| `ForwardTunnel` | Tokio `AsyncRead + AsyncWrite + Unpin + Send`; usable with `tokio::io::split`, `copy_bidirectional`, or an inner WebSocket client. Writes emit bounded binary chunks; flush sends pending output. Shutdown closes both directions; normal/going-away close is EOF, error close codes remain failures; drop immediately releases the network connection without background workers. |

The native connector verifies the **board** TLS certificate using public roots,
never follows redirects and never sends traffic directly to the app. Handshake
HTTP failures report their status without echoing credentials or server bodies.
The app target's TLS policy is owned solely by the server's registered forward.
`features(android, notifications)` advertises the tunnel on desktop independently
of notifications. `BoardClient::connect` preserves its notification-enabled
boolean return; consumers use `capabilities` for tunnel discovery. Older servers
and unknown flags remain compatible; Android builds exclude the desktop connector.
The shared fixture `internal/api/testdata/forward_tunnel_v1.json` is exercised by
both Go server and native Rust tests, including arbitrary message splitting.

The desktop registry reader retains entries independently of preview navigation
validation. `RegisteredForward::preview_url` validates only when preview is
requested: backslashes are forbidden in the path and preserved as data in the
query (for example `/?a=\b`). A preview error affects that action alone; other
apps and local exposure, which selects only the registered ID, remain usable.

## Notification polling

`GET /api/ui/notifications?cursor=41&limit=200`

No request body or content type is required. Query fields:

| Field | Meaning |
|---|---|
| `cursor` | Last scanned committed event ID, exclusive, as a canonical decimal string in `0..9223372036854775807`. Omitted means `0`, replay from the start. An explicitly empty, repeated, signed, padded or malformed cursor is rejected. |
| `limit` | Committed **events scanned**, from 1 through 200. Omitted or `0` means 200. An out-of-range value is `422 validation`; malformed or repeated values are `400 bad_request`. |

Example response:

```json
{
  "notifications": [
    {
      "id": "event:42",
      "kind": "question",
      "title": "Question for you on #7",
      "body": "Which option should we use?",
      "destination": "/7?tab=comments&comment=18"
    }
  ],
  "next_cursor": "45",
  "has_more": false
}
```

The `notifications` array is always present, including when empty. Items
are in ascending committed event order. A page can be empty and still have
`has_more: true`: it scanned events that did not generate notifications.
Continue immediately with `next_cursor` until `has_more` is false. New
events arriving between requests remain reachable; pagination never jumps
over unscanned events. After catching up, poll at the client's chosen
interval. An idle poll returns the same cursor and an empty list.

Keep the cursor as a string, independently for each UI installation and
server identity. Do not coerce it to a JavaScript number. Persist the new
cursor only after accepting the entire page for delivery. If a response is
lost, retry the old cursor: notification IDs, content and destinations for
those events remain stable, even if a ticket was renamed, a question was
answered or the browser's bell was marked read in the meantime. Deduplicate
by ID scoped to the configured server. A lost response or a crash between
system delivery and cursor persistence can replay the same IDs; the server
does not claim exactly-once delivery to the operating system.

The feed is an event history, rather than a list of things still unresolved:

| `kind` | Trigger | Destination |
|---|---|---|
| `mention` | A newly committed non-user comment mentioning the user, including system comments. | `/<ticket>?tab=comments&comment=<comment>` |
| `question` | A newly committed non-user question addressed to the user. A question that also mentions the user yields one item, of this kind. | `/<ticket>?tab=comments&comment=<comment>` |
| `attention` | A committed ticket summary enters the bell's attention category: attention is set and its supervisor is the user. | `/<ticket>` |
| `review` | A committed ticket summary enters the bell's review category: human review, with neither user-supervised attention nor open questions for the user taking precedence. | `/<ticket>` |

Repeated summaries in the same category produce no further ticket notice;
leaving and re-entering a category does. As in the bell, attention takes
precedence over questions, which take precedence over review. Questions
are delivered from comment events. The categories are determined from
stored `ticket.created`, `ticket.updated`, `ticket.moved` and
`comment.created` payloads. Ticket categories compare against the preceding
retained summary for that ticket, across page boundaries. If no preceding
summary survives, the first retained summary establishes its category.
An attention transition and a separate system comment mentioning the user
are separate committed events and can both produce notifications.

Titles and bodies are plain display text, never HTML or executable content.
Comment bodies retain their stored text; ticket notices use the stored
ticket title as their body. Clients render and, if needed, shorten/sanitize
text for their operating system. Resolve `destination` against the
configured board origin, not against the app's setup page. It is always a
board-relative path, with no server credentials or external host.

### Cursor errors and recovery

Malformed cursors return `400 bad_request`. A cursor ahead of the event
log, older than retained history, or missing inside retained history
returns `409 conflict` with recovery information:

```json
{
  "error": {
    "code": "conflict",
    "message": "notification cursor is outside retained event history; choose a recovery cursor explicitly",
    "details": {"reset_cursor":"100","latest_cursor":"350"}
  }
}
```

Choose recovery explicitly. `reset_cursor` is immediately before the
oldest retained event; retry it to replay retained history, deduplicating
IDs. `latest_cursor` is the committed event high-water mark; use it to
start after existing history. This can also establish a baseline for an
installation that should notify only about future events: request with
`cursor=9223372036854775807`, read the conflict's `latest_cursor`, then poll
from there. Events committed after that response remain reachable.
Unavailable history cannot be recovered by either cursor. If all events
were removed, both recovery cursors point to the retained AUTOINCREMENT
high-water mark. A new, empty board instead starts at `0`. Recovery
boundaries are valid even when no event currently has that exact ID.
The server currently keeps its event log; this handling also covers
truncated/imported history. Replacing a server's database should be treated
as a new server identity when storing client cursors and deduplication IDs.

### Independence from the browser bell

Polling never writes server delivery state, emits an event, consumes
another caller's notifications, or reads/changes the bell's marker.
`GET /api/notifications` and `PUT /api/notifications/seen` keep their
existing mention-list and user-reading semantics. Reading the bell also
never consumes this feed. Capability exchange does not change the browser
client or its desktop notification setting.

## UI device channel (desktop)

`ui.device.v1` lets a desktop UI give an external core access to TCP targets
reachable **from that UI computer**. Core does not resolve or dial these targets.
Android must not offer or advertise it. Port sharing and terminal access default
to off in the client. Terminal sessions use the same control channel; see
[Terminal sessions](#terminal-sessions).

### Control connection and settings

Open `GET /api/ui/device` with required WebSocket subprotocol `ui.device.v1`.
Use the configured core's user credentials, including when transported through
the relay. Normal Host and Origin checks apply before upgrade; native clients
omit Origin. Agent sessions receive HTTP 403 on this and the stream route.
These sockets are reserved board sockets, so app Referer/cookie routing cannot
redirect them to a Web UI forward. Missing protocol returns 400; authentication
failures retain 401/403. There is no query-string credential or target selector.

Send this **text JSON** message within 20 seconds after upgrade, and resend a
complete snapshot whenever settings change:

```json
{"type":"announce","name":"work laptop","port_mode":"manual","targets":[{"port":3000},{"host":"nas.local","port":8080}],"terminal":false}
```

| Field | Contract |
|---|---|
| `name` | Unique among connected devices, case-sensitive, 1–80 UTF-8 bytes, no surrounding whitespace, NUL or line breaks. Duplicate names are refused. |
| `port_mode` | `off` (default if omitted), `manual`, or `agents`. |
| `targets` | Complete user-named/approved allowlist, at most 128 distinct host/port pairs; omitted/null means empty. |
| `targets[].host` | Omitted/empty means `127.0.0.1` on the UI computer. DNS name, IPv4 or unbracketed IPv6 literal, without a zone, scheme, path or port. Names are lowercased and one trailing dot is removed; IPs use canonical spelling, with IPv4-mapped IPv6 unmapped. |
| `targets[].port` | Integer 1–65535. |
| `terminal` | Boolean, false if omitted. True only when the user turned the terminal on; see [Terminal sessions](#terminal-sessions). |

Core replies **after** applying the complete snapshot and closing revoked
listeners/connections:

```json
{"type":"announced","device":{"id":"<device-id>","name":"work laptop","port_mode":"manual","targets":[{"host":"127.0.0.1","port":3000},{"host":"nas.local","port":8080}],"terminal":false,"forwards":[{"target":{"host":"127.0.0.1","port":3000},"address":"127.0.0.1:49152"},{"target":{"host":"nas.local","port":8080},"address":"127.0.0.1:49153"}]}}
```

`id` is an opaque, connection-scoped identifier. A reconnect gets a new ID.
`address` is a random-port TCP listener on **the core host's IPv4 loopback**.
It is not a browser URL or an address on the UI computer. `forwards` and
`targets` are always arrays in device records. A dynamic forward may also carry
`owner`, the creating agent's display name (or `user`); session credentials are
never returned. Settings are ephemeral and not written to core configuration.

Manual mode publishes exactly the named targets. Agents may use their addresses
but cannot add or remove targets. Agents mode also publishes named targets and
lets agents create dynamic forwards. Off publishes none, even with a retained
allowlist. Removing a named target closes its listener and active connections.
Switching agents to manual removes dynamic targets absent from the new list.
Switching off closes everything. A new snapshot cancels all pending approval
and connection requests evaluated against the previous snapshot. Invalid
snapshots preserve the last acknowledged settings and listeners, returning:

```json
{"type":"error","code":"validation","reason":"port_mode must be off, manual or agents"}
```

Control messages in either direction are text JSON objects, at most 131072 bytes,
with a string `type`. Request IDs are at most 128 bytes; refusal/approval
reasons are at most 1024 bytes. Larger IDs/reasons get a `validation` error
without echoing the overlong field. Unknown fields are ignored for additive evolution. Unknown
types get `error` with `bad_request`; unknown/expired/already answered request
IDs get `error` with `not_found` and the original `id`. Invalid JSON closes with
1007; binary control messages close with 1003; oversized messages close the
connection. The client must keep reading while any request is outstanding.
No application-level heartbeat or replay/resume is defined; WebSocket controls
are permitted. A control write stalled for 20 seconds ends the channel.

### Network approval

In agents mode, a request for a target other than a literal loopback address
(`127.0.0.0/8`, `::1`, including canonicalized mapped IPv4) or exactly `localhost`
requires approval unless that exact host/port is already named or has a live
forward. No DNS resolution is used to infer loopback; other spellings/aliases
need approval. Core sends:

```json
{"type":"approve","id":"<request-id>","target":{"host":"nas.local","port":8080},"owner":"developer-luna"}
```

`owner` is the display name of the agent that asked, or `user`; show it in the prompt.
It is informational and may be missing in an older core.

UI asks its user, then sends one answer:

```json
{"type":"approval","id":"<request-id>","approved":true}
```

Denial uses `approved:false` (also the default if omitted), optionally with a
plain-text `reason`. No listener or target stream opens before approval. The
request expires after **60 seconds**, or sooner on caller cancellation, settings
change, disconnect or shutdown. Late/duplicate answers cannot revive it.
Approval is scoped to the target of that request. The resulting forward is
usable by other agents while live; closing it requires fresh approval for a
later open unless the user names it in a new snapshot. An approval does not
change the UI's settings automatically. UI remains the authority on every dial,
including named/loopback targets, and can still refuse the connection below.
Concurrent approvals do not block other channel requests or API reads.

### Opening a TCP stream

For each accepted core-loopback connection, core sends:

```json
{"type":"connect","id":"<stream-id>","target":{"host":"127.0.0.1","port":3000}}
```

UI checks its **current** local policy and dials the exact target on its computer.
Only after the dial succeeds, open a separate authenticated WebSocket:

`GET /api/ui/device/{device-id}/streams/{stream-id}`

Its required subprotocol is `ui.device.stream.v1`. Both IDs must match a live,
unclaimed core request. No target or destination may be substituted through the
URL. User auth/Host/Origin gates apply again. Unknown, expired, duplicate or
revoked streams return HTTP 404; missing subprotocol returns 400. The admission
budget is **20 seconds** from the connect request, including UI dialing.
A stream may outlive that admission budget once accepted.

If dialing or policy checks fail, send on the control channel instead:

```json
{"type":"refused","id":"<stream-id>","reason":"connection refused"}
```

A missing reason gets a generic refusal. It fails the waiting open with 503,
or closes the waiting local TCP connection. A raw TCP listener cannot convey a
structured error; callers see EOF/reset. The agent **port open API probes a
stream before publishing/returning an address**, so a UI refusal is an API error
instead of an address that hangs. This probe opens and immediately closes a
real target connection. UI implementations must support it. Even an idempotent
open probes again. The actual subsequent local connection uses a fresh stream.
There is no guarantee a target remains reachable between probe and use.

Stream messages are **binary only**, each at most **65536 bytes**. Concatenate
payloads in order; boundaries have no TCP meaning. Empty binary messages carry
no bytes. Text/oversized messages fail that stream. Compression is not
negotiated. Data stays opaque, including TLS, and outer credentials never enter
it. Pumps use bounded buffers and backpressure, without whole-stream buffering.
Closing either stream endpoint or the local TCP connection ends both directions;
no half-close, replay or reconnect is provided. Reusing a forward is cancelled if that forward is closed during the open probe.
Revoking a forward, closing its
control channel or shutting down core closes listeners and established streams.

Core bounds each channel to 128 forwards/named targets, 128 pending requests,
a 64-message control queue, and 256 connection endpoints per forward (each
accepted TCP connection reserves two endpoints, including before its return
stream arrives). At most 32 device channels may be
connected. Capacity errors fail requests rather than growing an unbounded queue.

### Agent API, CLI and MCP

The following ordinary JSON routes admit user and authenticated agent sessions;
none can change device settings:

| Route | Request/response |
|---|---|
| `GET /api/devices` | `{ "devices": [<device records above>] }`, sorted by name; empty is `[]`. |
| `POST /api/devices/ports/open` | `{ "device":"work laptop", "host":"127.0.0.1", "port":3000 }`; success 200 with `{ "target":{"host":"127.0.0.1","port":3000}, "address":"127.0.0.1:49152", "owner":"agent name" }`. |
| `POST /api/devices/ports/close` | Same selection/target input; success 200 `{}` after listener/connection revocation. |

`device` is an optional exact name. Without it, select the only connected device
whose ports are on. Zero/multiple eligible devices, or an unknown name, returns
409 with connected names and a request to select `--device`. Manual/off open
returns 403 naming the mode and available named targets. Invalid host/port
returns 422. Denied approval returns 403; timeout, refusal, cancellation, changed
settings, resource exhaustion or disconnect returns 503. Existing forwards are
reused after probing. Close returns 404 for a missing target and 403 for a named
forward or another agent session's forward. User may close any dynamic forward.
Agent-created listeners last until explicitly closed, settings revocation or
device disconnect; they do not belong to a ticket or the Web UI proxy registry.

```sh
omo ai device list
omo ai device port open 3000 --device "work laptop"
omo ai device port open nas.local:8080 --device "work laptop"
omo ai device port close '[::1]:3000' --device "work laptop"
```

Shared MCP tools are `device_list`, `device_port_open`, `device_port_close`.
Port tools take `target` as `[HOST:]PORT` and optional `device`; bracket IPv6 in
this string. CLI/MCP output prints the local core address. Local programs on the
core host can use that address without additional authentication; enabling
sharing grants that host access. This is TCP forwarding, independent of the
HTTP Web UI proxy and its cookies, URLs and grants.

### Terminal sessions

With `terminal:true` in its last announcement, a device accepts shell sessions
from agents of the core. Session messages are ordinary text JSON control
messages (same limits as above; **no extra WebSocket or binary stream**: terminal
data is small and must stay ordered with the session's lifecycle). Terminal
data is base64 in `data`. The `id` is a core-made session id (a UUID, at most
128 bytes); it is never an agent session id.

Core to device:

| Message | Fields | Meaning |
|---|---|---|
| `terminal_open` | `id`, optional `cwd`, `cols`, `rows`, `command` | Start a session: a PTY running the **user's shell** (login shell, or the platform default) on the UI computer. `cwd` is a folder on that computer (at most 4096 bytes; empty means the shell's default). `cols`/`rows` (1 to 1000, default 120 and 30) are the initial size. When `command` is set (at most 64 KiB) the shell runs that one command line (`-c` or the platform's equivalent) in the PTY and the session ends with the command's exit code; otherwise the shell is interactive. |
| `terminal_input` | `id`, `data` | Bytes to write to the PTY, in order. At most 32768 raw bytes per message. Keys such as Enter (`\r`) or Ctrl+C (`\x03`) arrive as their bytes. |
| `terminal_close` | `id` | End the session now: terminate the shell and its process group, release the PTY. Sent when the agent closes it, an exec times out, the agent session ended or the setting was turned off. No reply is needed. |

Device to core:

| Message | Fields | Meaning |
|---|---|---|
| `terminal_opened` | `id` | The session runs. Send it **before** any output. Core waits at most 20 seconds for it (or for `terminal_refused`) and fails the agent's request with 503 otherwise; a session never counts as running because it was asked for. |
| `terminal_refused` | `id`, `reason` | The session did not start: terminal off, folder missing, shell not found, policy. Fails the agent's open with 503 and the reason. |
| `terminal_output` | `id`, `data` | PTY output bytes in order, any boundaries, at most 32768 raw bytes per message. UTF-8 splitting across messages is fine. Core keeps at most 256 KiB unread per session and drops the oldest output beyond that; it never slows the UI. |
| `terminal_exit` | `id`, optional `exit_code`, optional `reason` | The session ended (shell or command exited, or the UI ended it). Send all output first. `exit_code` is the process exit code; omit it when there is none (killed by a signal, closed by the user). |

Rules:

- **The terminal setting is the gate.** While the last announcement has
  `terminal:false`, core refuses every terminal request with 403 and sends
  **nothing**. The UI must refuse a `terminal_open` it receives while its own
  setting is off (`terminal_refused`), whatever core believes.
- A new announcement with `terminal:false` ends every running session of the
  device in core at once (the agent's next read says "terminal turned off"); core
  sends `terminal_close` for each, and the UI must also end them itself when the
  user turns the terminal off. A closed or lost channel ends them in core too
  ("device disconnected"); the UI must end all its sessions when the channel
  closes.
- Core never forgets a live session silently: when it cannot queue a
  `terminal_close` because the control queue is full, it closes the channel
  instead, and the UI ends all its sessions as for any closed channel. A
  `terminal_close` always follows the `terminal_open` of its session on the
  channel, also when the agent session ended while the open was on its way.
- A character split across two `terminal_output` messages is delivered whole;
  core holds a partial one back until the rest arrives or the session ended.
- Messages for an unknown, ended or foreign session id (late output after
  a close, for example) are ignored without an error. Unknown `terminal_*` types
  from core must be ignored by the UI.
- Core allows at most 8 sessions per agent session and 128 in all; `command`
  sessions of `exec` count too.
- Hidden characters, escape sequences and control bytes are in the raw data;
  core hands them to agents through the API and the `omo ai` commands write them
  as `\u{N}`.

#### Agent API, CLI and MCP

All routes admit the user and authenticated agent sessions (`agentRead` /
`agentWrite`); none can change device settings, and the device channel stays
user-only (agents get 403). JSON bodies:

| Route | Request / response |
|---|---|
| `POST /api/devices/terminal/open` | `{device?, cwd?, cols?, rows?}` → `{id, device, cwd?, state, unread}` after `terminal_opened`. |
| `POST /api/devices/terminal/send` | `{id, text?, keys?}` → `{}`. `text` is typed first (at most 64 KiB), then each key of `keys` in order: `enter`, `tab`, `esc`, `backspace`, `space`, `up`, `down`, `left`, `right`, `home`, `end`, `delete`, `pageup`, `pagedown`, `ctrl-a` to `ctrl-z`. |
| `POST /api/devices/terminal/read` | `{id, wait_ms?}` (0 to 120000) → `{output, more, dropped, ended, exit_code?, end_note?}`. Returns at once when output or the end is there, else after `wait_ms` at the latest. At most 64 KiB per call (`more` says to read again); `dropped` counts bytes lost to the 256 KiB bound since the last read; `ended` is true only once all output was read. |
| `POST /api/devices/terminal/close` | `{id}` → `{}`; tells the UI and forgets the session. |
| `GET /api/devices/terminal` | `{terminals: [{id, device, cwd?, state: running\|ended, exit_code?, end_note?, unread}]}`, the caller's own sessions (the user sees all). |
| `POST /api/devices/exec` | `{device?, cwd?, command, timeout_ms?}` (default 60000, at most 3600000) → `{output, truncated, exit_code?, timed_out, end_note?}`; opens a `command` session, waits for its end or the timeout, then closes it. `truncated` means only the last 256 KiB of output is shown. |

Device selection is as for ports with the terminal setting as the criterion: a
named device whose terminal is off gives 403; without `device`, the only
connected device with the terminal on is used; none connected gives 409; the
terminal off everywhere gives 403 naming the devices; several candidates give 409
naming them. A session id of another agent session is answered 404, as an
unknown id. Sessions of an agent session are closed when it ends. A session
that has ended stays readable until it is closed.

```sh
omo ai device terminal open --device "work laptop" --cwd ~/project
omo ai device terminal send ID 'npm test' --key enter
omo ai device terminal read ID --wait 10s
omo ai device terminal send ID --key ctrl-c
omo ai device terminal close ID
omo ai device exec --device "work laptop" --timeout 30s 'git status'
```

MCP tools: `device_terminal_open`, `device_terminal_send`, `device_terminal_read`,
`device_terminal_close`, `device_terminal_list` and `device_exec`.
