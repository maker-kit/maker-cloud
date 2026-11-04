// Package account 是 user 服务的领域核（核重所在）。
// 它承载全部账号业务——注册、登录、信息读改、JWT 签发——不感知 MCP、不感知 pgx。
// 核只依赖三个下层抽象：Repository、PasswordHasher、TokenSigner。
package account

import "time"

// AccountRecord 是持久化视图（核与 Repository 之间的数据契约）。
// 它含 password_hash，是库里的完整形状；对外绝不整体暴露（Profile 才是对外视图）。
type AccountRecord struct {
	UserID       string
	Name         string
	PasswordHash string
	DisplayName  string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// RegisterResult 是注册成功的返回：只回 user_id。
type RegisterResult struct {
	UserID string
}

// LoginResult 是登录成功的返回：user_id + 签发的 JWT。
type LoginResult struct {
	UserID string
	Token  string
}

// Profile 是账号信息的对外视图。它绝不含 password / password_hash（Req 4.4）——
// 字段上就没有该列，序列化结果也不可能带出哈希。
type Profile struct {
	UserID      string
	Name        string
	DisplayName string
}

// PublicUserPage is the bounded public account directory view used by the
// dev-only local administrator. Profile structurally excludes credentials.
type PublicUserPage struct {
	Users      []Profile
	Offset     int
	Limit      int
	HasMore    bool
	NextOffset int
}

// ProfilePatch 是信息修改补丁。用指针区分「不改」(nil) 与「改为空串」(&"")。
type ProfilePatch struct {
	DisplayName *string
}

// Claims 是 JWT 的载荷。user_id 承载于 sub（事务级身份契约）。
type Claims struct {
	Subject   string // sub = user_id
	Issuer    string // iss = maker-cloud/user
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// Contract 是对外公布的验签契约：下游凭这三项即可本地验签，无需回调 user。
type Contract struct {
	Algorithm   string // "EdDSA"
	PublicKey   string // PEM 编码的 Ed25519 公钥
	UserIDClaim string // "sub"
}
