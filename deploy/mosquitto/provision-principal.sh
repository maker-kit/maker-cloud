#!/bin/sh
# 按 app_id / device_id 为 MQTT principal 创建 dynsec 账号 + exact-topic ACL。
#
# 本质：这是 broker 第一道门的 provisioning 步骤（部署面职责，不在业务核）。
# dynsec username 带类型前缀（app:<id> / device:<id>，design §2.2），ACL 精确到
# 自己的两条 topic、默认拒绝其余（design §6.1）：
#   app:<id>    publish app/<id>/send   subscribe app/<id>/recv
#   device:<id> publish iot/<id>/up     subscribe iot/<id>/down
#
# 密码不经仓库/日志；app/device 随机密码优先经 stdin 传入，避免出现在宿主
# docker exec 参数中。mosquitto_ctrl 调用期间，密码仍会短暂出现在容器内进程参数中。
# 与业务注册 API 用同一 app_id/device_id 对齐（design §6.1）。幂等：重复执行不报错。
#
# 用法：
#   provision-principal.sh app    <app_id>    <password>
#   provision-principal.sh device <device_id> <password>
#   provision-principal.sh camera <camera_id> <password>
#   printf '%s\n' <password> | provision-principal.sh app <app_id> -
#
# 需要环境变量 MOSQUITTO_ADMIN_USER / MOSQUITTO_ADMIN_PASSWORD 与可达的 broker。
set -eu

KIND="${1:?usage: provision-principal.sh <app|device|camera> <id> <password>}"
ID="${2:?missing id}"
PASSWORD="${3:?missing password}"
if [ "$PASSWORD" = "-" ]; then
    IFS= read -r PASSWORD || {
        echo "provision: password stdin is required when password is '-'" >&2
        exit 2
    }
fi
if [ -z "$PASSWORD" ]; then
    echo "provision: password must not be empty" >&2
    exit 2
fi

: "${MOSQUITTO_ADMIN_USER:?MOSQUITTO_ADMIN_USER is required}"
: "${MOSQUITTO_ADMIN_PASSWORD:?MOSQUITTO_ADMIN_PASSWORD is required}"
BROKER_HOST="${MOSQUITTO_HOST:-127.0.0.1}"
BROKER_PORT="${MOSQUITTO_PORT:-1883}"

# ID 字符集与 topic 安全约束保持与 cloud-sdk 一致（design §2.2）。
case "$ID" in
    *[!A-Za-z0-9._:-]*|'')
        echo "provision: invalid id '$ID' (allowed: A-Z a-z 0-9 . _ : -)" >&2
        exit 2
        ;;
esac

case "$KIND" in
    app)
        USERNAME="app:$ID"
        PUB_TOPIC="app/$ID/send"
        SUB_TOPIC="app/$ID/recv"
        ;;
    device|camera)
        USERNAME="device:$ID"
        PUB_TOPIC="iot/$ID/up"
        SUB_TOPIC="iot/$ID/down"
        ;;
    *)
        echo "provision: kind must be 'app', 'device', or 'camera', got '$KIND'" >&2
        exit 2
        ;;
esac

dynsec_ctrl() {
    status=0
    output=$(mosquitto_ctrl -h "$BROKER_HOST" -p "$BROKER_PORT" \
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

# mosquitto_ctrl 对 "Client not found" 仍返回 0，不能只看退出码，否则会把缺失账号
# 误判为已存在，随后 setClientPassword 失败但角色仍被创建。
query_status=0
query_output=$(mosquitto_ctrl -h "$BROKER_HOST" -p "$BROKER_PORT" \
    -u "$MOSQUITTO_ADMIN_USER" -P "$MOSQUITTO_ADMIN_PASSWORD" \
    dynsec getClient "$USERNAME" 2>&1) || query_status=$?
case "$query_output" in
    *"Client not found"*)
        dynsec_ctrl createClient "$USERNAME" -p "$PASSWORD" >/dev/null
        ;;
    *"Connection error"*|*"not authorised"*|*"Not authorized"*)
        echo "$query_output" >&2
        exit 1
        ;;
    *)
        if [ "$query_status" -ne 0 ]; then
            echo "$query_output" >&2
            exit "$query_status"
        fi
        dynsec_ctrl setClientPassword "$USERNAME" "$PASSWORD" >/dev/null
        ;;
esac

# exact-topic ACL：只放行自己的两条 topic，不加任何通配/旁路。
dynsec_ctrl addClientRole "$USERNAME" "$USERNAME" >/dev/null || true
dynsec_ctrl createRole "$USERNAME" >/dev/null || true
dynsec_ctrl addRoleACL "$USERNAME" publishClientSend "$PUB_TOPIC" allow >/dev/null || true
dynsec_ctrl addRoleACL "$USERNAME" subscribePattern "$SUB_TOPIC" allow >/dev/null || true
dynsec_ctrl addClientRole "$USERNAME" "$USERNAME" >/dev/null || true

echo "provision: $USERNAME -> publish $PUB_TOPIC, subscribe $SUB_TOPIC"
