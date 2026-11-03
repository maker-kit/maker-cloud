# iot-server 镜像：多阶段构建，锁定 Go 1.27.3（需求 11.1 / 11.6）。
#
# 构建上下文 = xt-line/（工作区根，见 docker-compose.yml），由 Dockerfile.dockerignore
# 收窄为 iot-kit/sdk/cloud-sdk 与 maker-kit/maker-cloud/services/iot 两处。
# services/iot/go.mod 用 replace 指向 ../../../../iot-kit/sdk/cloud-sdk，镜像内保持同样的
# 相对布局（cloud-sdk 尚未发版）。本机无 buildx，故不用 additional_contexts。
# CGO 关闭，产物为静态二进制。

# —— 构建阶段 ——
FROM golang:1.27.3-alpine AS build
WORKDIR /src

COPY iot-kit/sdk/cloud-sdk/ ./iot-kit/sdk/cloud-sdk/
COPY maker-kit/maker-cloud/services/iot/ ./maker-kit/maker-cloud/services/iot/

WORKDIR /src/maker-kit/maker-cloud/services/iot
ENV CGO_ENABLED=0
RUN go build -trimpath -o /out/iot-server ./cmd/iot-server

# —— 运行阶段 ——
# 明确 patch tag；发布时同时记录 digest（需求 11.6）。
FROM alpine:3.21.2
RUN adduser -D -u 10001 iot
WORKDIR /app
COPY --from=build /out/iot-server /app/iot-server
USER iot

# HTTP 管理面 + MCP + healthz 端口（与 IOT_HTTP_ADDR 对齐）。
EXPOSE 8080

ENTRYPOINT ["/app/iot-server"]
