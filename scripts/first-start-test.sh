#!/usr/bin/env bash
# Walks the first start of compose.yaml on a throwaway copy of the sources: no .env, sign-in, repeated up, down/up,
# .env passwords and back, lost password volumes, restore on a new computer, deploy/compose.yaml, and the upgrade of
# an installation with .env from the sources in OLD (default: OLD_REF, the last version that needed them).
#   scripts/first-start-test.sh
# Own project, container, volume and image names (NAME) and port (PORT); everything it made is removed at the end.
# no `| grep -q` here: it stops reading at the first match, and pipefail turns that into "not found"
set -Eeuo pipefail
trap 'echo "FAIL: line $LINENO: $BASH_COMMAND" >&2' ERR
cd "$(dirname "$0")/.."
SRC=$PWD
export MSYS_NO_PATHCONV=1

P=${NAME:-doska-first-$$}
PORT=${PORT:-18334}
URL=http://127.0.0.1:$PORT
WORK=$(mktemp -d)
OWNER_PW="first-start-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"
[[ $P =~ ^doska-.+ ]] || { echo "NAME must begin with doska-" >&2; exit 1; }
export COMPOSE_PROJECT_NAME=$P
unset COMPOSE_FILE COMPOSE_PROFILES DOSKA_IMAGE DOSKA_TAG DOSKA_BIND POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD DATABASE_URL MIGRATE_DATABASE_URL

step() { echo; echo "== $*"; }
ok() { echo "ok: $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }

cleanup() {
	for d in "$WORK"/src "$WORK"/up "$WORK"/one; do
		[ -f "$d/compose.yaml" ] && (cd "$d" && docker compose down -v --remove-orphans >/dev/null 2>&1) || true
	done
	docker image rm "$P:local" "$P:old" >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# renamed <compose file> <copy>: names and port of the copy never meet a running board. A file with real names never
# lies under the name compose reads: cleanup runs `down -v`.
renamed() {
	local new=$2.new
	sed -e 's/\r$//' -e "s/^name: doska\$/name: $P/" -e "s/container_name: doska\$/container_name: $P/" \
		-e "s/name: taskboard-data\$/name: $P-data/" -e "s/name: doska-data\$/name: $P-data/" \
		-e "s/127\.0\.0\.1:809[56]/127.0.0.1:$PORT/g" -e "s/localhost:809[56]/localhost:$PORT/g" \
		-e "s/doska:local/$P:local/g" -e "s|grinevr/doska:\${DOSKA_TAG:-latest}|$P:local|g" "$1" >"$new"
	! grep -vE '^ *#' "$new" | grep -E '^name: doska$|container_name: doska$|name: (taskboard|doska)-data$|:809[56]|doska:local|grinevr/doska' ||
		die "$1: a real name is left in the copy"
	grep -qx "name: $P" "$new" && grep -q "container_name: $P\$" "$new" && grep -q "name: $P-data\$" "$new" ||
		die "$1: the copy is not renamed"
	mv "$new" "$2"
}
sources() { # <dir> <compose file>
	mkdir -p "$1"
	rm -rf "$1"/cmd "$1"/internal
	cp -r cmd internal scripts go.mod go.sum Dockerfile .dockerignore "$1"/
	find "$1" -type f \( -name '*.sh' -o -name Dockerfile \) -exec sed -i 's/\r$//' {} +
	renamed "$2" "$1/compose.yaml"
}

healthy() {
	for _ in $(seq 1 60); do
		[ "$(docker exec "$P" /doska -health 2>/dev/null | tr -d '\r')" = ok ] && return 0
		sleep 1
	done
	docker compose ps -a >&2; docker compose logs --tail 20 >&2
	die "the board does not answer"
}
set_owner() { echo "$OWNER_PW" | docker exec -i "$P" /doska -set-password owner >/dev/null 2>&1 || die "set-password"; }
signin() {
	local code
	code=$(curl -s -o /dev/null -w '%{http_code}' -c "$WORK/jar" --data-urlencode username=owner \
		--data-urlencode "password=$OWNER_PW" "$URL/login")
	[ "$code" = 303 ] && grep -q "$PORT\|127.0.0.1" "$WORK/jar" || die "sign-in answered $code"
	[ "$(curl -s -o /dev/null -w '%{http_code}' -b "$WORK/jar" "$URL/")" = 200 ] || die "the board page after sign-in"
}
api() { curl -sS --fail-with-body -b "$WORK/jar" -H 'Content-Type: application/json' "$@"; }
make_issue() {
	api -d '{"key":"first"}' "$URL/api/projects" >"$WORK/out" || die "create a project: $(cat "$WORK/out")"
	api -d '{"title":"survives","project":"first"}' "$URL/api/tasks" >"$WORK/out" || die "create an issue: $(cat "$WORK/out")"
}
# the time of the dump, through the volume the board only reads
backup_time() { docker compose exec -T pgbackup cat /backup-state/last-backup 2>/dev/null | tr -d '\r'; }
backup_noted() {
	for _ in $(seq 1 60); do
		[[ $(backup_time) =~ ^[0-9]+$ ]] && return 0
		sleep 1
	done
	docker compose logs pgbackup --tail 20 >&2
	die "no time of the last dump"
}
health() { docker exec "$P" /doska -health | tr -d '\r'; }
backup_check() {
	local t
	backup_noted; t=$(backup_time)
	docker inspect -f '{{range .Mounts}}{{.Destination}}={{.RW}} {{end}}' "$P" >"$WORK/mounts"
	grep -q '/backup-state=false' "$WORK/mounts" && ! grep -q '/backups=' "$WORK/mounts" || die "the board's mounts: $(cat "$WORK/mounts")"
	# a restart: the board reads the file at most once a minute
	docker compose exec -T pgbackup sh -c 'echo 1 >/backup-state/last-backup'
	docker compose restart doska >/dev/null 2>&1; healthy_line
	[ "$(health)" = $'ok\nbackup: late' ] || die "the board did not read a late time: $(health)"
	curl -s -b "$WORK/jar" "$URL/" | grep 'docs/setup[.a-z]*md#' >/dev/null || die "no banner about the backup"
	docker compose exec -T pgbackup sh -c "echo $t >/backup-state/last-backup"
	docker compose restart doska >/dev/null 2>&1; healthy
	! curl -s -b "$WORK/jar" "$URL/" | grep 'docs/setup[.a-z]*md#' >/dev/null || die "a banner with a fresh backup"
}
healthy_line() {
	for _ in $(seq 1 60); do
		[ "$(health 2>/dev/null | head -1)" = ok ] && return 0
		sleep 1
	done
	die "the board does not answer"
}
has_issue() { api "$URL/api/tasks?backlog=1" | grep '"survives"' >/dev/null || die "the issue is gone"; }

secret() { docker compose run --rm --no-deps -T --entrypoint cat approle "/secrets/$1/password" 2>/dev/null; }
sql() { docker compose exec -T postgres psql -X -qtA -v ON_ERROR_STOP=1 -U taskboard_owner -d "${DB:-taskboard}" -c "$1"; }
verifier() { sql "select rolpassword from pg_authid where rolname = 'taskboard_owner'"; }
ids() { docker inspect -f '{{.Id}}' "$P" "$(docker compose ps -q postgres)" | tr '\n' ' '; }

# no password in any log, in the argv or environment of the board, or in an image layer
no_leak() {
	local owner app
	owner=$(secret owner); app=$(secret app)
	[ ${#owner} -ge 24 ] && [ ${#app} -ge 24 ] && [ "$owner" != "$app" ] || die "weak passwords"
	docker compose logs --no-color >"$WORK/logs" 2>&1
	docker inspect "$P" >"$WORK/inspect"
	docker history --no-trunc "$P:local" >"$WORK/history"
	for pw in "$owner" "$app" "$OWNER_PW"; do
		! grep -qF -- "$pw" "$WORK/logs" "$WORK/inspect" "$WORK/history" || die "a password in the log, inspect or layers"
	done
	! docker inspect -f '{{range .Mounts}}{{.Name}} {{end}}' "$P" | grep secret-owner >/dev/null || die "the board mounts the schema owner's secret"
}

step "fresh folder, no .env: docker compose up -d"
sources "$WORK/src" compose.yaml
cd "$WORK/src"
docker compose up -d
healthy
docker compose logs doska 2>&1 | grep 'set-password' >/dev/null || die "the log does not say how to set the password of the owner account"
set_owner; signin; make_issue; has_issue; no_leak
ok "up, sign-in, issue, no password in logs, inspect, layers"
backup_check
ok "the time of the first dump is there, the board reads it and nothing else of the copies"
docker compose run --rm --no-deps -T --entrypoint sh approle -c 'stat -c "%a %u:%g %n" /secrets/*/*'

step "repeated up"
passwords() { echo "$(secret owner) $(secret app) $(verifier)"; }
before="$(ids) $(passwords)"
docker compose up -d
healthy
[ "$before" = "$(ids) $(passwords)" ] || die "a repeated up changed something"
kept=$(passwords)
ok "same containers, same passwords"

step "down, up"
docker compose down
docker compose up -d
healthy; signin; has_issue
[ "$kept" = "$(passwords)" ] || die "down/up changed a password"
ok "data, session and passwords kept"

step "upgrade of the image"
echo "// rebuilt" >>internal/app/prepare.go
kept=$(passwords)
docker compose up -d --build
healthy; signin; has_issue
[ "$kept" = "$(passwords)" ] || die "a new image changed a password"
ok "a new image changes nothing"

step "generated -> .env passwords -> .env removed"
printf 'POSTGRES_PASSWORD=envowner%s\nTASKBOARD_APP_PASSWORD=envapp%s\n' "$$" "$$" >.env
docker compose up -d
healthy; signin; has_issue
[ "$(secret owner)" = "envowner$$" ] && [ "$(secret app)" = "envapp$$" ] || die ".env does not win"
docker compose logs pgowner 2>&1 | grep 'replaced' >/dev/null || die "pgowner did not say what it did"
rm .env
docker compose up -d
healthy; signin; has_issue
[ "$(secret owner)" = "envowner$$" ] || die "removing .env changed the password"
ok "both ways work; without .env the last password stays"

step "password volumes lost, pgdata alive"
docker compose down
docker volume rm "${P}_secret-owner" "${P}_secret-app" "${P}_pgtools" >/dev/null
docker compose up -d
healthy; signin; has_issue
[ "$(secret owner)" != "envowner$$" ] || die "no new password"
docker compose run --rm --no-deps -T pgbackup once lost | grep lost- >/dev/null || die "backup after the new password"
no_leak
ok "new passwords, the same data"

step "restore on a new computer (docs/setup.md, Backups)"
docker compose run --rm --no-deps -T pgbackup once moved >/dev/null
docker compose cp pgbackup:/backups "$WORK/copies" >/dev/null 2>&1
dump=$(basename "$(ls "$WORK"/copies/moved-*.dump)")
docker compose down -v >/dev/null 2>&1
docker compose up -d --wait postgres pgbackup
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose cp "$WORK/copies/." pgbackup:/backups/
docker compose run --rm --no-deps -T pgbackup once prerestore
DB=postgres sql 'CREATE DATABASE taskboard_restore'
DB=postgres sql 'REVOKE TEMPORARY ON DATABASE taskboard_restore FROM PUBLIC'
docker compose run --rm --no-deps -T --entrypoint pg_restore pgbackup -h postgres -U taskboard_owner \
	-d taskboard_restore --no-owner --exit-on-error --single-transaction "/backups/$dump"
docker compose stop doska pgbackup
DB=postgres sql 'ALTER DATABASE taskboard RENAME TO taskboard_old'
DB=postgres sql 'ALTER DATABASE taskboard_restore RENAME TO taskboard'
docker compose up -d
healthy; signin; has_issue
ok "restored with passwords of its own"
docker compose down -v >/dev/null 2>&1
cd - >/dev/null

step "deploy/compose.yaml alone in an empty folder"
mkdir -p "$WORK/one"
renamed deploy/compose.yaml "$WORK/one/compose.yaml"
cd "$WORK/one"
docker compose up -d
healthy; set_owner; signin; make_issue; has_issue; no_leak
backup_check
docker compose run --rm --no-deps -T pgbackup once one | grep one- >/dev/null || die "backup without a script next to it"
docker compose down -v >/dev/null 2>&1
ok "one file is enough"
cd - >/dev/null

step "upgrade of an installation with .env"
if [ -z "${OLD:-}" ]; then
	OLD=$WORK/oldsrc
	mkdir -p "$OLD" && git archive "${OLD_REF:-1535e67}" | tar -x -C "$OLD"
fi
mkdir "$WORK/up"
tar -c -C "$OLD" --exclude=./compose.yaml --exclude=./compose.override.yaml --exclude=./.env . | tar -x -C "$WORK/up"
find "$WORK/up" -type f \( -name '*.sh' -o -name Dockerfile \) -exec sed -i 's/\r$//' {} +
renamed "$OLD/compose.yaml" "$WORK/up/compose.yaml"
printf 'POSTGRES_PASSWORD=oldowner%s\nTASKBOARD_APP_PASSWORD=oldapp%s\n' "$$" "$$" >"$WORK/up/.env"
cd "$WORK/up"
# the board first: older compose files may start the backup beside the first migrations, which can deadlock
docker compose up -d --build doska
docker compose up -d
healthy; set_owner; signin; make_issue; has_issue
old_verifier=$(verifier)
(cd "$SRC" && sources "$WORK/up" compose.yaml)
docker compose up -d --build
healthy; signin; has_issue
[ "$(verifier)" = "$old_verifier" ] || die "the upgrade changed the database password"
[ "$(secret owner)" = "oldowner$$" ] && [ "$(secret app)" = "oldapp$$" ] || die "not the passwords of .env"
! docker compose logs pgowner 2>&1 | grep replaced >/dev/null || die "pgowner touched a password that works"
# the dump of the old version is younger than a day: its time must be noted without a new one
backup_noted
ok "an installation with .env goes on as it was"

echo; echo "ALL OK"
