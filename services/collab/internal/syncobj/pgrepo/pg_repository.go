// Package pgrepo 是 syncobj.Repository 的 pgx 实现。pgx 只出现在这个包内。
package pgrepo

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj"
)

type PgSyncRepository struct {
	pool *pgxpool.Pool
}

func NewPgSyncRepository(pool *pgxpool.Pool) *PgSyncRepository {
	return &PgSyncRepository{pool: pool}
}

var _ syncobj.Repository = (*PgSyncRepository)(nil)

func (r *PgSyncRepository) Create(ctx context.Context, rec syncobj.SyncObjectRecord) error {
	const q = `
		INSERT INTO sync_objects
			(sync_object_id, owner_user_id, data, version, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := r.pool.Exec(
		ctx,
		q,
		rec.SyncObjectID,
		rec.OwnerUserID,
		rec.Data,
		rec.Version,
		rec.CreatedAt,
		rec.UpdatedAt,
	)
	if isUniqueViolation(err) {
		return syncobj.ErrAlreadyExists
	}
	return err
}

func (r *PgSyncRepository) CompareAndSwap(
	ctx context.Context,
	id, ownerUserID string,
	baseVersion int64,
	data []byte,
) (syncobj.CASResult, error) {
	const q = `
		UPDATE sync_objects
		SET data = $4, version = version + 1, updated_at = now()
		WHERE sync_object_id = $1
		  AND owner_user_id = $2
		  AND version = $3
		RETURNING version`

	var newVersion int64
	err := r.pool.QueryRow(ctx, q, id, ownerUserID, baseVersion, data).Scan(&newVersion)
	if err == nil {
		return syncobj.CASResult{Outcome: syncobj.CASApplied, NewVersion: newVersion}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return syncobj.CASResult{}, err
	}

	current, findErr := r.FindOwned(ctx, id, ownerUserID)
	if findErr != nil {
		if errors.Is(findErr, syncobj.ErrNotAccessible) {
			return syncobj.CASResult{Outcome: syncobj.CASNotAccessible}, nil
		}
		return syncobj.CASResult{}, findErr
	}
	return syncobj.CASResult{
		Outcome:    syncobj.CASConflict,
		NewVersion: current.Version,
	}, nil
}

func (r *PgSyncRepository) FindOwned(
	ctx context.Context,
	id, ownerUserID string,
) (syncobj.SyncObjectRecord, error) {
	const q = `
		SELECT sync_object_id, owner_user_id, data, version, created_at, updated_at
		FROM sync_objects
		WHERE sync_object_id = $1 AND owner_user_id = $2`

	var rec syncobj.SyncObjectRecord
	err := r.pool.QueryRow(ctx, q, id, ownerUserID).Scan(
		&rec.SyncObjectID,
		&rec.OwnerUserID,
		&rec.Data,
		&rec.Version,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return syncobj.SyncObjectRecord{}, syncobj.ErrNotAccessible
	}
	if err != nil {
		return syncobj.SyncObjectRecord{}, err
	}
	return rec, nil
}

func (r *PgSyncRepository) ListByOwner(
	ctx context.Context,
	ownerUserID string,
) ([]syncobj.SyncObjectSummary, error) {
	const q = `
		SELECT sync_object_id, version
		FROM sync_objects
		WHERE owner_user_id = $1
		ORDER BY sync_object_id`

	rows, err := r.pool.Query(ctx, q, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]syncobj.SyncObjectSummary, 0)
	for rows.Next() {
		var item syncobj.SyncObjectSummary
		if err := rows.Scan(&item.SyncObjectID, &item.Version); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
