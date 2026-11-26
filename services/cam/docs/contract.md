# Cloud CAM task contract v1

This contract is limited to maker-sdk virtual CAM with `cavo-virtual-c-v1`
version 1. `cam_request` is a strict union: exactly one of `panelLayoutId` for
audited sheet-layout cutting or `surfaceBindingId` for surface-local engraving
is required. Router/FDM inputs, physical-machine claims, caller-provided
object/frame/bounds selection, arbitrary URLs, server paths and commands are
not accepted.

## HTTP

### Create

POST /v1/cam/jobs

    {
      "schema_version": 1,
      "idempotency_key": "client-request-01",
      "archive": {
        "object_ref": "rule-box",
        "sha256": "sha256:<64 lowercase hex>",
        "size_bytes": 140650,
        "mime_type": "application/vnd.cavo.project+zip"
      },
      "source": {
        "head_token": "sha256:<64 lowercase hex>",
        "revision": 2
      },
      "cam_request": {
        "schemaVersion": 1,
        "sourceRevision": 2,
        "machineProfile": {"id": "cavo-virtual-c-v1", "version": "1"},
        "toleranceMm": 0.05,
        "panelLayoutId": "furniture-divider-box-layout"
      },
      "sdk_version": "0.1.0"
    }

The surface form changes only the scope field:

    {
      "schemaVersion": 1,
      "sourceRevision": 2,
      "machineProfile": {"id": "cavo-virtual-c-v1", "version": "1"},
      "toleranceMm": 0.05,
      "surfaceBindingId": "front-decoration"
    }

`panelLayoutId` and `surfaceBindingId` cannot both be present or both be
absent. The service does not accept `objectIds`, frames, bounds or a physical
profile from the caller; the SDK worker resolves the complete persisted scope
from the frozen archive.

The service verifies and copies the controlled object before queueing. It does
not pass object_ref to the worker. sdk_version is checked against the worker's
returned package version; it is not trusted as cache engine identity. The
service-owned worker executable SHA-256 is also frozen and is part of
input_digest.

Response is 202 for a new task and 200 for an idempotent or cached task:

    {
      "job": {
        "job_id": "cam_...",
        "status": "queued",
        "input_digest": "sha256:...",
        "frozen_input": {}
      },
      "reused": false,
      "cache_hit": false
    }

The same idempotency key and same normalized input returns the same task. The
same key with different input returns idempotency_conflict. A queued, running
or succeeded task with the same full digest is reused across different keys.
Failed and cancelled tasks are not cache candidates.

The digest covers archive identity, frozen source head/revision, the complete
CAM request, profile/version, requested SDK package version and the trusted
worker executable SHA-256.

### Get

GET /v1/cam/jobs/{job_id}

States are queued, running, succeeded, failed and cancelled. Successful output
records frozen_input.source, imported_source, execution.requested,
execution.executed, actual worker identity and verified artifact metadata.
Surface results additionally expose `execution.surface_placement`, the
verified job SHA/profile and `job_coordinate_space:"surface-local"` with
`job_unit:"mm"`. They remain `physical_machine:false` and
`validation:"virtual-runtime-only"`.

For an explicit stale comparison:

    GET /v1/cam/jobs/{job_id}?current_source_head=sha256:...&current_source_revision=3

Both query fields are required together; the response then includes stale.

### Cancel

POST /v1/cam/jobs/{job_id}/cancel with an empty body.

Queued tasks become cancelled immediately. Running tasks get a cooperative
cancel file and are killed after a bounded grace period if necessary.
Cancellation never publishes the worker output directory.

### Download

GET /v1/cam/jobs/{job_id}/artifacts/{kind}, where kind is plan, preview or job.
Surface CAM requires a verified job artifact. Panel CAM may omit job only when
the SDK reports no job-reader capability. Only succeeded tasks expose
artifacts.

### Errors

HTTP responses use a JSON object with code:

| Code | HTTP | Meaning |
| --- | ---: | --- |
| invalid_argument | 400 | Unsupported schema/profile/parameters or malformed request |
| archive_not_found | 404 | Controlled object does not exist or is not a regular file |
| archive_mismatch | 422 | Declared archive size/hash differs from controlled bytes |
| idempotency_conflict | 409 | Key was already used for a different full input |
| job_not_found | 404 | Unknown task |
| job_not_cancellable | 409 | Task is already terminal |
| artifact_not_found | 404 | Task is not successful or kind was not published |
| internal_error | 500 | Persistence or service failure |

Worker failures are terminal task results, not create-request HTTP failures.
Bounded diagnostics include the SDK worker stage/state and a final
worker_failed or worker_contract_violation code.

## MCP

The streamable HTTP MCP endpoint is /mcp.

- cam.job.create: same input and output as HTTP create.
- cam.job.get: job_id plus optional current source head and revision.
- cam.job.cancel: job_id.

MCP does not duplicate artifact byte transfer. Successful job metadata contains
the same HTTP download paths.

## Worker boundary

The formal worker contract is owned by maker-sdk/docs/cloud-cam-worker.md.
Cloud invokes:

    maker-cloud-cam-worker --request /absolute/task/request.json

Cloud generates the absolute taskRoot. archive, outputDirectory and cancelFile
are normalized relative paths inside it. archiveSha256 is the raw 64-character
hash required by the SDK worker; the external API and stored metadata retain
the sha256: prefix.

The service accepts output/manifest.json only after independently checking
archive/source facts, the strict scope union, requested and executed CAM
requests, actual SDK identity, virtual-only flags, artifact paths, regular-file
status, size, SHA-256 and the plan header. Surface results must also have a
schema v2 `surface-local` plan, identical manifest/plan `surfacePlacement`, a
matching `surfaceBindingId`, `jobProfile`, `jobCoordinateSpace`, `jobUnit` and
job SHA. Panel results retain the existing schema v3 `sheet-layout` checks. The
complete output directory is renamed into the published artifact directory
only after validation; failure or cancellation removes unpublished output.

cmd/cam-fixture-worker implements the same file shape for isolated tests. Its
manifest is diagnostic-marked and it is not a substitute for the maker-sdk
worker.
