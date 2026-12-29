#!/usr/bin/env bash
# Ворота (predeploy.sh), сборка, копия базы, миграции, подъём через compose, ожидание doska -health. До
# копии базы рабочий экземпляр не трогается. Обойти ворота флагом нельзя намеренно.
# Проект и файл compose — COMPOSE_PROJECT_NAME / COMPOSE_FILE.
set -euo pipefail
cd "$(dirname "$0")/.."

# Без source: файл — не shell, в значениях бывают $ и пробелы.
envval() {
	[ -f .env ] || return 0
	{ grep -E "^$1=" .env || true; } | tail -n 1 | cut -d= -f2- | sed -e 's/\r$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

# Ключи из оболочки перебивают .env у compose: молча выкатить не то нельзя. До ворот, чтобы отказ не ждал тестов.
for k in DATABASE_URL POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL TASKBOARD_SHARED_TOKEN_MODE; do
	if [ -n "${!k:-}" ]; then
		echo "$k задан в окружении оболочки — он перебьёт .env у compose; снимите (unset $k)" >&2
		exit 1
	fi
done
case "$(envval TASKBOARD_SHARED_TOKEN_MODE)" in
"" | on | warn | off) ;;
*) echo "TASKBOARD_SHARED_TOKEN_MODE в .env: допустимо on, warn или off" >&2; exit 1 ;;
esac
for k in DATABASE_URL POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL; do
	[ -n "$(envval "$k")" ] || { echo "в .env нет $k (docs/setup.ru.md; доску на SQLite сначала перенести — «Переход с SQLite»)" >&2; exit 1; }
done

scripts/predeploy.sh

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
[ "$h" = ok ]
