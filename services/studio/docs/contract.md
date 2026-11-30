# Browser cloud integration contract v1

Status: existing service integration contract. The browser Frame transport is
implemented in IoT source and disabled by default; shared runtime activation is
a separate deployment. No Cloud Studio, Agent engine or cloud project space
is created by this document.

## Authority boundary

The browser owns the editable project through the local maker-sdk/WASM worker.
Local storage owns project persistence, scene and mesh data, transactions,
undo/redo and project epoch/revision. None of those facts require a cloud
account or cloud workspace.

Cloud remains limited to existing product services:

- the sibling `mako-cloud` service with its native mako-core runtime for Agent
  sessions, model calls, events, approval and cancellation;
- Community public list/detail and registered artifact reads;
- IoT identity, object tickets, device relay and authoritative device state;
- Cloud CAM for an explicitly requested frozen compute task.

The Agent session is not a CAD project session. `mako-cloud` must not receive a
host path, own a maker-sdk project handle, persist a Cavo project archive or
become the authority for browser project revision. Its browser-local CAD host
tool bridge is owned by the existing `mako-cloud` workstream and is not
reimplemented in maker-cloud.

## Browser transport

Production should expose a same-origin HTTPS facade. Development uses explicit
origin configuration or local dev-server proxies; wildcard credentialed CORS
is not allowed. Internal service secrets, object-store credentials, shared
broker/admin/device credentials and model keys are never shipped in JavaScript
or logged. A page-generated, owner-scoped App secret may live in that page's
memory for its authenticated transport session as specified below.

Public Community reads do not require login. Agent, publishing and owner-scoped
IoT operations retain their existing authentication requirements. Anonymous
local creation remains available and isolated in browser storage.

### Account and development routing

The existing User endpoint is Streamable HTTP MCP at
`http://127.0.0.1:8081/mcp`. Initialize with protocol `2025-03-26` (or a
mutually supported version), `Accept: application/json, text/event-stream` and
JSON `Content-Type`. Keep `Mcp-Session-Id`, send `notifications/initialized`,
then `tools/call`. Parse SSE `data:` records before decoding JSON; successful
typed results are in `result.structuredContent` (text content is a compatible
fallback). Check `result.isError` even on HTTP 200.

| Operation | Existing MCP tool arguments | Successful structured result |
| --- | --- | --- |
| Register | `account.register({name,password})` | `{user_id}` |
| Login | `account.login({name,password})` | `{user_id,token}` |
| Restore/validate | `account.get_profile({token})` | `{user_id,name,display_name}` |
| Verification contract | `account.verification_contract({})` | `{algorithm,public_key,user_id_claim}` |

JWT is EdDSA with `sub`, `iat` and `exp`, valid for 3600 seconds. There is no
refresh or server logout endpoint. Logout clears the page's JWT, transport and
App identity; closing an MCP transport session does not revoke a JWT. Restore
must use `account.get_profile`, not just decode an unverified JWT. Passwords
are never saved in configuration, logs or static assets. The existing User
handler has no `/healthz`; that path returning MCP HTTP 400 is not an outage.

At the development origin `http://127.0.0.1:4173`, use fixed same-origin proxy
routes to User 8081, Community 8082 and IoT 8080. The existing services do not
grant cross-origin HTTP access: User/Community OPTIONS return 405, IoT device
list OPTIONS returns 404 and file ticket OPTIONS returns 405 without ACAO.
The proxy must preserve MCP session/protocol headers and SSE, and target only
the configured local services. User credentials must never be forwarded to a
URL supplied by a project, QR code or signed object reference. This proxy is a
transport adapter; it adds no account or owner override.

## Agent via mako-cloud

The approved Agent backend is the existing sibling service at mako-cloud commit
`3432f3a`, not a new maker-cloud service. Its current HTTP/SSE surface is:

- `POST /v1/sessions` with `Idempotency-Key`;
- `GET /v1/sessions/{id}`;
- `POST /v1/sessions/{id}/inputs` with `Idempotency-Key`;
- `GET /v1/sessions/{id}/events` using SSE and `Last-Event-ID`;
- `POST /v1/sessions/{id}/decisions`;
- `POST /v1/sessions/{id}/cancel`.

Its MCP facade maps the same application service through
`mako_cloud_session_create/send/events/decide/cancel`. The browser consumes
ordered Core events from mako-cloud and never interprets an `action_request` as
permission to mutate CAD. Only the formal mako-core host-tool call delivered by
the mako-cloud browser bridge may request an operation from the local WASM
worker. The bridge must bind run/request/operation identifiers to the browser's
project ID, epoch and expected revision, and it must not replay an uncertain
side effect after disconnect or cancellation.

CAD success is reported back only after the local maker-sdk transaction returns
the confirmed revision. Failed, late, duplicate or cancelled tool results do
not advance model-visible project facts. The exact host-tool transport is being
implemented in the mako-cloud repository; this maker-cloud contract does not
invent a parallel Core bridge.

Mako-cloud owns model credentials and injects them into native mako-core. Keys
do not enter the PWA, CAD archive, SSE payload or logs. The current service uses
a configured bearer token and local owner identity; exposing it to a browser
requires the approved same-origin authentication adapter. A shared service
bearer must not be embedded in JavaScript.

## Community

The existing Community service is Streamable HTTP MCP. The browser uses the
standard initialize/session flow and these tools:

1. `work.list({limit,offset})` for cards and registered thumbnail metadata.
2. `work.get({work_id})` for current detail and artifact identities.
3. `work.artifact_download({work_id,artifact_kind,artifact_sha256})` for a
   short-lived GET URL to the currently registered `project` or `thumbnail`.

The browser never submits an IoT owner, object key or arbitrary URL to
`work.artifact_download`. It passes the work ID plus kind and SHA returned by
the current public Work. Deleted, hidden, replaced or mismatched artifacts are
rejected by Community.

For thumbnails, both registered PNG and JPEG MIME types must be preserved. The
browser fetches the signed URL without rewriting its origin, checks HTTP 200,
declared MIME, byte size and SHA-256, then decodes the image. Object-store CORS
must explicitly allow GET from the production PWA origin. A signed URL is
short-lived and must not be persisted as the artifact identity.

An editable project is downloaded only when the Work has a registered project
artifact and supported format. The verified bytes are imported into the local
maker-sdk/WASM worker; Community does not become an editor or project store.

## Cloud CAM

Cloud CAM is opt-in compute. The user first freezes a local archive and chooses
cloud CAM; background edits do not silently upload a project.

The minimal browser sequence is:

1. `POST /v1/cam/archives` with raw `.cavo` bytes and
   `Content-Type: application/vnd.cavo.project+zip`.
2. Use the returned server-generated `object_ref`, SHA-256, size and MIME in
   `POST /v1/cam/jobs` with the frozen head/revision and strict
   `panelLayoutId | surfaceBindingId` request.
3. Poll `GET /v1/cam/jobs/{job_id}` or use `cam.job.get`.
4. Cancel through `POST /v1/cam/jobs/{job_id}/cancel` or `cam.job.cancel`.
5. Download only the verified plan/preview/job paths returned by a succeeded
   task and recheck size/SHA/MIME in the browser.

The raw archive route is disabled unless `CAM_BROWSER_UPLOAD_ENABLED=1`.
Every CAM HTTP/MCP request and artifact download requires
`Authorization: Bearer <User JWT>`; only `/healthz` is public. CAM verifies the
existing User EdDSA public key and binds references, jobs, cancellation,
idempotency and cache to the verified `sub`. It ignores `X-Iot-Owner-Id` and
accepts no client owner. Missing/invalid/expired JWT returns 401
`{code:"unauthenticated"}`; another owner's or ownerless legacy job returns
404 `job_not_found`, and another owner's archive returns 404
`archive_not_found`. Artifact URLs are authenticated byte routes, requiring
fetch with the same Bearer and size/hash checks, not anonymous image URLs.
No anonymous CAM session fallback is implemented. Local development keeps it
on loopback behind the fixed PWA proxy forwarding Authorization; production
uses a same-origin HTTPS entry. See `services/cam/docs/contract.md` for the
unchanged request/response fields and public-key startup configuration.

Uploaded archives and terminal artifacts are short-lived task inputs/results,
not a cloud project library. Retention and cleanup are deployment policy; the
browser remains the durable project authority.

## IoT

Existing account and onboarding HTTP/MCP routes remain authoritative for
device ownership, grants, sessions and presence. Real user ownership comes
from the verified JWT subject; an invalid bearer token never falls back to a
dev owner header. Internal Community/IoT ticket tokens and broker credentials
never enter the browser.

Device job execution remains explicit:

- the browser prepares and verifies a JobArtifact before offering Start;
- Start requires a direct user confirmation tied to that artifact and device;
- an accepted request or relay ACK is not a terminal state;
- running/finished/failed/cancelled must come from ordered authoritative IoT
  state; disconnect or timeout becomes unknown and keeps the workflow locked;
- Agent output cannot automatically start a physical device.

### Account device list, App enrollment and object tickets

IoT base is `http://127.0.0.1:8080`. These are existing strict JSON routes:

| Route | Credentials and input | Output |
| --- | --- | --- |
| `POST /v1/device-list` | Body `{token:<User JWT>}` | `{devices:[{device_id,device_name,lifecycle,provisioning_state,claim_state,presence,last_seen?,runtime_state?}]}` |
| `POST /v1/device-app-enrollments` | Body `{token,device_id,app_id,app_secret}` | `{device_id,device_name,claim_state,broker:{endpoint,username,publish_topic,subscribe_topic}}` |
| `POST /v1/files/uploads` | `Authorization: Bearer <JWT>`, body `{content_type}` | `{object_key,method:"PUT",url,headers,expires_at}` |
| `POST /v1/files/downloads` | Same bearer, body `{object_key}` | `{method:"GET",url,expires_at}` |

Device list/enrollment take JWT in the **body**; file tickets take it in the
**Authorization header**. Invalid bearer never falls back to a dev owner header.
Onboarding MCP is `/devices/mcp` with `device.list` / `device.enroll_app` and the
same body arguments. Existing `/mcp` requires bearer on all requests, including
initialize, and exposes `send_frame({app_id,frame_json})`; its `accepted:true`
is transport acceptance only and supplies no receive channel.

Enroll only after choosing a claimed, provisioning-ready device actually
owned by the JWT subject. App IDs are 1–128 ASCII characters from
`A-Z a-z 0-9 . _ : -`; `browser-` plus 128 random bits in lowercase hex is
valid. App secret is exactly 32 random bytes encoded base64url without padding
(normally 43 characters). One page/login session generates its own identity,
keeps the secret only in memory and reuses it across WS reconnects and grants
to additional selected devices. The same App ID with a different secret returns
409; different owners cannot share an App ID. The existing API allows several
Apps per user, has no total App count limit, rotation or cleanup endpoint, and
retains past enrollment rows. Empty device lists do not trigger enrollment.

Logout, account/service changes and page teardown close WS and clear this
memory identity. A new page or login uses a new identity; it cannot silently
adopt an old job or claim that closing a page stopped the device. No Desktop
credential is borrowed and no persistent browser App secret is introduced.

Object PUT uses the signed URL and returned headers unchanged; GET also keeps
the exact signed origin. No user JWT is added to the object request. Browser
preflight must request only the actual method/headers. Tickets expire as
RFC3339 UTC and must not become stable project references. The current private
S3 endpoint is `http://10.20.34.202:9000`; local browser read/PUT preflight from
4173 is verified, but production must separately constrain its allowed origin.

### Native WebSocket Frame transport

Opt-in source route: `GET /v1/frames/ws`; production uses WSS through the fixed
same-origin facade. Configuration is `IOT_BROWSER_WS_ENABLED=true` and an
optional comma-separated `IOT_BROWSER_ORIGINS` of exact origins. The default
is disabled. Empty origins permits only same-origin WS. Development may
explicitly add `http://127.0.0.1:4173`; `localhost`, other ports and wildcard
origins are not implicitly equivalent. Production configured origins require
HTTPS. This option does not broaden HTTP CORS or broker ACLs.

Native WebSocket cannot set an Authorization header. It sends this first text
message within 5 seconds (maximum 16 KiB), with no credentials in URL,
subprotocol, logs or static assets:

```json
{"type":"authenticate","token":"<User JWT>","app_id":"browser-<32 hex>","app_secret":"<base64url 32 random bytes>"}
```

Unknown authentication fields, invalid JWT/expiry, mismatched user/App or wrong
secret fail closed before any relay. JWT proves the real user; the existing
Cloud Core proves App ownership and active status; a fresh MQTT connection as
`app:<app_id>` proves the App secret using the existing broker authentication.
Only the server-computed `app/<app_id>/recv` topic is subscribed. There are no
client-provided owners, topics, wildcard filters or broker/admin passwords.

Only after successful MQTT CONNECT and SUBACK does the server send:

```json
{"type":"ready","app_id":"browser-<32 hex>","expires_at":"2026-11-30T05:30:00Z"}
```

`expires_at` is an RFC3339 UTC **string**, derived from the verified JWT's Unix
seconds `exp`; it is not an epoch-millisecond number. The connection timer
closes at that expiry and each transfer checks it again. Before ready no Frame
can be forwarded. Every following text message in either direction is exactly
one original Frame JSON, up to 1 MiB. There is no additional Frame wrapper or
topic field and the transport never interprets action payloads.

Outbound bytes use the existing `BindingAwareCloud.RelayAsApp` path for source,
direction, owner, active resource, grant and camera binding checks. Inbound
bytes must target this exact App and pass the current device-to-App grant.
Accepted bytes are forwarded unchanged. A rejected outbound Frame may return
`{"type":"transport_error","code":"forbidden","request_id":42}`;
`request_id` is present only when the rejected Frame has one, and codes use
the existing Core errors (`invalid_argument`, `forbidden`, `unavailable`, etc.).
There is no successful synthetic response or terminal state.

Unauthorized/expired sessions close with WS 1008; broker loss or a slow
consumer closes with 1013; server shutdown uses 1001; non-text data uses 1003.
There are at most 64 active/authenticating sockets, bounded receive/error
queues, 20-second pings and a 60-second pong deadline. MQTT clean-session is
enabled, automatic broker reconnect is disabled and retained Frames are
ignored. Reconnecting WS with the same page identity performs fresh auth and
subscription. It does not replay commands: the client must obtain formal
runtime/job/boot/seq state and preserve unknown/locked status until recovery.

## Current deployment facts

Mako-cloud, Community and IoT remain their existing services; this contract
does not restart or replace them. CAM remains a separate service whose
development startup and formal worker path are documented in
`services/cam/README.md`. Browser deployment still requires deliberate
same-origin routing and origin allowlists; source completion alone does not
mean those routes are live.
