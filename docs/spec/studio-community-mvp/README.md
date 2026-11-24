# Cavo Studio 社区一期规格

状态：社区 CRUD、真实对象校验与范例导入已实现并通过候选镜像闭环；运行中 8082 服务按“不重启”约束仍为上一镜像，待正常部署切换。

## 1. 核心场景与边界

一期只打通一条社区主线：用户在原生 Qt6/QML Studio 中浏览 Cavo 云作品，查看详情，
把一份 `.cavo` 工程打开为本地可编辑工程，再把当前工程快照与缩略图发布回社区。
社区是 Studio 内的能力，不嵌 WebEngine、不跳后台管理页，也不把技术协议名放进主流程。

主线必须满足：

1. 浏览卡片显示标题、作者、缩略图和真实加载状态。
2. 详情明确作品来源、发布时间和可打开的工程产物。
3. “打开到工程”先下载、校验、原子落盘，再替换当前工作区；任一步失败都不改变当前工程。
4. “发布”取一个一致的本地工程快照，按 maker-sdk 当前共享工程契约生成带 manifest 版本的归档与缩略图，
   上传成功后才登记 Work。
5. 发布成功只表示社区作品已登记，不表示已下载到设备、已生成 CAM 或已完成加工。

本期不做点赞、收藏、评论、关注、排行榜、推荐、全文搜索、审核举报、二创关系、账号平台扩展，
也不做设备绑定。`/admin/` 固定 `demo-owner` 的设备/App/grant 管理页属于 IoT 运维边界，
不是社区入口。二期 3D 内雕、桌子装配以及 Flutter Android/iOS 应用交付不在本规格内；
本规格只保持云端与 maker-desktop application services、maker-sdk 本地工程能力的接缝可被后续客户端复用。
本期不投入 ESP32。

## 2. 已有事实与缺口

| 能力 | 当前事实 | 一期处理 |
| --- | --- | --- |
| 账号 | `services/user` 已实现注册、登录、资料与 Ed25519 JWT；`account.login` 返回 `user_id` 和 1 小时 JWT | 直接复用真实登录，JWT 只进入宿主会话与受保护 MCP 调用 |
| 社区元数据 | `services/community` 已实现 `work.publish/list/get/delete`、JWT 本地验签、Studio 产物校验、缩略图摘要与发布幂等 | 沿用现有 `work.*`，只补 owner-only `work.update`，不另建平行“社区图片 API” |
| community 部署 | demo Compose 已运行独立 community PostgreSQL 与旧版 community-service；2026-11-12 运行库有 40 条 Work、38 条真实可读 thumbnail，另有 2 条 legacy 无缩略图；旧镜像尚无 `work.update` 与分类字段 | 保持独立数据库与服务；候选新镜像必须经单服务部署授权后才可称上线，不把范例硬编码进 Studio UI |
| 对象存储 | IoT cloud 已实现 owner 作用域内的 `presign_upload` / `presign_download`；二进制直传 S3 兼容存储 | maker-desktop 的 Asset application service 复用这两个能力，community 只存稳定引用，不存二进制或预签名 URL |
| 设备底板照片 | 现有预签名能力已接受合法图片 MIME，但 `file_objects` 只有 owner/object_key/content_type/created_at，尚无设备、拍摄时间或标定关联 | 图片字节继续走同一 S3 兼容存储；设备照片元信息由 IoT 领域补最小关联，不并入 Work |
| 身份接缝 | community 认 user JWT 的 `sub`；IoT 仍认 `X-Iot-Owner-Id` opaque owner | 本机演示可显式使用 `demo-owner`；它不等于登录 user_id，界面不得假装已完成身份映射 |
| IoT 管理页 | `/admin/` 已可看 user 目录、设备、App、grant，但 `identity_linked=false` | 不从 Studio 社区调用；只作为演示环境准备工具 |

“服务健康”不等于“Studio 社区已可用”。当前后端能列出 Work，真实 thumbnail 也可经现有 asset ticket
读取，但 Studio 尚未解析 `cavo-object:` 并换取下载 ticket；后端还缺 owner-only 更新、严格发布/更新时的
对象存在性校验、可重复范例导入，以及非 demo 身份下的公开作品下载授权。

## 3. 领域与版本契约

### 3.1 Work 标识与可编辑字段

- 一次成功发布生成一个新的 `work_id`；`work_id`、发布者与 `created_at` 发布后不可变。
- 发布者可用 `work.update` 原地替换标题、描述以及完整 `project`/`thumbnail` 产物集合；更新成功写入
  `updated_at`。不提供局部 artifact patch，避免元数据与图片引用出现半套状态。
- 非发布者更新或删除均返回 `forbidden`，不存在返回 `work_not_found`。`work.delete` 让作品和图片立即
  从社区列表/详情消失；对象字节仍由共享 AssetPort 管理，不在 Work 删除中冒险删除可能复用的对象。
- 打开社区作品得到一份本地可编辑副本，不会回写原 Work；宿主来源元数据记录
  `origin_work_id` 仅用于显示来源与未来溯源，不擅自扩展 `.cavo` schema，也不赋予覆盖原作品的语义。
- 新版共享工程契约由 maker-sdk 持有和演进，工程 manifest 声明实际格式版本；community 不复制 schema，
  只记录 manifest 声明的版本。现有 `maker-kit/core-contract` 的 `.cavo` v2 仅作为旧格式兼容参考，
  不约束新版 Qt Studio 必须继续写 v2。maker-sdk 不支持的版本须拒绝打开并保持当前工程不变。

### 3.2 产物引用

新 Studio 客户端发布的 Work 必须恰有一个 `project` 和一个 `thumbnail` 产物：

```jsonc
{
  "url": "cavo-object:owners/<owner-hash>/<object-id>",
  "kind": "project",
  "mime_type": "application/zip",
  "sha256": "<64 lowercase hex>",
  "size_bytes": 184320,
  "format_version": 2
}
```

```jsonc
{
  "url": "cavo-object:owners/<owner-hash>/<object-id>",
  "kind": "thumbnail",
  "mime_type": "image/png",
  "sha256": "<64 lowercase hex>",
  "size_bytes": 42810
}
```

- `url` 是 maker-cloud 定义的稳定云对象引用，载荷是现有 object key；不得保存会过期的预签名
  HTTP URL。`cavo-object:` 是云端引用语义，不是 maker-sdk 私有工程格式；maker-sdk 只接收解析后的
  工程字节和摘要，不解析此 URI。
- `sha256` 与 `size_bytes` 由 maker-sdk 对本地工程产物字节计算，并交给宿主 application service
  上传和核对。
- `format_version` 只对 `project` 必填，值与工程 manifest 一致；示例中的 `2` 表示旧 v2 兼容产物，
  不是新版 Qt 的固定写出版本。缩略图不得伪装工程版本。
- community 仍只持久化 JSONB 引用，不代理二进制。现有 `ArtifactRef` 可增字段而无需拆新领域表。
- 严格 Studio 发布与更新在写库前必须经注入的 `AssetInspector` 逐个解析稳定引用、换取现有下载 ticket，
  流式读取对象并核对 MIME、size 与 SHA-256；对象不存在、无权读取或摘要不符时不写入 Work。
- 新 Studio 发布路径校验稳定引用、两类产物及上述元信息。旧发布者仍可按现有 URL/Kind/MimeType
  形状发布和读取，不因缺少新字段而失败；旧 Work 缺缩略图或新元数据时仍显示详情，卡片使用明确占位。
- 旧 `http(s)` artifact 保留展示兼容，但 application service 不默认下载任意第三方 project URL；
  只有批准的 maker-cloud 对象引用可自动打开。旧外部引用需明确来源提示与用户确认或部署白名单。

### 3.3 发布幂等

`work.publish` 接受可选 `client_publish_id`（宿主生成 UUID）。旧调用不传时保持现有语义：每次成功
调用创建一个新 Work，不承诺请求级幂等；新 Studio 客户端必须传入，community 在非空值的
`(publisher_user_id, client_publish_id)` 上保证唯一：

- 相同发布者、相同 `client_publish_id`、相同规范化请求重放，返回原 `work_id`。
- 同一 key 对应不同标题或产物引用时返回冲突，不覆盖旧 Work。
- 本地工程有新修改时必须生成新的 `client_publish_id`；它不是工程版本号，也不跨发布复用。
- 产物的严格 project/thumbnail/摘要校验只应用于带 `client_publish_id` 的新 Studio 发布路径；
  不传该字段的旧调用继续沿用标题非空、artifacts 非空的既有校验。

这使“服务已处理但响应丢失”可以安全重试。对象已上传但 Work 尚未登记时，宿主保存本地发布尝试，
可继续用同一稳定引用重试；当前对象存储没有删除接口，失败上传可能成为孤儿对象，UI 必须报失败，
不得宣称已经发布。孤儿清理是后续运维能力，不阻塞本期闭环。

### 3.4 设备底板照片复用对象存储

设备底板照片不是社区 thumbnail，也不进入 Work artifacts；它属于 IoT 设备/视觉定位上下文。
但字节传输可以直接复用现有对象存储能力：

- 上传前用 owner 作用域的 `presign_upload` 申请短期 PUT，`content_type` 使用真实的
  `image/jpeg` 或 `image/png`；App/设备按返回 headers 直传原始字节。
- 读取时用已关联的 object key 调 `presign_download` 申请短期 GET；不得把签名 URL 当永久地址、
  写进工程或长期缓存，也不得把 bucket 改成公开读。
- 当前上传接口在 PUT 前登记 `file_objects`，真正读取前会以 object `Stat` 检查存在。因此上传失败时
  不能把元数据登记视为“照片可用”，设备的 latest/current 指针只能在 PUT 完成并确认后推进。

现有签名与 S3 传输不需要新存储服务。最小缺口是 IoT 领域把 object key 与 owner、device、照片用途、
拍摄时间、内容类型及定位/标定有效性关联，并提供按设备读取当前照片元信息的 MCP 能力。字段名和 tool
名称以 iot-sdk 照片规格与总架构合并结果为准；maker-cloud 不在本规格里自行修改 IoT 协议。

### 3.5 分类、用途与来源署名（已接受契约，候选实现未部署）

> 本节已通过总架构 review。maker-cloud 候选实现与隔离测试不得被当作当前 8082 运行能力；
> 未经单服务部署许可不迁移或回填当前数据库，也不以标题前缀/描述文本作为生产查询协议。

Work 拟增加三个结构化字段：

```text
category = nameplate | pattern | glass | furniture | uncategorized
support  = editable | inspiration | unknown

source_attribution? {
  original_title, creator, source_url, license_id, license_url
}
```

- `category` 是题材，不代表可加工能力；客户端自行本地化显示为“铭牌装饰、图案手绘、玻璃、家具”。
  博物馆玻璃艺术照片是 `glass + inspiration`，真实玻璃内雕工程才可为 `glass + editable`。
- `support` 是服务端根据已验证产物形状写定的事实，不由标题或客户端按钮推断：严格
  `project + thumbnail` 工程为 `editable`；只有图片且有完整来源署名的内容为 `inspiration`；
  旧形状无法确认时为 `unknown`。缺 `project` 的条目不得显示“打开工程”。
- `publisher_user_id` 继续是 Work 所有权及更新/删除权限依据，唯一来源是发布 JWT 的 `sub`。
  `source_attribution.creator` 只表达原作者/馆藏来源，不参与授权，也不得把外部作者作品显示成 Cavo 原创。
- 新 Studio 发布/更新应提交 `category`；`support` 由 community 在完成 artifact 校验后派生。
  `inspiration` 新写入路径还必须提交 `source_attribution`，并对 thumbnail 走同一 `AssetInspector`；
  旧发布形状继续兼容，但默认落为 `uncategorized + unknown`。

`work.list` 拟在现有参数上追加可选过滤，不新增平行服务：

```jsonc
{
  "publisher_user_id": "<public profile filter, optional>",
  "mine": true,
  "token": "<required only when mine=true>",
  "category": "glass",
  "support": "inspiration",
  "limit": 20,
  "offset": 0
}
```

- `mine` 缺省为 `false`。`mine=true` 时必须提供 user JWT，community 验签后只用 `sub` 过滤；
  此时 `publisher_user_id` 必须省略。`demo-owner` 仍只是本机 Asset owner，永远不用于“我的发布”。
- `publisher_user_id` 保留公开作者页过滤语义；它不是“我的发布”的身份声明，也不授予写权限。
- `category`、`support`、发布者条件按 AND 组合，在数据库中先过滤，再按现有
  `created_at DESC, work_id DESC` 排序，最后应用 `offset/limit`。offset 始终相对过滤后的结果集，
  Desktop 的分类 tab 不得先取全量或逐条 `work.get` 后再过滤当前页。
- `category=uncategorized` 匹配旧行 NULL，`support=unknown` 匹配旧行 NULL。未传过滤条件保持当前
  全部作品行为。未知枚举值返回字段错误，不静默退回全量。
- `work.list` 的每个 `WorkCard` 直接返回 `category` 与 `support`；`work.get` 的 `WorkDetail`
  另返回可选 `source_attribution`。旧服务缺少这些响应字段时，新 Desktop 必须按
  `uncategorized + unknown` 降级；旧 Desktop 会忽略新字段。

数据库采用 additive nullable 列与枚举 CHECK；读取层把 NULL 映射为上述显式默认值。首次 backfill
只消费经过 review 的 seed 元数据映射，以标题、描述和 artifact SHA-256 的完整组合做唯一匹配：

- 33 条精选馆藏写入其 manifest 中的四类题材、`inspiration` 与逐资产来源署名；`ornament` seed 类别
  映射为公共枚举 `nameplate`。
- 4 条 desktop 范例按实际工程写入 `editable`：门牌/工作室铭牌为 `nameplate`，玻璃内雕为 `glass`，
  单板榫卯桌为 `furniture`。
- 匹配为 0 或多行时整项拒绝并报告，不按标题前缀猜测；其余 3 条 legacy 保持 NULL，读取为
  `uncategorized + unknown`。backfill 不删除、不重发、不改发布者与 artifact 引用。

该迁移允许旧二进制忽略新列；回滚服务不要求删除分类数据。`work.update` 是否上线仍服从独立的
community-service 单服务部署授权，本契约 review 不构成部署许可。

### 3.6 公共产物读取票据

公共客户端只经现有 Community MCP 调用 `work.artifact_download`。请求不得提交 IoT owner、object key、
`X-Iot-Owner-Id` 或 Community→IoT 内部凭据；响应也不另列 owner/object_key 字段，但必须原样返回既有
S3 短期签名 URL：该 URL 的 path 可以包含稳定 object key，客户端不得改写其 scheme、host、path 或查询串。

```jsonc
// input
{
  "work_id": "9356fe90-0e9d-4b0e-8781-bbbc9ca00bea",
  "artifact_kind": "project", // 本轮仅 project / thumbnail
  "artifact_sha256": "<work.get 返回的 64 位小写 SHA-256>"
}

// output
{
  "work_id": "9356fe90-0e9d-4b0e-8781-bbbc9ca00bea",
  "artifact": {
    "kind": "project",
    "mime_type": "application/zip",
    "sha256": "...",
    "size_bytes": 140956,
    "format_version": 4
  },
  "download": {
    "method": "GET",
    "url": "<短期签名 URL>",
    "expires_at": "2026-11-24T08:00:00Z"
  }
}
```

`format_version` 只在 project 响应中出现。`expires_at` 沿用 IoT 既有 UTC/RFC3339 票据格式。
服务端每次请求都重新读取当前 Work，按 `kind + SHA-256` 精确选择唯一登记 artifact，再校验稳定引用、
MIME、size、摘要形状及 project 版本；公共请求不接受 owner/object key，响应不新增独立稳定引用字段。
`download.url` 沿用现有 S3 直签语义，可能在路径中体现稳定 key，必须完整透传以保持签名有效。
删除后的 Work、当前已替换的 artifact、跨 Work 摘要拼接、重复 kind、非法/缺失 size 或摘要均不能进入签发链。

MCP 错误沿现有核错误集合返回：

| 情形 | 稳定错误 |
| --- | --- |
| Work 不存在、已删除或按当前可见性不可见 | `work: 作品不存在` (`ErrWorkNotFound`) |
| artifact 缺失、kind/SHA 已变化、跨 Work 替换、登记元数据非法 | `work: 产物不可用或元数据不一致` (`ErrAssetUnavailable`) |
| Community→IoT 内部签发不可用、对象不存在/无权、返回非 GET/非法 URL | `work: 产物不可用或元数据不一致` (`ErrAssetUnavailable`) |
| IoT 返回的 `expires_at` 已到期或不晚于 Community 当前时间 | `work: 产物不可用或元数据不一致` (`ErrAssetUnavailable`) |

内部签发复用 IoT `PresignDownload` 的 owner 检查、对象 Stat 与短期 GET 语义。IoT 只增加默认关闭的
`POST /internal/v1/community-artifact-downloads`：调用方必须持有部署 secret，请求体只含由 Community
服务器从登记引用解析出的 `object_key`；owner 固定取 IoT 部署配置，不能由请求覆盖。Community 是唯一
Work 可见性和 artifact 登记授权决策点，IoT 不读取 Community 数据库、不把桶设为公开读，也不改变对象
所有权。当前 demo owner 接缝只覆盖已登记在该 owner 下的候选公共产物；未来多 owner 发布仍需另行设计
正式 owner 映射，不能扩宽本内部入口为客户端任意 owner/key 转签。

## 4. Qt 宿主最小门面

QML 只绑定状态和发起意图。AccountSession、CommunityPort、AssetPort 以及 MCP/HTTP/JWT/预签名
URL 编排属于 maker-desktop 宿主的 application services，不进入 maker-sdk 的 CAD/CAM 领域库。
本规格不规定其具体 C++/Rust 网络库，也不引入 Qt WebEngine。点击操作与 AI chat 使用同一组宿主
application services、同一工程状态和同一错误语义，不另开 AI 专用后端。

```text
AccountSession.login(name, password) -> Session{user_id, expires_at}

AssetPort.prepareUpload(content_type) -> UploadTicket
AssetPort.prepareDownload(stable_object_ref) -> DownloadTicket

CommunityPort.list(offset, limit) -> WorkPage
CommunityPort.get(work_id) -> WorkDetail
CommunityPort.open(work_id, target_directory) -> OpenedProject
CommunityPort.publish(local_project, title, description) -> PublishedWork
CommunityPort.update(work_id, local_project, title, description) -> UpdatedWork
CommunityPort.delete(work_id) -> DeletedWork
```

maker-sdk 只提供本地能力：工程检查、只读快照、受支持 manifest 版本判断、归档读写、资产字节、
缩略图所需本地渲染数据以及 size/SHA-256 摘要。宿主 application service 负责把这些本地产物接到
CommunityPort/AssetPort，并负责取消、超时、重试和可见状态。

最小可见 DTO：

```text
WorkCard {
  work_id, title, publisher_user_id, publisher_label?, created_at,
  updated_at, thumbnail_ref?, thumbnail_state
}

WorkDetail {
  work_id, title, description, publisher_user_id, publisher_label?,
  created_at, updated_at, project_ref?, thumbnail_ref?
}

OpenedProject {
  local_path, origin_work_id, format_version
}

PublishedWork {
  work_id, published_at, local_snapshot_sha256
}

UpdatedWork {
  work_id, updated_at, local_snapshot_sha256
}
```

所有方法异步返回结构化结果；取消、超时、离线、凭证过期、版本不支持、校验失败和权限失败必须是
可区分错误。QML 不接收 raw JWT，不持久化预签名 URL，也不自行拼 object key。

## 5. 现有 MCP 映射与调用例子

以下 JSON 是 maker-desktop application service 的底层映射，不是让 QML 或 maker-sdk 直接调用的 API。

登录：

```json
{ "tool": "account.login", "arguments": { "name": "alice", "password": "<secret>" } }
```

浏览与详情：

```json
{ "tool": "work.list", "arguments": { "limit": 20, "offset": 0 } }
```

```json
{ "tool": "work.get", "arguments": { "work_id": "<uuid>" } }
```

`work.list` 保留 offset/limit 和 created_at/work_id 稳定倒序；列表摘要增加可选 `thumbnail` 引用，
避免每张卡都先调用 `work.get`。旧行无缩略图时字段为空。

上传对象时先申请 ticket，再按返回的 method、headers、URL 直传原始字节；URL 到期只重新申请，
不把 URL 写入 Work：

```json
{ "tool": "presign_upload", "arguments": { "content_type": "application/zip" } }
```

```jsonc
{
  "object_key": "owners/.../...",
  "method": "PUT",
  "url": "<short-lived URL>",
  "headers": { "Content-Type": "application/zip" },
  "expires_at": "<RFC3339>"
}
```

发布登记：

```jsonc
{
  "tool": "work.publish",
  "arguments": {
    "token": "<user JWT>",
    "client_publish_id": "<uuid>",
    "title": "黄铜门牌",
    "description": "双层文字和边框",
    "artifacts": [
      {
        "url": "cavo-object:owners/.../project-key",
        "kind": "project",
        "mime_type": "application/zip",
        "sha256": "<sha256>",
        "size_bytes": 184320,
        "format_version": 2
      },
      {
        "url": "cavo-object:owners/.../thumbnail-key",
        "kind": "thumbnail",
        "mime_type": "image/png",
        "sha256": "<sha256>",
        "size_bytes": 42810
      }
    ]
  }
}
```

编辑元数据或替换图片/工程时上传新对象后提交完整替换；旧引用不自动删除：

```jsonc
{
  "tool": "work.update",
  "arguments": {
    "token": "<user JWT>",
    "work_id": "<uuid>",
    "title": "黄铜门牌（新版）",
    "description": "替换封面与工程快照",
    "artifacts": ["<same complete project + thumbnail shape as work.publish>"]
  }
}
```

下载时从稳定 URI 提取 object key，申请一次新的 GET URL，再下载和校验：

```json
{ "tool": "presign_download", "arguments": { "object_key": "owners/.../project-key" } }
```

IoT MCP 的初始化、tool discovery 与调用都需要有效 owner header。当前本机 demo 明确使用
`X-Iot-Owner-Id: demo-owner`；这只证明共享演示空间可用，不证明登录用户拥有该对象。

## 6. 端到端流程与可见状态

### 6.1 浏览、详情与打开

1. `work.list` 返回卡片摘要；缩略图分别进入 `loading/ready/failed/missing`，单张失败不清空整页。
2. 点击卡片调用 `work.get`。作品不存在显示“作品已不可用”，不沿用缓存详情冒充成功。
3. 宿主 Asset application service 解析 `project` 稳定引用并取得临时 GET URL；按真实字节显示进度，
   未知长度时显示进行中。
4. 宿主把下载字节和摘要交给 maker-sdk；maker-sdk 校验 size、SHA-256、归档、工程 manifest 与支持版本。
5. 全部成功后宿主原子落盘并让 maker-sdk 加载；随后才切换工作区、清空旧选择/撤销瞬态并标记来源。

切换到新工程后，旧工程的 CAM 计划一律失效，必须基于新工程重新生成；不得沿用旧 CAM 冒充模板
已经可加工。

任何下载、校验、解包或落盘错误都删除临时文件，保留原工作区与未保存状态。模板打开后是本地副本；
后续手动编辑与 AI 编辑继续走同一 maker-sdk 工程能力，community 不参与编辑或 CAM。

### 6.2 发布

1. 若未登录或 JWT 过期，停在登录要求；不得回退为 `demo-owner` 发布者。
2. maker-sdk 固定一个只读工程快照，按其当前共享工程契约检查并写出带 manifest 版本的归档，同时
   提供同一快照的缩略图数据、资产字节和摘要。
3. 宿主 application service 对两个字节流申请 upload ticket 并 PUT；任一失败则 Work 不登记。
4. 两个 PUT 成功后，以同一 `client_publish_id` 调用 `work.publish`；超时可原样重试。
5. 得到 `work_id` 后调用 `work.get` 复核可见，再显示“已发布”。本地后续修改显示为“有未发布更改”。

### 6.3 更新与删除

1. 更新先生成并上传新的完整 project/thumbnail，再调用 `work.update`；community 完成对象读取与摘要核对后
   才在一个数据库更新中替换元数据，失败时旧 Work 保持不变。
2. 删除调用既有 `work.delete`；成功后该 `work_id` 不再出现在 list/get。共享对象不随 Work 自动物理删除，
   避免误删被其他 Work 复用的对象；孤儿对象清理由后续 owner-scoped 运维能力处理。

发布阶段状态固定为 `preparing/uploading_project/uploading_thumbnail/registering/verifying/published/failed`。
不使用伪百分比；上传有总字节时才显示百分比。失败保留本地工程和发布尝试，可重试，不自动切换工程版本。

## 7. 身份、授权与安全边界

- user JWT 是 community 发布者身份的唯一来源；community 继续本地验签 `EdDSA`、从 `sub` 取
  user_id，不在运行期回调 user。JWT、密码、预签名 URL 不写日志、工程包或社区数据库。
- 浏览 list/get 维持公开；发布仍需 JWT。作者一期允许直接显示稳定 user_id，或复用当前环境已有的
  公开资料字段；不为了显示名增加账号平台能力。展示文本不是权限依据，所有权只比较 user_id。
- 本机 demo 同时显示“社区账号”和“本机演示文件空间”状态；`demo-owner` 不得显示成已绑定账号。
- community artifact 必须引用由批准的对象存储签发的 object key；不得接受任意 `file://`、公网 HTTP
  或路径穿越形式作为新发布作品的 project/thumbnail 引用。
- 社区 thumbnail、社区 project 与设备底板照片可以共享同一 S3 兼容存储和 `AssetPort` 传输机制，
  但元数据归属互不混用；任何一种都只保存稳定 object key/reference，不保存短期签名 URL。
- 对公网部署必须 TLS。Qt 宿主只信任配置的 maker-cloud 端点，不把签名密钥或 S3 凭据带到客户端。

## 8. 主要实现增量

保持现有 Go 服务和 MCP 门面，不另建第二个社区后端：

1. 在现有 `ArtifactRef` 增加可选 `sha256/size_bytes/format_version`；带 `client_publish_id` 的新 Studio
   发布严格校验稳定引用、kind、MIME、大小和 project/thumbnail 唯一性，旧调用与旧 JSONB 行继续兼容。
2. 为 Work 增加 nullable `client_publish_id`，以非空值和发布者建立部分唯一约束，实现新 Studio 发布的
   幂等重放；旧调用不传时保持既有语义，不改旧 `work_id`。
3. `work.list` 摘要投影一个可选 thumbnail 引用；仍不做全文搜索、标签或推荐。
4. 增加 `work.update`、`updated_at` 迁移与发布者归属校验；严格 publish/update 通过注入的
   `AssetInspector` 复用 IoT file ticket 并实际校验对象字节，不新增存储或平行图片协议。
5. 增加可重复范例导入命令：从配置的 `desktop-studio/example/proj/` 读取工程目录和 cover，生成工程归档
   与 PNG，使用现有 upload ticket 上传后调用 `work.publish`；范例内容不进入 UI 或业务代码。
6. demo Compose 增加独立 community PostgreSQL、迁移和 community-service。验签公钥从 user 的同一
   Ed25519 私钥派生后以环境变量注入，community 不在运行期拉取 user。
7. maker-desktop application services 实现 Account/Community/Asset 网络 adapter、原子落盘、发布编排
   和可见状态；maker-sdk 只实现工程检查、快照、归档、资产字节与摘要等本地能力。Qt/QML 只消费宿主
   门面。网络实现与 Qt 模块选择由 maker-desktop 规格按工程准则第十二节审核。

## 9. 验收

规格进入代码阶段后，最小验收必须覆盖：

- 未登录可浏览 list/get；真实账号登录后发布，community 记录的 publisher_user_id 等于 JWT `sub`。
- 一页卡片能显示真实 thumbnail；缺失或下载失败显示明确占位，不影响其他卡片。
- 一个 maker-sdk 支持版本的工程经上传、发布、详情、下载、SHA/size 校验后原子打开，内容与发布
  快照一致；另覆盖旧 `.cavo` v2 兼容读取。
- 损坏 ZIP、错误 hash、超出支持版本、对象不存在或无下载权限时，当前工作区逐字节/状态均不变。
- 同一 `client_publish_id` 在响应丢失后重试只得到一个 `work_id`；同 key 不同载荷返回冲突。
- strict publish/update 引用不存在、MIME/size/SHA 不匹配时不写库；成功后 thumbnail/project 均可用
  新 ticket 读取并逐字节匹配。
- 只有发布者能更新/删除；更新完整替换元数据与两类产物且保留 `work_id/created_at`，删除后 list/get
  均不可见。
- 范例导入重复执行不产生重复 Work，导入后的标题、封面与工程归档来自配置的 example/proj 数据。
- 不带 `client_publish_id` 的旧 `work.publish` 请求与旧三字段 artifact 继续按既有语义成功，不被新
  Studio 严格校验破坏。
- 发布任一阶段失败不出现 Work 成功状态；成功后 `work.get` 可读，且本地再编辑显示未发布更改。
- demo 环境明确显示 `demo-owner` 资产边界；不得把 `identity_linked=false` 展示成生产身份已打通。
- 设备照片若参与 Studio 定位，PUT 未完成、对象不存在、元数据未关联或标定无效时必须显示不可用；
  每次读取重新申请短期 GET，不出现永久 OSS URL，也不把照片冒充社区缩略图。
- QML 不含 MCP/S3/HTTP 业务编排，不使用 WebEngine；社区页面不出现设备绑定管理操作。

## 10. 实现任务

1. **community 核与迁移**：保留已有 ArtifactRef/幂等发布/thumbnail 摘要，增加 owner-only update、
   updated_at 和真实对象检查，补核、Repository、MCP handler 的相关测试与迁移兼容测试。
2. **部署**：在现有 demo Compose 增加 community_db/community-service 与公钥注入；保持三库独占，
   不改现有共享容器数据，不把密钥写入仓库或 `.demo-env`。
3. **宿主与 maker-sdk 接缝**：maker-desktop application services 实现 account/community/asset 网络
   编排、稳定 URI 解析、上传/下载和状态；maker-sdk 实现工程检查、快照、归档、字节摘要与加载。
4. **Studio 页面**：原生 QML 实现卡片、详情、登录要求、下载/发布真实状态；不嵌网页、不复制后端逻辑。
5. **最小相关检查**：community 单元/持久化/MCP 测试，maker-sdk 的坏包与原子失败测试，以及一次真实
   user → community → object store → 本地打开闭环。最终交互效果由用户验收。
6. **范例数据**：用独立 importer 读取 maker-desktop `example/proj/`，经真实 upload ticket 与
   `work.publish` 导入；不在 UI、迁移或 community 核里硬编码范例。

## 11. 待总架构统一的跨域项

以下事项超出 maker-cloud 单仓权限，本规格不自行改别仓：

1. **公开作品对象读取**：一期演示现在就采用明确标注的 `demo-owner` 共享资产空间 + 真实 JWT 发布者，
   不把生产映射作为 demo 开工前置。生产多用户浏览仍需要“已发布 Work 可换取临时 GET”的授权接缝；
   应由现有 asset/IoT 能力扩展还是由 community 增加受限 resolver，需总架构统一，不能公开 bucket 或
   让客户端伪造 owner。
2. **user_id 与 IoT owner 映射**：当前 `identity_linked=false`。生产上传归属、设备归属与登录用户如何
   对齐须统一身份契约；一期 demo 必须显式分开两种身份。
3. **设备照片元数据接缝**：短期 PUT/GET 可直接复用现有 S3 预签名能力；device/photo/calibration
   关联、完成态与当前照片查询由 iot-sdk 照片规格定义。maker-cloud 只复用最终契约，不另建照片存储。
4. **宿主 API 与工程契约**：Account/Community/Asset 网络 API、错误码、线程/取消模型由 maker-desktop
   application services 规格统一；新版共享工程契约由 maker-sdk 持有，`maker-kit/core-contract` 仅作旧
   v2 兼容参考，本仓不复制两者 schema。

上述 1、2 是生产身份与公开下载的后续硬缺口，不阻塞明确标注的本机 demo 闭环立即实现和验收；
demo 通过也不得宣称多用户生产社区已经完成。
