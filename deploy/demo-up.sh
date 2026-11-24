#!/bin/sh
# 启动 maker-cloud 联调环境，生成可 source 的测试环境并 provisioning app/main/camera principal。
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
COMPOSE_FILE="$SCRIPT_DIR/docker-compose.yml"
LAN_COMPOSE_FILE="$SCRIPT_DIR/docker-compose.lan.yml"
ENV_FILE="$SCRIPT_DIR/.demo-env"
SECRET_FILE="$SCRIPT_DIR/secrets/broker_password.txt"
ADMIN_SECRET_FILE="$SCRIPT_DIR/secrets/broker_admin_password.txt"
COMMUNITY_ARTIFACT_SECRET_FILE="$SCRIPT_DIR/secrets/community_artifact_ticket_token.txt"

USE_LAN=0
case "${1:-}" in
    "")
        ;;
    --lan)
        USE_LAN=1
        ;;
    -h|--help)
        cat <<'EOF'
用法: deploy/demo-up.sh [--lan]

  --lan   额外把 Mosquitto 暴露到 0.0.0.0:1883，供同一局域网设备联调。
          dev-only；PostgreSQL、HTTP/MCP 仍只绑定本机；S3 在 dev compose 中对局域网开放。
EOF
        exit 0
        ;;
    *)
        echo "demo-up: unknown argument: $1" >&2
        echo "usage: deploy/demo-up.sh [--lan]" >&2
        exit 2
        ;;
esac
[ "$#" -le 1 ] || {
    echo "usage: deploy/demo-up.sh [--lan]" >&2
    exit 2
}

require_command() {
    command -v "$1" >/dev/null 2>&1 || {
        echo "demo-up: required command not found: $1" >&2
        exit 1
    }
}

require_command docker-compose
require_command docker
require_command curl
require_command openssl

umask 077
trap 'rm -f "${TMP_SECRET:-}" "${TMP_ADMIN_SECRET:-}" "${TMP_ENV:-}"' EXIT HUP INT TERM

load_saved_env_if_unset() {
    name="$1"
    eval "[ \"\${$name+x}\" = x ]" && return 0
    [ -f "$ENV_FILE" ] || return 0
    value=$(sh -c 'set -a; . "$1" >/dev/null 2>&1; eval "printf %s \"\${$2-}\""' sh "$ENV_FILE" "$name")
    [ -z "$value" ] || export "$name=$value"
}

generate_password() {
    openssl rand -hex 24
}

validate_no_newline() {
    name="$1"
    value="$2"
    case "$value" in
        *'
'*)
            echo "demo-up: $name must not contain a newline" >&2
            exit 2
            ;;
    esac
}

detect_lan_ip() {
    if [ -n "${IOT_DEMO_LAN_IP:-}" ]; then
        printf '%s' "$IOT_DEMO_LAN_IP"
        return 0
    fi
    if [ "$(uname -s)" = "Darwin" ]; then
        iface=$(route -n get default 2>/dev/null | awk '/interface:/{print $2; exit}')
        if [ -n "$iface" ]; then
            ipconfig getifaddr "$iface" 2>/dev/null && return 0
        fi
        return 1
    fi
    if command -v ip >/dev/null 2>&1; then
        iface=$(ip route show default 2>/dev/null | awk '/default/{print $5; exit}')
        if [ -n "$iface" ]; then
            ip -4 -o addr show dev "$iface" 2>/dev/null | awk '{split($4,a,"/"); print a[1]; exit}' | grep .
            return
        fi
    fi
    return 1
}

compose() {
    if [ "$USE_LAN" -eq 1 ]; then
        (
            cd "$SCRIPT_DIR"
            docker-compose -f "$COMPOSE_FILE" -f "$LAN_COMPOSE_FILE" --profile dev "$@"
        )
    else
        (
            cd "$SCRIPT_DIR"
            docker-compose -f "$COMPOSE_FILE" --profile dev "$@"
        )
    fi
}

wait_for_broker() {
    attempt=0
    while [ "$attempt" -lt 60 ]; do
        if docker exec iot-broker sh -c '
            client=$(mosquitto_ctrl -h 127.0.0.1 -p 1883 \
                -u "$MOSQUITTO_ADMIN_USER" -P "$MOSQUITTO_ADMIN_PASSWORD" \
                dynsec getClient cloud 2>&1) || exit 1
            case "$client" in
                *"Client not found"*) exit 1 ;;
            esac
            role=$(mosquitto_ctrl -h 127.0.0.1 -p 1883 \
                -u "$MOSQUITTO_ADMIN_USER" -P "$MOSQUITTO_ADMIN_PASSWORD" \
                dynsec getRole cloud 2>&1) || exit 1
            case "$role" in
                *"Role not found"*) exit 1 ;;
            esac
        ' >/dev/null 2>&1; then
            return 0
        fi
        attempt=$((attempt + 1))
        sleep 1
    done
    echo "demo-up: broker/dynsec did not become ready in 60s" >&2
    docker logs --tail 80 iot-broker >&2 || true
    exit 1
}

wait_for_server() {
    attempt=0
    while [ "$attempt" -lt 90 ]; do
        if curl -fsS --max-time 2 http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
            return 0
        fi
        attempt=$((attempt + 1))
        sleep 1
    done
    echo "demo-up: iot-server /healthz did not become ready in 90s" >&2
    docker logs --tail 100 iot-server >&2 || true
    exit 1
}

wait_for_community() {
    attempt=0
    while [ "$attempt" -lt 90 ]; do
        if curl -fsS --max-time 2 http://127.0.0.1:8082/healthz >/dev/null 2>&1; then
            return 0
        fi
        attempt=$((attempt + 1))
        sleep 1
    done
    echo "demo-up: community-service /healthz did not become ready in 90s" >&2
    docker logs --tail 100 maker-community-service >&2 || true
    exit 1
}

provision_principal() {
    kind="$1"
    id="$2"
    password="$3"
    printf '%s\n' "$password" |
        docker exec -i iot-broker /mosquitto/dynsec/provision-principal.sh "$kind" "$id" -
}

ensure_iot_resource() {
    method="$1"
    path="$2"
    body="$3"
    status=$(curl -sS --max-time 5 -o /dev/null -w '%{http_code}' \
        -X "$method" \
        -H 'X-Iot-Owner-Id: demo-owner' \
        -H 'Content-Type: application/json' \
        --data "$body" \
        "http://127.0.0.1:8080$path")
    case "$status" in
        200|201|409) return 0 ;;
        *)
            echo "demo-up: $method $path failed with HTTP $status" >&2
            exit 1
            ;;
    esac
}

mkdir -p "$SCRIPT_DIR/secrets"
if [ ! -f "$SECRET_FILE" ]; then
    TMP_SECRET=$(mktemp "$SCRIPT_DIR/secrets/.broker_password.XXXXXX")
    printf '%s\n' "dev-cloud-pass" >"$TMP_SECRET"
    chmod 600 "$TMP_SECRET"
    mv "$TMP_SECRET" "$SECRET_FILE"
    TMP_SECRET=
fi
chmod 600 "$SECRET_FILE"
MOSQUITTO_ADMIN_PASSWORD="${MOSQUITTO_ADMIN_PASSWORD:-dev-admin-pass}"
export MOSQUITTO_ADMIN_PASSWORD
TMP_ADMIN_SECRET=$(mktemp "$SCRIPT_DIR/secrets/.broker_admin_password.XXXXXX")
printf '%s\n' "$MOSQUITTO_ADMIN_PASSWORD" >"$TMP_ADMIN_SECRET"
chmod 600 "$TMP_ADMIN_SECRET"
mv "$TMP_ADMIN_SECRET" "$ADMIN_SECRET_FILE"
TMP_ADMIN_SECRET=
chmod 600 "$ADMIN_SECRET_FILE"
if [ ! -f "$COMMUNITY_ARTIFACT_SECRET_FILE" ]; then
    TMP_COMMUNITY_ARTIFACT_SECRET=$(mktemp "$SCRIPT_DIR/secrets/.community_artifact_ticket_token.XXXXXX")
    generate_password >"$TMP_COMMUNITY_ARTIFACT_SECRET"
    chmod 600 "$TMP_COMMUNITY_ARTIFACT_SECRET"
    mv "$TMP_COMMUNITY_ARTIFACT_SECRET" "$COMMUNITY_ARTIFACT_SECRET_FILE"
    TMP_COMMUNITY_ARTIFACT_SECRET=
fi
chmod 600 "$COMMUNITY_ARTIFACT_SECRET_FILE"
# 本轮不接登录，dev 签名 key 无持久化必要；只在当前脚本进程与 Compose 子进程间传递。
USER_SIGNING_PRIVATE_KEY="${USER_SIGNING_PRIVATE_KEY:-$(openssl genpkey -algorithm ED25519 2>/dev/null)}"
export USER_SIGNING_PRIVATE_KEY
COMMUNITY_VERIFICATION_PUBLIC_KEY="${COMMUNITY_VERIFICATION_PUBLIC_KEY:-$(printf '%s' "$USER_SIGNING_PRIVATE_KEY" | openssl pkey -pubout 2>/dev/null)}"
export COMMUNITY_VERIFICATION_PUBLIC_KEY
export IOT_USER_VERIFICATION_PUBLIC_KEY="$COMMUNITY_VERIFICATION_PUBLIC_KEY"
IOT_TEST_CLOUD_USER="${IOT_TEST_CLOUD_USER:-cloud}"
IOT_TEST_CLOUD_PASSWORD=$(sed -n '1p' "$SECRET_FILE")
[ -n "$IOT_TEST_CLOUD_PASSWORD" ] || {
    echo "demo-up: broker password file is empty: $SECRET_FILE" >&2
    exit 1
}
validate_no_newline IOT_TEST_CLOUD_PASSWORD "$IOT_TEST_CLOUD_PASSWORD"

# app/device 密码优先用调用方环境，其次沿用 .demo-env，最后生成新值。
load_saved_env_if_unset IOT_TEST_APP_A_PASSWORD
load_saved_env_if_unset IOT_TEST_APP_B_PASSWORD
load_saved_env_if_unset IOT_TEST_DEVICE_A_PASSWORD
load_saved_env_if_unset IOT_TEST_CAMERA_A_PASSWORD
load_saved_env_if_unset IOT_TEST_BROKER_URL
load_saved_env_if_unset IOT_TEST_DATABASE_URL
load_saved_env_if_unset IOT_TEST_S3_ENDPOINT
load_saved_env_if_unset IOT_TEST_S3_BUCKET

IOT_TEST_APP_A_PASSWORD="${IOT_TEST_APP_A_PASSWORD:-$(generate_password)}"
IOT_TEST_APP_B_PASSWORD="${IOT_TEST_APP_B_PASSWORD:-$(generate_password)}"
IOT_TEST_DEVICE_A_PASSWORD="${IOT_TEST_DEVICE_A_PASSWORD:-$(generate_password)}"
IOT_TEST_CAMERA_A_PASSWORD="${IOT_TEST_CAMERA_A_PASSWORD:-$(generate_password)}"
IOT_TEST_BROKER_URL="${IOT_TEST_BROKER_URL:-mqtt://127.0.0.1:1883}"
IOT_TEST_DATABASE_URL="${IOT_TEST_DATABASE_URL:-postgres://iot:dev-pg-pass@127.0.0.1:5432/iot?sslmode=disable}"
IOT_TEST_S3_ENDPOINT="${IOT_TEST_S3_ENDPOINT:-http://127.0.0.1:9000}"
IOT_TEST_S3_BUCKET="${IOT_TEST_S3_BUCKET:-iot-private}"
AWS_ACCESS_KEY_ID="${AWS_ACCESS_KEY_ID:-minioadmin}"
AWS_SECRET_ACCESS_KEY="${AWS_SECRET_ACCESS_KEY:-dev-minio-pass}"

IOT_DEMO_LAN_IP=$(detect_lan_ip 2>/dev/null || true)
IOT_DEMO_BROKER_LAN_URL=
if [ "$USE_LAN" -eq 1 ]; then
    [ -n "$IOT_DEMO_LAN_IP" ] || {
        echo "demo-up: cannot detect the default-route LAN IP; set IOT_DEMO_LAN_IP explicitly" >&2
        exit 1
    }
    IOT_DEMO_BROKER_LAN_URL="mqtt://$IOT_DEMO_LAN_IP:1883"
fi
IOT_PUBLIC_BROKER_URL="${IOT_PUBLIC_BROKER_URL:-${IOT_DEMO_BROKER_LAN_URL:-$IOT_TEST_BROKER_URL}}"
export IOT_PUBLIC_BROKER_URL
# 预签名 URL 必须对宿主机/设备可达：iot-server 用同一可达地址签名（内部 Stat 与外部客户端同 host）。
# 未探测到 LAN IP 时退回容器内名（仅容器内部可用，宿主不可达）。
if [ -n "$IOT_DEMO_LAN_IP" ]; then
    IOT_S3_ENDPOINT="${IOT_S3_ENDPOINT:-http://$IOT_DEMO_LAN_IP:9000}"
fi
export IOT_S3_ENDPOINT

for name in \
    IOT_TEST_BROKER_URL \
    IOT_TEST_DATABASE_URL \
    IOT_TEST_CLOUD_USER \
    IOT_TEST_CLOUD_PASSWORD \
    IOT_TEST_APP_A_PASSWORD \
    IOT_TEST_APP_B_PASSWORD \
    IOT_TEST_DEVICE_A_PASSWORD \
    IOT_TEST_CAMERA_A_PASSWORD \
    IOT_TEST_S3_ENDPOINT \
    IOT_TEST_S3_BUCKET \
    AWS_ACCESS_KEY_ID \
    AWS_SECRET_ACCESS_KEY \
    IOT_DEMO_LAN_IP \
    IOT_DEMO_BROKER_LAN_URL
do
    eval "value=\${$name-}"
    validate_no_newline "$name" "$value"
    export "$name=$value"
done

TMP_ENV=$(mktemp "$SCRIPT_DIR/.demo-env.XXXXXX")
chmod 600 "$TMP_ENV"
{
    for name in \
        IOT_TEST_BROKER_URL \
        IOT_TEST_DATABASE_URL \
        IOT_TEST_CLOUD_USER \
        IOT_TEST_CLOUD_PASSWORD \
        IOT_TEST_APP_A_PASSWORD \
        IOT_TEST_APP_B_PASSWORD \
        IOT_TEST_DEVICE_A_PASSWORD \
        IOT_TEST_CAMERA_A_PASSWORD \
        IOT_TEST_S3_ENDPOINT \
        IOT_TEST_S3_BUCKET \
        AWS_ACCESS_KEY_ID \
        AWS_SECRET_ACCESS_KEY \
        IOT_DEMO_LAN_IP \
        IOT_DEMO_BROKER_LAN_URL
    do
        eval "value=\${$name-}"
        printf "export %s='" "$name"
        printf '%s' "$value" | sed "s/'/'\\\\''/g"
        printf "'\n"
    done
} >"$TMP_ENV"
mv "$TMP_ENV" "$ENV_FILE"
TMP_ENV=

# Compose 和服务读取同一个 cloud principal 密码，避免 broker 与 secret 不一致。
export MOSQUITTO_CLOUD_PASSWORD="$IOT_TEST_CLOUD_PASSWORD"

echo "demo-up: starting dev services"
compose up -d --build

wait_for_broker
provision_principal app A "$IOT_TEST_APP_A_PASSWORD"
provision_principal app B "$IOT_TEST_APP_B_PASSWORD"
provision_principal device A "$IOT_TEST_DEVICE_A_PASSWORD"
provision_principal camera camera-A "$IOT_TEST_CAMERA_A_PASSWORD"

wait_for_server
ensure_iot_resource POST /v1/devices '{"device_id":"A"}'
ensure_iot_resource POST /v1/apps '{"app_id":"A"}'
ensure_iot_resource POST /v1/cameras '{"camera_id":"camera-A","device_id":"A","capabilities":{"capture_still":true,"content_types":["image/jpeg"],"max_width_px":1920,"max_height_px":1080},"profile":{"workspace_id":"bed-main","width_mm":500,"height_mm":300,"origin":"device_profile","axes":"device_profile","device_config_revision":"sim-config-v1"}}'
ensure_iot_resource PUT /v1/grants/A/camera-A '{"app_to_device":true,"device_to_app":true}'
wait_for_community

echo
echo "demo-up: ready"
echo "  source $ENV_FILE"
if [ "$USE_LAN" -eq 1 ]; then
    echo "  LAN MQTT: $IOT_DEMO_BROKER_LAN_URL (dev-only, plaintext)"
else
    echo "  MQTT: $IOT_TEST_BROKER_URL (127.0.0.1 only)"
fi
echo "  HTTP/MCP: http://127.0.0.1:8080"
echo "  Admin: http://127.0.0.1:8080/admin/ (dev-only)"
echo "  User MCP: http://127.0.0.1:8081"
echo "  Community MCP: http://127.0.0.1:8082"
echo "  E2E: cd $SCRIPT_DIR/../../../iot-kit/sdk/cloud-sdk && go test -p 1 -count=1 -run '^TestMQTTEndToEndFrameRoundTrip$' ./relay"
