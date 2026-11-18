CREATE TABLE IF NOT EXISTS device_app_credentials (
    app_id TEXT PRIMARY KEY,
    owner_user_id TEXT NOT NULL,
    credential_salt BYTEA NOT NULL,
    credential_hash BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(app_id, owner_user_id)
);

CREATE TABLE IF NOT EXISTS device_app_enrollments (
    app_id TEXT NOT NULL REFERENCES device_app_credentials(app_id) ON DELETE CASCADE,
    device_id TEXT NOT NULL REFERENCES device_identities(device_id) ON DELETE CASCADE,
    owner_user_id TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending', 'ready')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (app_id, device_id),
    FOREIGN KEY (app_id, owner_user_id)
        REFERENCES device_app_credentials(app_id, owner_user_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_device_app_enrollments_owner_device
    ON device_app_enrollments(owner_user_id, device_id);

INSERT INTO device_app_credentials(app_id, owner_user_id, credential_salt, credential_hash)
SELECT app_id, owner_user_id, app_credential_salt, app_credential_hash
FROM device_identities
WHERE owner_user_id IS NOT NULL AND app_id IS NOT NULL
  AND app_credential_salt IS NOT NULL AND app_credential_hash IS NOT NULL
ON CONFLICT (app_id) DO NOTHING;

INSERT INTO device_app_enrollments(app_id, device_id, owner_user_id, state)
SELECT app_id, device_id, owner_user_id,
       CASE WHEN claim_state = 'ready' THEN 'ready' ELSE 'pending' END
FROM device_identities
WHERE owner_user_id IS NOT NULL AND app_id IS NOT NULL
ON CONFLICT (app_id, device_id) DO NOTHING;
