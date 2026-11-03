#!/bin/sh
# 停止 iot-cloud 联调容器；保留 PostgreSQL/dynsec/S3 volume，绝不删除数据。
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

command -v docker-compose >/dev/null 2>&1 || {
    echo "demo-down: docker-compose is required" >&2
    exit 1
}

(
    cd "$SCRIPT_DIR"
    docker-compose -f docker-compose.yml --profile dev down
)

echo "demo-down: services stopped; named volumes were preserved"
