# IoT 设备注册与单用户认领 MVP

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
- 成功返回 MQTT endpoint、username、精确 topics，以及 128 bit claim token 和 8 位 PIN；二维码只能包含云端地址与 claim token，不能包含长期 secret。

### 2. 认领与 App 身份

- claim token/PIN 有效 10 分钟；PIN 最多失败 5 次。服务端只存带 salt 的哈希、过期时间和失败计数。
- 手机提交真实 user JWT、claim token 或 PIN，并在本地生成、保存本客户端稳定随机 `app_id` 与 256 bit `app_secret`。App secret 同样只存哈希、只在请求内存传给 dynsec；云只向这个已验签请求返回对应 broker 配置，不向其他调用者交付凭据。
- IoT 服务用 user 的 Ed25519 公钥本地验证 JWT，只接受 `EdDSA`、必需 `exp`，owner 只取 `sub`，不回调 user。
- 认领以数据库行锁原子完成 `unclaimed -> claimed(sub)`；同 user、同 app 凭据重试幂等，其他 user 或不同 app 凭据拒绝。
- maker-cloud 幂等建立 app principal、真实 owner 下的 device/app 业务记录和双向 grant。全部完成后认领状态才是 `ready`。
- MVP 明确拒绝 transfer、share、unbind；凭据丢失不自动弱化认证。

### 3. 设备列表与 presence

- `device.list` 只按 JWT `sub` 返回自己的设备；返回名称、lifecycle、claim/provisioning 状态、presence、last seen，不返回 secret、PIN 或 claim token。
- `active/disabled` 是生命周期，不表示在线。
- 设备用长期 secret 打开 session；服务端生成随机 session token 和单调 session epoch，并绑定 `boot_id`。
- heartbeat/status 上报携带 session token、boot ID、严格递增 seq 和 runtime 快照。`last_seen` 使用服务端接收时间，不信任设备时钟。
- 旧 session、旧 boot 或不递增 seq 不能覆盖当前快照；online 由 `now-last_seen <= TTL` 派生，否则 offline。
- runtime 快照来自设备运行时，网页或客户端不得伪造加工进度。

### 4. 控制、文件与 MCP

- 控制继续走现有 Frame + grant；relay 只读帧头，不解析 presence 或作业 payload。
- jog、download/load/home/start/progress 只使用 protocol owner 冻结的方法和事件；maker-cloud 不增加每动作一套 HTTP API。
- OSS 继续使用现有短时预签 PUT/GET，长期 URL 和对象字节不进入数据库或 MQTT。
- HTTP 的注册、认领、列表、session、presence 能力均提供同功能 MCP tools；领域核不依赖 HTTP/MCP。

## HTTP 与 MCP 面

| 能力 | HTTP | MCP tool |
|---|---|---|
| 设备注册/重试 | `POST /v1/device-registrations` | `device.register` |
| JWT 认领 | `POST /v1/device-claims` | `device.claim` |
| 我的设备 | `POST /v1/device-list` | `device.list` |
| 打开设备 session | `POST /v1/device-sessions` | `device.open_session` |
| presence/status | `POST /v1/device-presence` | `device.report_presence` |

设备注册与 session 请求不接受 owner 字段；claim/list 的 user 身份只来自输入 JWT。MCP 挂在 `/devices/mcp`，避免改动现有 `/mcp` cloud-sdk 公共门面。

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
  "expires_at": "2026-11-14T03:54:18Z"
}
```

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
  "last_seen": "2026-11-13T03:54:19Z"
}
```

错误 session token、已过期/被轮换的 session 或 boot 不匹配返回 `401 unauthenticated`；同 session/boot 下重复或倒退的 `seq` 返回 `409 conflict`。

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

`/devices/mcp` 是 stateless Streamable HTTP MCP；五个 tool 的 input/output schema 与上述 HTTP JSON 完全同形。成功结果在 MCP `structuredContent` 中返回对应 DTO；失败返回 `isError:true`，唯一文本 content 是同名 code（如 `unauthenticated` 或 `conflict`），HTTP transport 本身仍按 MCP 协议返回。`tools/list` 可发现且只发现 `device.register`、`device.claim`、`device.list`、`device.open_session`、`device.report_presence`。

## 持久化与恢复

- 新表与索引全部用 `CREATE TABLE/INDEX IF NOT EXISTS` 追加，不修改、删除或回填旧 `devices/apps/grants`、camera/photo、community 数据。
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
