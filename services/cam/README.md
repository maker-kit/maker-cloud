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

Then build the Cloud service and prepare independent mode-0700 object/state
directories. Obtain only the public PEM from the existing User
`account.verification_contract({})` and save it as
`/private/tmp/cam-user-verification.pem` (no private key or user token). To
start after runtime authorization:

    cd ../maker-cloud/services/cam
    go build -o /private/tmp/cam-service ./cmd/cam-service
    CAM_WORKER_PATH=../../../maker-sdk/target/release/maker-cloud-cam-worker \
    CAM_OBJECT_ROOT=/private/tmp/cam-objects \
    CAM_STATE_ROOT=/private/tmp/cam-state \
    CAM_LISTEN_ADDR=127.0.0.1:8084 \
    CAM_BROWSER_UPLOAD_ENABLED=1 \
    CAM_USER_VERIFICATION_PUBLIC_KEY_FILE=/private/tmp/cam-user-verification.pem \
    /private/tmp/cam-service

CAM_WORKER_PATH is required. The service hashes the executable at startup and
includes that trusted digest in every frozen input and cache key. The fixture
worker is test-only and is rejected unless CAM_ALLOW_FIXTURE_WORKER=1 is set
explicitly.

`CAM_USER_VERIFICATION_PUBLIC_KEY_FILE` or `CAM_USER_VERIFICATION_PUBLIC_KEY`
(PEM, exactly one) is mandatory. It is the existing User Ed25519 public key,
also used to verify User JWTs in IoT. No new account or private key is created.
Every HTTP/MCP operation except health requires `Authorization: Bearer <User
JWT>`; uploads, jobs, cache, cancellation and downloads use only verified
`sub`. There is no owner-header or anonymous fallback. The service refuses
startup without a valid key.

`CAM_BROWSER_UPLOAD_ENABLED=1` enables the authenticated raw archive upload
route for an explicit browser CAM action; it is disabled by default. A fixed
browser dev proxy forwards Authorization to loopback. Production uses a
same-origin HTTPS entry; this does not add CORS or relax JWT verification.

Controlled objects resolve as
CAM_OBJECT_ROOT/sha256(verified_owner)/object_ref.cavo. The owner directory is
server-computed and `object_ref` cannot contain a path separator. Task records
and published artifacts are under CAM_STATE_ROOT/jobs/job_id/; records persist
the verified owner privately. Ownerless old records and root-level objects
are inaccessible and are not automatically adopted or migrated.

Stopping only this standalone process restores the previous no-8084 state;
it does not affect IoT/User/Community/Shop or their databases. Preserve staging
directories for recovery. Do not roll back to a pre-auth CAM binary against
these directories or expose a pre-auth listener. SIGTERM performs graceful
HTTP shutdown; unfinished owned tasks are marked failed at the next start.

These directories are task staging and result storage, not a cloud project
space. The browser remains the authority for the editable project and sends a
fresh frozen archive only after the user explicitly requests cloud CAM.

See [the contract](docs/contract.md) for HTTP, MCP and worker details.

The standalone FDM slicer has its own entry point and
[FDM contract](docs/fdm.md).
