package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// Work 是核对外（对门面）暴露的唯一接口。门面只认这一个接口。
type Work interface {
	// Publish 入参含 raw JWT。核内先本地验签取发布者 user_id，再校验字段、签发 work_id、落库。
	Publish(ctx context.Context, token string, in PublishInput) (PublishResult, error)
	// Update 仅允许发布者完整替换标题、描述、结构化元数据与产物集合。
	Update(ctx context.Context, token, workID string, in UpdateInput) (UpdateResult, error)
	// List 公开过滤不需身份；mine 查询在核内验 JWT sub 后返回摘要列表。
	List(ctx context.Context, q ListQuery) (ListResult, error)
	// Get 按 work_id 返回详情，不需身份。
	Get(ctx context.Context, workID string) (WorkDetail, error)
	// DownloadArtifact 只为当前公共 Work 已登记的精确产物签发短期只读票据。
	DownloadArtifact(ctx context.Context, in ArtifactDownloadInput) (ArtifactDownloadResult, error)
	// Delete 入参含 raw JWT 与 work_id。核内先验签取操作者 user_id，查归属，比对后删或拒。
	Delete(ctx context.Context, token string, workID string) error
}

type core struct {
	repo     Repository
	verifier TokenVerifier
	clk      Clock
	idgen    IDGenerator
	assets   AssetInspector
	tickets  ArtifactTicketIssuer
}

type CoreOption func(*core)

func WithArtifactTicketIssuer(issuer ArtifactTicketIssuer) CoreOption {
	return func(c *core) { c.tickets = issuer }
}

// NewWorkCore 是核的构造。依赖倒置的「倒」由组装点（cmd）注入实现完成。
func NewWorkCore(repo Repository, verifier TokenVerifier, clk Clock, idgen IDGenerator, assets AssetInspector, options ...CoreOption) Work {
	c := &core{repo: repo, verifier: verifier, clk: clk, idgen: idgen, assets: assets}
	for _, option := range options {
		if option != nil {
			option(c)
		}
	}
	return c
}

// Publish 发布：验签取 user_id → 字段校验 → 签发 work_id → 落库。验签前置、失败不触达持久化。
func (c *core) Publish(ctx context.Context, token string, in PublishInput) (PublishResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return PublishResult{}, ErrInvalidToken
	}

	// 旧调用只维持原有最小校验；严格 Studio 契约由 client_publish_id 显式选择。
	if strings.TrimSpace(in.Title) == "" || len(in.Artifacts) == 0 {
		return PublishResult{}, ErrFieldMissing
	}

	var requestHash *string
	var support Support
	if in.ClientPublishID != nil {
		clientID := strings.TrimSpace(*in.ClientPublishID)
		if _, err := uuid.Parse(clientID); err != nil {
			return PublishResult{}, ErrInvalidStudioPublish
		}
		support, err = strictSupport(in.Artifacts, in.Category, in.Attribution)
		if err != nil {
			return PublishResult{}, err
		}
		if err := c.inspectAssets(ctx, in.Artifacts); err != nil {
			return PublishResult{}, err
		}
		in.ClientPublishID = &clientID
		in.Title = strings.TrimSpace(in.Title)
		hash := normalizedRequestHash(in)
		requestHash = &hash
	} else {
		// Legacy callers remain readable but cannot assert unverified classification or authorship metadata.
		in.Category = nil
		in.Attribution = nil
	}

	createdAt := c.clk.Now()
	rec := WorkRecord{
		WorkID:          c.idgen.NewID(), // work_id 核本地签发
		Title:           in.Title,
		Description:     in.Description,
		Artifacts:       in.Artifacts,
		PublisherUserID: claims.UserID, // 发布者取自 JWT，写定不可变
		ClientPublishID: in.ClientPublishID,
		RequestHash:     requestHash,
		Category:        categoryValue(in.Category),
		Support:         support,
		Attribution:     cloneAttribution(in.Attribution),
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if rec.ClientPublishID != nil {
		workID, err := c.repo.CreateIdempotent(ctx, rec)
		if err != nil {
			return PublishResult{}, err
		}
		return PublishResult{WorkID: workID}, nil
	}
	if err := c.repo.Create(ctx, rec); err != nil {
		return PublishResult{}, err
	}
	return PublishResult{WorkID: rec.WorkID}, nil
}

// Update 验签、归属和产物字节校验全部在写库前完成，任何失败都保留原 Work。
func (c *core) Update(ctx context.Context, token, workID string, in UpdateInput) (UpdateResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return UpdateResult{}, ErrInvalidToken
	}
	rec, err := c.repo.FindByID(ctx, workID)
	if err != nil {
		return UpdateResult{}, err
	}
	if rec.PublisherUserID != claims.UserID {
		return UpdateResult{}, ErrForbidden
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return UpdateResult{}, ErrInvalidStudioPublish
	}
	category := rec.Category
	if in.Category != nil {
		category = *in.Category
	}
	attribution := rec.Attribution
	if in.Attribution != nil {
		attribution = cloneAttribution(in.Attribution)
	}
	support, err := strictSupport(in.Artifacts, categoryPointer(category), attribution)
	if err != nil {
		return UpdateResult{}, err
	}
	if err := c.inspectAssets(ctx, in.Artifacts); err != nil {
		return UpdateResult{}, err
	}
	rec.Title = in.Title
	rec.Description = in.Description
	rec.Artifacts = in.Artifacts
	rec.Category = category
	rec.Support = support
	rec.Attribution = attribution
	rec.UpdatedAt = c.clk.Now()
	if err := c.repo.Update(ctx, rec); err != nil {
		return UpdateResult{}, err
	}
	return UpdateResult{WorkID: rec.WorkID, UpdatedAt: rec.UpdatedAt}, nil
}

func (c *core) inspectAssets(ctx context.Context, artifacts []ArtifactRef) error {
	if c.assets == nil {
		return ErrAssetUnavailable
	}
	for _, artifact := range artifacts {
		if err := c.assets.Inspect(ctx, artifact); err != nil {
			return ErrAssetUnavailable
		}
	}
	return nil
}

var (
	studioObjectRef = regexp.MustCompile(`^cavo-object:owners/[0-9a-f]{64}/[0-9a-f]{32}$`)
	studioDigest    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validStudioArtifacts(artifacts []ArtifactRef) bool {
	if len(artifacts) != 2 {
		return false
	}
	seen := map[string]bool{}
	for _, artifact := range artifacts {
		if seen[artifact.Kind] || !studioObjectRef.MatchString(artifact.URL) ||
			!studioDigest.MatchString(artifact.SHA256) || artifact.SizeBytes == nil || *artifact.SizeBytes <= 0 {
			return false
		}
		seen[artifact.Kind] = true
		switch artifact.Kind {
		case "project":
			if artifact.MimeType != "application/zip" || artifact.FormatVersion == nil || *artifact.FormatVersion <= 0 {
				return false
			}
		case "thumbnail":
			if artifact.MimeType != "image/png" || artifact.FormatVersion != nil {
				return false
			}
		default:
			return false
		}
	}
	return seen["project"] && seen["thumbnail"]
}

func validInspirationArtifacts(artifacts []ArtifactRef) bool {
	if len(artifacts) != 1 {
		return false
	}
	artifact := artifacts[0]
	return artifact.Kind == "thumbnail" && studioObjectRef.MatchString(artifact.URL) &&
		studioDigest.MatchString(artifact.SHA256) && artifact.SizeBytes != nil && *artifact.SizeBytes > 0 &&
		(artifact.MimeType == "image/png" || artifact.MimeType == "image/jpeg") && artifact.FormatVersion == nil
}

// A reusable 3D asset is source material, not a native editable Studio project.
// It therefore carries the original model plus a browse thumbnail and no project format version.
func validAssetArtifacts(artifacts []ArtifactRef) bool {
	if len(artifacts) != 2 {
		return false
	}
	seen := map[string]bool{}
	for _, artifact := range artifacts {
		if seen[artifact.Kind] || !studioObjectRef.MatchString(artifact.URL) ||
			!studioDigest.MatchString(artifact.SHA256) || artifact.SizeBytes == nil || *artifact.SizeBytes <= 0 ||
			artifact.FormatVersion != nil {
			return false
		}
		seen[artifact.Kind] = true
		switch artifact.Kind {
		case "model":
			if artifact.MimeType != "model/gltf-binary" && artifact.MimeType != "model/gltf+json" {
				return false
			}
		case "thumbnail":
			if artifact.MimeType != "image/png" && artifact.MimeType != "image/jpeg" {
				return false
			}
		default:
			return false
		}
	}
	return seen["model"] && seen["thumbnail"]
}

func strictSupport(artifacts []ArtifactRef, category *Category, attribution *SourceAttribution) (Support, error) {
	if category != nil && !validWriteCategory(*category) {
		return "", ErrInvalidMetadata
	}
	if attribution != nil && !validAttribution(*attribution) {
		return "", ErrInvalidMetadata
	}
	if validStudioArtifacts(artifacts) {
		return SupportEditable, nil
	}
	if validAssetArtifacts(artifacts) {
		if category == nil || attribution == nil {
			return "", ErrInvalidMetadata
		}
		return SupportAsset, nil
	}
	if !validInspirationArtifacts(artifacts) {
		return "", ErrInvalidStudioPublish
	}
	if category == nil || attribution == nil {
		return "", ErrInvalidMetadata
	}
	return SupportInspiration, nil
}

func validWriteCategory(category Category) bool {
	switch category {
	case CategoryNameplate, CategoryPattern, CategoryGlass, CategoryFurniture,
		CategoryToy, CategoryFigurine, CategoryDecor:
		return true
	default:
		return false
	}
}

func validCategoryFilter(category Category) bool {
	return validWriteCategory(category) || category == CategoryUncategorized
}

func validSupportFilter(support Support) bool {
	switch support {
	case SupportEditable, SupportInspiration, SupportAsset, SupportUnknown:
		return true
	default:
		return false
	}
}

func validAttribution(attribution SourceAttribution) bool {
	values := []string{attribution.OriginalTitle, attribution.Creator, attribution.SourceURL, attribution.LicenseID, attribution.LicenseURL}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return validHTTPSURL(attribution.SourceURL) && validHTTPSURL(attribution.LicenseURL)
}

func validHTTPSURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}

func normalizedRequestHash(in PublishInput) string {
	artifacts := append([]ArtifactRef(nil), in.Artifacts...)
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Kind < artifacts[j].Kind })
	payload := struct {
		Title       string             `json:"title"`
		Description string             `json:"description"`
		Artifacts   []ArtifactRef      `json:"artifacts"`
		Category    *Category          `json:"category,omitempty"`
		Attribution *SourceAttribution `json:"source_attribution,omitempty"`
	}{Title: in.Title, Description: in.Description, Artifacts: artifacts, Category: in.Category, Attribution: in.Attribution}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// List 检索：先解析 mine 身份与过滤条件，再由 Repository 在分页前过滤。
func (c *core) List(ctx context.Context, q ListQuery) (ListResult, error) {
	if q.Limit <= 0 || q.Limit > ListLimitMax || q.Offset < 0 {
		return ListResult{}, ErrInvalidPagination
	}
	if q.Mine {
		if q.PublisherUserID != nil || strings.TrimSpace(q.Token) == "" {
			return ListResult{}, ErrInvalidMetadata
		}
		claims, err := c.verifier.Verify(q.Token)
		if err != nil {
			return ListResult{}, ErrInvalidToken
		}
		q.PublisherUserID = &claims.UserID
	} else if q.Token != "" {
		return ListResult{}, ErrInvalidMetadata
	}
	if q.PublisherUserID != nil && strings.TrimSpace(*q.PublisherUserID) == "" {
		return ListResult{}, ErrInvalidMetadata
	}
	if q.Category != nil && !validCategoryFilter(*q.Category) {
		return ListResult{}, ErrInvalidMetadata
	}
	if q.Support != nil && !validSupportFilter(*q.Support) {
		return ListResult{}, ErrInvalidMetadata
	}
	q.Mine = false
	q.Token = ""
	items, err := c.repo.List(ctx, q)
	if err != nil {
		return ListResult{}, err
	}
	for index := range items {
		items[index].Category = publicCategory(items[index].Category)
		items[index].Support = publicSupport(items[index].Support)
	}
	return ListResult{Items: items}, nil
}

// Get 详情：按 work_id 查；不存在 ErrWorkNotFound。不需身份。
func (c *core) Get(ctx context.Context, workID string) (WorkDetail, error) {
	rec, err := c.repo.FindByID(ctx, workID)
	if err != nil {
		return WorkDetail{}, err
	}
	return WorkDetail{
		WorkID:          rec.WorkID,
		Title:           rec.Title,
		Description:     rec.Description,
		Artifacts:       rec.Artifacts,
		PublisherUserID: rec.PublisherUserID,
		Category:        publicCategory(rec.Category),
		Support:         publicSupport(rec.Support),
		Attribution:     cloneAttribution(rec.Attribution),
		CreatedAt:       rec.CreatedAt,
		UpdatedAt:       rec.UpdatedAt,
	}, nil
}

// DownloadArtifact re-reads the current Work, selects one exact registered
// artifact, validates its persisted identity, and only then asks IoT for a
// short-lived read ticket. Public callers cannot submit owner/object keys or
// receive the internal service credential; the signed URL is returned intact.
func (c *core) DownloadArtifact(ctx context.Context, in ArtifactDownloadInput) (ArtifactDownloadResult, error) {
	if strings.TrimSpace(in.WorkID) == "" ||
		(in.ArtifactKind != "project" && in.ArtifactKind != "thumbnail" && in.ArtifactKind != "model") ||
		!studioDigest.MatchString(in.ArtifactSHA256) || c.tickets == nil {
		return ArtifactDownloadResult{}, ErrAssetUnavailable
	}
	rec, err := c.repo.FindByID(ctx, in.WorkID)
	if err != nil {
		return ArtifactDownloadResult{}, err
	}
	var selected *ArtifactRef
	for index := range rec.Artifacts {
		artifact := &rec.Artifacts[index]
		if artifact.Kind != in.ArtifactKind {
			continue
		}
		if selected != nil {
			return ArtifactDownloadResult{}, ErrAssetUnavailable
		}
		selected = artifact
	}
	if selected == nil || selected.SHA256 != in.ArtifactSHA256 ||
		!validDownloadArtifact(publicSupport(rec.Support), *selected, rec.Artifacts) {
		return ArtifactDownloadResult{}, ErrAssetUnavailable
	}
	objectKey, ok := strings.CutPrefix(selected.URL, "cavo-object:")
	if !ok || objectKey == "" {
		return ArtifactDownloadResult{}, ErrAssetUnavailable
	}
	ticket, err := c.tickets.IssueDownload(ctx, objectKey)
	if err != nil || ticket.Method != "GET" || !validDownloadURL(ticket.URL) || !ticket.ExpiresAt.After(c.clk.Now()) {
		return ArtifactDownloadResult{}, ErrAssetUnavailable
	}
	return ArtifactDownloadResult{WorkID: rec.WorkID, Artifact: *selected, Ticket: ticket}, nil
}

func validDownloadArtifact(support Support, artifact ArtifactRef, artifacts []ArtifactRef) bool {
	if !studioObjectRef.MatchString(artifact.URL) || !studioDigest.MatchString(artifact.SHA256) ||
		artifact.SizeBytes == nil || *artifact.SizeBytes <= 0 {
		return false
	}
	switch artifact.Kind {
	case "model":
		return support == SupportAsset && validAssetArtifacts(artifacts)
	case "project":
		return support == SupportEditable && artifact.MimeType == "application/zip" &&
			artifact.FormatVersion != nil && *artifact.FormatVersion > 0
	case "thumbnail":
		return (artifact.MimeType == "image/png" || artifact.MimeType == "image/jpeg") && artifact.FormatVersion == nil
	default:
		return false
	}
}

func validDownloadURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil
}

func publicCategory(category Category) Category {
	if category == "" {
		return CategoryUncategorized
	}
	return category
}

func publicSupport(support Support) Support {
	if support == "" {
		return SupportUnknown
	}
	return support
}

func categoryValue(category *Category) Category {
	if category == nil {
		return ""
	}
	return *category
}

func categoryPointer(category Category) *Category {
	if category == "" {
		return nil
	}
	copy := category
	return &copy
}

func cloneAttribution(attribution *SourceAttribution) *SourceAttribution {
	if attribution == nil {
		return nil
	}
	copy := *attribution
	return &copy
}

// Delete 删除——重点：归属校验前置、路径唯一。
// 验签取操作者 → 查归属 → 逐字符比对 → 相等才删、不等返回 ErrForbidden 且作品保留。
func (c *core) Delete(ctx context.Context, token string, workID string) error {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return ErrInvalidToken
	}

	rec, err := c.repo.FindByID(ctx, workID)
	if err != nil {
		return err // ErrWorkNotFound
	}

	// 归属比对：操作者必须等于发布者才可删。核内无绕过此比对的删除分支。
	if rec.PublisherUserID != claims.UserID {
		return ErrForbidden
	}
	return c.repo.Delete(ctx, workID)
}
