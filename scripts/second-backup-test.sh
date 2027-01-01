#!/usr/bin/env bash
# The whole path of the second place of the copies on a throwaway copy of compose.yaml: a folder and SFTP, the second
# place down and back, rotation, then a restore on an empty board by the commands of docs/setup.md.
#   scripts/second-backup-test.sh
# Own project, container, volume and image names (NAME) and port (PORT); everything it made is removed at the end.
# no `| grep -q` here: it stops reading at the first match, and pipefail turns that into "not found"
set -Eeuo pipefail
trap 'echo "FAIL: line $LINENO: $BASH_COMMAND" >&2' ERR
cd "$(dirname "$0")/.."
export MSYS_NO_PATHCONV=1

P=${NAME:-doska-second-$$}
PORT=${PORT:-18343}
URL=http://127.0.0.1:$PORT
WORK=$(mktemp -d)
# docker on Windows takes C:/..., not /tmp/...
if command -v cygpath >/dev/null; then WORK=$(cygpath -m "$WORK"); fi
[[ $P =~ ^doska-.+ ]] || { echo "NAME must begin with doska-" >&2; exit 1; }
export COMPOSE_PROJECT_NAME=$P
unset COMPOSE_FILE COMPOSE_PROFILES DOSKA_IMAGE POSTGRES_PASSWORD TASKBOARD_APP_PASSWORD DATABASE_URL MIGRATE_DATABASE_URL
unset BACKUP_SECOND_DIR BACKUP_SECOND_SSH BACKUP_SECOND_SSH_PORT BACKUP_SECOND_CONF PG_BACKUP_KEEP
PG_IMAGE=postgres:17.6
OWNER_PW="second-test-$(head -c 12 /dev/urandom | od -An -tx1 | tr -d ' \n')"

step() { echo; echo "== $*"; }
ok() { echo "ok: $*"; }
die() { echo "FAIL: $*" >&2; exit 1; }

cleanup() {
	cd /
	docker rm -f "$P-nas" "$P-holder" >/dev/null 2>&1 || true
	[ ! -f "$WORK/src/compose.yaml" ] || (cd "$WORK/src" && docker compose down -v --remove-orphans >/dev/null 2>&1) || true
	docker volume rm "$P-fetched" "$P-full" >/dev/null 2>&1 || true
	docker image rm "$P:local" "$P-pgoffsite" "$P-nas" >/dev/null 2>&1 || true
	# files made by containers belong to root
	docker run --rm -v "$WORK":/w "$PG_IMAGE" find /w -mindepth 1 -delete >/dev/null 2>&1 || true
	rmdir "$WORK" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT TERM

S=$WORK/src
mkdir -p "$S/offsite" "$WORK/second" "$WORK/own"
cp -r cmd internal scripts go.mod go.sum Dockerfile .dockerignore "$S"/
find "$S" -type f \( -name '*.sh' -o -name Dockerfile \) -exec sed -i 's/\r$//' {} +
sed -e 's/\r$//' -e "s/^name: doska\$/name: $P/" -e "s/container_name: doska\$/container_name: $P/" \
	-e "s/name: taskboard-data\$/name: $P-data/" -e "s/127\.0\.0\.1:8095/127.0.0.1:$PORT/g" \
	-e "s/localhost:8095/localhost:$PORT/g" -e "s/doska:local/$P:local/g" compose.yaml >"$S/compose.new"
! grep -vE '^ *#' "$S/compose.new" | grep -E '^name: doska$|container_name: doska$|name: taskboard-data$|:8095|doska:local' ||
	die "a real name is left in the copy"
mv "$S/compose.new" "$S/compose.yaml"
cd "$S"

step "keys: the public one for the board's computer, the private one kept apart, with a passphrase"
docker run --rm --network none -v "$WORK/own":/k -v "$S/offsite":/pub "$PG_IMAGE" bash -ec '
	export GNUPGHOME=$(mktemp -d)
	gpg --batch --pinentry-mode loopback --passphrase secret-phrase --quick-gen-key "doska backup" default default never
	gpg --armor --export >/pub/backup.pub.asc
	gpg --batch --pinentry-mode loopback --passphrase secret-phrase --armor --export-secret-keys >/k/secret.asc
' >/dev/null 2>&1

cat >.env <<EOF
DOSKA_ADMIN_PASSWORD=$OWNER_PW
PG_BACKUP_KEEP=3
COMPOSE_PROFILES=offsite
BACKUP_SECOND_DIR=$WORK/second
EOF

healthy() {
	for _ in $(seq 1 90); do
		[ "$(docker exec "$P" /doska -health 2>/dev/null | head -1 | tr -d '\r')" = ok ] && return 0
		sleep 1
	done
	docker compose ps -a >&2; docker compose logs --tail 20 >&2
	die "the board does not answer"
}
signin() {
	[ "$(curl -s -o /dev/null -w '%{http_code}' -c "$WORK/jar" --data-urlencode username=owner \
		--data-urlencode "password=$OWNER_PW" "$URL/login")" = 303 ] || die "sign-in"
}
api() { curl -sS --fail-with-body -b "$WORK/jar" "$@"; }
json() { api -H 'Content-Type: application/json' "$@"; }
attach() { api -H 'Content-Type: application/octet-stream' -H "X-Filename: $1" --data-binary "$2" "$URL/api/tasks/$T/attachments"; }
# one run of the sender with its own settings: arguments of `compose run`
once() { docker compose run --rm --no-deps -T "$@" pgoffsite once </dev/null 2>&1; }
listing() { (cd "$1" && find . -type f -exec sha256sum {} + | sort -k2); }
send() { docker compose exec -T pgoffsite bash /tools/pg-second.sh once </dev/null 2>&1; }
dump() { sleep 1; docker compose exec -T pgbackup bash /tools/pg-backup.sh once </dev/null >/dev/null; }
there() { ls "$WORK/second" | grep -c "${1:-\\.dump\\.gpg\$}" || true; }
att_there() { ls "$WORK/second/attachments" | wc -l | tr -d ' '; }
state() { docker compose exec -T pgoffsite cat /backup-state/last-second </dev/null | tr -d '\r'; }
health() { docker exec "$P" /doska -health | tr -d '\r'; }
files() { docker run --rm -v "$P-data":/data:ro "$PG_IMAGE" sh -c 'ls /data/attachments | sort'; }
local_dumps() { docker compose exec -T pgbackup sh -c 'ls /backups | grep -c "^taskboard-.*\.dump$"' </dev/null | tr -d '\r'; }

step "up with a folder as the second place; the folder is not prepared yet"
docker compose up -d --build 2>&1 | tail -3
healthy; signin
json -d '{"key":"first"}' "$URL/api/projects" >/dev/null
json -d '{"title":"MARKER-TITLE","project":"first"}' "$URL/api/tasks" >"$WORK/out"
T=$(grep -o '"id": *[0-9]*' "$WORK/out" | head -1 | grep -o '[0-9]*$')
json -X PATCH -d '{"comment":"a comment"}' "$URL/api/tasks/$T" >/dev/null
# the demo project of a new board has attachments of its own
base=$(files | grep -c . || true)
attach one.bin "attachment one" >/dev/null
for _ in $(seq 1 60); do [ "$(local_dumps 2>/dev/null)" -ge 1 ] 2>/dev/null && break; sleep 2; done
dump
! send >"$WORK/out" || die "sent into a folder without the marker: $(cat "$WORK/out")"
grep '\.doska-backups' "$WORK/out" >/dev/null || die "$(cat "$WORK/out")"
[ "$(there .)" = 0 ] || die "something was written without the marker"
[ "$(state)" = 0 ] || die "state: $(state)"
[ "$(local_dumps)" -ge 2 ] || die "no local copy while the second place is away"
ok "nothing sent, the local copy is made"

step "the folder is ready: what was missed is sent"
touch "$WORK/second/.doska-backups"
send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(there)" = "$(local_dumps)" ] && [ "$(there '\.counts\.gpg$')" = "$(there)" ] && [ "$(there '\.files\.gpg$')" = "$(there)" ] &&
	[ "$(att_there)" = $((base + 1)) ] && [ "$(there '\.part$')" = 0 ] || die "$(ls -R "$WORK/second")"
! grep -r -E 'MARKER-TITLE|attachment one|PGDMP' "$WORK/second" >/dev/null || die "readable text in the second place"
[[ $(state) -gt 1000 ]] || die "state: $(state)"
docker compose restart doska >/dev/null 2>&1; healthy
[ "$(health)" = ok ] || die "healthz: $(health)"
ok "dump, lists and the attachment are there, encrypted"

step "the board: no copies, no key, no address; a late second place is shown"
docker inspect -f '{{range .Mounts}}{{.Destination}} {{end}}|{{range .Config.Env}}{{println .}}{{end}}' "$P" >"$WORK/inspect"
! grep -E '/backups|/offsite|/second|BACKUP_SECOND_(DIR|SSH)' "$WORK/inspect" >/dev/null || die "$(cat "$WORK/inspect")"
docker compose exec -T pgbackup sh -c 'echo 1 >/backup-state/last-second' </dev/null
docker compose restart doska >/dev/null 2>&1; healthy
[ "$(health)" = $'ok\nsecond backup: late' ] || die "healthz: $(health)"
signin
api "$URL/" >"$WORK/out"
grep 'a-second-place-for-the-copies' "$WORK/out" >/dev/null || die "no banner"
ok "banner and healthz"

step "rotation: three copies; an attachment stays while a kept copy lists it"
attach two.bin "attachment two" >/dev/null
dump; dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(there)" = 3 ] && [ "$(there '\.counts\.gpg$')" = 3 ] && [ "$(att_there)" = $((base + 2)) ] || die "$(ls -R "$WORK/second")"
id=$(api "$URL/api/tasks/$T/attachments" | grep -o '"id": *[0-9]*[^}]*one\.bin' | head -1 | grep -o '[0-9]*' | head -1)
json -X DELETE "$URL/api/attachments/$id" >/dev/null
dump; dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(att_there)" = $((base + 2)) ] || die "gone while a kept copy lists it: $(att_there)"
dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(there)" = 3 ] && [ "$(att_there)" = $((base + 1)) ] || die "not removed: $(ls -R "$WORK/second")"
ok "old copies and the attachment nobody lists are gone"
attach three.bin "attachment three" >/dev/null
dump; send >"$WORK/out" || die "$(cat "$WORK/out")"

step "what the script did not write is left alone"
echo plain >"$WORK/second/taskboard-20200101-000000.dump"
echo plain >"$WORK/second/taskboard-20200101-000000.dump.files"
echo other >"$WORK/second/attachments/my photo.jpg"
echo other >"$WORK/second/attachments/$(printf '%064d' 7)"
dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
for f in taskboard-20200101-000000.dump taskboard-20200101-000000.dump.files "attachments/my photo.jpg" \
	"attachments/$(printf '%064d' 7)"; do
	[ -f "$WORK/second/$f" ] || die "removed: $f"
done
rm "$WORK/second"/taskboard-20200101-* "$WORK/second/attachments/my photo.jpg" "$WORK/second/attachments/$(printf '%064d' 7)"
ok "a plain dump and foreign files stay"

step "another key: refused, nothing changes; a new folder takes it"
mkdir -p "$WORK/conf2" "$WORK/second2"
docker run --rm --network none -v "$WORK/own":/k -v "$WORK/conf2":/pub "$PG_IMAGE" bash -ec '
	export GNUPGHOME=$(mktemp -d)
	gpg --batch --pinentry-mode loopback --passphrase secret-phrase --quick-gen-key "another" default default never
	gpg --armor --output /pub/backup.pub.asc --export
	gpg --batch --pinentry-mode loopback --passphrase secret-phrase --armor --output /k/secret2.asc --export-secret-keys
' >/dev/null 2>&1
listing "$WORK/second" >"$WORK/before"
dump
! BACKUP_SECOND_CONF=$WORK/conf2 once >"$WORK/out" || die "sent with another key"
grep 'другим ключом' "$WORK/out" >/dev/null || die "$(cat "$WORK/out")"
listing "$WORK/second" >"$WORK/after"
cmp -s "$WORK/before" "$WORK/after" || die "the place changed: $(diff "$WORK/before" "$WORK/after")"
docker compose restart doska >/dev/null 2>&1; healthy
[ "$(health)" = $'ok\nsecond backup: late' ] || die "healthz: $(health)"
signin; api "$URL/" >"$WORK/out"
grep -E 'another key|другим ключом' "$WORK/out" >/dev/null || die "no banner of another key"
# a place from before the fingerprint: the newest dump tells whose it is
mv "$WORK/second/.doska-backups-key" "$WORK/key.saved"
! BACKUP_SECOND_CONF=$WORK/conf2 once >"$WORK/out" || die "took a place of another key"
[ ! -f "$WORK/second/.doska-backups-key" ] || die "the fingerprint of another key was written"
send >"$WORK/out" || die "$(cat "$WORK/out")"
cmp -s "$WORK/key.saved" "$WORK/second/.doska-backups-key" || die "the fingerprint was not taken back"
touch "$WORK/second2/.doska-backups"
BACKUP_SECOND_CONF=$WORK/conf2 BACKUP_SECOND_DIR=$WORK/second2 once >"$WORK/out" || die "$(cat "$WORK/out")"
# both sides restore: the old folder with the old key, the new one with the new
restorable() { # <folder> <private key>
	docker volume rm "$P-fetched" >/dev/null 2>&1 || true
	BACKUP_SECOND_DIR=$1 docker compose run --rm --no-deps -T -v "$WORK/own/$2":/restore-key.asc:ro \
		-v "$P-fetched":/restore pgoffsite fetch >"$WORK/out" 2>&1 <<<secret-phrase || die "$(cat "$WORK/out")"
}
restorable "$WORK/second" secret.asc
restorable "$WORK/second2" secret2.asc
ok "refused and untouched; old and new folders both restore"

step "a full place recovers with a lower KEEP"
docker volume create --driver local --opt type=tmpfs --opt device=tmpfs --opt o=size=8m "$P-full" >/dev/null
# holds the tmpfs mounted between the runs
docker run -d --name "$P-holder" -v "$P-full":/f "$PG_IMAGE" sleep 900 >/dev/null
docker exec "$P-holder" touch /f/.doska-backups
once -v "$P-full":/second >"$WORK/out" || die "$(cat "$WORK/out")"
# room for a small attachment, not for the dump
docker exec "$P-holder" sh -c 'cat /dev/zero >/f/filler 2>/dev/null; truncate -s -40K /f/filler'
attach four.bin "attachment four" >/dev/null
dump
atts() { docker exec "$P-holder" sh -c 'cd /f/attachments && stat -c "%n %i" *' | tr -d '\r' | sort; }
was=$(atts | wc -l)
! once -v "$P-full":/second >"$WORK/out" || die "sent to a full place"
atts >"$WORK/atts"
[ "$(wc -l <"$WORK/atts")" = $((was + 1)) ] || die "the attachment did not go before the dump: $(cat "$WORK/out")"
! once -v "$P-full":/second >"$WORK/out" || die "sent to a full place"
[ "$(atts)" = "$(cat "$WORK/atts")" ] || die "an attachment that had arrived was sent again"
[ "$(docker exec "$P-holder" sh -c 'ls /f/*.dump.gpg | wc -l' | tr -d '\r')" = 3 ] || die "a copy was lost on a full place"
once -v "$P-full":/second -e BACKUP_KEEP=1 >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(docker exec "$P-holder" sh -c 'ls /f/*.dump.gpg | wc -l; ls /f/filler | wc -l' | tr -d '\r' | tr '\n' ' ')" = "1 1 " ] ||
	die "$(docker exec "$P-holder" ls -la /f)"
docker rm -f "$P-holder" >/dev/null
ok "the extra copies go first, then the new one fits"

step "SFTP: a throwaway server"
docker build -q -t "$P-nas" - >/dev/null <<'EOF'
FROM alpine:3
RUN apk add --no-cache openssh-server openssh-keygen && ssh-keygen -A && adduser -D keeper && echo keeper:unused-9 | chpasswd \
 && mkdir -p /home/keeper/copies && chown -R keeper /home/keeper
CMD ["/usr/sbin/sshd", "-D", "-e"]
EOF
docker run -d --name "$P-nas" --network "${P}_default" --network-alias nas "$P-nas" >/dev/null
docker exec "$P-nas" sh -ec 'cd /home/keeper; mkdir .ssh; ssh-keygen -q -t ed25519 -N "" -f /tmp/id
	echo "restrict,command=\"internal-sftp\" $(cat /tmp/id.pub)" >.ssh/authorized_keys; chown -R keeper .ssh; chmod 700 .ssh'
docker exec "$P-nas" cat /tmp/id >offsite/id
echo "nas $(docker exec "$P-nas" cat /etc/ssh/ssh_host_ed25519_key.pub)" >offsite/known_hosts
sed -i "s|^BACKUP_SECOND_DIR=.*|BACKUP_SECOND_SSH=keeper@nas:copies|" .env
docker compose up -d 2>&1 | tail -3; healthy
nas() { docker exec "$P-nas" sh -c "cd /home/keeper/copies && $1" | tr -d '\r'; }
! send >"$WORK/out" || die "sent without the marker over SFTP"
nas 'touch .doska-backups; chown keeper .doska-backups'
send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(nas 'ls *.dump.gpg | wc -l')" = 3 ] && [ "$(nas 'ls *.dump.counts.gpg | wc -l')" = 3 ] &&
	[ "$(nas 'ls attachments | wc -l')" = $((base + 3)) ] || die "$(nas 'ls -R')"
[[ $(state) -gt 1000 ]] || die "state: $(state)"
ok "sent over SFTP"

step "the server stops, a copy is made, the server returns"
docker stop "$P-nas" >/dev/null
before=$(state)
dump
! send >"$WORK/out" || die "sent to a stopped server"
[ "$(state)" = "$before" ] || die "the state moved without a server"
docker start "$P-nas" >/dev/null; sleep 2
# a half-sent file of an interrupted run
nas 'echo half >taskboard-20000101-000000.dump.gpg.part; chown keeper taskboard-*.part'
send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(state)" -gt "$before" ] && [ "$(nas 'ls | grep -c part || true')" = 0 ] && [ "$(nas 'ls *.dump.gpg | wc -l')" = 3 ] ||
	die "$(nas 'ls -R')"
ok "sent after the server came back, no .part left"

step "rotation over SFTP"
dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
[ "$(nas 'ls *.dump.gpg | wc -l')" = 3 ] && [ "$(nas 'ls *.dump.counts.gpg | wc -l')" = 3 ] &&
	[ "$(nas 'ls *.dump.files.gpg | wc -l')" = 3 ] || die "$(nas 'ls -R')"
ok "three copies stay"

step "fetch from the folder, which still holds the copies sent there"
BACKUP_SECOND_SSH= BACKUP_SECOND_DIR=$WORK/second docker compose run --rm --no-deps -T -v "$WORK/own/secret.asc":/restore-key.asc:ro \
	-v "$P-fetched":/restore pgoffsite fetch >"$WORK/out" 2>&1 <<<secret-phrase || die "$(cat "$WORK/out")"
docker run --rm -v "$P-fetched":/r:ro "$PG_IMAGE" bash -ec 'pg_restore -l /r/*.dump >/dev/null
	while read -r h; do [ "$(sha256sum "/r/attachments/$h" | cut -c1-64)" = "$h" ]; done < <(cat /r/*.files)' || die "the fetched copy"
ok "the newest copy of the folder, its dump and files are whole"

count() {
	docker compose exec -T postgres psql -X -qtA -U taskboard_owner -d "${1:-taskboard}" -c \
		"select (select count(*) from tasks), (select count(*) from entries), (select count(*) from attachments)" </dev/null | tr -d '\r'
}
want=$(count)
# files of deleted attachments stay on the disk for a while, after the database has dropped them
want_files=$(docker compose exec -T postgres psql -X -qtA -U taskboard_owner -d taskboard -c \
	"select distinct sha256 from attachments" </dev/null | tr -d '\r')
[ -n "$want_files" ] || die "no attachments to compare"

step "an empty computer: only .env, the second place, the key"
dump; send >"$WORK/out" || die "$(cat "$WORK/out")"
docker compose down -v >/dev/null 2>&1
docker compose up -d --wait postgres >/dev/null 2>&1
docker compose run --rm --no-deps migrate >/dev/null 2>&1
docker compose run --rm --no-deps approle >/dev/null 2>&1
echo secret-phrase | docker compose run --rm --no-deps -T -v "$WORK/own/secret.asc":/restore-key.asc:ro \
	-v "${P}_pgbackups":/restore pgoffsite fetch >"$WORK/out" 2>&1 || die "$(cat "$WORK/out")"
name=$(docker compose run --rm --no-deps -T --entrypoint sh pgbackup -c 'ls /backups/*.dump' </dev/null 2>/dev/null | tr -d '\r')
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 -q \
	-c 'CREATE DATABASE taskboard_restore' -c 'REVOKE TEMPORARY ON DATABASE taskboard_restore FROM PUBLIC' </dev/null
docker compose run --rm --no-deps -T --entrypoint pg_restore pgbackup \
	-h postgres -U taskboard_owner -d taskboard_restore --no-owner --exit-on-error --single-transaction "$name" </dev/null
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 -q \
	-c 'ALTER DATABASE taskboard RENAME TO taskboard_old' -c 'ALTER DATABASE taskboard_restore RENAME TO taskboard' </dev/null
docker run --rm -v "${P}_pgbackups":/backups:ro -v "$P-data":/data alpine sh -c '
	mkdir -p /data/attachments && cp -r /backups/attachments/. /data/attachments/ && chown 65532:65532 /data && chown -R 65532:65532 /data/attachments'
docker compose up -d >/dev/null 2>&1; healthy
[ "$(count)" = "$want" ] || die "counts: $(count), were $want"
got=$(files)
for f in $want_files; do grep -x "$f" <<<"$got" >/dev/null || die "a file is missing: $f"; done
signin
[ "$(api "$URL/api/tasks/$T/attachments" | grep -o 'two\.bin\|three\.bin' | sort -u | wc -l | tr -d ' ')" = 2 ] || die "attachments in the API"
ok "issues, comments, attachments: $want"

echo; echo "second-backup-test: ok"
