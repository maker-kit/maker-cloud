# services/iot

IoT 云服务（原 `iot-kit/iot-cloud/iot-server`），独立 Go module：
`github.com/xt-line/maker-kit/maker-cloud/services/iot`。

- `cmd/iot-server/`：唯一组装点，只装配 cloud-sdk（中转/绑定/通道/对象存储）+ HTTP/MCP 门面。
- `internal/auth/`：鉴权适配层。当前沿用 `identity.TrustedHeaderAuthenticator`
  （`X-Iot-Owner-Id` opaque owner，不验签）。
- `internal/admin/`：dev-only 本机管理应用。Web 与 `/admin/mcp` 共用应用服务，
  所有写入固定 `demo-owner`；账号目录只经 `services/user` 的 MCP client 读取。
- 部署：`../../deploy`（容器名、端口、凭据变量名与迁移前一致）。

## 本机管理入口

管理入口默认关闭。仅 `IOT_ENV=dev` 且显式设置 `IOT_ADMIN_ENABLED=true` 时挂载：

- Web：`/admin/`
- 管理 MCP：`/admin/mcp`
- 用户目录：可选 `IOT_ADMIN_USER_MCP_URL`，指向启用了
  `account.list_public_users` 的 user MCP；未配置或不可达时页面明确显示“用户服务未连接”。

`IOT_MCP_PATH` 不得占用 `/admin` 路径空间。部署必须在宿主层只映射 loopback；
容器内监听 `:8080` 只是为了接受 Docker 转发，不代表允许公网暴露。

## cloud-sdk 依赖

`go.mod` 用 `replace` 临时指向 `../../../../iot-kit/sdk/cloud-sdk`（本地双仓并列检出），
待 cloud-sdk 打 tag 后改为版本 require。

## 鉴权后续（本次未实现登录体系）

后续由 `services/user` 签发/校验身份，`internal/auth` 内改为调用 user 服务取得 owner_id，
并实现 `identity.OwnerAuthenticator`。约束：

- 鉴权实现不得进入 cloud-sdk；
- cloud-sdk 不出现 maker 概念（用户、社区、工单）；
- HTTP/MCP 路由与 `X-Iot-Owner-Id` 契约在对接完成前保持不变。
