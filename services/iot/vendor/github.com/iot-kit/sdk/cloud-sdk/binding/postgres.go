package binding

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS devices (
		device_id  TEXT PRIMARY KEY,
		owner_id   TEXT NOT NULL,
		status     TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
		created_at BIGINT NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS apps (
		app_id     TEXT PRIMARY KEY,
		owner_id   TEXT NOT NULL,
		status     TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
		created_at BIGINT NOT NULL,
		updated_at BIGINT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS app_device_grants (
		app_id        TEXT NOT NULL REFERENCES apps(app_id) ON DELETE CASCADE,
		device_id     TEXT NOT NULL REFERENCES devices(device_id) ON DELETE CASCADE,
		app_to_device BOOLEAN NOT NULL,
		device_to_app BOOLEAN NOT NULL,
		created_at    BIGINT NOT NULL,
		updated_at    BIGINT NOT NULL,
		PRIMARY KEY (app_id, device_id)
	)`,
	`CREATE TABLE IF NOT EXISTS file_objects (
		object_key  TEXT PRIMARY KEY,
		owner_id    TEXT NOT NULL,
		content_type TEXT NOT NULL,
		created_at  BIGINT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_devices_owner ON devices(owner_id)`,
	`CREATE INDEX IF NOT EXISTS idx_apps_owner ON apps(owner_id)`,
	`CREATE INDEX IF NOT EXISTS idx_file_objects_owner ON file_objects(owner_id)`,
}

// PostgresRepository is the PostgreSQL implementation of Repository. pgx types
// remain private to this package.
type PostgresRepository struct {
	pool *pgxpool.Pool
	now  func() int64
}

// OpenPostgres opens a pool, verifies connectivity, and initializes the schema.
func OpenPostgres(ctx context.Context, dsn string) (*PostgresRepository, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("%w: empty PostgreSQL DSN", ErrInvalidArgument)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid PostgreSQL DSN", ErrInvalidArgument)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: open PostgreSQL pool", ErrInvalidArgument)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("%w: ping PostgreSQL", ErrInvalidArgument)
	}
	for _, statement := range schemaStatements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			return nil, fmt.Errorf("initialize PostgreSQL schema: %w", err)
		}
	}
	return &PostgresRepository{pool: pool, now: nowUnix}, nil
}

func (r *PostgresRepository) CreateDevice(ctx context.Context, device Device) (Device, error) {
	if !ValidID(device.ID) || !validOwnershipRef(device.OwnershipRef) || !validStatus(device.Status) {
		return Device{}, ErrInvalidArgument
	}
	now := r.now()
	device.CreatedAt = now
	device.UpdatedAt = now
	_, err := r.pool.Exec(ctx, `
		INSERT INTO devices(device_id, owner_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)`,
		device.ID, device.OwnershipRef, device.Status, device.CreatedAt, device.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return Device{}, ErrExists
		}
		return Device{}, fmt.Errorf("create device: %w", err)
	}
	return device, nil
}

func (r *PostgresRepository) GetDevice(ctx context.Context, ownerID, deviceID string) (Device, error) {
	if !ValidID(deviceID) || !validOwnershipRef(ownerID) {
		return Device{}, ErrInvalidArgument
	}
	var device Device
	err := r.pool.QueryRow(ctx, `
		SELECT device_id, owner_id, status, created_at, updated_at
		FROM devices WHERE device_id = $1 AND owner_id = $2`,
		deviceID, ownerID,
	).Scan(&device.ID, &device.OwnershipRef, &device.Status, &device.CreatedAt, &device.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, fmt.Errorf("get device: %w", err)
	}
	return device, nil
}

func (r *PostgresRepository) ListDevices(ctx context.Context, ownerID string) ([]Device, error) {
	if !validOwnershipRef(ownerID) {
		return nil, ErrInvalidArgument
	}
	rows, err := r.pool.Query(ctx, `
		SELECT device_id, owner_id, status, created_at, updated_at
		FROM devices WHERE owner_id = $1 ORDER BY device_id`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	defer rows.Close()
	out := []Device{}
	for rows.Next() {
		var device Device
		if err := rows.Scan(&device.ID, &device.OwnershipRef, &device.Status, &device.CreatedAt, &device.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan device: %w", err)
		}
		out = append(out, device)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	return out, nil
}

func (r *PostgresRepository) CreateApp(ctx context.Context, app App) (App, error) {
	if !ValidID(app.ID) || !validOwnershipRef(app.OwnershipRef) || !validStatus(app.Status) {
		return App{}, ErrInvalidArgument
	}
	now := r.now()
	app.CreatedAt = now
	app.UpdatedAt = now
	_, err := r.pool.Exec(ctx, `
		INSERT INTO apps(app_id, owner_id, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5)`,
		app.ID, app.OwnershipRef, app.Status, app.CreatedAt, app.UpdatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return App{}, ErrExists
		}
		return App{}, fmt.Errorf("create app: %w", err)
	}
	return app, nil
}

func (r *PostgresRepository) GetApp(ctx context.Context, ownerID, appID string) (App, error) {
	if !ValidID(appID) || !validOwnershipRef(ownerID) {
		return App{}, ErrInvalidArgument
	}
	var app App
	err := r.pool.QueryRow(ctx, `
		SELECT app_id, owner_id, status, created_at, updated_at
		FROM apps WHERE app_id = $1 AND owner_id = $2`,
		appID, ownerID,
	).Scan(&app.ID, &app.OwnershipRef, &app.Status, &app.CreatedAt, &app.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, ErrNotFound
	}
	if err != nil {
		return App{}, fmt.Errorf("get app: %w", err)
	}
	return app, nil
}

func (r *PostgresRepository) ListApps(ctx context.Context, ownerID string) ([]App, error) {
	if !validOwnershipRef(ownerID) {
		return nil, ErrInvalidArgument
	}
	rows, err := r.pool.Query(ctx, `
		SELECT app_id, owner_id, status, created_at, updated_at
		FROM apps WHERE owner_id = $1 ORDER BY app_id`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	defer rows.Close()
	out := []App{}
	for rows.Next() {
		var app App
		if err := rows.Scan(&app.ID, &app.OwnershipRef, &app.Status, &app.CreatedAt, &app.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan app: %w", err)
		}
		out = append(out, app)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	return out, nil
}

func (r *PostgresRepository) PutGrant(ctx context.Context, ownerID string, grant Grant) (Grant, error) {
	if !validOwnershipRef(ownerID) || !ValidID(grant.AppID) || !ValidID(grant.DeviceID) {
		return Grant{}, ErrInvalidArgument
	}
	if !grant.AppToDevice && !grant.DeviceToApp {
		return Grant{}, ErrInvalidArgument
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Grant{}, fmt.Errorf("begin grant transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var appStatus, deviceStatus Status
	err = tx.QueryRow(ctx, `
		SELECT a.status, d.status
		FROM apps a
		JOIN devices d ON d.device_id = $2 AND d.owner_id = a.owner_id
		WHERE a.app_id = $1 AND a.owner_id = $3`,
		grant.AppID, grant.DeviceID, ownerID,
	).Scan(&appStatus, &deviceStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return Grant{}, ErrNotFound
	}
	if err != nil {
		return Grant{}, fmt.Errorf("load grant resources: %w", err)
	}
	if appStatus != StatusActive || deviceStatus != StatusActive {
		return Grant{}, ErrForbidden
	}

	now := r.now()
	grant.CreatedAt = now
	grant.UpdatedAt = now
	err = tx.QueryRow(ctx, `
		INSERT INTO app_device_grants(
			app_id, device_id, app_to_device, device_to_app, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT(app_id, device_id) DO UPDATE SET
			app_to_device = EXCLUDED.app_to_device,
			device_to_app = EXCLUDED.device_to_app,
			updated_at = EXCLUDED.updated_at
		RETURNING app_id, device_id, app_to_device, device_to_app, created_at, updated_at`,
		grant.AppID, grant.DeviceID, grant.AppToDevice, grant.DeviceToApp, grant.CreatedAt, grant.UpdatedAt,
	).Scan(&grant.AppID, &grant.DeviceID, &grant.AppToDevice, &grant.DeviceToApp, &grant.CreatedAt, &grant.UpdatedAt)
	if err != nil {
		return Grant{}, fmt.Errorf("upsert grant: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Grant{}, fmt.Errorf("commit grant: %w", err)
	}
	return grant, nil
}

func (r *PostgresRepository) GetGrant(ctx context.Context, ownerID, appID, deviceID string) (Grant, error) {
	if !validOwnershipRef(ownerID) || !ValidID(appID) || !ValidID(deviceID) {
		return Grant{}, ErrInvalidArgument
	}
	var grant Grant
	err := r.pool.QueryRow(ctx, `
		SELECT g.app_id, g.device_id, g.app_to_device, g.device_to_app, g.created_at, g.updated_at
		FROM app_device_grants g
		JOIN apps a ON a.app_id = g.app_id
		JOIN devices d ON d.device_id = g.device_id
		WHERE g.app_id = $1 AND g.device_id = $2
		  AND a.owner_id = $3 AND d.owner_id = $3`,
		appID, deviceID, ownerID,
	).Scan(&grant.AppID, &grant.DeviceID, &grant.AppToDevice, &grant.DeviceToApp, &grant.CreatedAt, &grant.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Grant{}, ErrNotFound
	}
	if err != nil {
		return Grant{}, fmt.Errorf("get grant: %w", err)
	}
	return grant, nil
}

func (r *PostgresRepository) DeleteGrant(ctx context.Context, ownerID, appID, deviceID string) error {
	if !validOwnershipRef(ownerID) || !ValidID(appID) || !ValidID(deviceID) {
		return ErrInvalidArgument
	}
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM app_device_grants
		WHERE app_id = $1 AND device_id = $2
		  AND EXISTS (SELECT 1 FROM apps WHERE app_id = $1 AND owner_id = $3)
		  AND EXISTS (SELECT 1 FROM devices WHERE device_id = $2 AND owner_id = $3)`,
		appID, deviceID, ownerID)
	if err != nil {
		return fmt.Errorf("delete grant: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PostgresRepository) AuthorizeRelay(ctx context.Context, source, target Principal) error {
	if !ValidID(source.ID) || !ValidID(target.ID) || source.Kind == target.Kind {
		return ErrForbidden
	}
	var sourceStatus, targetStatus Status
	var directionAllowed bool

	var err error
	switch source.Kind {
	case ResourceApp:
		if target.Kind != ResourceDevice {
			return ErrForbidden
		}
		err = r.pool.QueryRow(ctx, `
			SELECT a.status, d.status, COALESCE(g.app_to_device, FALSE)
			FROM apps a
			JOIN devices d ON d.device_id = $2 AND d.owner_id = a.owner_id
			LEFT JOIN app_device_grants g ON g.app_id = a.app_id AND g.device_id = d.device_id
			WHERE a.app_id = $1`,
			source.ID, target.ID,
		).Scan(&sourceStatus, &targetStatus, &directionAllowed)
	case ResourceDevice:
		if target.Kind != ResourceApp {
			return ErrForbidden
		}
		err = r.pool.QueryRow(ctx, `
			SELECT d.status, a.status, COALESCE(g.device_to_app, FALSE)
			FROM devices d
			JOIN apps a ON a.app_id = $2 AND a.owner_id = d.owner_id
			LEFT JOIN app_device_grants g ON g.app_id = a.app_id AND g.device_id = d.device_id
			WHERE d.device_id = $1`,
			source.ID, target.ID,
		).Scan(&sourceStatus, &targetStatus, &directionAllowed)
	default:
		return ErrForbidden
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("authorize relay: %w", err)
	}
	if sourceStatus != StatusActive || targetStatus != StatusActive || !directionAllowed {
		return ErrForbidden
	}
	return nil
}

func (r *PostgresRepository) CreateFileObject(ctx context.Context, object FileObject) (FileObject, error) {
	if object.ObjectKey == "" || !validOwnershipRef(object.OwnershipRef) || strings.TrimSpace(object.ContentType) == "" {
		return FileObject{}, ErrInvalidArgument
	}
	object.CreatedAt = r.now()
	_, err := r.pool.Exec(ctx, `
		INSERT INTO file_objects(object_key, owner_id, content_type, created_at)
		VALUES ($1, $2, $3, $4)`,
		object.ObjectKey, object.OwnershipRef, object.ContentType, object.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return FileObject{}, ErrExists
		}
		return FileObject{}, fmt.Errorf("create file object: %w", err)
	}
	return object, nil
}

func (r *PostgresRepository) GetFileObject(ctx context.Context, ownerID, objectKey string) (FileObject, error) {
	if objectKey == "" || !validOwnershipRef(ownerID) {
		return FileObject{}, ErrInvalidArgument
	}
	var object FileObject
	err := r.pool.QueryRow(ctx, `
		SELECT object_key, owner_id, content_type, created_at
		FROM file_objects WHERE object_key = $1 AND owner_id = $2`,
		objectKey, ownerID,
	).Scan(&object.ObjectKey, &object.OwnershipRef, &object.ContentType, &object.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return FileObject{}, ErrNotFound
	}
	if err != nil {
		return FileObject{}, fmt.Errorf("get file object: %w", err)
	}
	return object, nil
}

func (r *PostgresRepository) Close() error {
	r.pool.Close()
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
