package syncobj

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// Sync 是核对外（对门面）暴露的唯一接口。三个方法入参都含 raw JWT——核内先本地验签取 user_id 再执行。
type Sync interface {
	Push(ctx context.Context, token string, in PushInput) (PushResult, error)
	Pull(ctx context.Context, token string, in PullInput) (PullResult, error)
	List(ctx context.Context, token string) (ListResult, error)
}

type core struct {
	repo     Repository
	verifier TokenVerifier
	clk      Clock
}

// NewSyncCore 是核的构造。依赖倒置的「倒」由组装点（cmd）注入实现完成。
func NewSyncCore(repo Repository, verifier TokenVerifier, clk Clock) Sync {
	return &core{repo: repo, verifier: verifier, clk: clk}
}

// Push 推送——检查顺序写死：验签取 user_id → 字段校验 → 归属校验与版本 CAS（并入同一条 SQL）。
// base_version==0 走新建（Create，主键兜底并发）；>0 走更新（CompareAndSwap，条件 UPDATE 兜底并发）。
func (c *core) Push(ctx context.Context, token string, in PushInput) (PushResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return PushResult{}, ErrInvalidToken
	}

	// 必填字段：id 非空且为合法 UUID、data 非空。base_version 恒有值（0 即新建语义，合法）。
	if in.SyncObjectID == "" || len(in.Data) == 0 {
		return PushResult{}, ErrFieldMissing
	}
	if _, err := uuid.Parse(in.SyncObjectID); err != nil {
		return PushResult{}, ErrFieldMissing
	}

	if in.BaseVersion == InitialVersion {
		return c.pushCreate(ctx, claims.UserID, in)
	}
	return c.pushUpdate(ctx, claims.UserID, in)
}

// pushCreate 新建语义：Create 插入新行；撞主键冲突（id 已存在）译为版本冲突，端应改走拉取再更新。
func (c *core) pushCreate(ctx context.Context, userID string, in PushInput) (PushResult, error) {
	now := c.clk.Now()
	rec := SyncObjectRecord{
		SyncObjectID: in.SyncObjectID,
		OwnerUserID:  userID,
		Data:         in.Data,
		Version:      InitialVersion,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	err := c.repo.Create(ctx, rec)
	if err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			// 只有属主可见该 id 的当前版本；非属主同样走统一不可访问口径。
			current, findErr := c.repo.FindOwned(ctx, in.SyncObjectID, userID)
			if findErr != nil {
				if errors.Is(findErr, ErrNotAccessible) {
					return PushResult{}, ErrNotAccessible
				}
				return PushResult{}, findErr
			}
			return PushResult{}, &VersionConflictError{CurrentVersion: current.Version}
		}
		return PushResult{}, err
	}
	return PushResult{SyncObjectID: in.SyncObjectID, Version: InitialVersion, Created: true}, nil
}

// pushUpdate 更新语义：一条条件 UPDATE 同时做归属校验 + 版本校验 + 写入 + version+1。
func (c *core) pushUpdate(ctx context.Context, userID string, in PushInput) (PushResult, error) {
	res, err := c.repo.CompareAndSwap(ctx, in.SyncObjectID, userID, in.BaseVersion, in.Data)
	if err != nil {
		return PushResult{}, err
	}
	switch res.Outcome {
	case CASApplied:
		return PushResult{SyncObjectID: in.SyncObjectID, Version: res.NewVersion, Created: false}, nil
	case CASConflict:
		// 版本冲突：回传服务端当前最新 version，数据与 version 不变。
		return PushResult{}, &VersionConflictError{CurrentVersion: res.NewVersion}
	default: // CASNotAccessible
		// 归属不符或对象不存在——统一口径，不泄露存在性。
		return PushResult{}, ErrNotAccessible
	}
}

// Pull 拉取：验签 → 按归属取对象（数据隔离一次完成）→ 返回数据与 version、判定端是否最新。
func (c *core) Pull(ctx context.Context, token string, in PullInput) (PullResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return PullResult{}, ErrInvalidToken
	}
	rec, err := c.repo.FindOwned(ctx, in.SyncObjectID, claims.UserID)
	if err != nil {
		return PullResult{}, err // ErrNotAccessible（不存在/无权限归一）
	}
	upToDate := in.KnownVersion != nil && *in.KnownVersion >= rec.Version
	return PullResult{
		SyncObjectID: rec.SyncObjectID,
		Data:         rec.Data,
		Version:      rec.Version,
		UpToDate:     upToDate,
	}, nil
}

// List 列出：验签 → 只查 owner=请求者 的对象（数据隔离落在 WHERE）。核内无不带 owner 过滤的列表路径。
func (c *core) List(ctx context.Context, token string) (ListResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return ListResult{}, ErrInvalidToken
	}
	items, err := c.repo.ListByOwner(ctx, claims.UserID)
	if err != nil {
		return ListResult{}, err
	}
	return ListResult{Items: items}, nil
}
