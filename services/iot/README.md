# services/iot

IoT 云服务（原 `iot-kit/iot-cloud/iot-server`），独立 Go module：
`github.com/xt-line/maker-kit/maker-cloud/services/iot`。

- `cmd/iot-server/`：唯一组装点，只装配 cloud-sdk（中转/绑定/通道/对象存储）+ HTTP/MCP 门面。
- `internal/auth/`：鉴权适配层。真实账号用 user Ed25519 JWT 的 `sub`；未带 bearer 时仍保留
  `X-Iot-Owner-Id` 给可信 dev/demo 调用，无效 bearer 不会降级到 header。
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

接口同时接受真实账号 `Authorization: Bearer <JWT>` 与既有可信 dev owner header，且 camera 使用独立 `device:<camera_id>` MQTT principal：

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

- HTTP：`/v1/device-registrations`、`/v1/device-claims`、`/v1/device-app-enrollments`、`/v1/device-list`、
  `/v1/device-sessions`、`/v1/device-presence`；
- MCP：`/devices/mcp`，tools 为 `device.register`、`device.claim`、`device.enroll_app`、`device.list`、
  `device.open_session`、`device.report_presence`。

该路径用 user Ed25519 公钥本地验 JWT，真实 owner 只取 `sub`；同一 owner 的每个客户端安装
使用独立 App 凭据和 device grant。它不删除旧的 `X-Iot-Owner-Id`/`demo-owner` dev 接口，
不把注册/认领塞进 Frame，也不把 `active` 当在线状态。
设备与 App 的 256 bit secret 只保存带 salt 的哈希；claim token/PIN 和 presence session token
同样只保存不可逆验证值。

## cloud-sdk 依赖

`go.mod` 用 `replace` 临时指向 `../../../../iot-kit/sdk/cloud-sdk`（本地双仓并列检出），
待 cloud-sdk 打 tag 后改为版本 require。

## 鉴权边界

user 服务签发 Ed25519 JWT；IoT 使用注入公钥本地验签，不在文件票据、Frame 或 onboarding 请求中接受客户端自报 owner。约束：

- 鉴权实现不得进入 cloud-sdk；
- cloud-sdk 不出现 maker 概念（用户、社区、工单）；
- 真实账号 bearer 存在但无效时立即拒绝，不能回退到 `X-Iot-Owner-Id`；
- 文件上传/下载继续复用既有 HTTP/MCP 路由与 Cloud Core owner 检查。

## 浏览器 Frame 通道

`IOT_BROWSER_WS_ENABLED=true` 显式挂载 `GET /v1/frames/ws`。默认关闭。
`IOT_BROWSER_ORIGINS=http://127.0.0.1:4173` 允许此精确开发 origin；留空只允许
同源。生产 origin 必须 HTTPS，入口使用同源 WSS 反代并保留 WebSocket Upgrade。
此配置不开放 HTTP CORS，也不改变既有账号、设备与文件鉴权。

浏览器在首条有界消息中提交真实 user JWT、当前页面的 app_id 和其自主生成的
256 bit app_secret。服务端确认账号归属，并以既有 `app:<id>` broker 身份认证、
订阅唯一 `app/<id>/recv` 后才返回 ready。后续双向都是原始 Frame；出站复用
现有 Cloud Core/Camera relay，入站复核目标和当前反向 grant。

精确消息形状、UTC 到期时间和内存身份生命周期统一见
`../studio/docs/contract.md` 的 IoT 节。broker 断线、JWT 过期和慢消费者都会断开
WS；重连必须恢复权威设备状态，不自动重发动作。未部署新镜像时该路由仍不存在。
