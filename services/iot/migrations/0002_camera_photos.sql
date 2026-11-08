CREATE TABLE IF NOT EXISTS camera_bindings (
    camera_id TEXT PRIMARY KEY REFERENCES devices(device_id) ON DELETE CASCADE,
    main_device_id TEXT NOT NULL REFERENCES devices(device_id) ON DELETE CASCADE,
    owner_id TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
    capabilities JSONB NOT NULL,
    profile JSONB NOT NULL,
    binding_revision TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_camera_bindings_owner_device
    ON camera_bindings(owner_id, main_device_id);

CREATE TABLE IF NOT EXISTS photo_images (
    image_id TEXT PRIMARY KEY REFERENCES file_objects(object_key) ON DELETE CASCADE,
    capture_id TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    camera_id TEXT NOT NULL REFERENCES camera_bindings(camera_id) ON DELETE RESTRICT,
    main_device_id TEXT NOT NULL REFERENCES devices(device_id) ON DELETE RESTRICT,
    workspace_id TEXT NOT NULL,
    content_type TEXT NOT NULL,
    width_px INTEGER NOT NULL,
    height_px INTEGER NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL,
    clock_quality TEXT NOT NULL,
    calibration JSONB NOT NULL,
    placement_revision TEXT NOT NULL,
    simulated BOOLEAN NOT NULL,
    status TEXT NOT NULL CHECK (status = 'ready'),
    request_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE(owner_id, capture_id)
);
CREATE INDEX IF NOT EXISTS idx_photo_images_owner_camera
    ON photo_images(owner_id, camera_id, captured_at DESC);
