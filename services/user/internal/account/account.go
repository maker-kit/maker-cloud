package account

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Account 是核对外（对门面）暴露的唯一接口。门面只认这一个接口，不认具体实现。
type Account interface {
	Register(ctx context.Context, name, password string) (RegisterResult, error)
	Login(ctx context.Context, name, password string) (LoginResult, error)
	// GetProfile / UpdateProfile 入参是 raw token——核内先验签取 user_id 再执行，门面不验签。
	GetProfile(ctx context.Context, token string) (Profile, error)
	UpdateProfile(ctx context.Context, token string, patch ProfilePatch) (Profile, error)
	ListPublicUsers(ctx context.Context, offset, limit int) (PublicUserPage, error)
	VerificationContract(ctx context.Context) (Contract, error)
}

const (
	DefaultPublicUserPageSize = 50
	MaxPublicUserPageSize     = 100
)

// core 是 Account 的实现。它只持有三个下层抽象 + 一个 Clock，没有任何 MCP / pgx 类型。
type core struct {
	repo   Repository
	hasher PasswordHasher
	signer TokenSigner
	clk    Clock

	tokenTTL time.Duration // JWT 有效期（MVP 基线 1h）
	issuer   string        // iss 声明
}

// NewAccountCore 是核的构造。依赖倒置的「倒」由组装点（cmd）注入三个实现完成。
func NewAccountCore(repo Repository, hasher PasswordHasher, signer TokenSigner, clk Clock) Account {
	return &core{
		repo:     repo,
		hasher:   hasher,
		signer:   signer,
		clk:      clk,
		tokenTTL: time.Hour,
		issuer:   "maker-cloud/user",
	}
}

// ListPublicUsers returns a deterministic bounded page containing public
// account fields only. Exposure is gated in the transport assembly, while the
// domain owns pagination validation and result shape.
func (c *core) ListPublicUsers(ctx context.Context, offset, limit int) (PublicUserPage, error) {
	if offset < 0 || limit < 0 || limit > MaxPublicUserPageSize {
		return PublicUserPage{}, ErrInvalidPagination
	}
	if limit == 0 {
		limit = DefaultPublicUserPageSize
	}
	profiles, err := c.repo.ListPublicProfiles(ctx, offset, limit+1)
	if err != nil {
		return PublicUserPage{}, err
	}
	hasMore := len(profiles) > limit
	if hasMore {
		profiles = profiles[:limit]
	}
	if profiles == nil {
		profiles = []Profile{}
	}
	next := offset + len(profiles)
	return PublicUserPage{
		Users:      profiles,
		Offset:     offset,
		Limit:      limit,
		HasMore:    hasMore,
		NextOffset: next,
	}, nil
}

// Register 注册：校验非空 → 哈希密码 → 本地生成 UUID → 落库（唯一冲突译 ErrNameTaken）。
func (c *core) Register(ctx context.Context, name, password string) (RegisterResult, error) {
	// 字段校验：name/password 不能空或全空白（Req 2.5）。
	if strings.TrimSpace(name) == "" || strings.TrimSpace(password) == "" {
		return RegisterResult{}, ErrFieldMissing
	}

	// 密码加盐哈希——库被拖走时密码不可逆（Req 2.2/2.3）。
	hash, err := c.hasher.Hash(password)
	if err != nil {
		return RegisterResult{}, err
	}

	// user_id 在核本地生成——签发权在核不在库（Req 2.6/5.3）。
	userID := uuid.NewString()
	now := c.clk.Now()
	rec := AccountRecord{
		UserID:       userID,
		Name:         name,
		PasswordHash: hash,
		DisplayName:  "",
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	// 唯一性最终由 DB UNIQUE 约束兜底：并发撞车也只有一条成功，另一条译 ErrNameTaken。
	if err := c.repo.Create(ctx, rec); err != nil {
		return RegisterResult{}, err
	}
	return RegisterResult{UserID: userID}, nil
}

// Login 登录：查账号 → 验密码 → 签 JWT。失败路径一律归一到 ErrInvalidCredentials（不泄露账号是否存在）。
func (c *core) Login(ctx context.Context, name, password string) (LoginResult, error) {
	rec, err := c.repo.FindByName(ctx, name)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			// 账号不存在——不提前返回「账号不存在」，归一到凭据无效（Req 3.5，Property 9）。
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, err
	}

	ok, err := c.hasher.Verify(password, rec.PasswordHash)
	if err != nil {
		return LoginResult{}, err
	}
	if !ok {
		// 密码错——与「账号不存在」同一个错误值，对外不可区分。
		return LoginResult{}, ErrInvalidCredentials
	}

	// 构造 claims（sub=user_id, iat, exp），私钥签名。
	now := c.clk.Now()
	token, err := c.signer.Sign(Claims{
		Subject:   rec.UserID,
		Issuer:    c.issuer,
		IssuedAt:  now,
		ExpiresAt: now.Add(c.tokenTTL),
	})
	if err != nil {
		return LoginResult{}, err
	}
	return LoginResult{UserID: rec.UserID, Token: token}, nil
}

// GetProfile 带 JWT 读信息：核内先验签取 sub 作 user_id，再查库组 Profile（剔除哈希）。
func (c *core) GetProfile(ctx context.Context, token string) (Profile, error) {
	claims, err := c.signer.Verify(token)
	if err != nil {
		return Profile{}, ErrInvalidToken
	}
	rec, err := c.repo.FindByID(ctx, claims.Subject)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Profile{}, ErrInvalidToken
		}
		return Profile{}, err
	}
	return toProfile(rec), nil
}

// UpdateProfile 带 JWT 改信息：验签取 user_id → 应用补丁持久化 → 返回更新后的 Profile。
func (c *core) UpdateProfile(ctx context.Context, token string, patch ProfilePatch) (Profile, error) {
	claims, err := c.signer.Verify(token)
	if err != nil {
		return Profile{}, ErrInvalidToken
	}
	rec, err := c.repo.UpdateProfile(ctx, claims.Subject, patch)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Profile{}, ErrInvalidToken
		}
		return Profile{}, err
	}
	return toProfile(rec), nil
}

// VerificationContract 公布验签契约——下游凭此本地验签，不回调 user（Req 5.2/5.4）。
func (c *core) VerificationContract(ctx context.Context) (Contract, error) {
	return c.signer.Contract(), nil
}

// toProfile 把库记录投影成对外视图，结构上就不含 password_hash（Property 13）。
func toProfile(rec AccountRecord) Profile {
	return Profile{
		UserID:      rec.UserID,
		Name:        rec.Name,
		DisplayName: rec.DisplayName,
	}
}
