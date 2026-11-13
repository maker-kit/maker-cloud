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
