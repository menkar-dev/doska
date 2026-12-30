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
scripts/predeploy.sh

echo "== сборка образа"
# Образ, на котором контейнер работает СЕЙЧАС, а не тег local: после неудачного выката local уже новый. Нет контейнера — previous не трогаем.
live=$(docker compose ps -q doska 2>/dev/null | head -n 1 || true)
if [ -n "$live" ]; then
	docker tag "$(docker inspect -f '{{.Image}}' "$live")" doska:previous
fi
# no git or no tags: the binary shows the release it was made after
DOSKA_VERSION=$(scripts/version.sh snapshot 2>/dev/null || true)
DOSKA_REVISION=$(git rev-parse HEAD 2>/dev/null || true)
export DOSKA_VERSION DOSKA_REVISION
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
«Резервные копии»), затем docker tag doska:previous doska:local && docker compose up -d (compose.yaml — того же коммита,
что и прежний образ).
Либо починить причину и повторить scripts/deploy.sh (миграции идемпотентны).
HINT
	fi
}
trap hint EXIT

echo "== Postgres: сервис и копия перед миграцией"
docker compose up -d --wait postgres
# the dump and the migrations need the current owner password to work
docker compose run --rm --no-deps pgowner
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
docker compose run --rm --no-deps migrate
scripts/pg-app-role.sh
# без ключа DATABASE_URL доска берёт пароль из того же тома, что и approle, расходиться нечему
if [ -n "$(envval DATABASE_URL)" ]; then
	echo "== Postgres: вход по DATABASE_URL"
	# До замены контейнера: расхождение URL и пароля роли иначе роняет доску после неё. Значение идёт через окружение и не печатается.
	DATABASE_URL=$(envval DATABASE_URL) \
		docker compose run --rm --no-deps -e DATABASE_URL --entrypoint sh pgbackup \
		-c 'test "$(psql -X -qtA "$DATABASE_URL" -c "select current_user")" = taskboard_app' ||
		{ echo "DATABASE_URL из .env не входит в базу ролью taskboard_app (пароль, хост postgres, имя базы) — доска не заменена" >&2; exit 1; }
fi

echo "== подъём"
docker compose up -d
# внутри контейнера: секрет /healthz наружу не выходит
h=""
err=$(mktemp)
for _ in $(seq 1 30); do
	h=$(MSYS_NO_PATHCONV=1 docker compose exec -T doska /doska -health 2>"$err" | tr -d '\r' || true)
	[ "${h%%$'\n'*}" = ok ] && break
	sleep 1
done
echo "healthz: ${h:-нет ответа} ($(date +%H:%M))"
[ -n "$h" ] || tail -n 3 "$err" >&2
rm -f "$err"
# a second line may say that the backup is late: not a failed deploy
[ "${h%%$'\n'*}" = ok ]
