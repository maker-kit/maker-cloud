package deviceclaim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var onboardingSchema = []string{
	`CREATE TABLE IF NOT EXISTS device_identities (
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
	)`,
	`CREATE INDEX IF NOT EXISTS idx_device_identities_owner ON device_identities(owner_user_id, device_id)`,
	`CREATE TABLE IF NOT EXISTS device_app_credentials (
		app_id TEXT PRIMARY KEY,
		owner_user_id TEXT NOT NULL,
		credential_salt BYTEA NOT NULL,
		credential_hash BYTEA NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		UNIQUE(app_id, owner_user_id)
	)`,
	`CREATE TABLE IF NOT EXISTS device_app_enrollments (
		app_id TEXT NOT NULL REFERENCES device_app_credentials(app_id) ON DELETE CASCADE,
		device_id TEXT NOT NULL REFERENCES device_identities(device_id) ON DELETE CASCADE,
		owner_user_id TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('pending', 'ready')),
		created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		PRIMARY KEY (app_id, device_id),
		FOREIGN KEY (app_id, owner_user_id)
			REFERENCES device_app_credentials(app_id, owner_user_id) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_device_app_enrollments_owner_device
		ON device_app_enrollments(owner_user_id, device_id)`,
	`INSERT INTO device_app_credentials(app_id, owner_user_id, credential_salt, credential_hash)
		SELECT app_id, owner_user_id, app_credential_salt, app_credential_hash
		FROM device_identities
		WHERE owner_user_id IS NOT NULL AND app_id IS NOT NULL
		  AND app_credential_salt IS NOT NULL AND app_credential_hash IS NOT NULL
		ON CONFLICT (app_id) DO NOTHING`,
	`INSERT INTO device_app_enrollments(app_id, device_id, owner_user_id, state)
		SELECT app_id, device_id, owner_user_id,
			CASE WHEN claim_state='ready' THEN 'ready' ELSE 'pending' END
		FROM device_identities
		WHERE owner_user_id IS NOT NULL AND app_id IS NOT NULL
		ON CONFLICT (app_id, device_id) DO NOTHING`,
}

type PostgresRepository struct{ pool *pgxpool.Pool }

func OpenPostgres(ctx context.Context, dsn string) (*PostgresRepository, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("deviceclaim repository: empty PostgreSQL DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("deviceclaim repository: parse PostgreSQL DSN: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("deviceclaim repository: open PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("deviceclaim repository: ping PostgreSQL: %w", err)
	}
	for _, statement := range onboardingSchema {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			return nil, fmt.Errorf("deviceclaim repository: initialize schema: %w", err)
		}
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Close() { r.pool.Close() }

func (r *PostgresRepository) CreateIdentity(ctx context.Context, value Identity) (Identity, error) {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO device_identities(
			device_id, device_name, credential_salt, credential_hash,
			provisioning_state, claim_state
		) VALUES ($1, $2, $3, $4, $5, $6)`,
		value.DeviceID, value.DeviceName, value.CredentialSalt, value.CredentialHash,
		value.ProvisioningState, value.ClaimState,
	)
	if uniqueViolation(err) {
		return Identity{}, ErrConflict
	}
	if err != nil {
		return Identity{}, err
	}
	return r.GetIdentity(ctx, value.DeviceID)
}

func (r *PostgresRepository) GetIdentity(ctx context.Context, deviceID string) (Identity, error) {
	return scanIdentity(r.pool.QueryRow(ctx, identitySelect+` WHERE device_id = $1`, deviceID))
}

func (r *PostgresRepository) SetProvisioningState(ctx context.Context, deviceID, state string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE device_identities SET provisioning_state=$2, updated_at=now() WHERE device_id=$1`, deviceID, state)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) RefreshClaim(ctx context.Context, deviceID string, tokenSalt, tokenHash, pinSalt, pinHash []byte, expiresAt time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE device_identities SET
			claim_token_salt=$2, claim_token_hash=$3, claim_pin_salt=$4, claim_pin_hash=$5,
			claim_expires_at=$6, claim_failures=0, updated_at=now()
		WHERE device_id=$1 AND owner_user_id IS NULL AND provisioning_state='ready'`,
		deviceID, tokenSalt, tokenHash, pinSalt, pinHash, expiresAt,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

func (r *PostgresRepository) Claim(ctx context.Context, mutation ClaimMutation) (Identity, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Identity{}, err
	}
	defer tx.Rollback(ctx)
	identity, err := scanIdentity(tx.QueryRow(ctx, identitySelect+` WHERE device_id=$1 FOR UPDATE`, mutation.DeviceID))
	if err != nil {
		return Identity{}, err
	}
	if identity.ProvisioningState != ProvisionReady {
		return Identity{}, ErrForbidden
	}
	if identity.OwnerUserID != "" {
		if identity.OwnerUserID != mutation.UserID {
			return Identity{}, ErrForbidden
		}
		if identity.AppID != mutation.AppID || !sameBytes(identity.AppCredentialHash, mutation.AppCredentialHash) {
			return Identity{}, ErrConflict
		}
		if err := ensureAppEnrollmentTx(ctx, tx, AppEnrollmentMutation{
			DeviceID: mutation.DeviceID, UserID: mutation.UserID, AppID: mutation.AppID,
			AppSecret: mutation.AppSecret, AppCredentialSalt: mutation.AppCredentialSalt,
			AppCredentialHash: mutation.AppCredentialHash,
		}); err != nil {
			return Identity{}, err
		}
		return identity, tx.Commit(ctx)
	}
	if identity.ClaimFailures >= mutation.MaxFailures {
		return Identity{}, ErrRateLimited
	}
	if !mutation.Now.Before(identity.ClaimExpiresAt) {
		return Identity{}, ErrExpired
	}
	valid := mutation.ClaimToken != "" && verifyCode(mutation.ClaimToken, identity.ClaimTokenSalt, identity.ClaimTokenHash) ||
		mutation.PIN != "" && verifyCode(mutation.PIN, identity.ClaimPINSalt, identity.ClaimPINHash)
	if !valid {
		_, updateErr := tx.Exec(ctx, `UPDATE device_identities SET claim_failures=claim_failures+1, updated_at=now() WHERE device_id=$1`, mutation.DeviceID)
		if updateErr != nil {
			return Identity{}, updateErr
		}
		if err := tx.Commit(ctx); err != nil {
			return Identity{}, err
		}
		return Identity{}, ErrUnauthenticated
	}
	_, err = tx.Exec(ctx, `
		UPDATE device_identities SET
			owner_user_id=$2, claim_state='pending', app_id=$3,
			app_credential_salt=$4, app_credential_hash=$5,
			claim_token_salt=NULL, claim_token_hash=NULL, claim_pin_salt=NULL,
			claim_pin_hash=NULL, claim_expires_at=NULL, updated_at=now()
		WHERE device_id=$1`,
		mutation.DeviceID, mutation.UserID, mutation.AppID, mutation.AppCredentialSalt, mutation.AppCredentialHash,
	)
	if err != nil {
		return Identity{}, err
	}
	if err := ensureAppEnrollmentTx(ctx, tx, AppEnrollmentMutation{
		DeviceID: mutation.DeviceID, UserID: mutation.UserID, AppID: mutation.AppID,
		AppSecret: mutation.AppSecret, AppCredentialSalt: mutation.AppCredentialSalt,
		AppCredentialHash: mutation.AppCredentialHash,
	}); err != nil {
		return Identity{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Identity{}, err
	}
	return r.GetIdentity(ctx, mutation.DeviceID)
}

func (r *PostgresRepository) EnrollApp(ctx context.Context, mutation AppEnrollmentMutation) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	identity, err := scanIdentity(tx.QueryRow(ctx, identitySelect+` WHERE device_id=$1 FOR UPDATE`, mutation.DeviceID))
	if err != nil {
		return err
	}
	if identity.OwnerUserID != mutation.UserID {
		return ErrForbidden
	}
	if identity.ProvisioningState != ProvisionReady || identity.ClaimState != ClaimReady {
		return ErrForbidden
	}
	if err := ensureAppEnrollmentTx(ctx, tx, mutation); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ensureAppEnrollmentTx(ctx context.Context, tx pgx.Tx, mutation AppEnrollmentMutation) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO device_app_credentials(app_id, owner_user_id, credential_salt, credential_hash)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (app_id) DO NOTHING`, mutation.AppID, mutation.UserID, mutation.AppCredentialSalt, mutation.AppCredentialHash)
	if err != nil {
		return err
	}
	var owner string
	var salt, hash []byte
	err = tx.QueryRow(ctx, `
		SELECT owner_user_id, credential_salt, credential_hash
		FROM device_app_credentials WHERE app_id=$1 FOR UPDATE`, mutation.AppID).Scan(&owner, &salt, &hash)
	if err != nil {
		return err
	}
	if owner != mutation.UserID || !verifyCredential(mutation.AppSecret, salt, hash) {
		return ErrConflict
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO device_app_enrollments(app_id, device_id, owner_user_id, state)
		VALUES ($1, $2, $3, 'pending')
		ON CONFLICT (app_id, device_id) DO NOTHING`, mutation.AppID, mutation.DeviceID, mutation.UserID)
	if err != nil {
		return err
	}
	var enrollmentOwner string
	if err := tx.QueryRow(ctx, `
		SELECT owner_user_id FROM device_app_enrollments
		WHERE app_id=$1 AND device_id=$2`, mutation.AppID, mutation.DeviceID).Scan(&enrollmentOwner); err != nil {
		return err
	}
	if enrollmentOwner != mutation.UserID {
		return ErrConflict
	}
	return nil
}

func (r *PostgresRepository) SetAppEnrollmentReady(ctx context.Context, owner, appID, deviceID string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE device_app_enrollments SET state='ready', updated_at=now()
		WHERE owner_user_id=$1 AND app_id=$2 AND device_id=$3`, owner, appID, deviceID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

func (r *PostgresRepository) SetClaimReady(ctx context.Context, deviceID, owner string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE device_identities SET claim_state='ready', updated_at=now()
		WHERE device_id=$1 AND owner_user_id=$2 AND claim_state IN ('pending','ready')`, deviceID, owner)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrForbidden
	}
	return nil
}

func (r *PostgresRepository) RotateSession(ctx context.Context, deviceID, sessionID string, tokenSalt, tokenHash []byte, bootID string, expiresAt time.Time) (Identity, error) {
	row := r.pool.QueryRow(ctx, `
		UPDATE device_identities SET
			session_id=$2, session_token_salt=$3, session_token_hash=$4,
			session_epoch=session_epoch+1, session_expires_at=$5, boot_id=$6,
			last_seq=0, last_seen=NULL, runtime_state='{}'::jsonb, updated_at=now()
		WHERE device_id=$1 AND provisioning_state='ready'
		RETURNING session_epoch`, deviceID, sessionID, tokenSalt, tokenHash, expiresAt, bootID)
	var epoch int64
	if err := row.Scan(&epoch); errors.Is(err, pgx.ErrNoRows) {
		return Identity{}, ErrForbidden
	} else if err != nil {
		return Identity{}, err
	}
	return r.GetIdentity(ctx, deviceID)
}

func (r *PostgresRepository) UpdatePresence(ctx context.Context, in PresenceInput, expectedTokenHash []byte, now time.Time) (Identity, error) {
	state, err := json.Marshal(in.State)
	if err != nil {
		return Identity{}, ErrInvalidArgument
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE device_identities SET last_seq=$6, last_seen=$7, runtime_state=$8, updated_at=now()
		WHERE device_id=$1 AND session_id=$2 AND session_token_hash=$3
		  AND boot_id=$4 AND session_expires_at>$5 AND last_seq<$6`,
		in.DeviceID, in.SessionID, expectedTokenHash, in.BootID, now, in.Seq, now, state,
	)
	if err != nil {
		return Identity{}, err
	}
	if tag.RowsAffected() == 0 {
		current, getErr := r.GetIdentity(ctx, in.DeviceID)
		if getErr != nil {
			return Identity{}, getErr
		}
		if current.SessionID != in.SessionID || current.BootID != in.BootID || !sameBytes(current.SessionTokenHash, expectedTokenHash) || !now.Before(current.SessionExpiresAt) {
			return Identity{}, ErrUnauthenticated
		}
		return Identity{}, ErrStalePresence
	}
	return r.GetIdentity(ctx, in.DeviceID)
}

func (r *PostgresRepository) ListByOwner(ctx context.Context, owner string) ([]Identity, error) {
	rows, err := r.pool.Query(ctx, identitySelect+` WHERE owner_user_id=$1 ORDER BY device_id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Identity{}
	for rows.Next() {
		item, err := scanIdentity(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

const identitySelect = `SELECT
	device_id, device_name, credential_salt, credential_hash, provisioning_state,
	COALESCE(owner_user_id,''), claim_state,
	COALESCE(claim_token_salt,'\\x'::bytea), COALESCE(claim_token_hash,'\\x'::bytea),
	COALESCE(claim_pin_salt,'\\x'::bytea), COALESCE(claim_pin_hash,'\\x'::bytea),
	claim_expires_at, claim_failures, COALESCE(app_id,''),
	COALESCE(app_credential_salt,'\\x'::bytea), COALESCE(app_credential_hash,'\\x'::bytea),
	COALESCE(session_id,''), COALESCE(session_token_salt,'\\x'::bytea), COALESCE(session_token_hash,'\\x'::bytea),
	session_epoch, session_expires_at, COALESCE(boot_id,''), last_seq, last_seen, runtime_state
	FROM device_identities`

type rowScanner interface{ Scan(...any) error }

func scanIdentity(row rowScanner) (Identity, error) {
	var value Identity
	var claimExpires, sessionExpires *time.Time
	var state []byte
	err := row.Scan(
		&value.DeviceID, &value.DeviceName, &value.CredentialSalt, &value.CredentialHash, &value.ProvisioningState,
		&value.OwnerUserID, &value.ClaimState,
		&value.ClaimTokenSalt, &value.ClaimTokenHash, &value.ClaimPINSalt, &value.ClaimPINHash,
		&claimExpires, &value.ClaimFailures, &value.AppID, &value.AppCredentialSalt, &value.AppCredentialHash,
		&value.SessionID, &value.SessionTokenSalt, &value.SessionTokenHash,
		&value.SessionEpoch, &sessionExpires, &value.BootID, &value.LastSeq, &value.LastSeen, &state,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Identity{}, ErrNotFound
	}
	if err != nil {
		return Identity{}, err
	}
	if claimExpires != nil {
		value.ClaimExpiresAt = *claimExpires
	}
	if sessionExpires != nil {
		value.SessionExpiresAt = *sessionExpires
	}
	if len(state) > 0 && json.Unmarshal(state, &value.RuntimeState) != nil {
		return Identity{}, fmt.Errorf("deviceclaim repository: decode runtime state")
	}
	return value, nil
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func sameBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var different byte
	for i := range a {
		different |= a[i] ^ b[i]
	}
	return different == 0
}
