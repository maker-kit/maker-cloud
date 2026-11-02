# Collab PostgreSQL 集成测试报告

- 执行时间：2026-11-02 20:48:01 CST
- 仓库：`maker-kit/maker-cloud`
- 测试：`TestPgSyncRepositoryIntegration`
- Docker Server：29.5.2
- PostgreSQL：16.10（`postgres:16.10-alpine`）
- 容器：`collab-test-postgres`
- 主机端口：`127.0.0.1:55433`，未使用已有的 `5432` 或 `55432`

## 容器启动

启动命令：

```bash
docker run -d \
  --name collab-test-postgres \
  -e POSTGRES_USER=collab \
  -e POSTGRES_PASSWORD=collab_test_password \
  -e POSTGRES_DB=postgres \
  -p 127.0.0.1:55433:5432 \
  postgres:16.10-alpine
```

容器 ID：

```text
22f30ceb0fec7c8b22cbeb72d3456448e5de9108f0462e483563ff6b69aa559a
```

就绪检查命令与输出：

```bash
docker exec collab-test-postgres pg_isready -U collab -d postgres
```

```text
/var/run/postgresql:5432 - accepting connections
```

容器端口和状态：

```bash
docker inspect --format 'name={{.Name}} image={{.Config.Image}} status={{.State.Status}} started={{.State.StartedAt}} port={{range $p, $bindings := .NetworkSettings.Ports}}{{$p}}={{range $bindings}}{{.HostIp}}:{{.HostPort}}{{end}}{{end}}' collab-test-postgres
```

```text
name=/collab-test-postgres image=postgres:16.10-alpine status=running started=2026-11-02T12:45:52.71837614Z port=5432/tcp=127.0.0.1:55433
```

## 创建测试数据库

命令：

```bash
docker exec -e PGPASSWORD=collab_test_password collab-test-postgres \
  psql -U collab -d postgres -v ON_ERROR_STOP=1 \
  -c 'CREATE DATABASE collab_test;'
```

完整输出：

```text
CREATE DATABASE
```

## 连接串

```text
postgres://collab:collab_test_password@127.0.0.1:55433/collab_test?sslmode=disable
```

## 集成测试

在 `services/collab` 下执行：

```bash
GOCACHE=/private/tmp/codex-collab-go-cache \
GOPROXY=off \
COLLAB_TEST_DATABASE_URL='postgres://collab:collab_test_password@127.0.0.1:55433/collab_test?sslmode=disable' \
go test -v -count=1 \
  -run '^TestPgSyncRepositoryIntegration$' \
  ./internal/syncobj/pgrepo
```

完整输出：

```text
=== RUN   TestPgSyncRepositoryIntegration
--- PASS: TestPgSyncRepositoryIntegration (0.05s)
PASS
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj/pgrepo	0.401s
```

结果为 `PASS`，不是 `SKIP`。测试实际连接了独立容器中的 PostgreSQL，执行了临时 schema 建表、Create 冲突映射、FindOwned/ListByOwner 归属隔离、CAS 冲突/无权/成功路径，以及两个连接并发 CAS 时恰一成功一冲突且最终版本只增加 1 的断言。

第一次执行发生在工具网络沙箱内，Go 无法连接本机端口，测试未进入数据库逻辑。该次输出如下：

```text
=== RUN   TestPgSyncRepositoryIntegration
    pg_repository_integration_test.go:39: 创建测试 schema 失败: failed to connect to `user=collab database=collab_test`: 127.0.0.1:55433 (127.0.0.1): dial error: dial tcp 127.0.0.1:55433: connect: operation not permitted
--- FAIL: TestPgSyncRepositoryIntegration (0.00s)
FAIL
FAIL	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj/pgrepo	0.838s
FAIL
```

随后使用同一连接串在允许访问本机网络的条件下重跑，得到上面的 `PASS` 结果。因此该沙箱失败不属于代码或 PostgreSQL 测试失败。

## 全量验证

在 `services/collab` 下，将集成测试连接串注入全量测试：

```bash
GOCACHE=/private/tmp/codex-collab-go-cache \
GOPROXY=off \
COLLAB_TEST_DATABASE_URL='postgres://collab:collab_test_password@127.0.0.1:55433/collab_test?sslmode=disable' \
go test -count=1 ./...
```

完整输出：

```text
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/cmd/collab-service	1.556s
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/config	0.664s
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/facade	2.286s
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj	2.938s
ok  	github.com/xt-line/maker-kit/maker-cloud/services/collab/internal/syncobj/pgrepo	0.996s
```

其他静态验证均通过且无输出：

```bash
GOCACHE=/private/tmp/codex-collab-go-cache GOPROXY=off go build ./...
GOCACHE=/private/tmp/codex-collab-go-cache GOPROXY=off go vet ./...
```

## 清理

```bash
docker stop collab-test-postgres
docker rm collab-test-postgres
docker ps -a --filter name='^/collab-test-postgres$' \
  --format 'table {{.Names}}\t{{.Image}}\t{{.Status}}'
```

清理输出：

```text
collab-test-postgres
collab-test-postgres
NAMES     IMAGE     STATUS
```

最终状态：`collab-test-postgres` 已停止并删除，没有遗留容器；原有 `5432` 和 `55432` 端口上的容器未被修改。
