#!/usr/bin/env bash
# Gate (predeploy.sh), build, database copy, migrations, compose up, then wait for doska -health. The running
# instance is untouched until the copy is taken. There is deliberately no flag that skips the gate.
# Project and compose file: COMPOSE_PROJECT_NAME / COMPOSE_FILE.
set -euo pipefail
cd "$(dirname "$0")/.."

# No source: .env is not a shell script, values may hold $ and spaces.
envval() {
	[ -f .env ] || return 0
	{ grep -E "^$1=" .env || true; } | tail -n 1 | cut -d= -f2- | sed -e 's/\r$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

# Shell variables override .env in compose, so refuse before the gate rather than deploy something else.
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
# The image the container runs NOW, not the local tag, which a failed deploy has already replaced.
# With no container, previous is left alone.
live=$(docker compose ps -q doska 2>/dev/null | head -n 1 || true)
if [ -n "$live" ]; then
	docker tag "$(docker inspect -f '{{.Image}}' "$live")" doska:previous
fi
# no git or no tags: the binary shows the release it was made after
DOSKA_VERSION=$(scripts/version.sh snapshot 2>/dev/null || true)
DOSKA_REVISION=$(git rev-parse HEAD 2>/dev/null || true)
export DOSKA_VERSION DOSKA_REVISION
docker compose build -q

# After the migration doska:previous refuses the new schema (ErrNewerSchema): roll back with the copy and the image.
PREDEPLOY_DUMP=""
MIGRATING=""
STOPPED=""
hint() {
	local rc=$?
	# before the migrations the old container is fine as it is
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
# initdb applies to an empty volume only: a warning, not a refusal.
[ "$(docker compose exec -T postgres sh -c 'psql -X -qtA -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "select datlocprovider = '"'"'i'"'"' and pg_encoding_to_char(encoding) = '"'"'UTF8'"'"' from pg_database where datname = current_database()"')" = t ] ||
	echo "ПРЕДУПРЕЖДЕНИЕ: база создана не с UTF-8 + ICU — lower()/ILIKE по кириллице могут не работать (docs/setup.ru.md)" >&2
# anything written after the dump would be lost on a rollback to it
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
# without DATABASE_URL the board reads the password from the volume approle reads, so they cannot differ
if [ -n "$(envval DATABASE_URL)" ]; then
	echo "== Postgres: вход по DATABASE_URL"
	# Before replacing the container: a URL that disagrees with the role password would take the board down.
	# The value goes through the environment and is not printed.
	DATABASE_URL=$(envval DATABASE_URL) \
		docker compose run --rm --no-deps -e DATABASE_URL --entrypoint sh pgbackup \
		-c 'test "$(psql -X -qtA "$DATABASE_URL" -c "select current_user")" = taskboard_app' ||
		{ echo "DATABASE_URL из .env не входит в базу ролью taskboard_app (пароль, хост postgres, имя базы) — доска не заменена" >&2; exit 1; }
fi

echo "== подъём"
docker compose up -d
# inside the container: the /healthz secret stays there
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
