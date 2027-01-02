#!/usr/bin/env bash
# Sends the daily pgbackup copies to a second place, encrypted to a public key: the server cannot read old ones.
#   pg-second.sh loop            # sends what is missing, repeats
#   pg-second.sh once
#   pg-second.sh fetch [name]    # get a copy (latest by default) with attachments into RESTORE_DIR
# Place: BACKUP_SECOND_DIR (a folder, SECOND_PATH in the container) or BACKUP_SECOND_SSH ([user@]host:path).
# It must hold the file .doska-backups, or an unmounted network disk would look like an empty folder.
# A dump appears last, under its name only after verification: <name>.dump.gpg is a whole copy.
set -euo pipefail

DIR=${BACKUP_DIR:-/backups}
KEEP=${BACKUP_KEEP:-14}
CONF=${BACKUP_SECOND_CONF_DIR:-/offsite}
WORK=${BACKUP_SECOND_WORK:-/work}
STATE=${BACKUP_SECOND_STATE_FILE:-/backup-state/last-second}
MOUNT=${SECOND_PATH:-/second}
TO_DIR=${BACKUP_SECOND_DIR:-}
TO_SSH=${BACKUP_SECOND_SSH:-}
EVERY=${BACKUP_SECOND_EVERY:-600}
LIMIT=${BACKUP_SECOND_TIMEOUT:-3600}
MARKER=.doska-backups
KEYFILE=.doska-backups-key
# the script writes only these names and removes only them
NAME_RE='^taskboard-[0-9]{8}-[0-9]{6}\.dump'
ATT_RE='^[0-9a-f]{64}\.gpg'

log() { echo "$(date '+%F %T') pg-second: $*"; }
fail() { log "$*" >&2; return 1; }

[[ $KEEP =~ ^0*[1-9][0-9]*$ ]] || { fail "BACKUP_KEEP=$KEEP, нужно число не меньше 1" || exit 2; }

# ---- the place: a folder or sftp ----

setup() {
	[ -z "$TO_DIR" ] || [ -z "$TO_SSH" ] || { fail "заданы и BACKUP_SECOND_DIR, и BACKUP_SECOND_SSH — нужно одно"; return 1; }
	[ -n "$TO_DIR$TO_SSH" ] || { fail "не задано ни BACKUP_SECOND_DIR, ни BACKUP_SECOND_SSH"; return 1; }
	mkdir -p "$WORK" && exec 9>"$WORK/.lock" || return 1
	# a manual check next to loop would overwrite its temporary files
	flock 9 || return 1
	mkdir -p "$WORK/lists" "$WORK/tmp" || return 1
	[ -n "$TO_SSH" ] || return 0
	local re='^([^:]*\[[^]]*\]|[^:[]+):(.*)$'
	[[ $TO_SSH =~ $re ]] || { fail "BACKUP_SECOND_SSH: нужно [user@]host:путь"; return 1; }
	HOST=${BASH_REMATCH[1]} RPATH=${BASH_REMATCH[2]:-.}
	[[ $RPATH != *[\"\*\?\[\\]* && $HOST != -* ]] || { fail "BACKUP_SECOND_SSH: в пути не должно быть кавычек и * ? [ \\"; return 1; }
	[ -s "$CONF/id" ] && [ -s "$CONF/known_hosts" ] || { fail "нет ключа SSH $CONF/id или $CONF/known_hosts"; return 1; }
	# ssh refuses a key others can read, and a mounted file has permissions that are not ours
	(umask 077 && cat "$CONF/id" >/tmp/id) || return 1
}

# sftp commands one per line; the first failure without a "-" stops the batch
sftp_run() {
	printf '%s\n' "$@" | timeout "$LIMIT" sftp -q -b - -P "${BACKUP_SECOND_SSH_PORT:-22}" -i /tmp/id \
		-o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$CONF/known_hosts" \
		-o ConnectTimeout=30 -o ServerAliveInterval=30 -o ServerAliveCountMax=4 \
		-o ControlMaster=auto -o ControlPath=/tmp/cm-%C -o ControlPersist=60 "$HOST"
}

r_ready() {
	if [ -n "$TO_SSH" ]; then
		sftp_run "ls \"$RPATH/$MARKER\"" >/dev/null
	else
		timeout 60 test -f "$MOUNT/$MARKER"
	fi
}

r_mkdir() {
	if [ -n "$TO_SSH" ]; then
		sftp_run "-mkdir \"$RPATH/attachments\"" >/dev/null 2>&1
	else
		mkdir -p "$MOUNT/attachments"
	fi
}

# file names in a subfolder ("." is the folder itself)
r_list() {
	local out
	if [ -n "$TO_SSH" ]; then
		out=$(sftp_run "ls -1a \"$RPATH/$1\"") || return 1
	else
		out=$(timeout "$LIMIT" ls -1A "$MOUNT/$1") || return 1
	fi
	sed -e '/^sftp>/d' -e 's#.*/##' -e '/^\.\.\?$/d' -e '/^$/d' <<<"$out"
}

# via .part: read back what was written, compare, only then rename
r_put() {
	local src=$1 to=$2 back=$WORK/tmp/back
	if [ -n "$TO_SSH" ]; then
		rm -f "$back"
		sftp_run "put \"$src\" \"$RPATH/$to.part\"" "get \"$RPATH/$to.part\" \"$back\"" >/dev/null || return 1
		cmp -s "$src" "$back" || { rm -f "$back"; fail "отправленный $to не совпал с исходным"; return 1; }
		rm -f "$back"
		sftp_run "-rm \"$RPATH/$to\"" "rename \"$RPATH/$to.part\" \"$RPATH/$to\"" >/dev/null 2>&1 || return 1
	else
		timeout "$LIMIT" cp "$src" "$MOUNT/$to.part" && sync "$MOUNT/$to.part" || return 1
		timeout "$LIMIT" cmp -s "$src" "$MOUNT/$to.part" || { fail "отправленный $to не совпал с исходным"; return 1; }
		mv -f "$MOUNT/$to.part" "$MOUNT/$to"
	fi
}

r_get() {
	if [ -n "$TO_SSH" ]; then
		sftp_run "get \"$RPATH/$1\" \"$2\"" >/dev/null
	else
		timeout "$LIMIT" cp "$MOUNT/$1" "$2"
	fi
}

r_rm() {
	[ $# -gt 0 ] || return 0
	local f cmds=()
	if [ -n "$TO_SSH" ]; then
		for f; do cmds+=("-rm \"$RPATH/$f\""); done
		sftp_run "${cmds[@]}" >/dev/null 2>&1 || return 1
		# "-rm" swallows the refusal, so check the listing
		local left
		left=$(r_list . && r_list attachments | sed 's#^#attachments/#') || return 1
		for f; do
			! grep -qxF "$f" <<<"$left" || { fail "во втором месте не удаляется $f"; return 1; }
		done
	else
		for f; do rm -f "$MOUNT/$f" || return 1; done
	fi
}

# ---- sending ----

encrypt_put() {
	local src=$1 to=$2 enc=$WORK/tmp/enc rc=0
	rm -f "$enc"
	gpg --batch --no-options --homedir /tmp/gnupg --trust-model always --compress-algo none \
		--recipient-file "$CONF/backup.pub.asc" --output "$enc" --encrypt "$src" || rc=1
	[ "$rc" = 0 ] && { r_put "$enc" "$to" || rc=1; }
	rm -f "$enc"
	return $rc
}

refuse() {
	write_state key
	fail "копии в этом месте зашифрованы другим ключом: ничего не отправлено и не удалено. Для нового ключа дайте новую пустую папку"
}

# the place remembers its key: under another one the copies would mix and fail to restore
check_key() {
	local remote=$1 info fpr d keyid
	info=$(gpg --batch --no-options --homedir /tmp/gnupg --with-colons --with-key-data --show-keys "$CONF/backup.pub.asc" 2>/dev/null) &&
		fpr=$(awk -F: '$1 == "pub" { p = 1 } p && $1 == "fpr" { print $10; p = 0 }' <<<"$info") && [ -n "$fpr" ] ||
		{ fail "открытый ключ не читается: $CONF/backup.pub.asc"; return 1; }
	# salt from the key itself: the place does not hold it, and exporting the same key again does not change it
	SALT=$(awk -F: '$1 == "sub" { exit } $1 == "pkd"' <<<"$info" | sha256sum | cut -c1-64)
	if grep -qxF "$KEYFILE" <<<"$remote"; then
		r_get "$KEYFILE" "$WORK/tmp/key" || return 1
		[ "$(tr -d ' \r' <"$WORK/tmp/key")" = "$fpr" ] || { refuse; return 1; }
		return 0
	fi
	d=$(dumps_of "$remote" | sort -r | sed -n 1p)
	if [ -n "$d" ]; then
		r_get "$d.gpg" "$WORK/tmp/enc" || return 1
		keyid=$(gpg --batch --no-options --homedir /tmp/gnupg --list-only --list-packets "$WORK/tmp/enc" 2>/dev/null |
			sed -n 's/^:pubkey enc packet:.* keyid \([0-9A-F]*\).*/\1/p' | sed -n 1p)
		rm -f "$WORK/tmp/enc"
		awk -F: '$1 == "pub" || $1 == "sub" { print $5 }' <<<"$info" | grep -xF "$keyid" >/dev/null || { refuse; return 1; }
	fi
	echo "$fpr" >"$WORK/tmp/key" && r_put "$WORK/tmp/key" "$KEYFILE"
}

# an attachment's name in the second place does not reveal its content
att_name() { printf '%s:%s' "$SALT" "$1" | sha256sum | cut -c1-64; }

local_dumps() { find "$DIR" -maxdepth 1 -name 'taskboard-*.dump' -printf '%f\n' | grep -E "$NAME_RE\$" || true; }
dumps_of() { grep -E "$NAME_RE\\.gpg\$" <<<"$1" | sed 's/\.gpg$//' || true; }
# timestamped names sort by time
newest() { grep . | sort -ru | head -n "$((10#$KEEP))"; }

# attachment lists of the copies decide what the second place still needs
cache_lists() {
	local d
	for d in $(local_dumps); do
		[ -f "$DIR/$d.files" ] || continue
		# a list cut short by a full disk would cost attachments
		cp "$DIR/$d.files" "$WORK/lists/$d.files.part" && mv "$WORK/lists/$d.files.part" "$WORK/lists/$d.files" || return 1
	done
}

send() {
	local remote have have_att keep d h n f missing=0
	[ -s "$CONF/backup.pub.asc" ] || { fail "нет открытого ключа $CONF/backup.pub.asc"; return 1; }
	! grep -q 'PRIVATE KEY' "$CONF/backup.pub.asc" || { fail "в $CONF/backup.pub.asc закрытый ключ: положите только открытый"; return 1; }
	mkdir -p -m 700 /tmp/gnupg
	r_ready || { fail "второе место недоступно или в нём нет файла $MARKER"; return 1; }
	remote=$(r_list .) || { fail "не читается список файлов второго места"; return 1; }
	check_key "$remote" || return 1
	[ "$(cat "$STATE")" != key ] || write_state 0 || return 1
	r_mkdir || true
	cache_lists || return 1
	# before sending: on a full place only this makes room
	rotate || log "ПРЕДУПРЕЖДЕНИЕ: старые копии во втором месте не убраны"
	remote=$(r_list .) && have_att=$(r_list attachments) || { fail "не читается список файлов второго места"; return 1; }
	have=$(dumps_of "$remote")
	keep=$( (local_dumps; echo "$have") | newest) || return 0

	# attachments first, so a dump appears when all it refers to is there
	for d in $keep; do
		[ -f "$WORK/lists/$d.files" ] || continue
		while read -r h; do
			n=$(att_name "$h").gpg
			grep -qxF "$n" <<<"$have_att" && continue
			[ -f "$DIR/attachments/$h" ] || { missing=$((missing + 1)); continue; }
			encrypt_put "$DIR/attachments/$h" "attachments/$n" || return 1
			have_att+=$'\n'$n
		done <"$WORK/lists/$d.files"
	done
	[ "$missing" = 0 ] || log "ПРЕДУПРЕЖДЕНИЕ: в $DIR/attachments нет файлов вложений, на которые ссылаются копии: $missing"

	for d in $(sort <<<"$keep"); do
		grep -qxF "$d" <<<"$have" && continue
		[ -f "$DIR/$d" ] || continue
		for f in "$d.counts" "$d.files" "$d"; do
			[ ! -f "$DIR/$f" ] || encrypt_put "$DIR/$f" "$f.gpg" || return 1
		done
		log "отправлена копия $d"
	done

	rotate || log "ПРЕДУПРЕЖДЕНИЕ: старые копии во втором месте не убраны"
	note
}

# the newest copy with all its attachments present stays, whatever else happens
newest_whole() {
	local d h ok
	for d in $(sort -r <<<"$1"); do
		[ -f "$WORK/lists/$d.files" ] || continue
		ok=1
		while read -r h; do
			grep -qxF "$(att_name "$h").gpg" <<<"$2" || ok=
		done <"$WORK/lists/$d.files"
		[ -z "$ok" ] || { echo "$d"; return 0; }
	done
}

# same rule as here: the KEEP latest, an attachment lives while a remaining copy names it
rotate() {
	local remote have keep att f d h needed=" " drop=()
	remote=$(r_list .) && att=$(r_list attachments) || return 1
	have=$(dumps_of "$remote")
	keep=$(newest <<<"$have" || true)$'\n'$(newest_whole "$have" "$att")
	for d in $have; do
		grep -qxF "$d" <<<"$keep" && continue
		# the dump first: without it there is no copy
		r_rm "$d.gpg" "$d.counts.gpg" "$d.files.gpg" || return 1
		log "во втором месте удалена по ротации: $d"
	done
	for f in $(grep -E "$NAME_RE(\\.counts|\\.files)?\\.gpg(\\.part)?\$" <<<"$remote" || true); do
		d=${f%.part}
		d=${d%.gpg}
		d=${d%.counts}
		d=${d%.files}
		if [[ $f == *.part ]] || ! grep -qxF "$d" <<<"$have"; then drop+=("$f"); fi
	done
	r_rm "${drop[@]}" || return 1

	for f in "$WORK"/lists/*.files; do
		[ -e "$f" ] || continue
		d=$(basename "$f" .files)
		grep -qxF "$d" <<<"$keep" || [ -f "$DIR/$d" ] || rm -f "$f"
	done
	[ -n "$have" ] || return 0
	# a list sent by another computer cannot be read, so attachments stay
	for d in $keep; do
		[ -f "$WORK/lists/$d.files" ] || return 0
		while read -r h; do needed+="$(att_name "$h").gpg "; done <"$WORK/lists/$d.files"
	done
	# attachments of a copy not yet complete, or a broken link would mean sending them again
	for d in $( (local_dumps; echo "$have") | newest); do
		[ -f "$WORK/lists/$d.files" ] || continue
		while read -r h; do needed+="$(att_name "$h").gpg "; done <"$WORK/lists/$d.files"
	done
	drop=()
	for f in $(grep -E "$ATT_RE(\\.part)?\$" <<<"$att" || true); do
		[[ $needed == *" $f "* ]] || drop+=("attachments/$f")
	done
	r_rm "${drop[@]}"
}

write_state() { echo "$1" >"$STATE.part" && mv "$STATE.part" "$STATE"; }

# the board learns only this: the time of the newest daily copy in the second place
note() {
	local have d t=0 m now
	have=$(dumps_of "$(r_list .)") || return 1
	now=$(date +%s)
	for d in $have; do
		[ -f "$DIR/$d" ] || continue
		m=$(stat -c %Y "$DIR/$d")
		[ "$m" -le $((now + 300)) ] && [ "$m" -gt "$t" ] && t=$m
	done
	[ "$t" = 0 ] || write_state "$t"
}

once() {
	# without the file the board would think there is nothing to check
	[ -s "$STATE" ] || write_state 0 || return 1
	setup && send
}

# ---- restore ----

fetch() {
	local out=${RESTORE_DIR:-/restore} key=${PRIVATE_KEY:-/restore-key.asc} remote d f n pass="" h
	setup || return 1
	[ -s "$key" ] || { fail "нет закрытого ключа $key"; return 1; }
	mkdir -p -m 700 /tmp/gnupg
	gpg --batch --no-options --homedir /tmp/gnupg --import "$key" 2>/dev/null || { fail "ключ не читается: $key"; return 1; }
	# without a terminal: a line from stdin
	if [ -t 0 ]; then
		read -rsp "Пароль ключа (пусто — без пароля): " pass && echo
	else
		IFS= read -r pass || true
	fi
	decrypt() {
		gpg --batch --no-options --homedir /tmp/gnupg --pinentry-mode loopback --passphrase-fd 3 --yes \
			--output "$2" --decrypt "$1" 3<<<"$pass" 2>"$WORK/tmp/gpg.log" || { cat "$WORK/tmp/gpg.log" >&2; return 1; }
	}
	r_ready || { fail "второе место недоступно или в нём нет файла $MARKER"; return 1; }
	remote=$(r_list .) || return 1
	if [ -n "${1:-}" ]; then
		d=${1%.gpg}
		dumps_of "$remote" | grep -xF "$d" >/dev/null || { fail "нет копии $d"; return 1; }
	else
		d=$(dumps_of "$remote" | newest | head -1) || { fail "во втором месте нет копий"; return 1; }
	fi
	mkdir -p "$out/attachments" || return 1
	for f in "$d.counts" "$d.files" "$d"; do
		grep -qxF "$f.gpg" <<<"$remote" || continue
		r_get "$f.gpg" "$WORK/tmp/enc" && decrypt "$WORK/tmp/enc" "$out/$f.part" && mv "$out/$f.part" "$out/$f" || return 1
	done
	# named after the copy, so pgbackup does not take an old one for today's
	f=${d#taskboard-}
	touch -t "${f:0:8}${f:9:4}.${f:13:2}" "$out/$d" || true
	# an attachment is named by content, so the name is restored from the decrypted file
	for n in $(r_list attachments | grep -E "$ATT_RE\$" || true); do
		r_get "attachments/$n" "$WORK/tmp/enc" || return 1
		if ! decrypt "$WORK/tmp/enc" "$out/attachments/.part"; then
			log "ПРЕДУПРЕЖДЕНИЕ: вложение $n не расшифровано (другой ключ?)"
			continue
		fi
		h=$(sha256sum "$out/attachments/.part" | cut -c1-64)
		mv "$out/attachments/.part" "$out/attachments/$h"
	done
	local lost=0
	while read -r h; do [ -f "$out/attachments/$h" ] || lost=$((lost + 1)); done < <(cat "$out/$d.files" 2>/dev/null)
	[ "$lost" = 0 ] || { fail "не хватает файлов вложений: $lost"; return 1; }
	log "копия $d и вложения в $out"
}

case "${1:-loop}" in
once) once ;;
fetch) fetch "${2:-}" ;;
loop)
	trap 'exit 0' TERM INT
	log "каждые $EVERY с, хранить $KEEP"
	while :; do
		# a separate process: set -e works inside an "it failed" check too
		bash "$0" once || log "не отправлено, повтор через $EVERY с"
		sleep "$EVERY" &
		wait $! || true
	done
	;;
*)
	echo "использование: pg-second.sh loop | once | fetch [имя копии]" >&2
	exit 2
	;;
esac
