package syncobj

import (
	"context"
	"time"
)

// Repository 是持久化抽象（依赖倒置核心）。核 import 的是接口，不 import pgx。
// 版本 CAS 的原子性落在实现里（真库=条件 UPDATE，内存=每对象互斥），核只调接口不感知锁机制。
type Repository interface {
	// Create 创建一个新 Sync_Object（初始 version）。
	// sync_object_id 主键冲突（并发双新建同 id）返回 ErrAlreadyExists。
	Create(ctx context.Context, rec SyncObjectRecord) error

	// CompareAndSwap 是版本裁决的核心：一条带 WHERE version=base AND owner=userID 的条件 UPDATE。
	// 归属校验与版本校验并入同一原子操作，消灭「先读后写」的丢更新。
	CompareAndSwap(ctx context.Context, id, ownerUserID string, baseVersion int64, data []byte) (CASResult, error)

	// FindOwned 按归属取对象全量；对象不存在或归属不符统一返回 ErrNotAccessible（堵存在性侧信道）。
	FindOwned(ctx context.Context, id, ownerUserID string) (SyncObjectRecord, error)

	// ListByOwner 返回某 owner 名下所有对象摘要。
	ListByOwner(ctx context.Context, ownerUserID string) ([]SyncObjectSummary, error)
}

// TokenVerifier 是验签替换点——只验签、无签发（与 community 同构）。
type TokenVerifier interface {
	Verify(token string) (Claims, error)
}

// Clock 抽出来使 created_at/updated_at 与「JWT 过期」在 PBT 里可控、可快进。
type Clock interface {
	Now() time.Time
}
