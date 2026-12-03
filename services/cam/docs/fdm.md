# FDM slice service

`fdm-service` runs the Electron FDM slicing pipeline for Browser, Tablet and
Mobile. The editable model stays with the client. An explicit slice request
uploads a frozen model placement and produces temporary G-code and a layer
preview. The service offers no printer connection or dispatch operation.

## Local setup

Build from `maker-cloud/services/cam`.

```sh
go build -o /private/tmp/fdm-service ./cmd/fdm-service
FDM_USER_VERIFICATION_PUBLIC_KEY_FILE=/absolute/path/to/user-public.pem \
FDM_SLICER_PATH=/absolute/path/to/PrusaSlicer \
FDM_PROFILE_PATH=/absolute/path/to/vendor/PrusaResearch.ini \
FDM_PREVIEW_PARSER_PATH=/absolute/path/to/desktop-studio/electron/services/fdm/gcode.mjs \
FDM_NODE_PATH=/absolute/path/to/node \
/private/tmp/fdm-service
```

Use the User Ed25519 public PEM from `account.verification_contract({})` and
the same PrusaSlicer 2.9.7 executable and vendor profile as Electron. Supply
operator-managed read-only executable and asset paths. The verified parser
is from Electron `e602e25` with SHA-256
`605ee247d54b62ad373a4a8655a3b6063529343bd21e59cde6ff6c79f5f76381`.
The binary version is checked at startup. The service records the digests of
the slicer, vendor profile and parser in every job. Verification to date uses
the macOS PrusaSlicer bundle. Linux packaging and process resource limits
remain deployment gates.

The listener defaults to `127.0.0.1:8085` (`FDM_LISTEN_ADDR`). `GET /healthz`
returns `{"status":"ok"}` on a ready process. Other requests require the
existing User `Authorization: Bearer <JWT>` and use the verified subject as
owner. Browser should forward the FDM routes through a fixed same-origin
proxy that preserves Authorization. The service supplies no CORS grants.
Native clients can use an authorized FDM origin directly.

`FDM_STATE_PARENT` optionally selects an existing writable parent for the
private instance directory. The instance keeps at most 16 uploads and 16
jobs across all owners, admits one upload at a time and runs a single
three-minute worker at a time. Uploads expire one hour after staging. Jobs
and outputs expire one hour after reaching a terminal state. A graceful stop
clears the instance directory. A new process uses fresh state. After an
abrupt process death the operator can remove that instance's stale directory.

## HTTP

- `POST /v1/fdm/archives` accepts raw `model/3mf` bytes up to 16 MiB. A 201
  response contains `{"archive":{"object_ref":"fdmobj_…","sha256":"sha256:…","size_bytes":9729,"mime_type":"model/3mf"}}`.
  Uploads use the Electron placement-only `build3mf` format. It contains the
  fixed content types and relationship files, a single millimetre model and
  Prusa volume metadata mapping each part to extruder 1 or 2. The service
  checks geometry and part ranges, rejects extra ZIP members and repacks
  the model for the slicer. A general exported 3MF with embedded printer
  configuration or external relationships is rejected. The archive hash
  and size describe the original upload.
- `POST /v1/fdm/jobs` takes `archive` (the full object from upload),
  `source` with positive integer `revision` and `model_digest`
  (`sha256:` plus 64 lowercase hex digits), exactly two `slots` in
  extruder order, and an `idempotency_key` of 1–128 bytes. Each slot has
  `material` (`pla` or `petg`) and `color` (`#RRGGBB`). The slice
  uses `Original Prusa XL - 2T Input Shaper 0.4 nozzle` and
  `0.20mm SPEED @XLIS 0.4`. Creation returns 202 with
  `{"job":{…},"reused":false}`. While the upload and job are retained, a
  replay of the same owner, key and input digest returns 200 with
  `reused:true`. A different input with the same owner and key returns 409.
- `GET /v1/fdm/jobs/{job_id}` returns the task directly, with `job_id`,
  `status`, `input_digest`, `source`, `engine` and `slots`. The
  digest binds the verified archive SHA, reported source, slots and actual
  engine identity. The service echoes the client-reported revision and model
  digest. The client compares both to its current model to detect a stale
  result. The service verifies the uploaded 3MF bytes independently.
- `POST /v1/fdm/jobs/{job_id}/cancel` takes an empty body and returns 202
  with the task. A queued task becomes `cancelled`. A running task first
  reports `cancel_requested:true`. Poll until it reaches `cancelled`.
  Terminal tasks return 409 on cancellation.
- A job transitions from `queued` to `running` and then to `succeeded`,
  `failed` or `cancelled`. A queued job can also be cancelled directly.
  A failed job includes a `failure` code. Only success publishes `stats`
  and both `artifacts`. Each artifact has `kind`, `mime_type`, `sha256`,
  `size_bytes` and a root-relative `url` for authenticated GET. Fetch
  through the same FDM origin or proxy, and verify MIME, length and SHA-256
  before using the result.

HTTP errors return `{"code":"…"}`. The codes include 400
`invalid_argument`, 401 `unauthenticated`, 404 `not_found` for missing
or foreign objects or jobs and unpublished artifacts, 409 `conflict`, 413
`archive_too_large`, 415 `unsupported_media_type`, 422 `invalid_3mf`,
429 `capacity`, and 500 `internal_error`.

## MCP and layer preview

Stateless Streamable HTTP at `/mcp` exposes `fdm.job.create`,
`fdm.job.get` and `fdm.job.cancel`. Create uses the same JSON input.
Get and cancel each accept `{"job_id":"…" }`. Tool errors use
`isError:true` with the corresponding code in a text content item.
Binary upload and artifact retrieval use the authenticated HTTP routes.

- `gcode` is `text/x.gcode`. The preflight confirms the configured printer,
  print profile, material and slot colors, bounded extrusion paths and
  actual model extrusion from each occupied slot.
- `preview` is `application/json` generated by Electron's parser from the
  same G-code. It contains `layers`, `layerZ` in millimetres and
  `groups[]` with `kind`, nullable `tool` (zero-based), `positions` and
  `layerEnds`. Each line segment uses six coordinates. For zero-based
  layer `n`, show the first `layerEnds[n] * 6` coordinates of that group.
  Groups can include model extrusion, travel, tool changes, start/end
  moves and the wipe tower.

## Desktop parity fixture

`deploy/fixtures/studio-fdm/rocket.3mf` came from Electron's
`electron/config/fdm-sample.json` via the real SDK model import, Apply,
slot assignment and placement pipeline. The main body uses slot 0
`#1F5FFF` and the base uses slot 1 `#FF7A00`, both PLA. Input SHA-256
is `93dd0f5d18e5197e606723340933d56c88f4faf21f14b6ea07fa331755e63c73`.
To check against a desktop-generated `job.gcode` for that exact archive,
export the engine paths above, set `FDM_DESKTOP_GCODE` to its absolute path
and run `go test -count=1 -v ./internal/fdm ./cmd/fdm-service`.

On macOS, the cloud and desktop runs both produced 2,934,317 bytes,
400 layers and 103 tool changes. Removing only the PrusaSlicer generation
timestamp yields identical G-code with SHA-256
`af3ecc1191d7d5ea62143b1a5b814a7f7415cc9800011f3f4eaae3438dfb1a2a`.
The preflight report and layer preview matched when parsed by the same
Electron parser. Artifact metadata always hashes the actual bytes.
