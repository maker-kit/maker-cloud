#!/bin/sh
# dev/CI 一次性初始化：创建 iot-private，并确认匿名访问为 none。
set -eu

MASTER="${SEAWEEDFS_MASTER:-seaweedfs:9333}"
BUCKET="${IOT_S3_BUCKET:-iot-private}"
OWNER="${SEAWEEDFS_S3_IDENTITY:-minioadmin}"

weed_shell() {
    /usr/bin/weed shell -master="$MASTER" -connectTimeout=5s
}

attempt=0
until bucket_list="$(printf 's3.bucket.list\n' | weed_shell 2>/dev/null)"; do
    attempt=$((attempt + 1))
    if [ "$attempt" -ge 30 ]; then
        echo "seaweedfs-init: master did not become ready" >&2
        exit 1
    fi
    sleep 2
done

if ! printf '%s\n' "$bucket_list" | grep -q "[[:space:]]${BUCKET}[[:space:]]"; then
    printf 's3.bucket.create --name %s --owner %s\n' "$BUCKET" "$OWNER" | weed_shell
fi

printf 's3.anonymous.set --bucket %s -access none\n' "$BUCKET" | weed_shell
anonymous_access="$(printf 's3.anonymous.get --bucket %s\n' "$BUCKET" | weed_shell)"
if ! printf '%s\n' "$anonymous_access" | grep -q '^Access: none$'; then
    echo "seaweedfs-init: anonymous access is not disabled" >&2
    exit 1
fi

echo "seaweedfs-init: private bucket ${BUCKET} ready"
