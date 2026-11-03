#!/bin/sh
# Mosquitto 2.0.22 dynsec 启动引导。
#
# 本质：首次启动时用环境变量里的密码物化 dynsec 初始配置 —— 一个 admin 账号
# （供 provisioning 用）和一个 cloud 角色（订通配入口、发通配出口）。密码只经
# 环境注入，绝不写进仓库（需求 5 / 8.3 / 11.7）。已存在的 dynsec 配置不覆盖，
# 保证重启不丢已 provision 的 app/device 账号。
set -eu

DYNSEC_DIR=/mosquitto/dynsec
DYNSEC_FILE="$DYNSEC_DIR/dynamic-security.json"

: "${MOSQUITTO_ADMIN_USER:?MOSQUITTO_ADMIN_USER is required}"
: "${MOSQUITTO_ADMIN_PASSWORD:?MOSQUITTO_ADMIN_PASSWORD is required}"
: "${MOSQUITTO_CLOUD_USER:?MOSQUITTO_CLOUD_USER is required}"
: "${MOSQUITTO_CLOUD_PASSWORD:?MOSQUITTO_CLOUD_PASSWORD is required}"

mkdir -p "$DYNSEC_DIR" /mosquitto/data

if [ ! -f "$DYNSEC_FILE" ]; then
    echo "entrypoint: initializing dynsec with admin account"
    mosquitto_ctrl dynsec init "$DYNSEC_FILE" "$MOSQUITTO_ADMIN_USER" "$MOSQUITTO_ADMIN_PASSWORD"
fi

# mosquitto_ctrl runs as root here, while the broker drops to the mosquitto user.
# The plugin must be able to rewrite its state file and temporary siblings.
chown mosquitto:mosquitto "$DYNSEC_DIR" "$DYNSEC_FILE"

# 启动 broker（后台），用 admin 账号经本地 control 通道配置 cloud principal，再前台等待。
mosquitto -c /mosquitto/config/mosquitto.conf &
BROKER_PID=$!

dynsec_ctrl() {
    status=0
    output=$(mosquitto_ctrl -h 127.0.0.1 -p 1883 \
        -u "$MOSQUITTO_ADMIN_USER" -P "$MOSQUITTO_ADMIN_PASSWORD" dynsec "$@" 2>&1) || status=$?
    case "$output" in
        *"Connection error"*|*"not authorised"*|*"Not authorized"*)
            echo "$output" >&2
            return 1
            ;;
    esac
    [ "$status" -eq 0 ] || echo "$output" >&2
    return "$status"
}

# 等 broker 起监听，并用一次只读 dynsec 查询确认 admin 已通过认证。
i=0
while [ $i -lt 30 ]; do
    if dynsec_ctrl listClients >/dev/null 2>&1; then
        break
    fi
    i=$((i + 1))
    sleep 1
done

if [ $i -eq 30 ]; then
    echo "entrypoint: dynsec admin did not become ready" >&2
    kill "$BROKER_PID" 2>/dev/null || true
    exit 1
fi

# cloud 角色：只能订阅通配入口、发布通配出口（需求 5.3 / design §6.1）。
# 幂等：已存在则忽略错误。
dynsec_ctrl createRole cloud >/dev/null || true
dynsec_ctrl addRoleACL cloud subscribePattern 'app/+/send' allow >/dev/null || true
dynsec_ctrl addRoleACL cloud subscribePattern 'iot/+/up' allow >/dev/null || true
dynsec_ctrl addRoleACL cloud publishClientSend 'app/+/recv' allow >/dev/null || true
dynsec_ctrl addRoleACL cloud publishClientSend 'iot/+/down' allow >/dev/null || true

dynsec_ctrl createClient "$MOSQUITTO_CLOUD_USER" -p "$MOSQUITTO_CLOUD_PASSWORD" >/dev/null || true
dynsec_ctrl addClientRole "$MOSQUITTO_CLOUD_USER" cloud >/dev/null || true

echo "entrypoint: dynsec ready (cloud principal provisioned)"
wait $BROKER_PID
