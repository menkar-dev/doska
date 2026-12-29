#!/usr/bin/env bash
# Ворота (predeploy.sh), сборка, копия базы, миграции, подъём через compose, ожидание doska -health. До
# `docker compose up -d` рабочий экземпляр не трогается (на Postgres он останавливается перед копией).
# Обойти ворота флагом нельзя намеренно.
# Режим выбирает .env: DATABASE_URL задан -> Postgres, нет -> SQLite.
#   BOARD_URL=http://127.0.0.1:8095 scripts/deploy.sh   # адрес доски для снимка через API
# Проект и файл compose — COMPOSE_PROJECT_NAME / COMPOSE_FILE.
set -euo pipefail
cd "$(dirname "$0")/.."

# Без source: файл — не shell, в значениях бывают $ и пробелы.
envval() {
	[ -f .env ] || return 0
	{ grep -E "^$1=" .env || true; } | tail -n 1 | cut -d= -f2- | sed -e 's/\r$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

# Ключи из оболочки перебивают .env у compose: молча выкатить не то нельзя. До ворот, чтобы отказ не ждал тестов.
for k in DATABASE_URL POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL COMPOSE_PROFILES TASKBOARD_SHARED_TOKEN_MODE; do
	if [ -n "${!k:-}" ]; then
		echo "$k задан в окружении оболочки — он перебьёт .env у compose; снимите (unset $k)" >&2
		exit 1
	fi
done
case "$(envval TASKBOARD_SHARED_TOKEN_MODE)" in
"" | on | warn | off) ;;
*) echo "TASKBOARD_SHARED_TOKEN_MODE в .env: допустимо on, warn или off" >&2; exit 1 ;;
esac
PG=""
[ -n "$(envval DATABASE_URL)" ] && PG=1
if [ -n "$PG" ]; then
	for k in POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL; do
		[ -n "$(envval "$k")" ] || { echo "в .env нет $k (docs/setup.ru.md)" >&2; exit 1; }
	done
fi

scripts/predeploy.sh

[ -z "$PG" ] || export COMPOSE_PROFILES=pg

echo "== сборка образа"
# Образ, на котором контейнер работает СЕЙЧАС, а не тег local: после неудачного выката local уже новый. Нет контейнера — previous не трогаем.
live=$(docker compose ps -q doska 2>/dev/null | head -n 1 || true)
if [ -n "$live" ]; then
	docker tag "$(docker inspect -f '{{.Image}}' "$live")" doska:previous
fi
docker compose build -q

# После миграции doska:previous на новой схеме не стартует (ErrNewerSchema): откат — это копия + прежний образ.
PREDEPLOY_DUMP=""
MIGRATING=""
STOPPED=""
hint() {
	local rc=$?
	# до миграций прежний контейнер годен как есть
	if [ "$rc" -ne 0 ] && [ -z "$MIGRATING" ] && [ -n "$STOPPED" ]; then
		docker start "$STOPPED" >/dev/null && echo "прежняя доска снова запущена" >&2
	fi
	if [ "$rc" -ne 0 ] && [ -n "$MIGRATING" ]; then
		cat >&2 <<HINT

ВЫКАТ УПАЛ ПОСЛЕ НАЧАЛА МИГРАЦИЙ, прежняя доска остановлена. Прежний образ (doska:previous) на схеме новее не стартует
(ErrNewerSchema); миграции коммитятся по одной, так что схема могла уйти вперёд частично.
Откат: восстановить базу из ${PREDEPLOY_DUMP:-последней predeploy-*.dump в томе pgbackups} (docs/setup.ru.md,
«Postgres»), затем docker tag doska:previous doska:local && docker compose up -d.
Либо починить причину и повторить scripts/deploy.sh (миграции идемпотентны).
HINT
	fi
}
trap hint EXIT

if [ -n "$PG" ]; then
	echo "== Postgres: сервис и копия перед миграцией"
	docker compose up -d --wait postgres
	# initdb действует только на пустом томе: предупреждение, не отказ.
	[ "$(docker compose exec -T postgres sh -c 'psql -X -qtA -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "select datlocprovider = '"'"'i'"'"' and pg_encoding_to_char(encoding) = '"'"'UTF8'"'"' from pg_database where datname = current_database()"')" = t ] ||
		echo "ПРЕДУПРЕЖДЕНИЕ: база создана не с UTF-8 + ICU — lower()/ILIKE по кириллице могут не работать (docs/setup.ru.md)" >&2
	# всё записанное после дампа пропало бы при откате на него
	if [ -n "$live" ]; then
		STOPPED=$live
		docker stop "$live" >/dev/null
	fi
	out=$(docker compose run --rm --no-deps pgbackup once predeploy | tee /dev/stderr)
	PREDEPLOY_DUMP=$(echo "$out" | grep -o 'predeploy-[0-9]*-[0-9]*\.dump' | head -n 1 || true)
	echo "== Postgres: миграции под владельцем схемы"
	MIGRATING=1
	# URL владельца — через окружение: в argv и compose-файл не попадает.
	MIGRATE_DATABASE_URL=$(envval MIGRATE_DATABASE_URL) \
		docker compose run --rm --no-deps -e MIGRATE_DATABASE_URL doska -migrate
	scripts/pg-app-role.sh
	echo "== Postgres: вход по DATABASE_URL"
	# До замены контейнера: расхождение URL и пароля роли иначе роняет доску после неё. Значение идёт через окружение и не печатается.
	DATABASE_URL=$(envval DATABASE_URL) \
		docker compose run --rm --no-deps -e DATABASE_URL --entrypoint sh pgbackup \
		-c 'test "$(psql -X -qtA "$DATABASE_URL" -c "select current_user")" = taskboard_app' ||
		{ echo "DATABASE_URL из .env не входит в базу ролью taskboard_app (пароль, хост postgres, имя базы) — доска не заменена" >&2; exit 1; }
else
	echo "== SQLite: снимок рабочей базы"
	# Снимок — бинарём рабочего контейнера (токен не нужен); образ старше -snapshot — через API. Не вышло — предупреждение: сервис берёт снимок при старте.
	tok=$(envval TASKBOARD_TOKEN)
	snap_err=""
	if [ -n "$live" ] && snap_err=$(MSYS_NO_PATHCONV=1 docker exec "$live" /doska -snapshot 2>&1 >/dev/null); then
		echo "снимок сделан"
	elif [ -n "$tok" ] && [ -n "$live" ]; then
		base=${BOARD_URL:-http://127.0.0.1:8095}
		if printf 'header = "Authorization: Bearer %s"\n' "$tok" |
			curl -sf --max-time 120 -K - -X POST -H 'Content-Type: application/json' "$base/api/admin/backup" >/dev/null; then
			echo "снимок сделан"
		else
			echo "ПРЕДУПРЕЖДЕНИЕ: снимок не удался — выкат продолжается. Ответ doska -snapshot: ${snap_err:-пусто}" >&2
		fi
	else
		echo "рабочего контейнера или токена нет — снимок пропущен"
	fi
fi

echo "== подъём"
docker compose up -d
# внутри контейнера: секрет /healthz наружу не выходит
h=""
err=$(mktemp)
for _ in $(seq 1 30); do
	h=$(MSYS_NO_PATHCONV=1 docker compose exec -T doska /doska -health 2>"$err" | tr -d '\r' || true)
	[ "$h" = ok ] && break
	sleep 1
done
echo "healthz: ${h:-нет ответа} ($(date +%H:%M))"
[ -n "$h" ] || tail -n 3 "$err" >&2
rm -f "$err"
[ "$h" = ok ] || [ "$h" = degraded ]
