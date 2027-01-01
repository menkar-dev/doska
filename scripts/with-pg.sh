#!/usr/bin/env bash
# Runs a command with PG_TEST_URL of a throwaway postgres: locales and initdb as in compose.yaml (PG_IMAGE
# overrides), the password only for this run and not in argv.
#   scripts/with-pg.sh go test ./internal/store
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

# UTF-8 + ICU so that lower() lowercases Cyrillic (pglocale_test.go); fsync off, the database is for one run
docker run --rm -d --name "$NAME" -e POSTGRES_PASSWORD \
	-e POSTGRES_INITDB_ARGS='--encoding=UTF8 --locale-provider=icu --icu-locale=und' \
	-p 127.0.0.1::5432 "$PG_IMAGE" -c fsync=off -c full_page_writes=off -c synchronous_commit=off >/dev/null

# for example "127.0.0.1:49153"
PORT=""
for _ in $(seq 1 20); do
	PORT=$(docker port "$NAME" 5432/tcp 2>/dev/null | head -1 | sed 's/.*://') && [ -n "$PORT" ] && break
	sleep 0.5
done
[ -n "$PORT" ] || { echo "не удалось узнать порт контейнера" >&2; exit 1; }

# pg_isready also answers on the temporary initdb server, so a query over TCP is the check.
ready=""
for _ in $(seq 1 60); do
	if docker exec "$NAME" psql -h 127.0.0.1 -U postgres -tAc 'select 1' >/dev/null 2>&1; then ready=1; break; fi
	sleep 1
done
[ -n "$ready" ] || { echo "Postgres не поднялся за 60 с" >&2; docker logs "$NAME" >&2; exit 1; }

export PG_TEST_URL="postgres://postgres:${PASS}@127.0.0.1:${PORT}/postgres?sslmode=disable"
"$@"
