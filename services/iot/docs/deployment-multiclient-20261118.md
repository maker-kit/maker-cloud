# 本地 IoT 多客户端运行验收 — 2026-11-18

范围：仅更新 iot-server；未运行 demo-up，未重启 PostgreSQL、broker、SeaweedFS、User、Community、Shop 或设备运行时。

## 运行结果

- 基础实现提交：`50f6c08`。
- 镜像：`sha256:61ab98ee7ae3e084b18ca420604618f841353c770c79ee3983600be8d4009e29`。
- HTTP：`http://127.0.0.1:8080`；onboarding MCP：`/devices/mcp`；既有 MCP：`/mcp`；管理页：`/admin/`。
- 数据库先通过 pg_dump 自定义格式备份到 iot-postgres 容器 `/tmp/iot-pre-multiclient-20261118.dump`。
- 0004 以 `psql -v ON_ERROR_STOP=1 -1` 在目标数据库事务内执行：新增两表/索引，复制一条旧凭据和 enrollment；第二次执行 INSERT 0 0，未清空或删除任何数据。
- 回滚镜像：`deploy-iot-server:pre-multiclient-20261118`；原容器保留为 `iot-server-pre-multiclient-20261118`。新增表不要求回滚删除。

## 实际验收

使用独立随机用户、设备和两个 App；不操作 A。全部通过：

1. User MCP register/login，JWT sub 与注册 user_id 一致。
2. HTTP device register、claim、claim 幂等、本人 list 与异账号 list 隔离。
3. 独立 Mobile/Desktop App grant 均 ready；HTTP enrollment 幂等；MCP discover/enroll/list 可用。
4. 异 owner 403、不同 App secret 409、无效 JWT 401。
5. 设备 session 返回 unclaimed/expiry；claim 后当前 session presence 返回 ready 且不披露 owner/expiry；重复 seq 409。
6. JWT 上传票据、真实对象 PUT、下载票据与 GET 字节一致；异账号对象 404；坏 Bearer 加 demo header 仍 401。
7. A 前后 runtime JSON 完全一致：boot-13826-18e8d5779a738870、seq 77、job downloaded、camera idle、homed。

成功测试设备：`smoke-device-27e0ac8ee164`；App：`smoke-mobile-27e0ac8ee164` 与 `smoke-desktop-27e0ac8ee164`。保留测试记录和测试对象便于审计；不保留或公布明文凭据。此前重试诊断产生的独立 smoke 记录亦保留。

## 现场修复

Mosquitto 2.0.22 对已绑定角色再次 addClientRole 返回 Internal error。不能把通用 Internal error 当成功；修复为已认证凭据探测后读取 getClient，确认精确 username/rolename，已存在则跳过，仅缺失时添加。新增精确匹配单测，实际 claim/enroll 重试通过。

命令验证：`go test ./...`、`go vet ./...`、`go test -race ./internal/deviceclaim ./internal/auth ./cmd/iot-server` 均通过；Docker vendor 模式构建通过。

## 边界与后续

这是 Cloud API 运行 ready，不代替 Desktop/SDK UI 联调。QR v1、DTO、PIN 刷新详见既有 device-onboarding-mvp spec。

User 角色和真实 admin 鉴权仍未落地；admin 是 loopback/dev-only。Community 资产检查仍使用固定 dev owner。Collab 正式 migration/部署待 review。本次不扩展业务 service 或订单库存。
