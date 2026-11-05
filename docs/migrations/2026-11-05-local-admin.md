# 2026-11-05 本机 Web 管理页交付报告

## 结论

本次在现有 `services/iot` 组装点内增加 dev-only 本机管理入口，没有新建顶层项目。
管理页交付本身没有修改 cloud-sdk；后续 MQTT 通道修复作为独立提交同步。管理页与管理 MCP
共用 `internal/admin` 应用服务，所有写操作在服务端固定为 opaque owner `demo-owner`。

截至 2026-11-05，总架构已完成单实例运行时切换与真实验收。管理页 URL 为
`http://127.0.0.1:8080/admin/`，`/admin/` 与 `/admin/api/snapshot` 均已实测返回 200。

管理入口代码默认关闭：只有 `IOT_ENV=dev` 且显式设置
`IOT_ADMIN_ENABLED=true` 才挂载 `/admin/` 与 `/admin/mcp`。`IOT_MCP_PATH` 禁止占用
`/admin` 路径。demo Compose 显式开启，并只把宿主 `8080/8081` 映射到
`127.0.0.1`；容器内 `:8080/:8081` 只用于 Docker 转发。

## 数据与概念边界

- 账号用户：来自 `services/user` 新增的 `account.list_public_users` MCP tool。
  契约为 `offset >= 0`、`0 <= limit <= 100`，只返回
  `user_id/name/display_name`；PostgreSQL 查询不选择 `password_hash`。
- IoT owner：现阶段仍是 `X-Iot-Owner-Id` 的 dev-only opaque value。
  `demo-owner` 不代表任一账号用户，页面明确显示尚未建立身份映射。
- 设备与 App：通过现有 IoT `core.Service` 按 `demo-owner` 读取。
- App-device grant：管理应用在当前 owner 的 App × 设备集合上调用现有
  `GetGrant` 得到真实双向授权列表；写入复用 `PutGrant/RevokeGrant`。
- 用户服务未配置、不可达或 tool 未启用时统一显示“用户服务未连接”；只有 MCP
  成功返回零条记录时才显示真实空状态。

## 能力

- 中文轻量页面：公开用户、设备及 owner、App、App ↔ 设备双向授权。
- 绑定新设备到固定 `demo-owner`。
- 创建或替换一个 App-device grant 的两个独立方向，并可撤销全部方向。
- 加载中、真实空状态、IoT 不可达、用户服务未连接、写入成功或失败均有明确反馈。
- `/admin/mcp` 提供 `admin.snapshot`、`admin.bind_device`、
  `admin.put_grant`、`admin.revoke_grant` 四个 tool。
- 写接口要求 JSON 且拒绝跨源浏览器请求；不新增登录或角色体系。

## 本机部署

`deploy/demo-up.sh` 会在当前 shell 进程内生成一次性 dev Ed25519 PEM（调用方未提供时），
只通过既有 `USER_SIGNING_PRIVATE_KEY` 环境变量传入 Compose，不写文件、不写
`.demo-env`、不打印。Compose 新增独立 `maker-user-postgres` 数据卷和 user-service，
首次初始化复用 `services/user/migrations/0001_accounts.sql`，不触碰现有 iot PostgreSQL 数据。

完整命令与逐项配置见 `deploy/README-demo.md`。完整 iot-server 含 MQTT 通配 relay，
因此只能在停掉旧实例后做单实例替换；不得在共享 broker 上并行启动第二份完整实例。
隔离测试只使用内存 transport/HTTP handler，不订阅共享 broker。

## 实现验证记录

在仓库根执行：

```sh
(cd services/user && GOCACHE=/tmp/maker-cloud-go-cache go test -count=1 -json ./...)
(cd services/iot && GOCACHE=/tmp/maker-cloud-go-cache go test -count=1 -json ./...)
(cd services/user && GOCACHE=/tmp/maker-cloud-go-cache go test -race ./...)
(cd services/iot && GOCACHE=/tmp/maker-cloud-go-cache go test -race ./...)
(cd services/user && GOCACHE=/tmp/maker-cloud-go-cache go vet ./...)
(cd services/iot && GOCACHE=/tmp/maker-cloud-go-cache go vet ./...)
(cd services/user && GOCACHE=/tmp/maker-cloud-go-cache go build -o /tmp/maker-cloud-user-service ./cmd/user-service)
(cd services/iot && GOCACHE=/tmp/maker-cloud-go-cache go build -o /tmp/maker-cloud-iot-server ./cmd/iot-server)
sh -n deploy/demo-up.sh deploy/demo-down.sh
node --check services/iot/internal/admin/web/app.js
USER_SIGNING_PRIVATE_KEY="$(openssl genpkey -algorithm ED25519 2>/dev/null)" \
  docker-compose -f deploy/docker-compose.yml --profile dev config --quiet
git diff --check
```

结果：user 21 个测试、3 个含测试 package 通过；IoT 32 个测试、4 个 package 通过；
两 module 的 race、vet、build 均通过；shell、JavaScript、Compose 与 diff 检查通过。

交付提交形成时的切换前历史基线为：`8080/healthz` 返回 200，旧 iot-server 的
`/admin/` 返回 404，user `8081` 尚未监听；当时只做只读盘点，没有重启共享服务或写入
运行时数据。该段仅记录历史，不代表当前运行态。

## 最终运行时验收

- 管理页 `/admin/` 与 `/admin/api/snapshot` 均实测返回 200；真实 user MCP 已连接，公开
  账号为 0，页面显示真实空状态而非“用户服务未连接”。
- `demo-owner` 的 `identity_linked=false`；真实 snapshot 包含设备 `A`、App `A/B` 与 2 条
  双向 grant。对既有 grant 的幂等 PUT 返回 200，跨源 PUT 返回 403；`admin.snapshot`
  MCP tool 真实调用成功。
- user 模块此前亲验 21 个测试，IoT 模块此前亲验 32 个测试。cloud-sdk MQTT 修复同步后，
  总架构又在 vendor 模式执行 `go test -count=1 -mod=vendor ./...`，4 个 package 全部通过。
- cloud-sdk `9804f96` 修复 Paho ordered callback 内同步 `Publish` 等待 ACK 造成的入口阻塞；
  maker-cloud 以 `c8d553d` 同步 vendor，vendored `channel/mqtt.go` 已与 SDK 源码逐字比较一致。
- iot-server 镜像 `54cbb4b119e2` 已由总架构以单实例方式替换。旧镜像回滚 tag
  `pre-admin-20261105` 与 `pre-mqtt-fix-20261105` 已保留。
- 真实 native App A 经云授权、S3 与 C runtime 完成全链路验收：六阶段到
  `finished=100%`，61 条 MQTT job 与 WS 记录逐条一致，连续 Y jog/stop、非法 G91 拒绝与
  原生断连重连快照均通过。

验收证据位于不提交的交换区
`xt-line/docs/交换区-不提交/v13-iot-evidence/`，包括 acceptance JSON、native trace 与验收脚本；
交换区不作为正式配置或 Git 交付物。

user 镜像构建时 Docker 依赖下载超时；最终镜像由宿主使用锁定缓存对同一提交源码交叉编译，
再放入相同 Alpine 运行层完成。本轮不声称 `Dockerfile.user` 从零完整构建已通过。

局域网地址在本轮验收期间变化过两次，最终观测值 `10.20.35.159` 只是一条历史记录，
不是永久配置。地址必须由 `demo-up.sh --lan` 动态获取；换网后须重新运行脚本并重新加载
`.demo-env`。

## 未完成与回滚

- 现有 cloud-sdk 没有设备解绑/删除能力，本轮只提供“绑定新设备”；没有越权直连数据库
  补解绑。若需要解绑，应另行扩展 IoT 领域契约并评审数据语义。
- 本轮按批准范围不接用户登录，不建立 user_id ↔ owner 映射，不做跨 owner 改归属、删账号、
  批量重置、扫码 claim、AP 配网或 ESP32 实机接入。

管理页代码回滚使用 `git revert 0628690`；MQTT vendor 同步回滚使用 `git revert c8d553d`。
运行时回滚必须继续保持单实例：根据目标状态选择已保留的 `pre-admin-20261105` 或
`pre-mqtt-fix-20261105` 镜像 tag 替换 iot-server，确认旧实例停止后再启动回滚实例。若回滚
管理入口，再移除 `IOT_ADMIN_ENABLED`、`IOT_ADMIN_USER_MCP_URL` 与 user-service；不要删除
`user-pg-data`，以保留可能已创建的真实账号数据。
