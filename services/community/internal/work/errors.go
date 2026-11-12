package work

import "errors"

// 核的错误集（稳定、可被下游/测试断言）。错误在核里分类，门面只做翻译、不新增业务错误。
var (
	// ErrInvalidToken：JWT 验签失败/过期/格式非法。对外「登录状态无效，请重新登录」。
	ErrInvalidToken = errors.New("work: 登录状态无效，请重新登录")

	// ErrFieldMissing：发布缺标题或缺产物引用。对外「标题与产物引用不能为空」。
	ErrFieldMissing = errors.New("work: 标题与产物引用不能为空")

	// ErrInvalidStudioPublish：带 client_publish_id 的新版 Studio 请求不满足严格产物契约。
	ErrInvalidStudioPublish = errors.New("work: Studio 发布参数或产物元数据非法")

	// ErrPublishConflict：同一发布者的 client_publish_id 已用于不同规范化请求。
	ErrPublishConflict = errors.New("work: client_publish_id 已用于不同发布请求")

	// ErrAssetUnavailable：稳定引用无法读取，或对象 MIME/size/SHA 与声明不一致。
	ErrAssetUnavailable = errors.New("work: 产物不可用或元数据不一致")

	// ErrForbidden：更新/删除时操作者 user_id ≠ 发布者 user_id。
	ErrForbidden = errors.New("work: 无权修改该作品")

	// ErrWorkNotFound：详情/删除的 work_id 不存在。对外「作品不存在」。
	ErrWorkNotFound = errors.New("work: 作品不存在")

	// ErrInvalidPagination：列表分页参数越界。对外「分页参数非法」。
	ErrInvalidPagination = errors.New("work: 分页参数非法")

	// ErrInvalidMetadata：分类、用途过滤或来源署名不符合公共契约。
	ErrInvalidMetadata = errors.New("work: 分类、用途或来源署名非法")
)
