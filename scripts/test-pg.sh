#!/usr/bin/env bash
# Runs the given command against a throwaway PostgreSQL: data on tmpfs, random host port, removed on exit.
# Usage: scripts/test-pg.sh go test -tags integration ./...
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# 镜像只在 compose.dev.yaml 里写一次，这里从那儿读，不另抄 digest
image=$(awk '/^  postgres:/{f=1;next} f&&/^  [a-z]/{f=0} f&&$1=="image:"{print $2;exit}' "$root/deploy/compose.dev.yaml")
[ -n "$image" ] || { echo "postgres image not found in deploy/compose.dev.yaml" >&2; exit 1; }

engine=${CONTAINER_ENGINE:-}
if [ -z "$engine" ]; then
	if command -v docker >/dev/null; then engine=docker; elif command -v podman >/dev/null; then engine=podman; else
		echo "docker or podman is required" >&2; exit 1
	fi
fi

name=madoumaki-test-pg-$$-$RANDOM
cleanup() { "$engine" rm -f "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT
trap 'exit 130' INT TERM

"$engine" run -d --rm --name "$name" \
	--tmpfs /var/lib/postgresql \
	-e POSTGRES_USER=madoumaki -e POSTGRES_PASSWORD=madoumaki -e POSTGRES_DB=madoumaki \
	-p 127.0.0.1::5432 \
	"$image" -c fsync=off -c synchronous_commit=off -c full_page_writes=off -c max_connections=500 >/dev/null

port=
for _ in $(seq 1 60); do
	port=$("$engine" port "$name" 5432/tcp 2>/dev/null | head -n1 | sed 's/.*://') || true
	# 镜像的初始化脚本会先起一个只听 socket 的临时实例，所以要从 TCP 检查
	if [ -n "$port" ] && "$engine" exec "$name" pg_isready -h 127.0.0.1 -U madoumaki -d madoumaki >/dev/null 2>&1; then
		break
	fi
	port=
	sleep 1
done
[ -n "$port" ] || { "$engine" logs "$name" >&2 || true; echo "postgres did not start" >&2; exit 1; }

MADOUMAKI_TEST_DB=postgres \
MADOUMAKI_TEST_PG_DSN="postgres://madoumaki:madoumaki@127.0.0.1:$port/madoumaki?sslmode=disable" \
	"$@"
