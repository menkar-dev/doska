#!/usr/bin/env bash
# Тесты на Postgres (DOSKA-124 схема, DOSKA-125 весь набор: хелпер openMem берёт базу из шаблона,
# по базе на тест): одноразовый контейнер postgres:17.6 (Debian, с настоящими
# локалями — тот же образ и параметры initdb в compose.yaml, DOSKA-128; PG_IMAGE подменяет) на случайном
# порту loopback, пароль сгенерирован на прогон, не лежит в файлах и не попадает в argv docker
# (передаётся из окружения процесса), контейнер удаляется при любом выходе, в том числе по сигналу. Нужен docker. Аргументы передаются в go test:
#   scripts/pg-test.sh            # go test -tags testkit,pg -run Pg ./...
#   scripts/pg-test.sh -v         # то же подробно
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

# Набор initdb — как у postgres в compose.yaml (UTF-8 + ICU: lower() понижает кириллицу, pglocale_test.go).
docker run --rm -d --name "$NAME" -e POSTGRES_PASSWORD \
	-e POSTGRES_INITDB_ARGS='--encoding=UTF8 --locale-provider=icu --icu-locale=und' \
	-p 127.0.0.1::5432 "$PG_IMAGE" >/dev/null

# Порт, который выбрал docker: «127.0.0.1:49153».
PORT=""
for _ in $(seq 1 20); do
	PORT=$(docker port "$NAME" 5432/tcp 2>/dev/null | head -1 | sed 's/.*://') && [ -n "$PORT" ] && break
	sleep 0.5
done
[ -n "$PORT" ] || { echo "не удалось узнать порт контейнера" >&2; exit 1; }

# Готовность: pg_isready срабатывает и на временном сервере инициализации, поэтому
# проверяем настоящим запросом через TCP (во время initdb сервер слушает только сокет).
ready=""
for _ in $(seq 1 60); do
	if docker exec "$NAME" psql -h 127.0.0.1 -U postgres -tAc 'select 1' >/dev/null 2>&1; then ready=1; break; fi
	sleep 1
done
[ -n "$ready" ] || { echo "Postgres не поднялся за 60 с" >&2; docker logs "$NAME" >&2; exit 1; }

export PG_TEST_URL="postgres://postgres:${PASS}@127.0.0.1:${PORT}/postgres?sslmode=disable"
# -p 1: пакеты store и app строят шаблон базы в одном сервере (CREATE ROLE), параллельно они спотыкаются друг о друга.
go test -tags testkit,pg -count=1 -p 1 "$@" ./...
