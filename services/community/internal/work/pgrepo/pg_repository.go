// Package pgrepo 是 work.Repository 的 pgx 实现。pgx 只在这一个包里出现。
// artifacts 以 JSONB 列内聚存储；work_id 唯一性靠 PRIMARY KEY 约束兜底。
package pgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type PgWorkRepository struct {
	pool *pgxpool.Pool
}

func NewPgWorkRepository(pool *pgxpool.Pool) *PgWorkRepository {
	return &PgWorkRepository{pool: pool}
}

var _ work.Repository = (*PgWorkRepository)(nil)

func (r *PgWorkRepository) Create(ctx context.Context, w work.WorkRecord) error {
	artifacts, err := json.Marshal(w.Artifacts)
	if err != nil {
		return err
	}
	const q = `
		INSERT INTO works (
			work_id, publisher_user_id, title, description, artifacts,
			client_publish_id, request_hash, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	_, err = r.pool.Exec(ctx, q, w.WorkID, w.PublisherUserID, w.Title, w.Description, artifacts,
		w.ClientPublishID, w.RequestHash, w.CreatedAt, w.UpdatedAt)
	return err
}

func (r *PgWorkRepository) CreateIdempotent(ctx context.Context, w work.WorkRecord) (string, error) {
	artifacts, err := json.Marshal(w.Artifacts)
	if err != nil {
		return "", err
	}
	const insert = `
		INSERT INTO works (
			work_id, publisher_user_id, title, description, artifacts,
			client_publish_id, request_hash, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (publisher_user_id, client_publish_id)
			WHERE client_publish_id IS NOT NULL
		DO NOTHING`
	tag, err := r.pool.Exec(ctx, insert, w.WorkID, w.PublisherUserID, w.Title, w.Description, artifacts,
		w.ClientPublishID, w.RequestHash, w.CreatedAt, w.UpdatedAt)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 1 {
		return w.WorkID, nil
	}
	const existing = `
		SELECT work_id, request_hash
		FROM works
		WHERE publisher_user_id = $1 AND client_publish_id = $2`
	var workID, requestHash string
	if err := r.pool.QueryRow(ctx, existing, w.PublisherUserID, w.ClientPublishID).Scan(&workID, &requestHash); err != nil {
		return "", fmt.Errorf("find idempotent publish: %w", err)
	}
	if w.RequestHash == nil || requestHash != *w.RequestHash {
		return "", work.ErrPublishConflict
	}
	return workID, nil
}

func (r *PgWorkRepository) List(ctx context.Context, q work.ListQuery) ([]work.WorkSummary, error) {
	// 按发布者过滤（可选）+ 按发布时间降序稳定排序 + limit/offset 分页。
	const sql = `
		SELECT work_id, title, publisher_user_id, artifacts, created_at, updated_at
		FROM works
		WHERE ($1::text IS NULL OR publisher_user_id = $1)
		ORDER BY created_at DESC, work_id DESC
		LIMIT $2 OFFSET $3`
	rows, err := r.pool.Query(ctx, sql, q.PublisherUserID, q.Limit, q.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []work.WorkSummary
	for rows.Next() {
		var s work.WorkSummary
		var artifacts []byte
		if err := rows.Scan(&s.WorkID, &s.Title, &s.PublisherUserID, &artifacts, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		var refs []work.ArtifactRef
		if err := json.Unmarshal(artifacts, &refs); err != nil {
			return nil, err
		}
		s.Thumbnail = thumbnail(refs)
		items = append(items, s)
	}
	return items, rows.Err()
}

func thumbnail(artifacts []work.ArtifactRef) *work.ArtifactRef {
	for _, artifact := range artifacts {
		if artifact.Kind == "thumbnail" {
			copy := artifact
			return &copy
		}
	}
	return nil
}

func (r *PgWorkRepository) FindByID(ctx context.Context, workID string) (work.WorkRecord, error) {
	const q = `
		SELECT work_id, publisher_user_id, title, description, artifacts, created_at, updated_at
		FROM works WHERE work_id = $1`
	var rec work.WorkRecord
	var artifacts []byte
	err := r.pool.QueryRow(ctx, q, workID).Scan(
		&rec.WorkID, &rec.PublisherUserID, &rec.Title, &rec.Description, &artifacts, &rec.CreatedAt, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return work.WorkRecord{}, work.ErrWorkNotFound
		}
		return work.WorkRecord{}, err
	}
	if err := json.Unmarshal(artifacts, &rec.Artifacts); err != nil {
		return work.WorkRecord{}, err
	}
	return rec, nil
}

func (r *PgWorkRepository) Update(ctx context.Context, w work.WorkRecord) error {
	artifacts, err := json.Marshal(w.Artifacts)
	if err != nil {
		return err
	}
	const q = `
		UPDATE works
		SET title = $2, description = $3, artifacts = $4, updated_at = $5
		WHERE work_id = $1`
	tag, err := r.pool.Exec(ctx, q, w.WorkID, w.Title, w.Description, artifacts, w.UpdatedAt)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return work.ErrWorkNotFound
	}
	return nil
}

func (r *PgWorkRepository) Delete(ctx context.Context, workID string) error {
	const q = `DELETE FROM works WHERE work_id = $1`
	tag, err := r.pool.Exec(ctx, q, workID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return work.ErrWorkNotFound
	}
	return nil
}
