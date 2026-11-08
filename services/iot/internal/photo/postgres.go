package photo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS camera_bindings (
		camera_id TEXT PRIMARY KEY REFERENCES devices(device_id) ON DELETE CASCADE,
		main_device_id TEXT NOT NULL REFERENCES devices(device_id) ON DELETE CASCADE,
		owner_id TEXT NOT NULL,
		status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
		capabilities JSONB NOT NULL,
		profile JSONB NOT NULL,
		binding_revision TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_camera_bindings_owner_device
		ON camera_bindings(owner_id, main_device_id)`,
	`CREATE TABLE IF NOT EXISTS photo_images (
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
	)`,
	`CREATE INDEX IF NOT EXISTS idx_photo_images_owner_camera
		ON photo_images(owner_id, camera_id, captured_at DESC)`,
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func OpenPostgres(ctx context.Context, dsn string) (*PostgresRepository, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("photo repository: empty PostgreSQL DSN")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("photo repository: parse PostgreSQL DSN: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("photo repository: open PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("photo repository: ping PostgreSQL: %w", err)
	}
	for _, statement := range schemaStatements {
		if _, err := pool.Exec(ctx, statement); err != nil {
			pool.Close()
			return nil, fmt.Errorf("photo repository: initialize schema: %w", err)
		}
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Close() {
	r.pool.Close()
}

func (r *PostgresRepository) UpsertCamera(ctx context.Context, value CameraBinding) (CameraBinding, error) {
	capabilities, err := json.Marshal(value.Capabilities)
	if err != nil {
		return CameraBinding{}, err
	}
	profile, err := json.Marshal(value.Profile)
	if err != nil {
		return CameraBinding{}, err
	}
	const query = `
		INSERT INTO camera_bindings (
			camera_id, main_device_id, owner_id, status, capabilities, profile,
			binding_revision, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), now())
		ON CONFLICT (camera_id) DO UPDATE SET
			main_device_id = EXCLUDED.main_device_id,
			status = EXCLUDED.status,
			capabilities = EXCLUDED.capabilities,
			profile = EXCLUDED.profile,
			binding_revision = EXCLUDED.binding_revision,
			updated_at = now()
		WHERE camera_bindings.owner_id = EXCLUDED.owner_id
		RETURNING created_at, updated_at`
	err = r.pool.QueryRow(ctx, query,
		value.CameraID, value.DeviceID, value.OwnerID, value.Status, capabilities, profile, value.BindingRevision,
	).Scan(&value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return CameraBinding{}, ErrRepositoryForbidden
	}
	if err != nil {
		if uniqueViolation(err) {
			return CameraBinding{}, ErrRepositoryConflict
		}
		return CameraBinding{}, err
	}
	value.Provision = provision(value.CameraID)
	return value, nil
}

func (r *PostgresRepository) GetCamera(ctx context.Context, owner, cameraID string) (CameraBinding, error) {
	const query = `
		SELECT camera_id, main_device_id, owner_id, status, capabilities, profile,
			binding_revision, created_at, updated_at
		FROM camera_bindings
		WHERE owner_id = $1 AND camera_id = $2`
	return scanCamera(r.pool.QueryRow(ctx, query, owner, cameraID))
}

func (r *PostgresRepository) GetCameraByID(ctx context.Context, cameraID string) (CameraBinding, error) {
	const query = `
		SELECT camera_id, main_device_id, owner_id, status, capabilities, profile,
			binding_revision, created_at, updated_at
		FROM camera_bindings
		WHERE camera_id = $1`
	return scanCamera(r.pool.QueryRow(ctx, query, cameraID))
}

func (r *PostgresRepository) ListCameras(ctx context.Context, owner, deviceID string) ([]CameraBinding, error) {
	const query = `
		SELECT camera_id, main_device_id, owner_id, status, capabilities, profile,
			binding_revision, created_at, updated_at
		FROM camera_bindings
		WHERE owner_id = $1 AND main_device_id = $2
		ORDER BY camera_id`
	rows, err := r.pool.Query(ctx, query, owner, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []CameraBinding{}
	for rows.Next() {
		camera, err := scanCamera(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, camera)
	}
	return result, rows.Err()
}

type rowScanner interface {
	Scan(...any) error
}

func scanCamera(row rowScanner) (CameraBinding, error) {
	var value CameraBinding
	var capabilities, profile []byte
	err := row.Scan(
		&value.CameraID, &value.DeviceID, &value.OwnerID, &value.Status, &capabilities, &profile,
		&value.BindingRevision, &value.CreatedAt, &value.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return CameraBinding{}, ErrRepositoryNotFound
	}
	if err != nil {
		return CameraBinding{}, err
	}
	if err := json.Unmarshal(capabilities, &value.Capabilities); err != nil {
		return CameraBinding{}, err
	}
	if err := json.Unmarshal(profile, &value.Profile); err != nil {
		return CameraBinding{}, err
	}
	value.Provision = provision(value.CameraID)
	return value, nil
}

func (r *PostgresRepository) CreatePhoto(ctx context.Context, value PhotoImage) (PhotoImage, error) {
	calibration, err := json.Marshal(value.Calibration)
	if err != nil {
		return PhotoImage{}, err
	}
	const insert = `
		INSERT INTO photo_images (
			image_id, capture_id, owner_id, camera_id, main_device_id, workspace_id,
			content_type, width_px, height_px, size_bytes, sha256, captured_at,
			clock_quality, calibration, placement_revision, simulated, status,
			request_hash, created_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
		ON CONFLICT (owner_id, capture_id) DO NOTHING`
	tag, err := r.pool.Exec(ctx, insert,
		value.ImageID, value.CaptureID, value.OwnerID, value.CameraID, value.DeviceID, value.WorkspaceID,
		value.ContentType, value.WidthPX, value.HeightPX, value.SizeBytes, value.SHA256, value.CapturedAt,
		value.ClockQuality, calibration, value.PlacementRevision, value.Simulated, value.Status,
		value.RequestHash, value.CreatedAt,
	)
	if err != nil {
		if uniqueViolation(err) {
			return PhotoImage{}, ErrRepositoryConflict
		}
		return PhotoImage{}, err
	}
	if tag.RowsAffected() == 1 {
		return value, nil
	}
	existing, err := r.GetPhoto(ctx, value.OwnerID, value.CaptureID)
	if err != nil {
		return PhotoImage{}, err
	}
	if existing.RequestHash != value.RequestHash {
		return PhotoImage{}, ErrRepositoryConflict
	}
	return existing, nil
}

func (r *PostgresRepository) GetPhoto(ctx context.Context, owner, captureID string) (PhotoImage, error) {
	const query = `
		SELECT image_id, capture_id, owner_id, camera_id, main_device_id, workspace_id,
			content_type, width_px, height_px, size_bytes, sha256, captured_at,
			clock_quality, calibration, placement_revision, simulated, status,
			request_hash, created_at
		FROM photo_images
		WHERE owner_id = $1 AND capture_id = $2`
	var value PhotoImage
	var calibration []byte
	err := r.pool.QueryRow(ctx, query, owner, captureID).Scan(
		&value.ImageID, &value.CaptureID, &value.OwnerID, &value.CameraID, &value.DeviceID, &value.WorkspaceID,
		&value.ContentType, &value.WidthPX, &value.HeightPX, &value.SizeBytes, &value.SHA256, &value.CapturedAt,
		&value.ClockQuality, &calibration, &value.PlacementRevision, &value.Simulated, &value.Status,
		&value.RequestHash, &value.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return PhotoImage{}, ErrRepositoryNotFound
	}
	if err != nil {
		return PhotoImage{}, err
	}
	if err := json.Unmarshal(calibration, &value.Calibration); err != nil {
		return PhotoImage{}, err
	}
	return value, nil
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
