package work

import (
	"context"
	"strings"
)

// Work 是核对外（对门面）暴露的唯一接口。门面只认这一个接口。
type Work interface {
	// Publish 入参含 raw JWT。核内先本地验签取发布者 user_id，再校验字段、签发 work_id、落库。
	Publish(ctx context.Context, token string, in PublishInput) (PublishResult, error)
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
}

// NewWorkCore 是核的构造。依赖倒置的「倒」由组装点（cmd）注入实现完成。
func NewWorkCore(repo Repository, verifier TokenVerifier, clk Clock, idgen IDGenerator) Work {
	return &core{repo: repo, verifier: verifier, clk: clk, idgen: idgen}
}

// Publish 发布：验签取 user_id → 字段校验 → 签发 work_id → 落库。验签前置、失败不触达持久化。
func (c *core) Publish(ctx context.Context, token string, in PublishInput) (PublishResult, error) {
	claims, err := c.verifier.Verify(token)
	if err != nil {
		return PublishResult{}, ErrInvalidToken
	}

	// 必填字段：title 非空白、artifacts 非空。校验在持久化之前。
	if strings.TrimSpace(in.Title) == "" || len(in.Artifacts) == 0 {
		return PublishResult{}, ErrFieldMissing
	}

	rec := WorkRecord{
		WorkID:          c.idgen.NewID(), // work_id 核本地签发
		Title:           in.Title,
		Description:     in.Description,
		Artifacts:       in.Artifacts,
		PublisherUserID: claims.UserID, // 发布者取自 JWT，写定不可变
		CreatedAt:       c.clk.Now(),
	}
	if err := c.repo.Create(ctx, rec); err != nil {
		return PublishResult{}, err
	}
	return PublishResult{WorkID: rec.WorkID}, nil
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
