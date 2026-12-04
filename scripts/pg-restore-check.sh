#!/usr/bin/env bash
# Проверка восстановления (DOSKA-128): берёт копию Postgres, разворачивает её в одноразовом
# контейнере postgres:17.6 (рабочая база не затрагивается) и сверяет число строк каждой таблицы
# со счётчиками, снятыми при самой копии (<копия>.counts, тот же снимок, что у pg_dump). Расхождение,
# лишняя или недостающая таблица, ошибка pg_restore — код возврата не 0. Контейнер удаляется
# при любом выходе. Нужен docker.
#
#   scripts/pg-restore-check.sh                       # последняя копия из тома <проект>_pgbackups
#   scripts/pg-restore-check.sh taskboard-20261204-120000.dump   # конкретная копия из тома
#   scripts/pg-restore-check.sh ./путь/к/копии.dump   # файл на хосте (счётчики — рядом, .counts)
#   PG_BACKUP_VOLUME=другой_том PG_IMAGE=postgres:17.6 scripts/pg-restore-check.sh
set -euo pipefail
cd "$(dirname "$0")/.."

PG_IMAGE=${PG_IMAGE:-postgres:17.6}
# Проект compose по умолчанию называется по каталогу (taskboard) — у рабочего стека том taskboard_pgbackups.
VOL=${PG_BACKUP_VOLUME:-$(basename "$PWD" | tr 'A-Z' 'a-z' | tr -cd 'a-z0-9_-')_pgbackups}
ARG=${1:-latest}
NAME="taskboard-pgrestore-$$-$RANDOM"
PASS=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
export POSTGRES_PASSWORD="$PASS"
export MSYS_NO_PATHCONV=1 # git bash на Windows не должен переписывать /backups в путь хоста

cleanup() { docker rm -f "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

if [ -f "$ARG" ]; then
	mount=()
	SRC_HOST=$ARG
else
	docker volume inspect "$VOL" >/dev/null 2>&1 || { echo "нет тома $VOL (PG_BACKUP_VOLUME)" >&2; exit 1; }
	mount=(-v "$VOL":/backups:ro)
	SRC_HOST=""
fi

# Тот же образ и параметры initdb, что у рабочей базы: проверяем восстановление в похожий сервер.
docker run --rm -d --name "$NAME" -e POSTGRES_PASSWORD \
	-e POSTGRES_INITDB_ARGS='--encoding=UTF8 --locale-provider=icu --icu-locale=und' \
	"${mount[@]}" "$PG_IMAGE" >/dev/null

ready=""
for _ in $(seq 1 60); do
	if docker exec "$NAME" psql -h 127.0.0.1 -U postgres -tAc 'select 1' >/dev/null 2>&1; then ready=1; break; fi
	sleep 1
done
[ -n "$ready" ] || { echo "Postgres не поднялся за 60 с" >&2; docker logs "$NAME" >&2; exit 1; }

if [ -n "$SRC_HOST" ]; then
	docker cp "$SRC_HOST" "$NAME":/tmp/check.dump
	[ -f "$SRC_HOST.counts" ] && docker cp "$SRC_HOST.counts" "$NAME":/tmp/check.dump.counts
	DUMP=/tmp/check.dump
else
	if [ "$ARG" = latest ]; then
		# Имена taskboard-... и predeploy-...: «последняя» — по метке времени в имени, а не по префиксу.
		DUMP=$(docker exec "$NAME" sh -c 'for f in /backups/*.dump; do [ -e "$f" ] && echo "$(basename "$f" .dump | sed "s/^[a-z]*-//") $f"; done | sort | tail -1 | cut -d" " -f2')
	else
		DUMP=/backups/$(basename "$ARG")
	fi
	[ -n "$DUMP" ] || { echo "в $VOL нет копий" >&2; exit 1; }
fi
echo "копия: $DUMP"

# Роли нужны заранее: в копии есть права для taskboard_app и ALTER DEFAULT PRIVILEGES владельца. Владельцем объектов
# остаётся postgres (--no-owner).
docker exec "$NAME" bash -c "
set -euo pipefail
psql -X -q -v ON_ERROR_STOP=1 -U postgres -c 'CREATE ROLE taskboard_app NOLOGIN' -c 'CREATE ROLE taskboard_owner NOLOGIN' -c 'CREATE DATABASE chk'
pg_restore -U postgres -d chk --no-owner --exit-on-error '$DUMP'
"

COUNTS_SQL="SELECT tablename, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from %I.%I', schemaname, tablename), false, true, '')))[1]::text FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"
GOT=$(docker exec "$NAME" psql -X -U postgres -d chk -tA -F "$(printf '\t')" -c "$COUNTS_SQL")
echo "восстановлено таблиц: $(echo "$GOT" | grep -c .), строк всего: $(echo "$GOT" | awk -F'\t' '{s+=$2} END{print s+0}')"

if ! docker exec "$NAME" test -s "$DUMP.counts"; then
	echo "нет $DUMP.counts — сверять не с чем (копия сделана не scripts/pg-backup.sh)" >&2
	echo "$GOT" >&2
	exit 3
fi
WANT=$(docker exec "$NAME" cat "$DUMP.counts")
if [ "$(echo "$GOT" | tr -d '\r')" = "$(echo "$WANT" | tr -d '\r')" ]; then
	echo "OK: счётчики строк всех таблиц совпали с записанными при копии"
else
	echo "РАСХОЖДЕНИЕ (< записано при копии, > восстановлено):" >&2
	diff <(echo "$WANT" | tr -d '\r') <(echo "$GOT" | tr -d '\r') >&2 || true
	exit 1
fi
