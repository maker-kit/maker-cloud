# maker-cloud CAM service

Standalone task service for the approved maker-sdk virtual laser CAM paths:
audited sheet-layout cutting selected by `panelLayoutId`, and surface-local
engraving selected by `surfaceBindingId`. It freezes controlled .cavo objects,
queues one worker process at a time, persists task state, validates the worker
manifest and publishes verified plan, preview and virtual JobArtifact bytes.

The service does not execute devices, accept arbitrary paths or URLs, expose a
physical machine profile, or replace local client CAM. IoT remains the consumer
of JobArtifact.

## Build and run

Build the formal SDK worker first. On Linux use the SDK-owned script:

    cd ../../../maker-sdk
    scripts/build-cloud-cam-worker.sh

For the currently verified macOS development build:

    cd ../../../maker-sdk
    cargo build --locked --offline --release --bin maker-cloud-cam-worker

Then start the Cloud service:

    cd ../maker-cloud/services/cam
    go build -o /private/tmp/cam-service ./cmd/cam-service
    CAM_WORKER_PATH=../../../maker-sdk/target/release/maker-cloud-cam-worker \
    CAM_OBJECT_ROOT=/private/tmp/cam-objects \
    CAM_STATE_ROOT=/private/tmp/cam-state \
    CAM_LISTEN_ADDR=127.0.0.1:8084 \
    CAM_BROWSER_UPLOAD_ENABLED=1 \
    /private/tmp/cam-service

CAM_WORKER_PATH is required. The service hashes the executable at startup and
includes that trusted digest in every frozen input and cache key. The fixture
worker is test-only and is rejected unless CAM_ALLOW_FIXTURE_WORKER=1 is set
explicitly.

`CAM_BROWSER_UPLOAD_ENABLED=1` enables the raw archive upload route for an
explicit local browser CAM action. It is disabled by default, has no CORS
support and must not be exposed anonymously on a public listener. A browser
development server should proxy the CAM paths to this loopback service. A
production same-origin gateway must bind uploads and jobs to its verified user
or anonymous session before forwarding to the internal service.

Controlled objects resolve as CAM_OBJECT_ROOT/object_ref.cavo. object_ref is an
opaque identifier and cannot contain a path separator. Task records and
published artifacts are under CAM_STATE_ROOT/jobs/job_id/.

These directories are task staging and result storage, not a cloud project
space. The browser remains the authority for the editable project and sends a
fresh frozen archive only after the user explicitly requests cloud CAM.

See [the contract](docs/contract.md) for HTTP, MCP and worker details.
