# 迁移记录：iot-server 与 deploy 迁入 maker-cloud（2026-11-03）

对应 iot-kit 决策 D20（`iot-kit/docs/design/decisions.md`）。

## 目录与模块路径

| 旧位置 | 新位置 |
|---|---|
| `iot-kit/iot-cloud/iot-server/main.go`、`main_test.go` | `services/iot/cmd/iot-server/` |
| `iot-kit/iot-cloud/iot-server/go.mod`、`go.sum` | `services/iot/go.mod`、`go.sum` |
| （新增） | `services/iot/internal/auth/`（鉴权适配层）、`services/iot/README.md` |
| `iot-kit/iot-cloud/deploy/**`（含被 gitignore 的 `.demo-env`、`secrets/broker_password.txt`） | `deploy/**` |
| `iot-kit/iot-cloud/cloud-sdk` | 不在本仓：已归 `iot-kit/sdk/cloud-sdk` |

- Go module：`github.com/xt-line/maker-kit/maker-cloud/services/iot`（`go 1.27.3`，依赖版本与原 iot-server 一致）。
- cloud-sdk：`require github.com/iot-kit/sdk/cloud-sdk v0.0.0`，`replace` 指向 `../../../../iot-kit/sdk/cloud-sdk`
  （临时桥接，待 cloud-sdk 打 tag 后改为版本 require）。要求 `xt-line/` 下 `iot-kit` 与 `maker-kit` 并列检出。
- 原 iot-server 没有 `internal/` 与迁移文件（schema 由 cloud-sdk 管理），故只迁入 main、测试与 go 文件。

## 部署变化

- 不变：容器名 `iot-server` / `iot-broker` / `iot-postgres` / `iot-seaweedfs`（及 `iot-seaweedfs-init`）；
  端口 1883、8080、5432、9000；`.demo-env` 变量名与凭据生成逻辑；compose project 名仍为 `deploy`，
  因此 volume（`deploy_pg-data` 等）原样复用，数据未清。
- 变化：
  - iot-server 镜像构建上下文为 `services/iot/`（`context: ../services/iot`，`dockerfile: ../../deploy/Dockerfile`）。
    cloud-sdk 经 `go mod vendor` 落在 `services/iot/vendor/`（已提交，提交 `514fa70`），Dockerfile 用 `-mod=vendor` 构建；
    go.mod 的 `replace` 仅供本地开发（vendor 模式不读取）。
  - Dockerfile 构建入口改为 `./cmd/iot-server`，产物路径 `/app/iot-server` 不变。
  - 对外名称：MCP server name `iot-cloud` → `iot`（sdk 提交 `%s`）；MQTT clientID 前缀 `iot-cloud-` 保持不动（兼容常量，改动等同协议变更）。
  - `demo-up.sh` 结尾提示的 E2E 路径与 `README-demo.md` 的 cloud-sdk 路径更新。
  - `maker-cloud/.gitignore` 增加 `deploy/secrets/*`（保留 `*.example`）与 `deploy/.demo-env`。
- 首次在新目录执行 `./demo-up.sh --lan` 时，broker/seaweedfs/iot-server 容器会因 bind mount 源路径变化被重建
  （postgres 未重建），volume 保留。

## 日常更新流程（cloud-sdk 改动 → re-vendor）

```sh
# 1. 在 iot-kit/sdk/cloud-sdk 修改并 go test ./... 通过，提交 sdk 仓
# 2. 重新 vendor
cd maker-kit/maker-cloud/services/iot
go mod vendor
go build ./... && go vet ./... && go test ./...
# 3. 审阅并提交 vendor 的 diff（只应包含 cloud-sdk 及其依赖变化），提交信息注明 sdk commit hash
git add -A vendor go.mod go.sum && git commit
# 4. 重建部署
cd ../../deploy && ./demo-up.sh --lan
```

cloud-sdk 打 tag 后：把 `replace` 删除、`require` 改为版本号，再 `go mod vendor`。

## 回滚：删除 vendor，恢复 replace 构建

```sh
cd maker-kit/maker-cloud
git rm -rq services/iot/vendor services/iot/.dockerignore
# deploy/docker-compose.yml: context 改回 ../../..，dockerfile 改回 maker-kit/maker-cloud/deploy/Dockerfile
# deploy/Dockerfile: 去掉 -mod=vendor，改回 COPY iot-kit/sdk/cloud-sdk 与 services/iot 两处（见提交 8260ff9 版本）
git checkout 8260ff9 -- deploy/Dockerfile deploy/Dockerfile.dockerignore deploy/docker-compose.yml
cd services/iot && go build ./...   # 经 replace 读取 ../../../../iot-kit/sdk/cloud-sdk
```
或直接 `git revert 514fa70`。

## 回滚路径

1. `iot-kit/iot-cloud`：从迁出前 commit `b2a2cd529817930fe4b0ddc95336708820066d81` 恢复
   （`git checkout b2a2cd5 -- cloud-sdk iot-server deploy`，再还原 README），cloud-sdk 的 import 路径改回
   `github.com/iot-kit/iot-cloud/cloud-sdk`。
2. `iot-kit/sdk`：反向 `git mv`（`app-sdk`、`common-sdk`、`device-ffi`、`device-sdk/rust` 移回 `crates/…`，
   `device-sdk/c` 移回 `c`），还原 `Cargo.toml` 与 ESP32 `idf_component` 路径；删除 `cloud-sdk/`。
3. 本仓：compose 指回旧目录——在 `iot-kit/iot-cloud/deploy` 下执行 `./demo-up.sh --lan`（project 名同为 `deploy`，
   容器名/端口/凭据/volume 不变）；`services/iot` 与 `deploy/` 可保留或 `git revert` 本次提交。
