# iot 联调环境

> 本目录自 `iot-kit/iot-cloud/deploy` 迁入；下列命令均在 `maker-cloud/deploy/` 下执行，
> cloud-sdk 位于 `iot-kit/sdk/cloud-sdk`（相对本目录 `../../../iot-kit/sdk/cloud-sdk`）。

本目录的脚本把一个可跑真实 MQTT/PG/S3 的 dev 环境拉起来，并生成
`.demo-env`。业务默认端口仍只绑定 `127.0.0.1`。

## 本机联调

前置：`docker`、`docker-compose`、`curl`、`openssl`。本项目使用独立的
`docker-compose` 命令，不依赖 `docker compose` 子命令。

```sh
# 纯逻辑测试不依赖容器
(cd ../../../iot-kit/sdk/cloud-sdk && go test ./...)

./demo-up.sh
source .demo-env

# 容器集成测试；串行避免多个测试共用 PG/broker 时互相干扰
(cd ../../../iot-kit/sdk/cloud-sdk && go test -p 1 -count=1 ./binding ./channel ./objectstore/s3store ./relay)

# 真实 MQTT 云居中闭环
(cd ../../../iot-kit/sdk/cloud-sdk && go test -p 1 -count=1 -run '^TestMQTTEndToEndFrameRoundTrip$' ./relay)
```

停止容器但保留 PostgreSQL、dynsec、SeaweedFS 数据：

```sh
./demo-down.sh
```

`demo-up.sh` 可重复执行：固定的 `app:A`、`app:B`、`device:A` principal 会被
幂等更新，已有 volume 不清空。`.demo-env` 权限为 `600` 且已被 gitignore。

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

Mac 防火墙若弹出网络访问提示，只放行 Docker 的局域网入站连接。ESP32 只支持
2.4 GHz Wi-Fi；设备与 Mac 必须在同一 LAN，且路由器不得开启客户端隔离。

这是 dev-only 明文 MQTT 暴露，仅用于受控局域网。禁止把 `--lan` 配置用于生产；
生产的 8883/mqtts、证书和访问控制由部署层提供。

## 凭据边界

- `app:A`、`app:B`、`device:A` 密码首次运行时随机生成；环境变量优先于
  `.demo-env`，`.demo-env` 优先于新随机值。
- cloud principal 密码读取 `secrets/broker_password.txt`；文件缺失时创建
  dev 占位密码。秘密不进入仓库。
- dynsec admin 只存在于 Mosquitto 容器环境，不进入 cloud 业务核。
- HTTP/MCP 仍只监听 `127.0.0.1:8080`，LAN 覆盖不会改变这一点。
