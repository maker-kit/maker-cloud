// Package work 是 community 服务的领域核（核重所在）。
// 它承载全部作品业务——发布、检索、详情、删除及归属校验、JWT 本地验签——
// 不感知 MCP、不感知 pgx、不签发身份只本地验签。核只依赖两个下层抽象：Repository、TokenVerifier。
package work

import "time"

type Category string

const (
	CategoryNameplate     Category = "nameplate"
	CategoryPattern       Category = "pattern"
	CategoryGlass         Category = "glass"
	CategoryFurniture     Category = "furniture"
	CategoryToy           Category = "toy"
	CategoryFigurine      Category = "figurine"
	CategoryDecor         Category = "decor"
	CategoryUncategorized Category = "uncategorized"
)

type Support string

const (
	SupportEditable    Support = "editable"
	SupportInspiration Support = "inspiration"
	SupportAsset       Support = "asset"
	SupportUnknown     Support = "unknown"
)

// SourceAttribution records original authorship separately from the Work publisher identity.
type SourceAttribution struct {
	OriginalTitle string `json:"original_title"`
	Creator       string `json:"creator"`
	SourceURL     string `json:"source_url"`
	LicenseID     string `json:"license_id"`
	LicenseURL    string `json:"license_url"`
}

// ArtifactRef 是产物引用：URL + 必要元信息，不含二进制本体（community 是作品社区不是对象存储）。
type ArtifactRef struct {
	URL           string `json:"url"`
	Kind          string `json:"kind"`
	MimeType      string `json:"mime_type,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	SizeBytes     *int64 `json:"size_bytes,omitempty"`
	FormatVersion *int   `json:"format_version,omitempty"`
}

// PublishInput 是发布入参：作品元信息 + 产物引用。不含发布者 user_id——身份只来自 JWT。
type PublishInput struct {
	ClientPublishID *string
	Title           string
	Description     string
	Artifacts       []ArtifactRef
	Category        *Category
	Attribution     *SourceAttribution
}

type PublishResult struct {
	WorkID string
}

// UpdateInput 是发布者对 Work 可编辑字段的完整替换；不提供 artifact 局部 patch。
type UpdateInput struct {
	Title       string
	Description string
	Artifacts   []ArtifactRef
	Category    *Category
	Attribution *SourceAttribution
}

type UpdateResult struct {
	WorkID    string
	UpdatedAt time.Time
}

// ListQuery 是列表检索入参：发布者/分类/用途过滤 + 分页。无全文搜索。
type ListQuery struct {
	PublisherUserID *string // nil 表示不按发布者过滤
	Mine            bool
	Token           string
	Category        *Category
	Support         *Support
	Limit           int
	Offset          int
}

type ListResult struct {
	Items []WorkSummary
}

// WorkSummary 是列表项摘要（详情才给全量产物元信息）。
type WorkSummary struct {
	WorkID          string
	Title           string
	Thumbnail       *ArtifactRef
	PublisherUserID string
	Category        Category
	Support         Support
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// WorkDetail 是详情：元信息 + 产物引用 + 发布者 user_id。
type WorkDetail struct {
	WorkID          string
	Title           string
	Description     string
	Artifacts       []ArtifactRef
	PublisherUserID string
	Category        Category
	Support         Support
	Attribution     *SourceAttribution
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ArtifactDownloadInput identifies one artifact already registered on a public Work.
// The caller never supplies an object key or owner identity.
type ArtifactDownloadInput struct {
	WorkID         string
	ArtifactKind   string
	ArtifactSHA256 string
}

type DownloadTicket struct {
	Method    string    `json:"method"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ArtifactDownloadResult struct {
	WorkID   string
	Artifact ArtifactRef
	Ticket   DownloadTicket
}

// WorkRecord 是持久化视图（核与 Repository 之间的数据契约）。
type WorkRecord struct {
	WorkID          string
	Title           string
	Description     string
	Artifacts       []ArtifactRef
	PublisherUserID string
	ClientPublishID *string
	RequestHash     *string
	Category        Category
	Support         Support
	Attribution     *SourceAttribution
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Claims 是从 JWT 取出的操作者身份。community 只读不造。
type Claims struct {
	UserID string // 取自身份契约约定的 sub 声明
}

// ListLimitMax 是分页每页上限，超过即判非法分页。
const ListLimitMax = 100
