package syncobj

import "errors"

// 核的错误集（稳定、可被端/测试断言）。
var (
	// ErrInvalidToken：JWT 验签失败/过期/格式非法（推送、拉取、列出）。对外「登录状态无效，请重新登录」。
	ErrInvalidToken = errors.New("sync: 登录状态无效，请重新登录")

	// ErrFieldMissing：推送缺 sync_object_id / base_version / data。对外「同步对象标识、基准版本与数据不能为空」。
	ErrFieldMissing = errors.New("sync: 同步对象标识、基准版本与数据不能为空")

	// ErrVersionConflict：推送 base_version ≠ 服务端当前 version（含新建撞已存在 id）。
	// 对外「版本冲突，请拉取最新后重试」，并附回传的最新 version——这是唯一「错误带数据」的错误。
	ErrVersionConflict = errors.New("sync: 版本冲突，请拉取最新后重试")

	// ErrNotAccessible：归属不符「或」对象不存在（推送/拉取的归属语境）——两路合一，不泄露对象是否存在。
	ErrNotAccessible = errors.New("sync: 同步对象不存在或无访问权限")

	// ErrAlreadyExists：Repository 内部用——并发双新建撞主键。核把它译为版本冲突。
	ErrAlreadyExists = errors.New("sync: 同步对象已存在")
)

// VersionConflictError 携带服务端当前最新 version——端据此拉取最新再重传。
// 核在版本冲突时返回它；门面把其中的 version 一并回传给端。
type VersionConflictError struct {
	CurrentVersion int64
}

func (e *VersionConflictError) Error() string { return ErrVersionConflict.Error() }

// Unwrap 使 errors.Is(err, ErrVersionConflict) 对 VersionConflictError 成立。
func (e *VersionConflictError) Unwrap() error { return ErrVersionConflict }
