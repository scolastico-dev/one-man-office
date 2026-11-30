# Relay

## Relay deployment

The standalone `omo-relay` executable connects outbound omo hosts and native UI
clients using the [version 1 protocol](relay-protocol.md). Both modes serve
`GET /v1/ws` and `GET /notifications/<host_id>/<ui_id>`. Both modes expose public
admission discovery; OIDC adds the [native sign-in service](#oidc-provider-sign-in).
The relay does not run omo,
serve the board, or store content or notifications. All routing state disappears
on restart. Endpoint pairing, keys and notification receipt state belong to the
host and UI.

Build and run without Node.js or an omo home:

```sh
make relay
./bin/omo-relay -listen 127.0.0.1:8091
./bin/omo-relay -version
```

The default listen address is `:8091`, with `-pairing-mode client-id`.
Client-id admission is disabled unless
`-password-file` names a readable, nonempty file. The file contains just the
password, optionally followed by a newline (maximum file size 4096 bytes).
It is loaded once at startup; restart the relay to change it. Keep the file
private and provide its path, rather than a password on the command line:

```sh
./bin/omo-relay -listen 127.0.0.1:8091 -password-file /run/secrets/relay_password
```

With client-id admission enabled, both routing routes require HTTP Basic username `relay` and
that password in the Authorization header. Missing or wrong credentials get
401 before upgrading or dispatching a notification. Credentials never belong
in URLs and are never forwarded to omo. Admission grants access to the relay;
endpoint authentication and encryption still happen between host and UI.

Build the separate container from `docker/relay/Dockerfile` (repository-root
build context):

```sh
make relay-image
docker run --rm --read-only --tmpfs /tmp:rw,noexec,nosuid,size=1m \
  -p 127.0.0.1:8091:8091 omo-relay:local
```

The image runs only `/omo-relay`, as UID/GID 65532, with no writable persistent
data and no shell. For protected admission, mount an individual secret file
read-only, readable by UID 65532, and add
`-password-file /run/secrets/relay_password`. For example, with an existing
Docker secret or a local secret file provisioned for that UID:

```sh
docker run --rm --read-only --tmpfs /tmp:rw,noexec,nosuid,size=1m \
  --mount type=bind,src=/absolute/private/relay_password,dst=/run/secrets/relay_password,readonly \
  -p 127.0.0.1:8091:8091 omo-relay:local \
  -password-file /run/secrets/relay_password
```

For Compose, `docker compose -f docker/relay/compose.yml up --build -d`
starts the relay on loopback port 8091. `RELAY_BIND` and `RELAY_PORT` change
the published address and port. To enable admission, add a Compose override
that mounts a secret and set `RELAY_PASSWORD_FILE` to its **container** path:

```yaml
services:
  relay:
    secrets:
      - relay_password
secrets:
  relay_password:
    file: /absolute/private/relay_password
```

```sh
RELAY_PASSWORD_FILE=/run/secrets/relay_password \
  docker compose -f docker/relay/compose.yml -f relay-secret.yaml up --build -d
```

Ensure the secret file is readable by UID 65532; local Compose secrets are
file mounts. Stop and remove with the same `-f` options and `down -v`.
The existing omo container and entrypoint are separate and unchanged.

For remote use, put HTTPS/WSS termination in front of the relay with an ordinary
valid certificate. Preserve the Authorization and `Omo-Notification-*` headers,
support WebSocket upgrades, and allow long-lived connections. Do not log those
headers, passwords, or payloads. Configure proxy timeouts to allow the mandatory
20-second Ping interval and 10-second matching-Pong deadline. Notification GETs
wait up to 30 seconds; replies are `Cache-Control: no-store`. An unavailable
host returns empty 204, which is an availability hint, not authenticated proof
that there are no notifications. The host needs no inbound port or certificate.

Host IDs use first-live-registration ownership. Each UI has a separate random
routing handle; host loss closes its UIs. Slow destinations are disconnected
when their bounded writer queue fills. A lost Pong immediately removes the
affected socket and cancels its pending work. GETs use fresh random IDs scoped
to the current host registration; cancellation and timeout remove them and
send cancellation to a still-connected host. The relay never acknowledges or
consumes notifications.

The binary build writes `bin/RELAY_THIRD_PARTY_NOTICES` with the licences of
every module `./cmd/omo-relay` links (derived by `tools/notices -pkg`, so a new
dependency cannot be left out). The scratch image carries the CA bundle at
`/etc/ssl/certs/ca-certificates.crt`, which Go's default verified HTTPS (OIDC
discovery, tokens, keys) reads; verification is never relaxed. The image includes
`LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES` under `/usr/share/doc/omo-relay/`.
Nightly and release cycles publish this image at
`ghcr.io/scolastico-dev/one-man-office-relay` for Linux amd64 and arm64. Use
`:nightly` for the nightly channel or `:<version>` / `:latest` for stable
releases. The cycle tests the executable and image with admission disabled and
enabled before any registry push.

Releases include `omo-relay-{linux,darwin}-{amd64,arm64}.tar.gz` and
`omo-relay-windows-{amd64,arm64}.zip`, with `LICENSE`, `NOTICE` and
`THIRD_PARTY_NOTICES` beside the executable at the archive root. Their hashes
share the release's `SHA256SUMS` with the core and UI packages. Nightly archives
are in the complete nightly workflow artifact. `make cross` builds both programs
for every supported target; `make relay-notices` collects the relay's licences
separately.

Focused verification:

```sh
go test ./cmd/omo-relay ./internal/relayserver ./internal/relayproto -count=1
CGO_ENABLED=1 go test -race ./cmd/omo-relay ./internal/relayserver -count=1
bash docker/relay/container_test.sh
```

The deployment test builds and runs the actual executable and image with and
without admission, verifies routing, wrong-password refusal, notification
forwarding and host loss, and removes its processes, containers, test image and
temporary files on exit. Containers use `--rm`, read-only roots and tmpfs;
only the individual read-only test secret is mounted from the host. Pass an
already-built image as the first argument to test it without rebuilding or
removing that image: `bash docker/relay/container_test.sh omo-relay:local`.

## OIDC provider sign-in

The operator selects exactly one admission mode. Existing invocations keep
client-id mode and its optional password. OIDC mode has no server password and
requires an operator-owned JSON file:

```sh
./bin/omo-relay -listen 127.0.0.1:8091 \
  -pairing-mode oidc -oidc-config /etc/omo-relay/oidc.json
```

```json
{
  "callback_origin": "https://relay.example",
  "providers": [
    {
      "id": "company",
      "name": "Company sign-in",
      "issuer": "https://login.example/realms/company",
      "client_id": "omo-relay",
      "client_secret_file": "/run/secrets/oidc_company"
    }
  ]
}
```

Create a confidential OAuth application at each provider. Enable authorization
code flow, OpenID Connect and PKCE S256, and register exactly
`https://relay.example/v1/auth/callback/company` for this example. Each provider
uses its own `/v1/auth/callback/<id>` on the configured origin; native clients
cannot supply another issuer, callback or redirect destination. The application
must support client-secret Basic or client-secret POST authentication and
asymmetric ID-token signatures. Provider discovery must publish authorization,
token and JWKS endpoints and supported signing algorithms. The relay verifies
exact issuer, signature, audience, authorized party where applicable, expiration,
subject and the flow's nonce. Identity is the exact `(issuer, subject)` tuple;
email, display name and the local provider alias do not identify an account.

The JSON file is at most 64 KiB, with one object and no unknown fields. Configure
1–16 providers; ids must match `[a-z][a-z0-9-]{0,31}` and be unique. Display names
are nonempty visible UTF-8 text, at most 128 bytes. Client ids are nonempty, at
most 1024 bytes. Client secret files are regular files, at most 4096 bytes,
containing a nonempty secret with an optional final newline. Protect the config
and secret files; in the relay container mount each read-only and readable by
UID 65532, passing the same flags as above. Settings and secrets load once at
startup. Conflicting mode/provider/password settings, invalid URLs, unreadable
secrets and failed discovery prevent startup with credential-free diagnostics.

`callback_origin` is an HTTPS origin with no path, trailing slash, credentials,
query or fragment. Issuers may have a path, but no credentials, query or fragment.
For explicit local development only, `"allow_loopback_http": true` in the JSON
also permits HTTP to localhost/loopback IP addresses for callback origin,
issuers and discovered endpoints. Other HTTP destinations remain refused.
Provider requests have ten-second deadlines and 1 MiB response bounds; HTTP
redirects are refused. Key retrieval runs synchronously within the callback and
supports provider key rotation without a background worker.

Expose `/v1/auth/*` through the same HTTPS proxy as the relay. Preserve callback
queries, Cookie/Set-Cookie, Content-Type and Authorization headers. Do not log
request/response bodies, Authorization or cookies. Disable callback/browser URL
query logging as well: ordinary OAuth state/code values are short-lived flow
material. Public discovery contains only provider ids and presentation names.
Provider secrets, handoff redemption material, identity proofs and admission
credentials never appear in browser URLs or completion pages. The OAuth
authorization redirect necessarily includes the public application client id,
state, nonce and PKCE challenge. No provider access, refresh or ID token is
returned to native clients.

### Native authentication wire contract

All responses use `Cache-Control: no-store`. JSON uses UTF-8; timestamps are RFC
3339 with optional fractional seconds. Native POSTs require
`Content-Type: application/json`, accept at most 4096 bytes, reject unknown fields
and trailing JSON, and must omit Origin. There is no CORS exception. Private
values go in JSON bodies or Authorization, never queries. All auth routes refuse
queries except the provider callback. Generic errors are JSON
`{"error":"<HTTP status text>"}`; browser callback failure uses fixed text.
Wrong methods return 405 with Allow. Bad requests return 400, browser-origin
private calls 403, and wrong content types 415.

1. **Discover:** `GET /v1/auth/providers`, public even on a password-protected
   client-id relay. HTTP 200:
   `{"mode":"oidc","providers":[{"id":"company","name":"Company sign-in"}]}`.
   Client-id mode returns `{"mode":"client-id","providers":[]}`. Missing
   discovery on an older relay can be treated as its existing client-id contract;
   connection/admission errors must not silently downgrade an OIDC relay.
2. **Start:** native `POST /v1/auth/start` with `{"provider":"company"}`. HTTP
   201 returns `{"sign_in_url":"https://relay.example/v1/auth/browser/<state>",
   "handoff_id":"<opaque-id>","handoff_secret":"<opaque-secret>",
   "expires_at":"<timestamp>"}`. Keep id and secret private in the initiating
   process; display only sign_in_url on a headless host or open that exact URL
   in the external system browser on desktop/Android. Do not open it in a
   forwarded board WebView. Unknown providers fail 400. Client-id mode has no
   start/result/credential service (404).
3. **Browser:** the one-use `GET /v1/auth/browser/<state>` sets a per-flow
   HttpOnly, SameSite=Lax cookie (Secure on HTTPS) and redirects to the configured
   provider. `GET /v1/auth/callback/<provider>?state=...&code=...` must carry that
   cookie and the matching state/provider. An optional `iss` parameter must
   match the provider exactly. Duplicate state/code/iss/error parameters fail.
   A valid bound callback consumes state before token exchange; denial or failed
   verification cannot be retried. Mismatched state/provider/cookie is refused
   without spending the legitimate flow. Successful completion returns HTTP 200
   fixed text asking the user to return to omo. No redirect delivers credentials
   to a native scheme, loopback callback or client-supplied URL. Missing,
   expired, mismatched or replayed browser flows return 400. Opening the browser
   link twice also fails; start a fresh sign-in if the browser leg is lost.
4. **Await privately:** native `POST /v1/auth/result` with
   `{"handoff_id":"<opaque-id>","handoff_secret":"<opaque-secret>"}`. Before
   completion, HTTP 202 returns `{"status":"pending","expires_at":"..."}`.
   Poll only while pending, with a cancellable delay (for example one second)
   and stop at expires_at. HTTP 200 returns
   `{"credential":"<opaque-bearer>","principal":{"provider":"company",
   "issuer":"https://login.example/realms/company","subject":"<verified-sub>"},
   "host_id":"<opaque-account-route>","expires_at":"<timestamp>"}`. The initiating secret is required even after
   successful provider login. Wrong/unknown/expired/failed/already-redeemed
   handoffs return 401. Bad secrets never consume a valid result. Successful
   redemption is atomic and one-use, including concurrent attempts; a lost 200
   response requires a fresh sign-in.
5. **Validate admission:** native `GET /v1/auth/credential` with exactly one
   `Authorization: Bearer <opaque-bearer>` header, omitting Origin. HTTP 200
   returns `{"principal":{...},"host_id":"<opaque-account-route>","expires_at":"..."}` with the same identity and
   expiration; it never echoes the credential. Missing, unknown or expired
   credentials return 401. This validates relay admission only.

Handoffs expire five minutes after start, including completed but unredeemed
flows. Credentials expire at the earlier of one hour after verified callback
and the ID token's expiration. Retrieval and reconnect never extend expiration.
Credentials and redemption secrets are independently random 256-bit values;
the relay retains only hashes of those secrets. All state is in memory on one
relay instance. Expired state is discarded on subsequent activity. There are
at most 1024 handoffs and 4096 credentials to bound transient memory, with 503
while capacity is occupied; these are service safety bounds, not account quotas.
Close cancels and joins admitted auth work, interrupts native request I/O and
discards credentials/handoffs. Private reads have a ten-second deadline; writes
have a thirty-second deadline. A closed service returns 503.

Reconnect may reuse the same bearer credential until expiry. There is no refresh
endpoint, offline refresh token or browser cookie login substitute. On 401,
expiry, relay restart, lost credentials or lost redemption, explicitly repeat
discovery/start/browser/result. Retain endpoint keys, accepted device trust,
pairing epochs and notification receipts; reauthentication never resets them.
Deploy one relay instance, or route all steps to that same instance. Neither
handoffs nor credentials survive failover to another process.

### Native UI provider sign-in

In omo ui, choose **Through a relay**, enter the relay origin and continue to
discovery. OIDC relays show the configured provider names. Choosing one opens the
system browser; the private handoff and credential remain native. Sign in to the
same issuer/subject as the host to select its route. Cancelled, denied or expired
sign-ins do not select a host or start pairing. Client-id relays retain manual
host id and optional password entry, including compatible saved profiles.

Sign-in alone never enables board or notification access. On a new UI, run
`omo relay pair begin` locally on the host, choose **Start pairing**, compare the
proved PIN and accept it on the host. The full-key alternative remains under
**Advanced**. Saved devices choose **Reconnect with saved trust**. Expired or
lost relay credentials require provider sign-in again while retaining device
keys, pinned host trust, pairing epochs and notification receipts. Changing
identity or host route requires explicit new pairing. See [omo ui](ui.md#connect-through-a-relay).

### Relay Go integration contract

`relayserver.Config` adds `PairingMode` (`ModeClientID` or `ModeOIDC`; empty
defaults to client-id) and `OIDC *OIDCConfig`. `LoadOIDCConfig(path)` loads the
strict file above. `New(config)` creates a relay;
`NewWithContext(ctx, config)` additionally makes discovery and service lifetime
cancellable. Both validate all configuration before serving. `Server.Close()`
cancels and joins auth work as well as upgraded sockets.

`Server.Authenticate(credential string) (relayserver.Admission, error)` validates
an opaque credential issued by that exact server. Invalid, expired, closed and
foreign-instance credentials return `ErrCredential` with an empty admission.
`Admission` contains `Principal Principal`, `HostID string` and `ExpiresAt time.Time`.
The wire types are shared through `relayproto.Admission`, `Principal`,
`Discovery`, `SignIn` and `Credential`.
`Principal` has `Provider`, `Issuer` and `Subject` string fields; only the exact
Issuer/Subject pair is the account identity. Values constructed by a caller are
not proof: integrations must call Authenticate on the private bearer for each
admission/reconnect, and stop live work at ExpiresAt or server shutdown.

### Identity routing and admission

The relay selects one stable route for the exact verified issuer and subject:

```text
host_id = base64url_no_padding(SHA256(E("omo-relay-v1/oidc-route", issuer, subject)))
```

`E` uses the protocol's unsigned 32-bit big-endian byte-length prefix for each
UTF-8 field. This yields 43 ASCII characters, independent of provider alias,
email, display name, credentials and relay process lifetime. Clients consume
`host_id` from result/credential responses and persist it with their endpoint
trust. It is a routing name, never a bearer secret. Multiple provider aliases
for the same issuer/subject select the same host; another issuer or subject
selects another route. There is one host per provider identity, without shared
or team routing.

In OIDC mode, `/v1/ws` and notification GETs require exactly one
`Authorization: Bearer <credential>` header. Missing, expired, forged or
foreign-instance credentials, including Basic/password credentials, return 401
with `WWW-Authenticate: Bearer` before upgrade or forwarding. No credential
belongs in a query. `host.register.host_id` and `ui.attach.host_id` must equal
the authenticated admission's host_id; another id receives the protocol's
`error {code:"protocol_error"}` and the socket closes. A notification path for
another route returns HTTP 403 before dispatch. The same authenticated identity
can attach to its live host; an absent host receives the existing `host_offline`
control or notification 204. A second live host registration receives
`id_in_use`; it never displaces the first registration.

Credential expiry closes each admitted socket and its dependent routing work.
A notification request ends at the earlier of its admission expiry or ordinary
30-second timeout, cancelling that exact host poll. Routing boundaries also
check expiry directly, so delayed timer scheduling cannot extend admission.

Provider login never authorizes application access, notification content, a
host/UI pair or replacement of pinned endpoint keys. Each new UI still needs
mutual key-possession proof and the real host's local PIN/full-key acceptance.
The ordinary accepted-device, encrypted transport, revocation and notification
MAC/receipt rules apply unchanged. Client-id mode retains its optional Basic
password and first-live-registration contract.

Focused deterministic fixture checks:

```sh
go test ./cmd/omo-relay ./internal/relayserver ./internal/relayproto ./internal/relayhost -count=1
CGO_ENABLED=1 go test -race ./internal/relayserver ./internal/relayhost -count=1
```

The isolated provider fixture signs real ID tokens and enforces code/PKCE
exchange. The real relay/host test covers native handoff, matching identity
routing, no application/notification admission before PIN acceptance, and
saved-key reconnect after host restart. No production provider or external
network is needed.

## Outbound relay host

omo can keep one outbound encrypted relay connection, preserving its host key,
routing name and paired devices across restarts. It opens no additional inbound
port and needs no host TLS certificate. The following sections describe host commands and
private state. The native UI is a separate application. The host installs application and notification
consumers; absent consumer callbacks grant no access.
The exact wire and crypto contract is [Relay protocol](relay-protocol.md).

## Local human commands

Start omo, then run these commands in a human terminal on the host. All relay
administration goes through the local socket; browser login, paired remote
access and agent sessions cannot administer the relay.

```bash
omo relay connect https://relay.example --client-id office
# Or generate a new random routing name explicitly, preserving the host key:
omo relay connect https://relay.example --new-id
# Read an optional admission password privately from standard input:
omo relay connect https://relay.example --password-stdin
# Without --password-stdin, connect in a terminal asks for the password
# (no echo) when the relay answers 401.
omo relay status
omo relay disconnect

omo relay pair begin
omo relay pair pending
omo relay pair accept --name phone <six-digit-PIN>   # without --name: the name the device reported
omo relay pair accept --public-key <full-unpadded-base64url-key> --name tablet -- <aid>
omo relay pair cancel
omo relay devices
omo relay unregister <ui-id>
```

Keep options before `--`: attempt ids are random base64url and may start with
`-`. The full public key remains the value of `--public-key`, before `--`, even
when the key starts with `-`. Keep all six PIN digits, including leading zeroes.

Connect discovers the relay's configured admission mode first. On an OIDC
relay, run:

```sh
omo relay connect https://relay.example
# With several configured providers, select the displayed provider id:
omo relay connect https://relay.example --provider company
```

One provider is selected automatically. Several providers produce a list of
ids/names and an instruction to retry with `--provider`. OIDC refuses
`--client-id`, `--new-id` and password input. The command prints only the browser
sign-in URL, then waits for completion; open that URL in any browser, including
one on another machine for a headless host. Keep this command running while
signing in. Ctrl+C cancels its local handoff. Pending, cancelled, expired and
failed sign-in are reported without printing bearer or handoff secrets.

Successful sign-in durably saves admission with the existing endpoint identity
before enabling the connection. An ordinary reconnect or host restart reuses
the same unexpired credential, route, host key and accepted devices. Expiry or
HTTP 401 changes status to `authentication_required`, with no retry loop and no
password fallback. Run `omo relay connect ORIGIN [--provider ID]` again. Relay
restart discards its credentials, so both host and UI must sign in again while
retaining their endpoint trust. A missing discovery route on an older relay
can use the legacy client-id contract; an origin already saved with OIDC
admission never downgrades after failed or missing discovery.

In client-id mode, without either name flag, connect reuses the saved client id, or generates and
saves 16 random bytes as unpadded base64url on first use. A changed relay origin
or name is an explicit local operation; the UI must be configured for the same
route. A password is reused on the same origin when omitted, cleared when the
origin changes, and replaced when password-stdin is supplied (an empty value
clears it). Passwords never appear in URLs, status or device listings.

Only HTTPS origins are accepted, with ordinary certificate verification; HTTP
is allowed for explicit loopback development. Origins have no trailing slash,
path, credentials, query or fragment. DNS names must already be ASCII, including
IDNA A-labels. Name collisions keep the saved id: status reports collision and
retries after 1, 2, 4, 8, 16 and then 30 seconds, capped. Admission denial is
shown separately: `omo relay status` reports `admission_denied` and says that the
relay requires a password and the one omo has is missing or wrong. The host Pings every 20 seconds and closes/redials when its
Pong is missing within 10 seconds, independently of application traffic.
Dial/upgrade and registration each have a 30-second deadline, so a silent peer
also triggers reconnection. At most 128 UI endpoints and 128 polls are admitted
on one host connection. Excess or duplicate items are refused individually.
Refusal/close replies are bounded and best effort: a full send queue may drop
that one reply while the control reader and other devices continue; a dropped
notification.empty leaves the relay's ordinary GET timeout to finish that poll.

Disconnect durably disables reconnection, closes live relay work and spends the
unfinished slot. It retains the host identity and paired devices. Enabled hosts
reconnect on restart; disabled hosts stay disabled. Config/state origin mismatch
and missing private identity pause connection until an explicit connect.

## Pairing and revocation

Pair begin opens one persisted five-minute ceremony for the whole host. It
replaces any unfinished ceremony with a visibly new attempt. The first UI
commitment freezes the attempt before the host sends its contribution. Reveal
must match it, then mutual ML-KEM proofs establish private-key possession.
Pending shows one attempt id, state and UI key fingerprint, never a PIN or a
list of candidates to search. Read the PIN in the native UI and type it on the
real host. The full-key alternative requires the complete raw 1184-byte UI
public key, encoded as unpadded base64url, plus the same possession proof.

Wrong PIN/key, invalid/changed proof, another attempt, cancellation, expiry,
disconnect or restart spends an unfinished slot. Remote retries cannot open it
again. Begin explicitly authorizes a new ceremony; it is not a retry of the old
commitment.

Successful local accept saves the device and notification root as active before
CLI success and encrypted pair.accepted. There is no extra UI confirmation step
or pair.confirm gate. Lost accepted replies recover by fresh authentication with
the exact saved device/key/epoch, even after restart. Neither network success
nor a timer authorizes an unaccepted device. The protocol's first-contact host
identity limitations still apply; see its trust section. The later UI must give
native pairing/connection screens distinct titlebar/chrome from forwarded pages.

Devices prints exact UI ids, local labels, host acceptance times, state and live
connection counts. Unregister durably removes that device before returning and
joins its sessions, stream callbacks and notification work. Other devices keep
working. Revocation works with the relay offline and blocks later authentication
and GET access. Pairing that key again requires a new locally accepted epoch.

## Private state and configuration

`server.yaml` contains `relay_url` and `relay_enabled` (default false). Use relay
connect/disconnect for immediate changes; ordinary config commands apply on the
next omo start. The manager saves private state before enabling configuration
and never generates a replacement identity merely because state is missing or
corrupt. Corruption, unknown state versions and failed disk saves fail closed.
Repair private state before restarting; deleting it loses host identity/trust.

`<OMO_HOME>/relay/state.json` is a bounded 4 MiB private file, mode 0600 with a
protected Windows ACL, in a plain private relay directory. It contains version
1, the 64-byte ML-KEM seed and host fingerprint, bound origin/id, admission
secret (client-id mode), optional `oidc` object with its bearer credential,
verified principal and expiry, global pairing slot, active devices and monotonic authorization
counter. Each device holds UI public key/id, epoch, original aid, notification
root, local label, acceptance time and generation. Notification state is an
independent cursor, exact last_ack receipt and optional pending receipt plus
ordered ids; notification bodies are not copied into relay state.

All updates use one server-owned transaction store with isolated copies and
atomic private replacement. CLI commands never edit this file concurrently.
Old version-1 client-id state without `oidc` remains readable. All original
required fields, duplicate/unknown-field checks and private-file protections
remain enforced. OIDC and a Basic admission secret cannot coexist.
Normal UI/host/relay restart preserves trust and receipt state. Settings/database
exports exclude the relay directory. An imported enabled server.yaml without
this private identity cannot enable an unknown host. Secure whole-home backup
rollback can restore revoked trust and older delivery state; that is an explicit
administrative rollback rather than normal restart behavior.

## Consumer interfaces

`internal/relayhost.OpenStore(dir)` opens the single store. `Store.Snapshot()`
returns an isolated State; `Store.Update(func(*State) error) error` serializes
copy/update/validation/durable replacement. Callback errors commit nothing;
disk save errors latch closed and cancel manager authority. One Manager owns a
Store; do not construct parallel managers or write private state elsewhere.

`NewManager(store, Options)` recovers unfinished pairing slots before remote
traffic. Server lifecycle calls `Manager.Run(ctx)` once and `Close()` on
shutdown. Local client-id setup can use Connect. Human administration uses
`BeginConnect(ctx, ConnectOptions) (ConnectResult, error)` to discover mode,
select `ConnectOptions.Provider` or resume valid saved admission. Its result
embeds Status plus Mode, Providers, SignInURL, LoginID and ExpiresAt.
`FinishLogin(ctx, loginID, cancel) (ConnectResult, error)` polls or cancels the
single pending handoff; raw handoff secrets remain manager-owned memory.
Disconnect and shutdown discard pending handoffs. Local operations also include
Disconnect, Status, PairBegin,
PairPending, PairAccept, PairCancel, Devices and Unregister.
`Server.RelayManager()` exposes that manager for the downstream integrations.
Startup installs both `relayhost.Callbacks` before `Manager.Run`.
`Manager.SetCallbacks` replaces the complete struct; callers must retain both
hooks when replacing it:

```go
ServeSession func(context.Context, relayhost.Capability, relayproto.RecordIO) error
PollNotifications func(context.Context, relayhost.Device, relayproto.Poll) (relayproto.NotificationEnvelope, error)
```

The local-human socket API adds optional `provider` to
`POST /api/relay/connect {origin,provider?,client_id?,new_id?,password?}`.
Responses extend RelayStatus with `mode`; `provider_required` also has
`providers:[{id,name}]`, while `sign_in_pending` has `sign_in_url`, a local
`login_id` and `expires_at`. `POST /api/relay/login {login_id,cancel:false}`
returns pending or completes the durable connection. `cancel:true` returns
`sign_in_cancelled`; reaching the handoff deadline returns `sign_in_expired`.
Failed/denied/already-used handoffs return a credential-free 400 message asking
the user to start again; private-store failure remains 503. Agent sessions,
browser TCP and paired remote devices are refused by the same local-human
provenance checks as other relay administration. Neither local endpoint returns
bearer credentials, raw handoff ids/secrets, provider tokens or endpoint keys.

The manager alone reads relay controls. It authenticates each active device and
completes reconnect ready/ready.ack before calling ServeSession. RecordIO Send
serializes seal-and-write globally per session; one callback Receive consumer
handles stream records. Close ends that endpoint. Callback contexts are cancelled
on disconnect/revoke/close; callbacks must stop and join their own work before
returning. Missing callbacks grant no application or notification access.

Capabilities have no exported minting fields. Use `Manager.Validate(cap)` at
request/stream admission; zero/foreign/revoked capabilities fail. Accessors are
UIID, PairEpoch, Generation and Context. Never derive a capability from a UI id
or forwarded header. Devices are private snapshots: explicitly project public
fields before exposing them, since they contain notification roots.

Notification callbacks run inside `Manager.WithDevice(ctx, uiID, fn)`, serializing
that device while leaving the global store unlocked during board/network work.
The manager checks active identity/epoch and verifies the poll MAC first.
`Manager.UpdateDevice(snapshot, func(*Device) error)` rechecks active generation
and changes only Cursor, LastAck and Pending, atomically. `Device.Cursor` is a
relayproto.Counter; LastAck is `*relayproto.Receipt`; Pending is
`*relayhost.PendingReceipt{Receipt relayproto.Receipt, IDs []relayproto.Counter}`.
Persist the exact full tuple; use Receipt.Equal for validated receipt comparison.
The callback implements the protocol's receipt transitions and seals its reply.
The manager rechecks authorization and socket scope before sending that response,
routes QID cancellation and joins the callback before unregister returns.

## Encrypted application transport

The host installs the application callback at startup after application routes
and their services, including MCP settings, are initialized. Authenticated devices can load the board APIs, assets, logs,
images and raw uploads, event streams and terminal WebSockets through the
relay. No additional host port is bound and no arbitrary upstream is dialed.
Each allocated relay stream becomes a virtual connection on a private
in-memory HTTP/1.1 listener. A real HTTP server preserves response flushing,
chunked request bodies and WebSocket Hijacker behavior; responses and
application JSON are not buffered or rewritten.

A native UI opens fresh sequential odd stream ids, starting at 1. It sends one
origin-form HTTP/1.1 request per stream, with Host `omo-relay.invalid` and either
no Origin or `http://omo-relay.invalid`. Connections do not persist for another
request. Upgraded connections remain bidirectional for terminal frames,
subprotocol `omo`, replay markers, input/message acknowledgments and close
frames. SSE reconnects in a new stream using the ordinary Last-Event-ID/resync
contract. Uncertain writes, including terminal input, are never automatically
replayed by this transport. The [native UI adapter](ui.md#native-board-adapter)
implements these streams and supplies a private loopback endpoint for desktop
and Android WebViews, with separate ephemeral Basic credentials and native
status/reconnect/close APIs. Setup/window integration remains a separate consumer.

Streams have at most 65,536 bytes of outstanding credit in each direction;
records carry at most 16,384 data bytes. Reading bytes grants credit, so a slow
consumer cannot create an unbounded receive queue. One demultiplexer and a
round-robin writer keep a stalled stream from blocking other streams. Each
session has 64 slots, including streams cancelling while their reciprocal
reset is still pending. FIN half-closes a direction. A cancelled pending open waits for opened/refused
before sending reset; it grants no premature data authority. For an allocated stream,
reset cancels both directions and is reciprocated once with reset code
`closed` (or the reset already being sent). Both resets establish when
in-flight data/credit have drained and the slot can be freed. No payloads are
retained during cancellation and no old ids are arbitrarily evicted. A refusal
before stream.opened grants no byte credit and needs no reciprocal reset.
A peer that withholds reset completion can exhaust its own session's slots;
it cannot grow host memory or consume another device's slots.

## Remote application trust

Application authority comes only from a manager-created active device
capability with its exact pairing epoch, generation and cancellation context.
The host validates it at stream and HTTP-request admission, then explicitly
uses the human board actor and normal board/resource rules. Missing, foreign
or revoked authority is refused. Socket identity headers and browser login
credentials cannot supply this authority. Unregister closes and joins that
device's idle connections, event subscriptions and terminal viewers before
returning. It leaves other devices, underlying shells and agents running.

The tunnel rejects CONNECT, absolute/authority targets, another Host or Origin,
ambiguous paths (including encoded separators and nested escaping), identity
headers under `X-Omo-*`, Proxy-Authorization, relay admission/notification
credentials and `omo-token.*` WebSocket subprotocols. Presence counts even for
empty or repeated headers. Declared and undeclared request trailers are refused.
Chunked ordinary API bodies are validated within the existing 1 MiB JSON bound
before dispatch, including methods whose handlers do not read a body; exact
bytes then reach the normal decoder. Raw uploads retain streaming reads and
validate trailer-free EOF before committing. GET/HEAD/OPTIONS carry no body. Authorization, Cookie
and forwarded identity headers are removed before dispatch.

Local `/api/relay/*` administration, `/mcp`, OAuth/admission endpoints and MCP
client token creation and upstream OAuth connect/disconnect are unavailable remotely. Existing browser `/proxy/`
routing and subdomains remain separate; this transport adds no forwarded-site
support. Application requests retain the normal JSON requirement and raw
image/zip upload exceptions. Security headers and committed event ids follow
the ordinary application behavior.

Focused application verification:

```sh
go test ./internal/relaytransport -count=1
go test ./internal/server -run TestRelay -count=1
CGO_ENABLED=1 go test -race ./internal/relaytransport ./internal/server -run 'TestRelay|TestStream|TestHTTP|TestReset|TestBackpressure|TestProtocol|TestConnection|TestPartialCredit|TestRemoteReset|TestWriter' -count=1
```

These tests include the actual standalone relay, production host callback
wiring, local pairing, authenticated reconnect/restart, application HTTP,
chunked images, SSE replay/resync, terminal frames/acknowledgments and device
revocation. In-memory protocol peers cover quota violations, half-close,
deadlines, reset crossings/churn and bounded backpressure deterministically.

## On-demand device notifications

A paired UI can poll `GET /notifications/<host_id>/<ui_id>` without opening a
UI WebSocket. Send the protocol's `Omo-Notification-Request` and
`Omo-Notification-MAC` headers, generated with the device's persisted pairing
epoch and private notification root. Relay admission uses the separate Authorization header: optional Basic in
client-id mode, required Bearer in OIDC mode. A public key or routing ID alone grants no access.
The host verifies authentication before reading mentions or applying a receipt.

Online responses are HTTP 200 encrypted envelopes, including an empty list and
`invalid_ack` errors. Every response uses fresh randomness and a derived
AES-256-GCM key authenticated by the pairing root; the UI must check the host,
device, epoch and outstanding request ID when decrypting. HTTP 204 (offline,
unknown/revoked device, invalid authentication or timeout) is an untrusted
availability hint. It never proves that the host has no notifications and never
acknowledges a receipt.

Each device starts its cursor at the newest retained mention that exists when
it is accepted (so first pairing and every new pairing show no old mentions) and
independently receives later comments that mention the user, excluding the
user's own comments, in ascending comment ID order. Browser bell reads and browser seen updates do not suppress device
delivery. Pages contain at most 50 notices and 256 KiB encoded plaintext. Titles
are limited to 128 UTF-8 bytes, bodies to 384 bytes, each truncated at a code-point
boundary with its own truncation flag. Invalid UTF-8 from native tool output is
replaced before applying those byte limits. Encoded notices fit 4096 bytes even
with JSON escaping. Retrieve full comments through the application transport; an
oversized comment does not block later notices.

The host saves one pending receipt (batch ID, ordered comment IDs, through and
secret token) before returning it. Polling alone never advances the cursor.
Retries return that same receipt and ordered IDs, freshly encrypted and with
current bounded source previews. Deleted or no longer qualifying sources appear
as `{id,unavailable:true}`. Neither the relay nor the private receipt store caches
notification content. `more` reflects whether later qualifying sources exist at
the time of the source read.

The acknowledgment transitions compare the exact full receipt tuple:

| Request receipt | Host result |
| --- | --- |
| Null | Keep cursor, last acknowledgment and current pending batch; prepare one if needed. |
| Current pending receipt | Atomically advance the cursor, save that exact last acknowledgment and clear pending; then prepare the next batch. |
| Exact last acknowledgment | Acknowledge it again and return the current newer batch unchanged. |
| Any other tuple | Encrypted `invalid_ack`; no delivery state changes. |

Cursor, last acknowledgment and pending receipt survive normal host restart. If
acknowledgment X committed but the reply containing batch Y was lost, retrying X
returns `acknowledged:X` plus the unchanged Y receipt. If the host stopped after
saving X but before saving Y, retrying X prepares Y from the saved cursor.
Revocation and GET cancellation stop in-flight source work; the manager rechecks
authority before commits and replies, and unregister joins notification work.

The following is the contract for a future native UI, not a UI implementation:

1. Keep one durable receipt chain per host/device identity and one logical
   outstanding poll. Use a fresh request ID on retry and abandon superseded IDs.
2. Authenticate/decrypt the current reply, then durably store and deduplicate
   **all** its notices by comment ID before sending its receipt back.
3. Clear an outstanding receipt only when `acknowledged` matches its batch ID.
   Atomically store/deduplicate the returned next batch and replace the receipt
   with its tuple, or null for an authenticated empty page.
4. Retain the receipt after a lost, invalid or untrusted empty/error response.
   For an authenticated `invalid_ack` only, discard the stale receipt, retain
   received notices/IDs, and poll with ack null to recover the host's current
   pending batch. Deduplicate and acknowledge that batch normally.

Delivery is at least once until durable acknowledgment. A receipt from one
device cannot consume another device's notifications.

The production adapter is `server/relay_notifications.go`, using the board's
`RelayMentionsAfter(ctx, actor, after, limit, maxBytes)` and
`RelayMentionsByID(ctx, actor, ids)` consistent reads with `board.User`.
`relayhost.Manager.PollNotifications` consumes `NotificationSource` inside the
manager's existing per-device gate; callers must not nest another `WithDevice`.
The startup installs all callbacks together before `Manager.Run`, preserving
both consumers when application transport is installed.

Focused notification verification:

```sh
go test ./internal/board -run 'TestRelayMentions|TestUserMentions' -count=1
go test ./internal/relayhost -run 'TestNotifications|TestNotification|TestRevocationWaits' -count=1
go test ./internal/server -run '^TestRelayNotifications' -count=1
```

The server tests use the real relay HTTP route and the production startup
callback with durable active-device fixtures and no UI socket. Host tests
exercise receipt persistence/restart, lost replies, source-read interruption
after acknowledgment commit, concurrent polls and cancellation at the source
read boundary. Existing host writer-join coverage checks revocation while an
admitted response write is unfinished.
