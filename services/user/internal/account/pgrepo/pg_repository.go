// Package pgrepo 是 account.Repository 的 pgx 实现。pgx 只在这一个包里出现——
// 核与门面都看不到 pgx。账号名唯一性靠 user_db 的 UNIQUE 约束兜底，冲突译为 account.ErrNameTaken。
package pgrepo

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/xt-line/maker-kit/maker-cloud/services/user/internal/account"
)

// PgAccountRepository 用 pgxpool 访问 user_db。
type PgAccountRepository struct {
	pool *pgxpool.Pool
}

func NewPgAccountRepository(pool *pgxpool.Pool) *PgAccountRepository {
	return &PgAccountRepository{pool: pool}
}

var _ account.Repository = (*PgAccountRepository)(nil)

func (r *PgAccountRepository) Create(ctx context.Context, a account.AccountRecord) error {
	const q = `
		INSERT INTO accounts (user_id, name, password_hash, display_name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := r.pool.Exec(ctx, q, a.UserID, a.Name, a.PasswordHash, a.DisplayName, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		// 唯一约束冲突（name UNIQUE）→ 账号名已存在。
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return account.ErrNameTaken
		}
		return err
	}
	return nil
}

func (r *PgAccountRepository) FindByName(ctx context.Context, name string) (account.AccountRecord, error) {
	const q = `
		SELECT user_id, name, password_hash, display_name, created_at, updated_at
		FROM accounts WHERE name = $1`
	return scanOne(r.pool.QueryRow(ctx, q, name))
}

func (r *PgAccountRepository) FindByID(ctx context.Context, userID string) (account.AccountRecord, error) {
	const q = `
		SELECT user_id, name, password_hash, display_name, created_at, updated_at
		FROM accounts WHERE user_id = $1`
	return scanOne(r.pool.QueryRow(ctx, q, userID))
}

func (r *PgAccountRepository) ListPublicProfiles(ctx context.Context, offset, limit int) ([]account.Profile, error) {
	const q = `
		SELECT user_id, name, display_name
		FROM accounts
		ORDER BY created_at, user_id
		OFFSET $1 LIMIT $2`
	rows, err := r.pool.Query(ctx, q, offset, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []account.Profile{}
	for rows.Next() {
		var profile account.Profile
		if err := rows.Scan(&profile.UserID, &profile.Name, &profile.DisplayName); err != nil {
			return nil, err
		}
		out = append(out, profile)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *PgAccountRepository) UpdateProfile(ctx context.Context, userID string, patch account.ProfilePatch) (account.AccountRecord, error) {
	// 只有提供的字段才改（COALESCE 到现值）。updated_at 一并刷新。
	const q = `
		UPDATE accounts
		SET display_name = COALESCE($2, display_name),
		    updated_at = now()
		WHERE user_id = $1
		RETURNING user_id, name, password_hash, display_name, created_at, updated_at`
	return scanOne(r.pool.QueryRow(ctx, q, userID, patch.DisplayName))
}

// scanOne 把单行扫进 AccountRecord；无行译为 account.ErrNotFound。
func scanOne(row pgx.Row) (account.AccountRecord, error) {
	var a account.AccountRecord
	err := row.Scan(&a.UserID, &a.Name, &a.PasswordHash, &a.DisplayName, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return account.AccountRecord{}, account.ErrNotFound
		}
		return account.AccountRecord{}, err
	}
	return a, nil
}
