package account

import (
	"context"
	"time"
)

// Repository 是持久化抽象（依赖倒置核心，Req 6.1）。核 import 的是这个接口，不 import pgx。
// pgx 只出现在 pgrepo 的 PG 实现包里。内存实现供 PBT 用。
type Repository interface {
	// Create 落库一条账号。账号名唯一冲突时返回 ErrNameTaken（Req 2.4，由 DB UNIQUE 约束兜底并发）。
	Create(ctx context.Context, a AccountRecord) error
	// FindByName 按账号名查；不存在返回 ErrNotFound。
	FindByName(ctx context.Context, name string) (AccountRecord, error)
	// FindByID 按 user_id 查；不存在返回 ErrNotFound。
	FindByID(ctx context.Context, userID string) (AccountRecord, error)
	// ListPublicProfiles 只读取公开列，绝不把 password_hash 装入结果。
	ListPublicProfiles(ctx context.Context, offset, limit int) ([]Profile, error)
	// UpdateProfile 按 user_id 应用补丁并返回更新后的记录；不存在返回 ErrNotFound。
	UpdateProfile(ctx context.Context, userID string, patch ProfilePatch) (AccountRecord, error)
}

// PasswordHasher 是密码哈希替换点（argon2id）。返回的编码串自带盐与代价参数。
type PasswordHasher interface {
	Hash(password string) (string, error)
	Verify(password, encodedHash string) (bool, error)
}

// TokenSigner 是签名替换点（EdDSA）。user 既签发又自验（含 Sign+Verify）——
// 这是 user 与下游 community/collab（只验不签）的本质差异。
type TokenSigner interface {
	Sign(claims Claims) (string, error)
	// Verify 验签 + 过期校验；失败返回 ErrInvalidToken。
	Verify(token string) (Claims, error)
	// Contract 公布算法 + 公钥 + user_id claim 名，供下游本地验签。
	Contract() Contract
}

// Clock 抽出来使「过期」在 PBT 里可控、可快进。
type Clock interface {
	Now() time.Time
}
