# IoT 设备注册、单用户认领与多客户端接入 MVP

## 核心

本次只补齐一条真实账号闭环：设备在可信本机开发入口注册身份，手机用 user 服务签发的 JWT 扫码或输入 PIN 认领，随后按既有 MQTT Frame、对象票据和设备领域方法完成控制与作业。注册、认领、设备列表和 presence 都属于 HTTP/MCP 管理面；Frame、relay 和 payload 规则不变。

旧的 `demo-owner`、预配 `A`/`camera-A` 和社区 40 条数据不迁移、不覆盖。新路径使用 JWT `sub` 作为 owner，不接受客户端提供 owner，也不把 `X-Iot-Owner-Id` 当作真实账号凭证。

## 契约

### 1. 设备注册

- 虚拟设备生成稳定随机 `device_id` 与 256 bit `device_secret`，提交 `device_name`。
- 注册入口只在 `IOT_ENV=dev`、显式启用且宿主端口保持 loopback 时开放；它不是生产公网零凭据 enrollment。
- PostgreSQL 先保存 device ID、名称、独立 salt 的凭据哈希和 `pending` 状态，永不保存明文 secret。
- maker-cloud 随后幂等创建 `device:<device_id>` broker principal，并只授予自己的 `iot/<id>/up` 发布和 `iot/<id>/down` 订阅 ACL。broker 与记录都成功后才标记 `ready`。
- 失败标为 `failed`。重试必须再次提供相同 device secret；secret 只在本次请求内存中传给 dynsec。maker-cloud 不建立保存秘密的通用 saga/outbox。
- 已存在且不能用同一 secret 认证的 broker principal 是冲突，禁止覆盖。
- 成功返回 MQTT endpoint、username、精确 topics，以及 128 bit claim token 和 8 位 PIN；二维码使用本文冻结的 `cavo://device-claim/v1` 载荷，不能包含长期 secret。

### 2. 认领与 App 身份

- claim token/PIN 有效 10 分钟；PIN 最多失败 5 次。服务端只存带 salt 的哈希、过期时间和失败计数。
- 手机提交真实 user JWT、claim token 或 PIN，并在本地生成、保存本客户端稳定随机 `app_id` 与 256 bit `app_secret`。App secret 同样只存哈希、只在请求内存传给 dynsec；云只向这个已验签请求返回对应 broker 配置，不向其他调用者交付凭据。
- IoT 服务用 user 的 Ed25519 公钥本地验证 JWT，只接受 `EdDSA`、必需 `exp`，owner 只取 `sub`，不回调 user。
- 认领以数据库行锁原子完成 `unclaimed -> claimed(sub)`；同 user、同首次 app 凭据重试幂等，其他 user 或不同 app 凭据拒绝。
- maker-cloud 幂等建立 app principal、真实 owner 下的 device/app 业务记录和双向 grant。全部完成后认领状态才是 `ready`。
- 已认领设备允许同一 owner 为另一客户端调用 `device.enroll_app`。每个客户端使用独立稳定 `app_id`/`app_secret`；服务端按 App ID 保存带 salt 哈希并按 `(app_id, device_id)` 保存 grant 状态，不覆盖首次认领客户端，也不交付或恢复任何客户端 secret。
- MVP 明确拒绝 transfer、share、unbind；凭据丢失不自动弱化认证。

### 3. 设备列表与 presence

- `device.list` 只按 JWT `sub` 返回自己的设备；返回名称、lifecycle、claim/provisioning 状态、presence、last seen，不返回 secret、PIN 或 claim token。
- `active/disabled` 是生命周期，不表示在线。
- 设备用长期 secret 打开 session；服务端生成随机 session token 和单调 session epoch，并绑定 `boot_id`。session 与 presence 成功响应同时返回权威 `claim_state`；仅在 `unclaimed` 时返回 `claim_expires_at`，不披露 owner 或账号资料。
- heartbeat/status 上报携带 session token、boot ID、严格递增 seq 和 runtime 快照。`last_seen` 使用服务端接收时间，不信任设备时钟。
- 旧 session、旧 boot 或不递增 seq 不能覆盖当前快照；online 由 `now-last_seen <= TTL` 派生，否则 offline。
- runtime 快照来自设备运行时，网页或客户端不得伪造加工进度。

### 4. 控制、文件与 MCP

- 控制继续走现有 Frame + grant；relay 只读帧头，不解析 presence 或作业 payload。
- jog、download/load/home/start/progress 只使用 protocol owner 冻结的方法和事件；maker-cloud 不增加每动作一套 HTTP API。
- OSS 继续使用现有 `POST /v1/files/uploads` 与 `POST /v1/files/downloads` 短时预签 PUT/GET，长期 URL 和对象字节不进入数据库或 MQTT。真实账号请求使用 `Authorization: Bearer <user JWT>`；IoT 验签后只从 JWT `sub` 派生 owner，下载仍由既有对象 owner 元数据检查。请求体不能提供 owner/sub。若请求带了 `Authorization`，错误/过期 token 必须失败，禁止降级到 `X-Iot-Owner-Id`；未带 bearer 时仅保留既有可信 dev header/demo 流程。
- HTTP 的注册、认领、App enrollment、列表、session、presence 能力均提供同功能 MCP tools；领域核不依赖 HTTP/MCP。

## HTTP 与 MCP 面

| 能力 | HTTP | MCP tool |
|---|---|---|
| 设备注册/重试 | `POST /v1/device-registrations` | `device.register` |
| JWT 认领 | `POST /v1/device-claims` | `device.claim` |
| 已有设备登记新客户端 | `POST /v1/device-app-enrollments` | `device.enroll_app` |
| 我的设备 | `POST /v1/device-list` | `device.list` |
| 打开设备 session | `POST /v1/device-sessions` | `device.open_session` |
| presence/status | `POST /v1/device-presence` | `device.report_presence` |

设备注册与 session 请求不接受 owner 字段；claim/enroll/list 的 user 身份只来自输入 JWT。MCP 挂在 `/devices/mcp`，避免改动现有 `/mcp` cloud-sdk 公共门面。文件票据继续由既有 cloud-sdk HTTP/MCP 门面提供，不新增每动作 API。

## HTTP DTO 与错误契约

所有 HTTP 操作均使用 `POST`、`Content-Type: application/json`，成功固定返回 `200 OK` 和 JSON；响应带 `Cache-Control: no-store`。请求使用严格 JSON 解码：未知字段、多个 JSON 值、错误类型、非 `application/json`、超过 128 KiB 均返回 `400 {"code":"invalid_argument"}`。JWT 放在请求体 `token` 字段，不从 `Authorization`、cookie 或 owner header 读取。

ID 规则统一为 1--128 个 ASCII 字符，只允许 `A-Z a-z 0-9 . _ : -`。`device_secret` 与 `app_secret` 必须分别是客户端稳定保存的 32 字节随机值，以无 padding 的 base64url 编码（通常 43 字符）；服务端不会生成、恢复或返回长期 secret。时间字段均为 RFC 3339 JSON 字符串。

### `POST /v1/device-registrations`

请求：

```json
{
  "device_id": "stable-random-device-id",
  "device_name": "Studio Laser",
  "device_secret": "base64url-encoded-32-random-bytes"
}
```

`device_name` trim 后必须为 1--100 字节。同 `device_id`、同名称、同 secret 的未认领设备可重试；名称或 secret 不同返回 `409 conflict`，已认领设备返回 `403 forbidden`。每次成功重试都会签发新的短期 claim token/PIN，并使旧 claim code 失效。

响应：

```json
{
  "device_id": "stable-random-device-id",
  "device_name": "Studio Laser",
  "provisioning_state": "ready",
  "broker": {
    "endpoint": "mqtt://127.0.0.1:1883",
    "username": "device:stable-random-device-id",
    "publish_topic": "iot/stable-random-device-id/up",
    "subscribe_topic": "iot/stable-random-device-id/down"
  },
  "claim": {
    "token": "base64url-encoded-16-random-bytes",
    "pin": "01234567",
    "expires_at": "2026-11-13T04:04:18Z"
  }
}
```

#### Claim QR v1

设备把本次注册响应编码为唯一规范 URI：

```text
cavo://device-claim/v1?cloud=<URL编码origin>&device_id=<URL编码ID>&claim_token=<URL编码短token>&expires_at=<URL编码RFC3339>
```

- `cloud` 是无 path/query/fragment/userinfo 的 origin；公网只允许 `https`。dev 只允许客户端显式配置过的可信 loopback 或开发 origin，不因为二维码内容临时加入信任列表。
- `device_id`、`claim_token`、`expires_at` 必须逐字来自同一次注册响应。载荷不含 PIN、JWT、device/app secret 或 broker password。
- 扫码只解析并填充认领表单；客户端先校验 scheme、版本、origin allowlist、字段唯一性与 expiry，再由已登录用户明确提交。禁止自动向二维码给出的任意地址发送 JWT。
- 手工入口使用 `device_id + 8 位 PIN`；token 与 PIN 仍严格互斥。
- PIN/token 过期或达到失败上限时，未认领设备用原 `device_id + device_name + device_secret` 重新调用 `device.register` 获取新 code。不得删除本地身份或生成新的长期 device secret；新 code 会使旧 code 失效。

### `POST /v1/device-claims`

请求必须二选一且只能提供一个 `claim_token` / `pin`：

```json
{
  "token": "user-service-EdDSA-JWT",
  "device_id": "stable-random-device-id",
  "claim_token": "short-lived-claim-token",
  "app_id": "stable-random-app-id",
  "app_secret": "base64url-encoded-32-random-bytes"
}
```

PIN 认领时用 `"pin":"01234567"` 替换 `claim_token`。JWT 必须是当前 User 服务 Ed25519 key 签发的 `alg=EdDSA` token，包含非空 `sub` 和尚未过期的 `exp`。同一 JWT `sub`、同一 `app_id`、同一 `app_secret` 的成功认领可幂等重试；不同 owner 返回 `403 forbidden`，同 owner 但 App ID/secret 不同返回 `409 conflict`。错误 code 会消耗一次 PIN/token 失败计数；累计 5 次后返回 `429 rate_limited`，过期返回 `410 expired`。

响应不会返回 App secret：

```json
{
  "device_id": "stable-random-device-id",
  "device_name": "Studio Laser",
  "claim_state": "ready",
  "broker": {
    "endpoint": "mqtt://127.0.0.1:1883",
    "username": "app:stable-random-app-id",
    "publish_topic": "app/stable-random-app-id/send",
    "subscribe_topic": "app/stable-random-app-id/recv"
  }
}
```

### `POST /v1/device-app-enrollments`

已登录客户端先通过 `device.list` 选择当前 JWT `sub` 已拥有且 `claim_state=ready` 的设备，再提交本客户端独立凭据：

```json
{
  "token": "user-service-EdDSA-JWT",
  "device_id": "stable-random-device-id",
  "app_id": "stable-random-desktop-installation-id",
  "app_secret": "base64url-encoded-32-random-bytes"
}
```

服务端只从 JWT `sub` 取得 owner。设备不存在返回 `404 not_found`；owner 不匹配或设备不是 provisioning/claim `ready` 返回 `403 forbidden`；同 `app_id + app_secret` 重试幂等；同 App ID 但 secret 不同或 App ID 已属于另一 owner 返回 `409 conflict`。该操作不接受或消耗 claim token/PIN，不修改设备 owner，不覆盖首次认领 App，也不返回/恢复 secret。

成功响应：

```json
{
  "device_id": "stable-random-device-id",
  "device_name": "Studio Laser",
  "claim_state": "ready",
  "broker": {
    "endpoint": "mqtt://127.0.0.1:1883",
    "username": "app:stable-random-desktop-installation-id",
    "publish_topic": "app/stable-random-desktop-installation-id/send",
    "subscribe_topic": "app/stable-random-desktop-installation-id/recv"
  }
}
```

Desktop/Mobile 必须把各自的 `app_id/app_secret` 放入平台安全存储；项目文件、普通配置、日志和客户端之间共享均不合规。

### `POST /v1/device-list`

请求：

```json
{"token":"user-service-EdDSA-JWT"}
```

响应只含 JWT `sub` 已认领的设备，`devices` 在无结果时为 `[]`：

```json
{
  "devices": [
    {
      "device_id": "stable-random-device-id",
      "device_name": "Studio Laser",
      "lifecycle": "active",
      "provisioning_state": "ready",
      "claim_state": "ready",
      "presence": "online",
      "last_seen": "2026-11-13T03:54:19Z",
      "runtime_state": {"mode":"idle","progress_percent":0}
    }
  ]
}
```

尚无 presence 时省略 `last_seen`，`presence` 为 `offline`；超过服务端 presence TTL 后也派生为 `offline`，但保留最后一次服务端接收时间和 runtime 快照。

### `POST /v1/device-sessions`

请求：

```json
{
  "device_id": "stable-random-device-id",
  "device_secret": "base64url-encoded-32-random-bytes",
  "boot_id": "random-id-for-this-process-boot"
}
```

响应中的 `session_token` 是短期敏感值，只在本次响应交付给已持有长期 device secret 的设备；每次成功调用都会提高 `session_epoch` 并使旧 session 立即失效：

```json
{
  "device_id": "stable-random-device-id",
  "session_id": "base64url-encoded-random-id",
  "session_token": "base64url-encoded-session-token",
  "session_epoch": 1,
  "expires_at": "2026-11-14T03:54:18Z",
  "claim_state": "unclaimed",
  "claim_expires_at": "2026-11-13T04:04:18Z"
}
```

`claim_state` 固定为 `unclaimed|pending|ready`。`claim_expires_at` 只在 `unclaimed` 且服务端仍保存本轮 code expiry 时出现；`pending/ready` 省略。设备不能从本地是否仍有 PIN 推断绑定状态。

### `POST /v1/device-presence`

请求中的 `seq` 必须为正数，并在当前 session/boot 内严格递增；`state` 必须能编码为不超过 64 KiB 的 JSON object：

```json
{
  "device_id": "stable-random-device-id",
  "session_id": "server-issued-session-id",
  "session_token": "server-issued-session-token",
  "boot_id": "same-boot-id-used-to-open-session",
  "seq": 1,
  "state": {"mode":"idle","progress_percent":0}
}
```

响应：

```json
{
  "accepted": true,
  "session_epoch": 1,
  "seq": 1,
  "last_seen": "2026-11-13T03:54:19Z",
  "claim_state": "ready"
}
```

错误 session token、已过期/被轮换的 session 或 boot 不匹配返回 `401 unauthenticated`；同 session/boot 下重复或倒退的 `seq` 返回 `409 conflict`。

### 真实账号文件票据

既有文件票据 DTO 与 URL 不变，仅增加真实账号鉴权方式：

```http
POST /v1/files/uploads
Authorization: Bearer <user-service-EdDSA-JWT>
Content-Type: application/json

{"content_type":"application/octet-stream"}
```

```http
POST /v1/files/downloads
Authorization: Bearer <user-service-EdDSA-JWT>
Content-Type: application/json

{"object_key":"owners/.../..."}
```

IoT 对 bearer 使用与认领相同的 Ed25519 verifier，owner 只取 `sub`。上传对象由既有 Cloud Core 写入该 owner；下载先按该 owner 查询 `file_objects`，跨账号对象按既有不泄露策略返回 `404 not_found`。控制与作业 Frame 继续按同一 owner 下的 App/device grant 校验。客户端不能在 body/header 另填 `sub` 覆盖 JWT；bearer 存在但无效时即使同时带 dev owner header 也返回 `401`。未带 bearer 的 `X-Iot-Owner-Id` 仅保留给既有可信 dev/demo 调用。文件票据继续使用 cloud-sdk 既有错误形状 `{"error":{"code":"<code>","message":"<message>"}}`，不改成 onboarding 的扁平错误 DTO。

### HTTP 错误映射

| HTTP | `code` | 含义 |
|---:|---|---|
| 400 | `invalid_argument` | DTO、JSON、Content-Type、ID、secret、互斥字段或大小约束错误 |
| 401 | `unauthenticated` | JWT、设备 secret、claim code 或 session 凭据无效 |
| 403 | `forbidden` | owner 不匹配、已认领设备重新注册或状态不允许 |
| 404 | `not_found` | `device_id` 不存在 |
| 409 | `conflict` | 身份/凭据碰撞或 presence `seq` 不递增 |
| 410 | `expired` | claim code 已过期 |
| 429 | `rate_limited` | claim code 失败次数已达 5 次 |
| 503 | `unavailable` | PostgreSQL、broker、绑定或服务内部依赖暂不可用 |

错误响应形状固定为 `{"code":"<code>"}`，不返回内部错误文本或凭据。

### MCP 对齐

`/devices/mcp` 是 stateless Streamable HTTP MCP；六个 tool 的 input/output schema 与上述 HTTP JSON 完全同形。成功结果在 MCP `structuredContent` 中返回对应 DTO；失败返回 `isError:true`，唯一文本 content 是同名 code（如 `unauthenticated` 或 `conflict`），HTTP transport 本身仍按 MCP 协议返回。`tools/list` 可发现且只发现 `device.register`、`device.claim`、`device.enroll_app`、`device.list`、`device.open_session`、`device.report_presence`。

## 持久化与恢复

- 新表与索引全部用 `CREATE TABLE/INDEX IF NOT EXISTS` 追加，不修改、删除旧 `devices/apps/grants`、camera/photo、community 数据。`device_app_credentials` 以全局随机 `app_id` 保存 owner 与凭据哈希；`device_app_enrollments` 以 `(app_id, device_id)` 保存 per-device 状态。
- 启动/迁移时只把 `device_identities` 里既有首次 App 的 owner、salt/hash 与 device 关系复制到新表，原列保留供旧镜像兼容；不复制明文、不改变 owner/grant。
- 部署前备份 IoT PostgreSQL；迁移失败停止新服务并恢复旧镜像。新增表不被旧镜像读取，因此应用回滚不要求删表。
- broker 配给必须先有 PostgreSQL 身份记录和凭据哈希；失败重试由设备/客户端再次带原 secret 发起。
- 注册、claim 和 session 都以 `(device_id, secret proof)` 幂等；任何不同身份碰撞都 fail closed。

## 工作项与完成定义

1. 新增 device onboarding 领域核、Ed25519 JWT verifier、凭据哈希与状态机。
2. 新增 PostgreSQL repository 与追加迁移。
3. 新增 Mosquitto dynsec adapter；单测证明同凭据重试、不同凭据不覆盖。
4. 新增 HTTP/MCP 薄门面和配置 fail-fast；默认关闭新入口。
5. 测试覆盖：token/PIN TTL/次数、原子 owner、同 user 幂等/异 user 拒绝、secret 不出响应与日志、session/boot/seq 防倒退、旧 demo 路由隔离。
6. `gofmt`、`go vet ./...`、`go test ./...`、`go build ./...` 全绿并本地 commit；不 push。
7. 部署另行执行：只重建/迁移 `iot-server` 所需 IoT 组件，不重建社区/用户、不清卷；迁移与回滚方案先报总架构。
