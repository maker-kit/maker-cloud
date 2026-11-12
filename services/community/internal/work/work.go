package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// Work 是核对外（对门面）暴露的唯一接口。门面只认这一个接口。
type Work interface {
	// Publish 入参含 raw JWT。核内先本地验签取发布者 user_id，再校验字段、签发 work_id、落库。
	Publish(ctx context.Context, token string, in PublishInput) (PublishResult, error)
	// Update 仅允许发布者完整替换标题、描述与 Studio 产物集合。
	Update(ctx context.Context, token, workID string, in UpdateInput) (UpdateResult, error)
	// List 不需身份，按过滤与分页返回摘要列表。
	List(ctx context.Context, q ListQuery) (ListResult, error)
	// Get 按 work_id 返回详情，不需身份。
	Get(ctx context.Context, workID string) (WorkDetail, error)
	// Delete 入参含 raw JWT 与 work_id。核内先验签取操作者 user_id，查归属，比对后删或拒。
	Delete(ctx context.Context, token string, workID string) error
}

type core struct {
	repo     Repository
	verifier TokenVerifier
	clk      Clock
	idgen    IDGenerator
	assets   AssetInspector
}

// NewWorkCore 是核的构造。依赖倒置的「倒」由组装点（cmd）注入实现完成。
func NewWorkCore(repo Repository, verifier TokenVerifier, clk Clock, idgen IDGenerator, assets AssetInspector) Work {
	return &core{repo: repo, verifier: verifier, clk: clk, idgen: idgen, assets: assets}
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
	if in.ClientPublishID != nil {
		clientID := strings.TrimSpace(*in.ClientPublishID)
		if _, err := uuid.Parse(clientID); err != nil || !validStudioArtifacts(in.Artifacts) {
			return PublishResult{}, ErrInvalidStudioPublish
		}
		if err := c.inspectAssets(ctx, in.Artifacts); err != nil {
			return PublishResult{}, err
		}
		in.ClientPublishID = &clientID
		in.Title = strings.TrimSpace(in.Title)
		hash := normalizedRequestHash(in)
		requestHash = &hash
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
	if in.Title == "" || !validStudioArtifacts(in.Artifacts) {
		return UpdateResult{}, ErrInvalidStudioPublish
	}
	if err := c.inspectAssets(ctx, in.Artifacts); err != nil {
		return UpdateResult{}, err
	}
	rec.Title = in.Title
	rec.Description = in.Description
	rec.Artifacts = in.Artifacts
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

func normalizedRequestHash(in PublishInput) string {
	artifacts := append([]ArtifactRef(nil), in.Artifacts...)
	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Kind < artifacts[j].Kind })
	payload := struct {
		Title       string        `json:"title"`
		Description string        `json:"description"`
		Artifacts   []ArtifactRef `json:"artifacts"`
	}{Title: in.Title, Description: in.Description, Artifacts: artifacts}
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// List 检索：校验分页合法 → 查库。不需身份。
func (c *core) List(ctx context.Context, q ListQuery) (ListResult, error) {
	if q.Limit <= 0 || q.Limit > ListLimitMax || q.Offset < 0 {
		return ListResult{}, ErrInvalidPagination
	}
	items, err := c.repo.List(ctx, q)
	if err != nil {
		return ListResult{}, err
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
		CreatedAt:       rec.CreatedAt,
		UpdatedAt:       rec.UpdatedAt,
	}, nil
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
