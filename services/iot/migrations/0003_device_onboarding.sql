CREATE TABLE IF NOT EXISTS device_identities (
    device_id TEXT PRIMARY KEY,
    device_name TEXT NOT NULL,
    credential_salt BYTEA NOT NULL,
    credential_hash BYTEA NOT NULL,
    provisioning_state TEXT NOT NULL CHECK (provisioning_state IN ('pending', 'ready', 'failed')),
    owner_user_id TEXT,
    claim_state TEXT NOT NULL CHECK (claim_state IN ('unclaimed', 'pending', 'ready')),
    claim_token_salt BYTEA,
    claim_token_hash BYTEA,
    claim_pin_salt BYTEA,
    claim_pin_hash BYTEA,
    claim_expires_at TIMESTAMPTZ,
    claim_failures INTEGER NOT NULL DEFAULT 0,
    app_id TEXT,
    app_credential_salt BYTEA,
    app_credential_hash BYTEA,
    session_id TEXT,
    session_token_salt BYTEA,
    session_token_hash BYTEA,
    session_epoch BIGINT NOT NULL DEFAULT 0,
    session_expires_at TIMESTAMPTZ,
    boot_id TEXT,
    last_seq BIGINT NOT NULL DEFAULT 0,
    last_seen TIMESTAMPTZ,
    runtime_state JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_device_identities_owner
    ON device_identities(owner_user_id, device_id);
