// Package syncobj 是 collab 服务的领域核（核重所在）。
// 包名叫 syncobj 而非 sync——sync 是 Go 标准库包名，同名会与 import "sync" 冲突。
// 核承载全部同步业务——推送（带版本 CAS 的乐观并发写入）、拉取、列出、数据隔离、JWT 本地验签——
// 不感知 MCP、不感知 pgx、不签发身份只本地验签。核只依赖两个下层抽象：Repository、TokenVerifier。
package syncobj

import "time"

// InitialVersion 是新建 Sync_Object 的初始版本号。端新建时携带 base_version=0。
const InitialVersion int64 = 0

// PushInput 是推送入参：目标对象 + 基准版本 + 新数据。不含归属 user_id——身份只来自 JWT。
type PushInput struct {
	SyncObjectID string
	BaseVersion  int64  // 本次变更所基于的版本；新建语义用 0
	Data         []byte // 整对象数据（MVP 不做字段级 diff）
}

// PushResult 是推送结果：写入后的最新 version。
type PushResult struct {
	SyncObjectID string
	Version      int64
	Created      bool // true=新建，false=更新既有对象
}

// PullInput 是拉取入参：目标对象 + 端已知版本（可选）。
type PullInput struct {
	SyncObjectID string
	KnownVersion *int64 // nil 表示无条件拉取
}

// PullResult 是拉取结果：最新数据 + 当前 version + 端是否已最新。
type PullResult struct {
	SyncObjectID string
	Data         []byte
	Version      int64
	UpToDate     bool // 服务端 version <= KnownVersion 时为 true
}

type ListResult struct {
	Items []SyncObjectSummary
}

// SyncObjectSummary 是列表项（不带数据体）。
type SyncObjectSummary struct {
	SyncObjectID string
	Version      int64
}

// SyncObjectRecord 是持久化视图（核与 Repository 之间的数据契约）。
type SyncObjectRecord struct {
	SyncObjectID string
	OwnerUserID  string
	Data         []byte
	Version      int64
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Claims 是从 JWT 取出的请求者身份。collab 只读不造。
type Claims struct {
	UserID string
}

// CASOutcome 是版本 CAS 的裁决结果。
type CASOutcome int

const (
	CASApplied       CASOutcome = iota // 命中：version +1
	CASConflict                        // base_version 不匹配：版本冲突
	CASNotAccessible                   // 对象不存在或归属不符：无权限/不存在
)

// CASResult 是 Repository.CompareAndSwap 的返回。
type CASResult struct {
	Outcome    CASOutcome
	NewVersion int64 // Applied 时为 +1 后的新版本；Conflict 时为服务端当前 version（回传给端）
}
