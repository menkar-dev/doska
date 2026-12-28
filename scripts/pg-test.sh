#!/usr/bin/env bash
# Одноразовый postgres с локалями и initdb как в compose.yaml (PG_IMAGE подменяет), пароль только на прогон и не в argv. Аргументы идут в go test:
#   scripts/pg-test.sh       # go test -tags pg -run Pg ./...
#   scripts/pg-test.sh -v
set -euo pipefail
cd "$(dirname "$0")/.."

NAME="doska-pgtest-$$-$RANDOM"
PASS=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
PG_IMAGE=${PG_IMAGE:-postgres:17.6}
export POSTGRES_PASSWORD="$PASS"

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

# UTF-8 + ICU: lower() понижает кириллицу (pglocale_test.go)
docker run --rm -d --name "$NAME" -e POSTGRES_PASSWORD \
	-e POSTGRES_INITDB_ARGS='--encoding=UTF8 --locale-provider=icu --icu-locale=und' \
	-p 127.0.0.1::5432 "$PG_IMAGE" >/dev/null

# например «127.0.0.1:49153»
PORT=""
for _ in $(seq 1 20); do
	PORT=$(docker port "$NAME" 5432/tcp 2>/dev/null | head -1 | sed 's/.*://') && [ -n "$PORT" ] && break
	sleep 0.5
done
[ -n "$PORT" ] || { echo "не удалось узнать порт контейнера" >&2; exit 1; }

# pg_isready срабатывает и на временном сервере initdb, поэтому проверяем запросом по TCP.
ready=""
for _ in $(seq 1 60); do
	if docker exec "$NAME" psql -h 127.0.0.1 -U postgres -tAc 'select 1' >/dev/null 2>&1; then ready=1; break; fi
	sleep 1
done
[ -n "$ready" ] || { echo "Postgres не поднялся за 60 с" >&2; docker logs "$NAME" >&2; exit 1; }

export PG_TEST_URL="postgres://postgres:${PASS}@127.0.0.1:${PORT}/postgres?sslmode=disable"
# -p 1: store и app строят шаблон базы в одном сервере (CREATE ROLE) и спотыкаются друг о друга.
go test -tags pg -count=1 -p 1 "$@" ./...
