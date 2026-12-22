#!/usr/bin/env bash
# Перенос данных доски SQLite -> Postgres (DOSKA-75): репетиция, пробный прогон, перенос, сверка.
# Файл SQLite никем здесь не меняется и остаётся путём отката. Порядок переключения — README,
# «Переключение на Postgres».
#
#   scripts/pg-import.sh check [файл.db]  # репетиция: одноразовые Postgres и том, копия последнего снимка
#                                         # из тома доски (или файл с хоста); рабочее не затрагивается
#   scripts/pg-import.sh dry              # пробный прогон в Postgres из compose: перенос и сверка с откатом
#   scripts/pg-import.sh apply            # перенос; доска должна быть остановлена. Перед ним — копия файла SQLite
#                                         # в томе (taskboard.db.before-pg-*). IMPORT_REPLACE=1 — СТИРАЕТ всё, что
#                                         # уже лежит в Postgres (в том числе записанное после переключения)
#   scripts/pg-import.sh verify           # сверка Postgres с файлом SQLite, без записи
#
# check: DATA_VOLUME (taskboard-data) — том доски, монтируется только на чтение; IMPORT_IMAGE — готовый
# образ доски (иначе собирается из этого каталога под одноразовым тегом); PG_IMAGE.
# dry/apply/verify: читают .env рядом с compose.yaml (POSTGRES_PASSWORD, TASKBOARD_APP_PASSWORD,
# MIGRATE_DATABASE_URL); DATABASE_URL для них не нужен — его добавляют после переноса.
set -euo pipefail
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1 # git bash на Windows не должен переписывать /data в путь хоста

MODE=${1:-}
SQLITE=/data/taskboard.db

envval() {
	[ -f .env ] || return 0
	{ grep -E "^$1=" .env || true; } | tail -n 1 | cut -d= -f2- | sed -e 's/\r$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

check() {
	# Не local: cleanup срабатывает по EXIT, когда локальных переменных функции уже нет.
	src=${1:-} id="doska-impchk-$$-$RANDOM" vol=${DATA_VOLUME:-taskboard-data}
	pg_image=${PG_IMAGE:-postgres:17.6} image=${IMPORT_IMAGE:-} built=""
	net=$id pgc=$id-pg app=$id-app
	cleanup() {
		docker rm -f "$pgc" "$app" >/dev/null 2>&1 || true
		docker volume rm "$id" >/dev/null 2>&1 || true
		docker network rm "$net" >/dev/null 2>&1 || true
		[ -z "$built" ] || docker rmi "$built" >/dev/null 2>&1 || true
	}
	trap cleanup EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM HUP

	if [ -z "$image" ]; then
		echo "== сборка образа из $(pwd)"
		built="doska-import-check:$$"
		docker build -q -t "$built" . >/dev/null
		image=$built
	fi
	local mount=()
	if [ -z "$src" ]; then
		docker volume inspect "$vol" >/dev/null 2>&1 || { echo "нет тома $vol (DATA_VOLUME)" >&2; exit 1; }
		mount=(-v "$vol":/src:ro)
	elif [ ! -f "$src" ]; then
		echo "нет файла $src" >&2; exit 1
	fi

	POSTGRES_PASSWORD=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	TASKBOARD_TOKEN=$(head -c 24 /dev/urandom | od -An -tx1 | tr -d ' \n')
	export POSTGRES_PASSWORD TASKBOARD_TOKEN
	docker network create "$net" >/dev/null
	docker volume create "$id" >/dev/null
	# Тот же образ и параметры initdb, что у рабочей базы.
	docker run --rm -d --name "$pgc" --network "$net" -e POSTGRES_PASSWORD \
		-e POSTGRES_INITDB_ARGS='--encoding=UTF8 --locale-provider=icu --icu-locale=und' \
		-v "$id":/work ${mount[@]+"${mount[@]}"} "$pg_image" >/dev/null
	local ready=""
	for _ in $(seq 1 60); do
		if docker exec "$pgc" psql -h 127.0.0.1 -U postgres -tAc 'select 1' >/dev/null 2>&1; then ready=1; break; fi
		sleep 1
	done
	[ -n "$ready" ] || { echo "Postgres не поднялся за 60 с" >&2; docker logs "$pgc" >&2; exit 1; }

	if [ -n "$src" ]; then
		docker cp "$src" "$pgc":/work/taskboard.db
		echo "источник: $src"
	else
		# Снимок (VACUUM INTO) — цельный файл; рабочую базу с её журналом из-под доски не копируем.
		docker exec "$pgc" sh -c 'f=$(ls -1t /src/backups/taskboard-*.db 2>/dev/null | head -n 1); [ -n "$f" ] || { echo "в томе нет снимков /backups/taskboard-*.db" >&2; exit 1; }; cp "$f" /work/taskboard.db; echo "источник: снимок $(basename "$f")"'
	fi
	docker exec "$pgc" chown -R 65532:65532 /work

	echo "== схема копии SQLite — до версии этого образа (на рабочем файле это делает сама доска при старте)"
	docker run --rm -d --name "$app" --network "$net" -v "$id":/data -e TASKBOARD_TOKEN "$image" >/dev/null
	ready=""
	for _ in $(seq 1 60); do
		if docker exec "$app" /doska -health >/dev/null 2>&1; then ready=1; break; fi
		sleep 1
	done
	[ -n "$ready" ] || { echo "доска на копии SQLite не поднялась" >&2; docker logs "$app" 2>&1 | tail -n 20 >&2; exit 1; }
	docker stop "$app" >/dev/null

	export MIGRATE_DATABASE_URL="postgres://postgres:${POSTGRES_PASSWORD}@${pgc}:5432/postgres?sslmode=disable"
	once() { docker run --rm --network "$net" -v "$id":/data -e MIGRATE_DATABASE_URL -e TASKBOARD_TOKEN "$image" "$@"; }
	echo "== схема Postgres"
	once -migrate
	echo "== пробный прогон"
	once -import-sqlite "$SQLITE" -n
	echo "== перенос"
	once -import-sqlite "$SQLITE"
	echo "== сверка"
	once -verify-sqlite "$SQLITE"
	echo "== доска на Postgres с перенесёнными данными"
	DATABASE_URL=$MIGRATE_DATABASE_URL docker run --rm -d --name "$app" --network "$net" -v "$id":/data \
		-e TASKBOARD_TOKEN -e DATABASE_URL "$image" >/dev/null
	ready=""
	for _ in $(seq 1 60); do
		if docker exec "$app" /doska -health >/dev/null 2>&1; then ready=1; break; fi
		sleep 1
	done
	[ -n "$ready" ] || { echo "доска на Postgres не поднялась" >&2; docker logs "$app" 2>&1 | tail -n 20 >&2; exit 1; }
	echo "репетиция пройдена: перенос сошёлся, доска на Postgres отвечает"
}

# Общая подготовка dry/apply/verify: Postgres из compose поднят, схема накатана, роль приложения с паролем.
prepare() {
	for k in DATABASE_URL POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL COMPOSE_PROFILES; do
		if [ -n "${!k:-}" ]; then
			echo "$k задан в окружении оболочки — он перебьёт .env у compose; снимите (unset $k)" >&2
			exit 1
		fi
	done
	for k in POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD MIGRATE_DATABASE_URL; do
		[ -n "$(envval "$k")" ] || { echo "в .env нет $k (README, «Postgres в эксплуатации»)" >&2; exit 1; }
	done
	export COMPOSE_PROFILES=pg
	# Образ доски должен уметь перенос: старый принял бы флаг за ошибку уже после подъёма Postgres.
	local help
	help=$(docker compose run --rm --no-deps doska -h 2>&1 || true)
	grep -q -- '-import-sqlite' <<<"$help" ||
		{ echo "образ доски не знает -import-sqlite: сначала выкатите эту версию (scripts/deploy.sh)" >&2; exit 1; }
	echo "== Postgres: сервис, схема, роль приложения"
	docker compose up -d --wait postgres
	MIGRATE_DATABASE_URL=$(envval MIGRATE_DATABASE_URL)
	export MIGRATE_DATABASE_URL
	docker compose run --rm --no-deps -e MIGRATE_DATABASE_URL doska -migrate
	scripts/pg-app-role.sh
}

tool() { docker compose run --rm --no-deps -e MIGRATE_DATABASE_URL doska "$@"; }

case "$MODE" in
check)
	check "${2:-}"
	;;
dry)
	prepare
	echo "== пробный прогон: перенос и сверка, транзакция откатывается"
	tool -import-sqlite "$SQLITE" -n
	;;
apply)
	# Подтверждение — первым: дальше docker compose run читает стандартный ввод.
	if [ -n "${IMPORT_REPLACE:-}" ]; then
		cat >&2 <<'WARN'
IMPORT_REPLACE: все данные в Postgres будут СТЁРТЫ и заменены содержимым файла SQLite.
Всё, что доска записала в Postgres после переключения (задачи, комментарии, пользователи, токены), пропадёт;
останется только копия preimport-*.dump. Чтобы продолжить, введите: replace
WARN
		read -r answer || answer=""
		[ "$answer" = replace ] || { echo "не подтверждено — перенос не начат" >&2; exit 1; }
	fi
	prepare
	# Остановлена — значит контейнер доски есть и он exited. Ошибка compose и любое другое состояние
	# (running, restarting, paused, created) — отказ: молчание здесь не знак остановки.
	state=$(docker compose ps -a --format '{{.State}}' doska) ||
		{ echo "состояние доски узнать не удалось (docker compose ps) — перенос не начат" >&2; exit 1; }
	for st in $state; do
		if [ "$st" != exited ]; then
			echo "доска не остановлена (состояние: $st): docker compose stop doska — иначе записи после переноса останутся только в SQLite" >&2
			exit 1
		fi
	done
	cid=$(docker compose ps -aq doska)
	[ -n "$cid" ] || { echo "контейнера доски нет — копию файла SQLite снять не с чего; поднимите и остановите доску" >&2; exit 1; }
	args=()
	if [ -n "${IMPORT_REPLACE:-}" ]; then
		echo "== копия Postgres перед заменой данных"
		docker compose run --rm --no-deps pgbackup once preimport
		args=(-import-replace)
	fi
	echo "== копия файла SQLite в томе доски"
	# В образе доски нет cp: копирует вспомогательный контейнер с томами остановленной доски.
	docker run --rm --volumes-from "$cid" "${PG_IMAGE:-postgres:17.6}" sh -c '
		set -e
		dst=/data/taskboard.db.before-pg-$(date +%Y%m%d-%H%M%S)
		cp -p /data/taskboard.db "$dst"
		for s in wal shm; do [ ! -e "/data/taskboard.db-$s" ] || cp -p "/data/taskboard.db-$s" "$dst-$s"; done
		echo "копия: $dst"'
	echo "== перенос"
	tool -import-sqlite "$SQLITE" ${args[@]+"${args[@]}"}
	cat <<'NEXT'

Данные в Postgres и сверены; у файла SQLite стоит метка переноса — без DATABASE_URL доска на нём не стартует.
Дальше (README, «Переключение на Postgres»):
  1. в .env добавить DATABASE_URL (роль taskboard_app) и COMPOSE_PROFILES=pg;
  2. docker compose up -d && curl -s http://127.0.0.1:8095/healthz
  3. открыть 2–3 карточки и сверить глазами с тем, что было.
Откат: убрать DATABASE_URL из .env, docker compose run --rm --no-deps doska -back-to-sqlite,
docker compose up -d doska. Файл SQLite не тронут; записанное в Postgres в него не попадёт.
NEXT
	;;
verify)
	prepare
	echo "== сверка Postgres с $SQLITE"
	tool -verify-sqlite "$SQLITE"
	;;
*)
	sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
	exit 1
	;;
esac
