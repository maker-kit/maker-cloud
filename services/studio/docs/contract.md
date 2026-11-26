# Browser cloud integration contract v1 (proposed)

Status: integration handoff only. No new Cloud Studio, Agent engine, cloud
project space or deployment is created by this document.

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
is not allowed. Internal service secrets, object-store credentials, broker
credentials and model keys are never shipped in JavaScript or logged.

Public Community reads do not require login. Agent, publishing and owner-scoped
IoT operations retain their existing authentication requirements. Anonymous
local creation remains available and isolated in browser storage.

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

The raw archive route is disabled unless `CAM_BROWSER_UPLOAD_ENABLED=1`. Local
development keeps it on loopback behind a PWA dev proxy. Production must put a
same-origin identity facade in front of it and scope archive/job IDs to the
verified user or isolated anonymous browser session. The bare internal route
must not be anonymously exposed to the internet.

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

The current IoT service exposes HTTP/MCP for owner-scoped metadata, file
tickets and onboarding, while device job command/status transport remains the
existing app/device relay. A browser must not embed the app or broker secret to
use that relay. Until an approved browser-safe channel exists, PWA device
control needs a narrow same-origin credential-terminating facade or another
reviewed non-extractable credential design. This is a precise integration gap,
not permission to report optimistic device completion or to build a second IoT
service.

## Current deployment facts

Mako-cloud, Community and IoT remain their existing services; this contract
does not restart or replace them. CAM remains a separate service whose
development startup and formal worker path are documented in
`services/cam/README.md`. Browser deployment still requires deliberate
same-origin routing and origin allowlists; source completion alone does not
mean those routes are live.
