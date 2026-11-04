package account

import "errors"

// 核的错误集（稳定、可被下游/测试断言）。错误在核里分类，门面只做翻译、不新增业务错误。
var (
	// ErrFieldMissing：注册缺 name/password（空或全空白）。对外「账号名或密码不能为空」。
	ErrFieldMissing = errors.New("account: 账号名或密码不能为空")

	// ErrNameTaken：注册撞已存在账号名。对外「账号名已存在」——注册阶段账号名可用性本就需告知。
	ErrNameTaken = errors.New("account: 账号名已存在")

	// ErrInvalidCredentials：登录账号不存在「或」密码错——两路合一，不暴露账号名是否存在这条爆破侧信道（Req 3.5）。
	ErrInvalidCredentials = errors.New("account: 账号名或密码错误")

	// ErrInvalidToken：JWT 验签失败/过期/格式非法。对外「登录状态无效，请重新登录」，不区分签名坏与已过期。
	ErrInvalidToken = errors.New("account: 登录状态无效，请重新登录")

	// ErrNotFound：Repository 内部用——按名/按 ID 查不到。核把登录路径的 ErrNotFound 收敛为 ErrInvalidCredentials。
	ErrNotFound = errors.New("account: 账号不存在")

	// ErrInvalidPagination：公开用户目录只接受非负 offset 与受限 page size。
	ErrInvalidPagination = errors.New("account: 分页参数无效")
)
