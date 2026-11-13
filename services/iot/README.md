# services/iot

IoT 云服务（原 `iot-kit/iot-cloud/iot-server`），独立 Go module：
`github.com/xt-line/maker-kit/maker-cloud/services/iot`。

- `cmd/iot-server/`：唯一组装点，只装配 cloud-sdk（中转/绑定/通道/对象存储）+ HTTP/MCP 门面。
- `internal/auth/`：鉴权适配层。当前沿用 `identity.TrustedHeaderAuthenticator`
  （`X-Iot-Owner-Id` opaque owner，不验签）。
- `internal/admin/`：dev-only 本机管理应用。Web 与 `/admin/mcp` 共用应用服务，
  所有写入固定 `demo-owner`；账号目录只经 `services/user` 的 MCP client 读取。
- `internal/photo/`：maker-cloud 的 camera-main owner 绑定、独立 camera principal 元数据、
  capability/profile 和照片 ready 元数据。它以透明 decorator 校验 `device.camera.*` Frame 中
  自报 ID 与云绑定一致，不修改 cloud-sdk 的 Frame/relay。
- 部署：`../../deploy`（容器名、端口、凭据变量名与迁移前一致）。

## 本机管理入口

管理入口默认关闭。仅 `IOT_ENV=dev` 且显式设置 `IOT_ADMIN_ENABLED=true` 时挂载：

- Web：`/admin/`
- 管理 MCP：`/admin/mcp`
- 用户目录：可选 `IOT_ADMIN_USER_MCP_URL`，指向启用了
  `account.list_public_users` 的 user MCP；未配置或不可达时页面明确显示“用户服务未连接”。

`IOT_MCP_PATH` 不得占用 `/admin` 路径空间。部署必须在宿主层只映射 loopback；
容器内监听 `:8080` 只是为了接受 Docker 转发，不代表允许公网暴露。

## Camera 与照片接口

所有接口沿用 `X-Iot-Owner-Id`，且 camera 使用独立 `device:<camera_id>` MQTT principal：

- `POST /v1/cameras`：绑定 camera 与主设备，并登记 capabilities/profile；两者必须属于同一 owner。
- `GET /v1/cameras/{camera_id}`：读取绑定与无秘密的 provisioning 元数据。
- `GET /v1/devices/{device_id}/cameras`：列出主设备的 camera。
- `POST /v1/photos/complete`：真实对象已经 PUT 后登记 ready；写库前检查 owner、camera-main 绑定、
  S3 `Stat`、size/MIME、像素能力和标定/profile 一致性。
- `GET /v1/photos/{capture_id}`：按 owner 读取稳定照片元数据。

图像字节继续只走 `POST /v1/files/uploads` 返回的短 PUT；`image_id` 等于 opaque `object_key`。
显示或恢复时把它作为 `object_key` 传给 `POST /v1/files/downloads` 续签短 GET。数据库、Frame 和
工程都不保存预签名 URL；broker 密码也不进入这些 API。

## 设备注册与真实账号认领

新增路径默认关闭，完整契约见 `docs/spec/device-onboarding-mvp.md`。显式启用后提供：

- HTTP：`/v1/device-registrations`、`/v1/device-claims`、`/v1/device-list`、
  `/v1/device-sessions`、`/v1/device-presence`；
- MCP：`/devices/mcp`，tools 为 `device.register`、`device.claim`、`device.list`、
  `device.open_session`、`device.report_presence`。

该路径用 user Ed25519 公钥本地验 JWT，真实 owner 只取 `sub`。它不替换旧的
`X-Iot-Owner-Id`/`demo-owner` dev 接口，不把注册/认领塞进 Frame，也不把 `active` 当在线状态。
设备与 App 的 256 bit secret 只保存带 salt 的哈希；claim token/PIN 和 presence session token
同样只保存不可逆验证值。

## cloud-sdk 依赖

`go.mod` 用 `replace` 临时指向 `../../../../iot-kit/sdk/cloud-sdk`（本地双仓并列检出），
待 cloud-sdk 打 tag 后改为版本 require。

## 鉴权后续（本次未实现登录体系）

后续由 `services/user` 签发/校验身份，`internal/auth` 内改为调用 user 服务取得 owner_id，
并实现 `identity.OwnerAuthenticator`。约束：

- 鉴权实现不得进入 cloud-sdk；
- cloud-sdk 不出现 maker 概念（用户、社区、工单）；
- HTTP/MCP 路由与 `X-Iot-Owner-Id` 契约在对接完成前保持不变。
