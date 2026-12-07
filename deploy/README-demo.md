# maker-cloud 联调环境

> 本目录自 `iot-kit/iot-cloud/deploy` 迁入；下列命令均在 `maker-cloud/deploy/` 下执行，
> cloud-sdk 位于 `iot-kit/sdk/cloud-sdk`（相对本目录 `../../../iot-kit/sdk/cloud-sdk`）。

本目录的脚本把一个可跑真实 MQTT/PG/S3 的 dev 环境拉起来，并生成
`.demo-env`。业务默认端口仍只绑定 `127.0.0.1`。

dev compose 同时启动独立的 user PostgreSQL/user MCP 与 community PostgreSQL/community MCP。
公开用户列表默认在代码中关闭，
本 compose 通过 `USER_ADMIN_LIST_ENABLED=true` 显式开启，并仅把 `8081` 映射到宿主
`127.0.0.1`；IoT 管理页同理由 `IOT_ADMIN_ENABLED=true` 显式开启。

Qt Desktop 不为社区或对象 HTTP 端点提供默认值。启动 Desktop 的同一进程必须显式设置：

```sh
export CAVO_COMMUNITY_MCP_URL=http://127.0.0.1:8082
export CAVO_IOT_HTTP_URL=http://127.0.0.1:8080
export CAVO_IOT_OWNER_ID=demo-owner
```

公开 `work.list/get` 不需要 `CAVO_COMMUNITY_ACCESS_TOKEN`；发布、更新、删除及 `mine=true` 查询才需要
真实 user JWT。`demo-owner` 只用于本机对象 ticket，不是社区账号身份。缺少前两个 URL 时 Desktop 会保持
`unconfigured`，即使两个 cloud 服务都健康也不会加载作品或封面。

## 本机联调

### Electron 演示入口

Electron 的 `npm run demo` 可从任意工作目录调用以下入口。要求本机已有
`deploy` 项目部署，使用 Python 3.9+、Docker CLI 和本机 Docker Unix socket。

```sh
python3 /absolute/path/to/maker-cloud/deploy/desktop-demo-cloud.py
python3 /absolute/path/to/maker-cloud/deploy/desktop-demo-cloud.py --check --timeout 15
```

默认按依赖顺序检查 PostgreSQL、SeaweedFS、MQTT、User 8081、IoT 8080 和
Community 8082。运行中的容器只等待就绪。已有停止容器使用原 ID 执行
`docker start`，继承容器部署时的配置和数据卷。SeaweedFS 初始化容器的
`Exited (0)` 是成功状态。`--check` 仅运行检查，`--timeout` 设置单项启动及就绪
等待的秒数（默认 45）。实际 S3 探针使用 IoT 容器的 `IOT_S3_ENDPOINT`。
容器健康但签名 origin 不通时，检查会额外探测宿主机映射的 SeaweedFS，并报告两者的结果。
该入口适用于现有部署恢复。容器或数据卷缺失时由部署负责人恢复原配置和状态。

| 退出码 | 含义 |
| --- | --- |
| `0` | 所有必要服务通过就绪检查，Electron 可继续启动 |
| `2` | 参数校验失败 |
| `3` | Docker 或现有部署不可用，含容器身份、数据卷或历史对象存储初始化异常 |
| `4` | 待启动容器的宿主端口无法绑定 |
| `5` | 具体服务未就绪，或 `--check` 发现已停止的容器 |
| `6` | 指定现有容器 ID 的 `docker start` 失败或超时 |
| `130` | 操作者中断 |

### 桌面雕刻跨容器验收

从 maker-cloud 根目录运行。复用 [Studio 隔离联调入口](../services/studio/docs/contract.md)
准备宿主机的 User、CAM、正式 SDK worker，以及 Electron 已构建好的原生桥和 SDK 库。
另外为本机 Docker 架构准备 Linux 二进制。IoT 用
`CGO_ENABLED=0 GOOS=linux GOARCH=<arm64-or-amd64> go build -mod=vendor ./cmd/iot-server`，
虚拟面板用现有 Linux Rust 环境从 iot-kit 的 SDK workspace 构建
`cargo build --locked -p iot-device --features mqtt --example iot-panel`。
本地 Docker 需已有 `alpine:3.21.2`、`rust:1.99.1-bookworm` 和
Studio 联调入口使用的 PostgreSQL、SeaweedFS、Mosquitto 镜像。

```sh
python3 -B deploy/studio-lab.py \
  --user /absolute/path/to/host/user-service \
  --cam /absolute/path/to/host/cam-service \
  --worker /absolute/path/to/host/maker-cloud-cam-worker \
  --iot /absolute/path/to/linux/iot-server \
  --panel /absolute/path/to/linux/iot-panel \
  --desktop-smoke <本机可由Docker访问的私有LAN-IPv4>
```

命令使用桌面现有的 `AssetService` 和 `NativeDeviceTransport`，在 Node 中
读取正式 SDK 生成的桌面板面雕刻样件。只对指定私有网卡开启临时 S3
转发。Docker 中的 IoT 与 C 虚拟设备共用网络命名空间，SeaweedFS 在另一
容器。App 通过宿主映射接入同一个 broker，设备通过 Docker DNS 接入。
App 和设备各自使用同一签名 origin，设备收到原样 GET URL。全部容器和临时端口随命令清理。

成功行列出票据和对象 PUT/GET 的 HTTP 状态、产物 SHA-256 和大小，以及
同一 `runtime_id/job_id` 的下载、装载、回零、运行和终态序号。虚拟设备
还必须拒绝缺 guard、未回零和使用旧就绪序号的启动请求。正式启动发回
`device.job.state.readiness.ready_seq` 的原始字符串及同次状态的
`runtime_id/job_id`。Cloud relay 路由 Frame，状态及启动判定由设备返回。
这条记录可作为后续断 Cloud/OSS 的 LAN 验收对照。复用同一件
`deploy/fixtures/studio-cam/tabletop.cavo`，比较产物摘要与设备回执。

失败行区分 `upload_ticket/download_ticket`、`object_put/object_get`、
`mqtt_*` 和 `device_*` 阶段。签发 HTTP 拒绝先核用户授权和对象归属。对象请求
失败核对签名 origin 的 DNS、路由和 HTTP 状态。收到下载接受回执但没有
`downloaded` 时，按同一作业查看设备 `job_download_failed` 的阶段、
错误码和 HTTP 状态。保留状态码、阶段、字节数、摘要和作业序号，
日志和回执省略签名 URL、对象授权头和身份凭据。

### 首次部署与手动联调

前置：`docker`、`docker-compose`、`curl`、`openssl`。本项目使用独立的
`docker-compose` 命令，不依赖 `docker compose` 子命令。

```sh
# 纯逻辑测试不依赖容器
(cd ../../../iot-kit/sdk/cloud-sdk && go test ./...)

./demo-up.sh
source .demo-env

# 管理页（账号登录尚未接入；写入范围固定为 demo-owner）
open http://127.0.0.1:8080/admin/

# 容器集成测试；串行避免多个测试共用 PG/broker 时互相干扰
(cd ../../../iot-kit/sdk/cloud-sdk && go test -p 1 -count=1 ./binding ./channel ./objectstore/s3store ./relay)

# 真实 MQTT 云居中闭环
(cd ../../../iot-kit/sdk/cloud-sdk && go test -p 1 -count=1 -run '^TestMQTTEndToEndFrameRoundTrip$' ./relay)
```

停止容器但保留 PostgreSQL、dynsec、SeaweedFS 数据：

```sh
./demo-down.sh
```

`demo-up.sh` 可重复执行：固定的 `app:A`、`app:B`、`device:A`、`device:camera-A` principal 会被
幂等更新，已有 volume 不清空。`.demo-env` 权限为 `600` 且已被 gitignore。

新设备注册/认领由 compose 显式开启，但仍只经宿主 loopback 暴露。HTTP 入口为
`/v1/device-registrations`、`/v1/device-claims`、`/v1/device-list`、
`/v1/device-sessions`、`/v1/device-presence`，同功能 MCP 位于 `/devices/mcp`。
它使用与 community 相同的 user Ed25519 验签公钥，但 owner 只取 JWT `sub`，不使用
`CAVO_IOT_OWNER_ID`。完整安全与幂等契约见
`../services/iot/docs/spec/device-onboarding-mvp.md`。
首次启动会创建独立 `maker_user` 数据卷并执行现有
`services/user/migrations/0001_accounts.sql`；已有数据卷不会被清空。user 的 dev 签名
私钥优先取调用方 `USER_SIGNING_PRIVATE_KEY`，否则由 `demo-up.sh` 只在当前进程内临时生成，
经环境传给 Compose，不写文件、不写 `.demo-env`、不打印。
脚本只在内存中由同一私钥导出 Ed25519 公钥并注入 community；community 不接触 user 私钥。
首次启动另建 `community-pg-data`，已有卷由 community-service 启动时执行 additive/idempotent 迁移。

脚本还会在 `demo-owner` 下幂等准备 main device `A`、camera `camera-A`、App `A` 和双向 grant。
camera 是独立 MQTT principal，但与主设备同 owner；不会建立 `demo-owner` 与真实 JWT user 的正式映射。

管理页的数据语义：

- 用户来自 `services/user` 的 `account.list_public_users` MCP，只含
  `user_id/name/display_name`；服务不可达显示“用户服务未连接”，连接成功但无记录才显示空。
- 设备、App 与授权来自 IoT `core.Service`，归属字段是 opaque IoT owner。
- `demo-owner` 是 dev-only 可信 owner，不代表任何账号用户；本轮不建立登录或身份映射。
- community 发布者仍来自真实 user JWT `sub`；共享 `demo-owner` 只表示一期资产空间。
- 页面可绑定新设备、创建/替换双向授权、撤销授权；不提供跨 owner 改归属、删账号或重置。

若不使用 compose，三个服务的最小本机配置如下（密钥与数据库凭据用调用方环境提供）：

```sh
(cd ../services/user && \
  USER_ENV=dev \
  USER_LISTEN_ADDR=127.0.0.1:8081 \
  USER_DATABASE_URL='postgres://...' \
  USER_SIGNING_PRIVATE_KEY="$USER_SIGNING_PRIVATE_KEY" \
  USER_ADMIN_LIST_ENABLED=true \
  go run ./cmd/user-service)

(cd ../services/community && \
  COMMUNITY_LISTEN_ADDR=127.0.0.1:8082 \
  COMMUNITY_DATABASE_URL='postgres://...' \
  COMMUNITY_VERIFICATION_PUBLIC_KEY="$COMMUNITY_VERIFICATION_PUBLIC_KEY" \
  COMMUNITY_ASSET_API_URL=http://127.0.0.1:8080 \
  COMMUNITY_ASSET_OWNER_ID=demo-owner \
  COMMUNITY_ARTIFACT_TICKET_TOKEN_FILE=../../deploy/secrets/community_artifact_ticket_token.txt \
  go run ./cmd/community-service)

# 仅在停掉旧 iot-server 后做单实例替换；不得与共享 broker 上的旧 relay 并行运行。
(cd ../services/iot && \
  IOT_ENV=dev \
  IOT_HTTP_ADDR=127.0.0.1:8080 \
  IOT_ADMIN_ENABLED=true \
  IOT_ADMIN_USER_MCP_URL=http://127.0.0.1:8081 \
  IOT_DATABASE_URL="$IOT_TEST_DATABASE_URL" \
  IOT_BROKER_URL="$IOT_TEST_BROKER_URL" \
  IOT_BROKER_USERNAME="$IOT_TEST_CLOUD_USER" \
  IOT_BROKER_PASSWORD_FILE=../../deploy/secrets/broker_password.txt \
  IOT_COMMUNITY_ARTIFACT_OWNER_ID=demo-owner \
  IOT_COMMUNITY_ARTIFACT_TOKEN_FILE=../../deploy/secrets/community_artifact_ticket_token.txt \
  IOT_S3_ENDPOINT="$IOT_TEST_S3_ENDPOINT" \
  IOT_S3_BUCKET="$IOT_TEST_S3_BUCKET" \
  IOT_S3_PATH_STYLE=true \
  go run ./cmd/iot-server)
```

不设置 `IOT_ADMIN_ENABLED=true` 时，`/admin` 与 `/admin/mcp` 均不挂载。

## 局域网设备联调

```sh
./demo-up.sh --lan
source .demo-env
```

`--lan` 只把 Mosquitto 覆盖为 `0.0.0.0:1883`，并在 `.demo-env` 写入：

```sh
IOT_DEMO_LAN_IP
IOT_DEMO_BROKER_LAN_URL
```

未显式设置 `IOT_DEMO_LAN_IP` 时，LAN 地址由 `demo-up.sh --lan` 每次运行时动态探测，
不是永久配置。Mac 换网、DHCP 地址变化或网络接口切换后，必须先清除或更新旧的显式覆盖，
再执行 `./demo-up.sh --lan` 并重新 `source .demo-env`；不要把某次观测到的 IP 或 broker URL
写死到仓库、脚本或设备长期配置中。

`IOT_S3_ENDPOINT` 同时用于 IoT 内部访问和签名 URL。它必须从签名服务、
App 及每个设备网络都可达。Docker 内部服务名只适用于全部调用方共享
Docker DNS 的拓扑。跨主机用各方都能解析和访问的固定 DNS，或显式配置
当前可达的主机地址。端点变更由部署方更新 IoT 容器原配置，保留现有
身份、数据库、存储卷及 broker，再重新签发票据。已签发 URL 始终按原样使用。

Mac 防火墙若弹出网络访问提示，只放行 Docker 的局域网入站连接。ESP32 只支持
2.4 GHz Wi-Fi；设备与 Mac 必须在同一 LAN，且路由器不得开启客户端隔离。

这是 dev-only 明文 MQTT 暴露，仅用于受控局域网。禁止把 `--lan` 配置用于生产；
生产的 8883/mqtts、证书和访问控制由部署层提供。

## 凭据边界

- `app:A`、`app:B`、`device:A`、`device:camera-A` 密码首次运行时随机生成；环境变量优先于
  `.demo-env`，`.demo-env` 优先于新随机值。
- cloud principal 密码读取 `secrets/broker_password.txt`；文件缺失时创建
  dev 占位密码。秘密不进入仓库。
- user Ed25519 私钥只经 `USER_SIGNING_PRIVATE_KEY` 环境注入；`demo-up.sh` 的缺省 dev key
  只存在于当前进程与 Compose 子进程，不落盘。
- community 只接收由该私钥即时导出的 Ed25519 公钥；MCP 只映射 `127.0.0.1:8082`。
- community 严格发布/更新经 `COMMUNITY_ASSET_API_URL` 复用现有 file download ticket，实际核对对象
  MIME、字节数与 SHA-256；demo owner 明确为 `demo-owner`，不代表生产身份映射。
- `community_artifact_ticket_token.txt` 仅在 Community 与 IoT 容器间共享，用于已登记公共 artifact 的
  内部短期 GET 签发；不写入 `.demo-env`、不传给 Studio 客户端，也不替代用户 JWT。
- dynsec admin 只存在于 Mosquitto 容器环境，不进入 cloud 业务核。
- HTTP/MCP 仍只监听 `127.0.0.1:8080`，LAN 覆盖不会改变这一点。
- user MCP 只映射 `127.0.0.1:8081`；管理页 URL 为 `http://127.0.0.1:8080/admin/`。

## 导入 Studio 范例

导入器读取 maker-desktop 的独立 `example/proj/` 数据，生成确定性工程 ZIP 与真实 PNG cover，走现有
upload ticket 和 `work.publish`。范例内容不写进 community 迁移或 Studio UI。JWT 可直接经
`COMMUNITY_SEED_TOKEN` 注入，也可只在进程内用 seed 账号登录/注册；密码与 token 不打印、不落库外文件：

```sh
cd ../services/community
COMMUNITY_SEED_EXAMPLES_ROOT=../../../desktop-studio/example/proj \
COMMUNITY_SEED_USER_NAME='<dev seed account>' \
COMMUNITY_SEED_USER_PASSWORD='<temporary password>' \
go run ./cmd/community-seed
```

重复运行会按标题、描述和两类产物摘要识别已导入版本，不重复创建 Work。

已由 maker-desktop SDK 导出的单个工程包使用 handoff JSON 入库，避免重新压缩或重新渲染产物：

```sh
cd ../services/community
COMMUNITY_SEED_PACKAGE_HANDOFF='/path/to/handoff.json' \
COMMUNITY_SEED_USER_NAME='<dev seed account>' \
COMMUNITY_SEED_USER_PASSWORD='<temporary password>' \
go run ./cmd/community-seed
```

该入口只接受精确的 `project(application/zip, format_version>0) + thumbnail(image/png)`；发布前会核对
handoff 大小与 SHA-256、ZIP 路径安全、manifest 版本/标题、scene、全部内容寻址 asset、内嵌 canonical
cover 与外部 PNG。发布固定为 `category=furniture`，并用同一组对象引用重复调用 `work.publish`，只有两次
返回相同 Work ID 才成功。只读复核可追加 `COMMUNITY_SEED_VERIFY_ONLY=1`。

### 导入精选灵感物料

`services/community/seed/curated-v1/` 是与代码解耦的精选物料包。每条都保留逐资产来源、作者、
CC0 1.0 URL/版本、下载日期、原始文件 SHA-256、真实尺寸和修改说明。它们只有 `thumbnail`，明确是
灵感/素材而非可编辑工程；Studio 不得对缺少 `project` 的条目显示“打开工程”。先做离线校验：

```sh
cd ../services/community
COMMUNITY_SEED_CURATED_MANIFEST=seed/curated-v1/manifest.json \
COMMUNITY_SEED_DRY_RUN=1 \
go run ./cmd/community-seed
```

校验通过后，用与工程范例相同的环境变量提供本机 seed 账号，再运行：

```sh
COMMUNITY_SEED_CURATED_MANIFEST=seed/curated-v1/manifest.json \
COMMUNITY_SEED_USER_NAME='<dev seed account>' \
COMMUNITY_SEED_USER_PASSWORD='<temporary password>' \
go run ./cmd/community-seed
```

重复运行会按标题、描述和缩略图摘要收敛，不重复创建条目。metadata-capable 服务上的新导入使用确定性
`client_publish_id`、结构化分类与来源署名，并以严格 thumbnail-only inspiration 形状发布；服务端仍会
读取对象并核对 MIME、大小和 SHA-256，不会把图片冒充工程。当前运行的旧镜像不支持该新形状，未获
单服务部署许可前不得再次执行 live import；已有 40 条作品不需要重灌。

无需账号、只读确认 manifest 中每条都已经存在：

```sh
COMMUNITY_SEED_CURATED_MANIFEST=seed/curated-v1/manifest.json \
COMMUNITY_SEED_VERIFY_ONLY=1 \
go run ./cmd/community-seed
```

只读核验当前社区和对象字节时，不需要账号：

```sh
COMMUNITY_SEED_AUDIT_ONLY=1 go run ./cmd/community-seed
```

### 分类元数据迁移与精确回填

`0004_work_metadata.sql` 只增加 nullable 分类、用途与来源署名列及索引。迁移后的旧行读取为
`uncategorized + unknown`。`services/community/seed/metadata-backfill-v1.json` 含 37 条经 review 的精确
映射；每条同时匹配标题、描述和完整 artifact kind/SHA-256 集合，不按标题前缀猜测。

回填工具默认开启 serializable 事务并回滚，只报告匹配计划；不会自动执行 schema migration：

```sh
COMMUNITY_METADATA_BACKFILL_DATABASE_URL='<isolated-or-approved-database-url>' \
COMMUNITY_METADATA_BACKFILL_PLAN=seed/metadata-backfill-v1.json \
go run ./cmd/community-metadata-backfill
```

只有经过独立部署授权后才可追加 `COMMUNITY_METADATA_BACKFILL_APPLY=1` 提交。任一条匹配为 0/多行、
已存在元数据冲突或同一 Work 被重复命中时，整个事务失败；不会改发布者、artifact 或 legacy 未匹配行。

Wayfair 署名勘误使用独立计划与命令，不放宽通用元数据回填规则。命令同时锁定 Work ID、分类、用途、
完整 artifact kind/SHA-256 集合和原署名；默认只读回滚，只有显式设置 apply 才更新
`source_attribution`：

```sh
COMMUNITY_ATTRIBUTION_CORRECTION_DATABASE_URL='<approved-database-url>' \
COMMUNITY_ATTRIBUTION_CORRECTION_PLAN=seed/attribution-correction-2026-11-wayfair.json \
go run ./cmd/community-attribution-correction
```

核对 dry-run 结果后追加 `COMMUNITY_ATTRIBUTION_CORRECTION_APPLY=1`。重复执行会报告 unchanged；任何守卫不匹配
都会回滚整批，不修改标题、描述、发布者、分类、用途或 artifact。

## Browser Frame transport: opt-in IoT-only update

`docker-compose.browser.yml` is a small overlay for the existing deployment.
It changes only the IoT image and the two browser transport options. It does
not configure a new broker, account service, network, database or storage.
Review the resolved configuration against the running container before use;
do not print `docker compose config` or container environment because they
contain credentials. The current protected resolver override preserves
the actual S3/broker endpoints and signing keys and must remain in the command.

`browser-iot.py` resolves only IoT from the existing base and protected
resolver override in memory. This avoids requiring a User signing private key
just to interpolate an unused service. It checks all environment names/values,
mounts, ports, networks and restart policy against the running IoT container,
outputs no credential values, and preserves literal dollar signs in secrets.
It uses the installed standalone `docker-compose` command. By default it only
checks; it never writes a resolved configuration or credentials to disk.

Review the immutable candidate, then after the deployment owner authorizes
the switch, run from `deploy/`:

```sh
python3 browser-iot.py --image 'sha256:<reviewed-candidate-id>'
python3 browser-iot.py --image 'sha256:<reviewed-candidate-id>' --apply
```

Only `iot-server` is replaced. Its HTTP/file-ticket/relay connections briefly
disconnect; already-running device work is not cancelled. User, Community,
Shop, broker, PostgreSQL and object storage stay running. Community ticket
requests may be temporarily unavailable while IoT restarts. The image adds no
schema or migration. Reconnect clients must synchronize authoritative device
state before allowing actions.

Check IoT `/healthz`, then the same-origin WS Upgrade, first-message auth and
one fixture Frame/response. Wrong JWT/App/secret or an unlisted origin must
remain rejected. Check public Community artifact resolution as an existing
downstream dependency. Do not send home/start to a real device for this check.

Rollback uses `python3 browser-iot.py --image 'sha256:<previous-image-id>'
--disable --apply` and the same original protected configuration. It replaces
only IoT again and requires no
data rollback. Keep the previous image until acceptance. This overlay does not
start CAM; the independent loopback CAM command is in `services/cam/README.md`.

### Correct an unreachable S3 signing origin

Use the same deployment guard with `--expect-s3-endpoint` (live origin) and
`--s3-endpoint` (replacement). Pass the running IoT image ID. The check
resolves the forward and rollback configurations. It requires exactly one
environment difference, `IOT_S3_ENDPOINT`, and verifies the existing mounts,
ports, network, restart policy and Browser settings.

Run from `deploy/` after checking the replacement origin from IoT and its
clients. Add `--apply` only for the scheduled switch.

```sh
python3 browser-iot.py --image "$iot_image_id" \
  --expect-s3-endpoint "$previous_s3_origin" --s3-endpoint "$candidate_s3_origin"
```

To restore the original settings with the replacement container present,
swap the endpoints and add `--apply`. A rollback to an unreachable origin
restores the configuration and brings back the earlier ticket failure.

```sh
python3 browser-iot.py --image "$iot_image_id" \
  --expect-s3-endpoint "$candidate_s3_origin" --s3-endpoint "$previous_s3_origin" --apply
```

Check IoT health and mint fresh public PNG and JPEG cover tickets. Fetch
each URL verbatim and compare media type, byte count and SHA-256 to the
registered artifact. A Tablet debug build using HTTP must allow the exact
origin in `CAVO_ASSET_DOWNLOAD_ORIGIN`. Report the results without ticket
URLs or credentials.
