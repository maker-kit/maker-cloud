# Cloud Studio host contract v1 (proposed)

Status: architecture handoff only. No Cloud Studio host is implemented or
deployed by this document. The existing CAM service is not a complete Studio
backend.

## Reuse boundary

The recommended host is an isolated Node.js 22 process that imports the
platform-neutral modules from `desktop-studio/electron/services`. One host owns
one active Cloud Studio session and constructs the existing `Application` with
server-controlled implementations of `native`, `storageRoot`, `emit`,
`renderInk`, `inspectImage`, `secureStore`, `fetchImpl`, and `deviceTransport`.

The host must use the existing Node-API bridge and the formal maker-sdk,
mako-core and IoT libraries. Go and browser JavaScript do not reimplement CAD,
transactions, CAM, proposal Apply, Agent tool dispatch or device state
machines. The public HTTP/MCP facade is a bounded adapter around Application;
it is not a raw `Application.request(method,args)` tunnel.

The current Electron modules require these minimal changes by their existing
owner before reuse:

- inject font, examples, artwork catalog, development service configuration
  and native addon paths instead of resolving repository/Electron paths inside
  `Application.initialize` and `native-runtime.mjs`;
- support Linux `.so` runtime paths while retaining the existing injectable
  maker/core/iot library map;
- keep `hostPath`, recent roots and local font paths trusted-host-only inputs;
  the Cloud facade must never accept those fields from a browser;
- expose a host shutdown/drain result so the supervisor does not release a
  process while SDK tasks, Agent tools or an authoritative device job remain
  unresolved.

No other domain rewrite is required for the first host proof.

## Session ownership and lifecycle

`POST /v1/studio/sessions` creates a session. The request is:

```json
{"schema_version":1,"client_instance_id":"browser-generated-uuid"}
```

The response is:

```json
{
  "session_id":"studio_opaque",
  "epoch":"opaque",
  "state":"ready",
  "event_cursor":0,
  "expires_at":"RFC3339 UTC"
}
```

Production returns the session credential only as a `Secure`, `HttpOnly`,
`SameSite=Strict` cookie. Authenticated sessions are additionally bound to the
verified user `sub`. Anonymous sessions receive a random 256-bit owner secret;
only its digest is retained by the supervisor. Session IDs alone never grant
access.

Each session owns:

- a mode `0700` storage root and server-generated project directories;
- one `Application`, maker-sdk project handles and mako-core engine contexts;
- a monotonically increasing event sequence and one command idempotency table;
- device recovery state, but never a claim that a command ACK is a terminal
  device state.

An active process lease is 30 minutes idle and may be renewed up to an 8-hour
session maximum. Authenticated project archives may outlive a process lease;
anonymous storage is deleted after the maximum lease unless explicitly
exported. Rehydration opens the canonical server-owned project root and creates
a new `epoch`; browser commands from an earlier epoch are rejected. A process
with an unresolved Agent tool, SDK mutation or device job is drained or marked
recovery-required, not silently recycled.

`DELETE /v1/studio/sessions/{session_id}` requests shutdown. It returns 202
while work is draining and 409 when an authoritative device terminal state is
still unknown. It never manufactures completion.

## Project input and assets

Browsers do not submit filesystem paths or arbitrary URLs.

- `POST /v1/studio/sessions/{session_id}/projects` with
  `{"schema_version":1,"kind":"new","title":"..."}` creates a project.
- The `kind:"archive"` form accepts only
  `{"object_ref":"opaque","sha256":"sha256:...","size_bytes":...}`. The
  supervisor resolves and copies the controlled object into the session root,
  then calls the existing archive import path with the generated host path.
- `POST /v1/studio/sessions/{session_id}/uploads` streams a bounded image/font
  input into a quarantine object and returns an opaque `upload_id`. Commands
  may reference that ID; they cannot supply its path.
- `GET /v1/studio/sessions/{session_id}/assets/{asset_id}` returns only an
  SDK/host-registered mesh, preview or scene asset after ownership and hash
  checks. Asset IDs are not paths.

## Command contract

`POST /v1/studio/sessions/{session_id}/commands/{command}` is the only browser
mutation entrance:

```json
{
  "schema_version":1,
  "command_id":"client-idempotency-key",
  "project":{"project_id":"...","epoch":"...","expected_revision":12},
  "arguments":{}
}
```

Responses contain `command_id`, `state`, and the confirmed project
`revision`. The same command ID and canonical input returns the recorded
result; changed input returns 409. SDK conflict/cancel/unavailable errors keep
their stable category and never trigger automatic replay.

The v1 allowlist maps to existing Application/domain operations:

- project: create/import/snapshot, save, check, undo, redo, select, view;
- artwork: text, transform, properties, batch, trace, ink and controlled image
  import by `upload_id`;
- furniture/layout/model/glass: only operations already implemented by the
  existing Application and formal SDK;
- proposal: generate, apply and reject with the existing source epoch/revision
  checks;
- Agent: start, stop and new conversation;
- device: connect/sync/prepare/start/stop with the existing explicit
  confirmation and recovery state machine.

`studio.open`, `studio.relocate`, `studio.cover`, `studio.export`,
`studio.import`, `artwork.image` and any other method carrying `hostPath` are
not public command names. The adapter may call them only after resolving a
server-owned object/upload to a canonical path below the session root.

## Scene and event channel

`GET /v1/studio/sessions/{session_id}` returns the latest bounded workspace,
tabs, connection state and event cursor. Large mesh/preview bytes remain asset
references.

`GET /v1/studio/sessions/{session_id}/events?after={sequence}` is an
`text/event-stream` channel. Each event has:

```json
{
  "schema_version":1,
  "sequence":42,
  "type":"workspace|tabs|agent|device|camera|command",
  "session_id":"studio_opaque",
  "project_id":"optional",
  "epoch":"optional",
  "revision":12,
  "payload":{}
}
```

Events are ordered per session. Reconnect resumes from `after`; a cursor older
than the retained ring returns a `reset` event followed by the current bounded
snapshot. Agent token/tool events are redacted by the existing Agent service
before publication. API keys, signed URLs, local paths, raw model requests and
native diagnostics are never event payloads or logs.

## MCP facade

The same session core may expose streamable HTTP MCP under `/mcp`; it does not
create a second workflow implementation. Initial tools are:

- `studio.session.get`
- `studio.project.snapshot`
- `studio.command.execute`
- `studio.agent.start`
- `studio.agent.stop`

Every call requires the same session owner context and command scope. The MCP
facade cannot accept a host path, arbitrary URL, model key, native library
path, owner override or object-store key.

## Agent credentials

Model credentials are server-side secret references. They are injected through
the existing `secureStore` interface and passed to mako-core in memory. The PWA
bundle, project archive, events and logs never contain a key. Development may
use one explicitly configured local secret file with mode `0600`; production
uses the deployment secret manager. Anonymous access must use a separately
rate-limited server credential or have Agent disabled; it must not borrow
another user's credential.

## CAM and device boundaries

The host freezes the current saved archive identity and calls the standalone
Cloud CAM service. It does not run a second CAM implementation. CAM results are
stale when the live project head/revision differs from the frozen identity.
Panel `sheet-layout` and surface `surface-local` plans remain separate virtual
jobs.

Device preparation requires a verified JobArtifact, explicit user action and
the existing Application device state machine. A command response only records
acceptance. `running`, `finished`, `failed` and `cancelled` come from ordered
authoritative IoT events. Disconnects and timeouts produce `unknown`, preserve
the workflow lock and require sync/recovery; the browser never reports an
optimistic terminal state.

## Deployment topology and dependencies

Preferred production ingress is one same-origin HTTPS endpoint. `/studio`,
`/mcp`, `/events` and controlled asset routes stay behind that origin. CORS is
disabled by default. Development permits only explicitly configured origins;
wildcard origins and credentialed cross-origin requests are rejected.

The first proof requires Node.js 22+, the Linux Node-API addon, compatible
maker-sdk/mako-core/IoT shared libraries, controlled object storage, a
server-side secret store and a process supervisor with CPU/memory/time limits.
PostgreSQL is not required to prove one isolated session; durable authenticated
session metadata and multi-host scheduling require a repository before
production rollout. The existing collab service stores versioned opaque sync
objects and is not a substitute for live SDK handles, Agent runs or device
authority.
