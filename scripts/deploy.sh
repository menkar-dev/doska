#!/usr/bin/env bash
# Выкат доски на этой машине: ворота (scripts/predeploy.sh — vet, unit-тесты, тесты на Postgres,
# сборка образа, UI-тесты), затем сборка, копия базы, миграции и подъём через compose, ожидание
# /healthz. Ворота не пройдены — до docker-изменений дело не доходит, рабочий экземпляр не
# трогается; он остановится (пересоздастся) только в `docker compose up -d` — после готовой
# сборки, копии и миграций. Обойти ворота флагом нельзя намеренно.
#
# Режим выбирает .env рядом с compose.yaml:
#   DATABASE_URL задан  -> Postgres: pg_dump (predeploy-*.dump) -> `taskboard -migrate` под владельцем
#                          (MIGRATE_DATABASE_URL) -> выдача входа taskboard_app -> подъём.
#   DATABASE_URL нет    -> SQLite, как раньше: снимок рабочей базы (POST /api/admin/backup), подъём.
#
#   scripts/deploy.sh
#   HEALTH_URL=http://127.0.0.1:8095/healthz scripts/deploy.sh
set -euo pipefail
cd "$(dirname "$0")/.."

# Значение ключа из .env без source: файл — не shell, в значениях бывают $ и пробелы.
envval() {
	[ -f .env ] || return 0
	{ grep -E "^$1=" .env || true; } | tail -n 1 | cut -d= -f2- | sed -e 's/\r$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

scripts/predeploy.sh

DATABASE_URL_SET=$(envval DATABASE_URL)
PG=""
[ -n "$DATABASE_URL_SET" ] && PG=1
[ -z "${DATABASE_URL:-}" ] || { echo "DATABASE_URL задан в окружении оболочки — он перебьёт .env у compose; снимите (unset DATABASE_URL)" >&2; exit 1; }
if [ -n "$PG" ]; then
	export COMPOSE_PROFILES=pg
	for k in POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL; do
		[ -n "$(envval "$k")" ] || { echo "в .env нет $k (README, «Postgres в эксплуатации»)" >&2; exit 1; }
	done
fi

echo "== сборка образа"
# Прежний образ остаётся под тегом previous: откат — `docker tag taskboard:previous taskboard:local`
# и `docker compose up -d` (README). Рабочий контейнер на этом шаге не трогается.
docker image inspect taskboard:local >/dev/null 2>&1 && docker tag taskboard:local taskboard:previous
docker compose build -q

if [ -n "$PG" ]; then
	echo "== Postgres: сервис и копия перед миграцией"
	docker compose up -d --wait postgres
	docker compose run --rm --no-deps pgbackup once predeploy
	echo "== Postgres: миграции под владельцем схемы"
	# URL владельца — из .env, через окружение этого процесса (в argv и в compose-файл не попадает).
	MIGRATE_DATABASE_URL=$(envval MIGRATE_DATABASE_URL) \
		docker compose run --rm --no-deps -e MIGRATE_DATABASE_URL taskboard -migrate
	scripts/pg-app-role.sh
else
	echo "== SQLite: снимок рабочей базы"
	# Снимок делает сам сервис (VACUUM INTO), поэтому — через API рабочего контейнера. Нет
	# контейнера или токена — предупреждение: ежедневный снимок сервис всё равно берёт при старте.
	tok=$(envval TASKBOARD_TOKEN)
	if [ -n "$tok" ] && [ -n "$(docker ps -q --filter name='^taskboard$')" ]; then
		base=${HEALTH_URL:-http://127.0.0.1:8095/healthz}
		printf 'header = "Authorization: Bearer %s"
' "$tok" |
			curl -sf --max-time 120 -K - -X POST -H 'Content-Type: application/json' "${base%/healthz}/api/admin/backup" >/dev/null 			&& echo "снимок сделан" || echo "ПРЕДУПРЕЖДЕНИЕ: снимок через API не удался — выкат продолжается" >&2
	else
		echo "рабочего контейнера или токена нет — снимок пропущен"
	fi
fi

echo "== подъём"
docker compose up -d
url="${HEALTH_URL:-http://127.0.0.1:8095/healthz}"
h=""
for _ in $(seq 1 30); do
	h=$(curl -s "$url" || true)
	[ "$h" = ok ] && break
	sleep 1
done
echo "healthz: ${h:-нет ответа} ($(date +%H:%M))"
[ "$h" = ok ] || [ "$h" = degraded ]
