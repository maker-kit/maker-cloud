package work

import (
	"context"
	"time"
)

// Repository 是持久化抽象（依赖倒置核心）。核 import 的是接口，不 import pgx。
type Repository interface {
	// Create 落库一件 Work（含 work_id、发布者 user_id、元信息、产物引用）。
	Create(ctx context.Context, w WorkRecord) error
	// CreateIdempotent 原子创建新版 Studio Work；相同请求返回既有 work_id，不同请求返回冲突。
	CreateIdempotent(ctx context.Context, w WorkRecord) (string, error)
	// List 按过滤与分页返回摘要；分页参数已由核校验合法。
	List(ctx context.Context, q ListQuery) ([]WorkSummary, error)
	// FindByID 返回一件 Work 全量；不存在返回 ErrWorkNotFound。
	FindByID(ctx context.Context, workID string) (WorkRecord, error)
	// Update 完整替换可编辑字段；归属判定已由核完成。
	Update(ctx context.Context, w WorkRecord) error
	// Delete 只按 work_id 删（归属判定在核完成后才调用，Repository 不承载归属逻辑）；不存在返回 ErrWorkNotFound。
	Delete(ctx context.Context, workID string) error
}

// AssetInspector 在严格 Studio 写入前证明对象字节可读且与声明元数据一致。
type AssetInspector interface {
	Inspect(ctx context.Context, artifact ArtifactRef) error
}

// ArtifactTicketIssuer exchanges one server-selected stable object key for a
// short-lived read-only ticket over the trusted Community -> IoT service path.
type ArtifactTicketIssuer interface {
	IssueDownload(ctx context.Context, objectKey string) (DownloadTicket, error)
}

// TokenVerifier 是验签替换点——只验签、无签发（与 user 的 TokenSigner 的本质差异）。
type TokenVerifier interface {
	// Verify 用注入的 Ed25519 公钥按身份契约本地验证签名与有效期，通过返回 Claims；
	// 失败/过期/格式非法返回 ErrInvalidToken。全程不回调 user。
	Verify(token string) (Claims, error)
}

// Clock 抽出来使 created_at 与「JWT 过期」在 PBT 里可控、可快进。
type Clock interface {
	Now() time.Time
}

// IDGenerator 抽出来使 work_id 签发可注入（测试用确定序列验唯一性），生产用 UUID v4。
type IDGenerator interface {
	NewID() string
}
