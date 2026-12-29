#!/usr/bin/env bash
# pg_dump -Fc и счётчики строк из того же снимка. Работает в контейнере pgbackup; соединение — из PG*.
#   pg-backup.sh loop            # раз в сутки (и при старте, если копия старше суток)
#   pg-backup.sh once [префикс]  # по умолчанию taskboard, deploy.sh берёт predeploy
# Хранится BACKUP_KEEP (14) копий каждого префикса. Файл появляется под своим именем только целым.
# BACKUP_STATE_FILE (если задан) — время последней суточной копии в секундах Unix: больше доска о копиях не знает.
# Вложения: <дамп>.files — их список из того же снимка, сами файлы — в общем каталоге attachments/.
set -euo pipefail

DIR=${BACKUP_DIR:-/backups}
KEEP=${BACKUP_KEEP:-14}
ATTACH=${ATTACH_DIR:-/data/attachments}
POOL=$DIR/attachments
# 0 удалил бы только что снятый дамп
[[ $KEEP =~ ^0*[1-9][0-9]*$ ]] || { echo "pg-backup: BACKUP_KEEP=$KEEP, нужно число не меньше 1" >&2; exit 2; }
mkdir -p "$DIR"

log() { echo "$(date '+%F %T') pg-backup: $*"; }

# без перечисления таблиц руками
COUNTS_SQL="SELECT tablename, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from %I.%I', schemaname, tablename), false, true, '')))[1]::text FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"

# Файлы названы по содержимому и не меняются: копируется только то, чего в общем каталоге нет.
copy_attachments() {
	local need have h missing=0
	mkdir -p "$POOL" && rm -f "$POOL"/*.part || return 1
	need=$(while read -r h; do [ -f "$POOL/$h" ] || echo "$h"; done <"$1") || return 1
	[ -n "$need" ] || return 0
	# отдельно от проверки файлов: нет прав или нет каталога — это не «файлов нет»
	have=$(ls -1 "$ATTACH") || return 1
	for h in $need; do
		if grep -qxF "$h" <<<"$have"; then
			cp "$ATTACH/$h" "$POOL/$h.part" && mv "$POOL/$h.part" "$POOL/$h" || return 1
		else
			missing=$((missing + 1))
		fi
	done
	[ "$missing" = 0 ] || log "ПРЕДУПРЕЖДЕНИЕ: в $ATTACH нет файлов вложений, на которые ссылается база: $missing"
}

# Не по факту прогона, а по файлам: после обновления или восстановления копия уже есть, а состояния нет.
note_state() {
	local t
	[ -n "${BACKUP_STATE_FILE:-}" ] || return 0
	# время из будущего не берём: оно заслонило бы настоящие копии
	t=$(find "$DIR" -maxdepth 1 -name 'taskboard-*.dump' -printf '%T@\n' |
		awk -v now="$(date +%s)" '$1 <= now + 300 && $1 > max { max = $1 } END { if (max) printf "%.0f", int(max) }') || return 1
	[ -n "$t" ] || return 0
	echo "$t" >"$BACKUP_STATE_FILE.part" && mv "$BACKUP_STATE_FILE.part" "$BACKUP_STATE_FILE"
}
note() { note_state || log "ПРЕДУПРЕЖДЕНИЕ: время копии не записано в $BACKUP_STATE_FILE"; }

# loop и разовая копия deploy.sh не должны чистить каталог друг у друга
backup() { (flock 9 && locked_backup "$1") 9>"$DIR/.lock"; }

locked_backup() {
	local prefix=$1 ts out
	ts=$(date +%Y%m%d-%H%M%S)
	out="$DIR/$prefix-$ts.dump"
	# .part от убитых прогонов иначе не убрал бы никто
	rm -f "$DIR/$prefix"-*.part "$DIR/$prefix"-*.part.ok
	export PGB_OUT="$out.part"
	# \! не отдаёт статус, поэтому успех pg_dump записывается маркером .ok. Одного pg_restore -l мало: оглавление -Fc в начале файла, и оборванный дамп проверку проходит.
	psql -X -q -v ON_ERROR_STOP=1 -tA -F "$(printf '\t')" <<SQL
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT pg_export_snapshot() \gset snap_
\setenv PGB_SNAP :snap_pg_export_snapshot
\o '$out.counts.part'
$COUNTS_SQL;
SELECT to_regclass('public.attachments') IS NOT NULL AS has_attachments \gset
\o '$out.files.part'
\if :has_attachments
SELECT DISTINCT sha256 FROM attachments WHERE sha256 ~ '^[0-9a-f]{64}\$' ORDER BY 1;
\endif
\o
\! pg_dump -Fc --lock-wait-timeout=60000 --snapshot="\$PGB_SNAP" --file="\$PGB_OUT" && : > "\$PGB_OUT.ok"
COMMIT;
SQL
	if [ ! -f "$out.part.ok" ] || [ ! -s "$out.part" ] || ! pg_restore -l "$out.part" >/dev/null; then
		rm -f "$out.part" "$out.part.ok" "$out.counts.part" "$out.files.part"
		log "копия $prefix не получилась"
		return 1
	fi
	if ! copy_attachments "$out.files.part"; then
		rm -f "$out.part" "$out.part.ok" "$out.counts.part" "$out.files.part"
		log "копия $prefix не получилась: не скопированы вложения из $ATTACH"
		return 1
	fi
	# дамп последним: без списка его файлы никто не бережёт
	mv "$out.files.part" "$out.files" && mv "$out.counts.part" "$out.counts" && rm -f "$out.part.ok" &&
		mv "$out.part" "$out" || return 1
	note
	log "готово: $(basename "$out") ($(du -h "$out" | cut -f1), таблиц: $(wc -l <"$out.counts"))"
	rotate "$prefix" "$out"
}

rotate() {
	local prefix=$1 just=$2 f refs
	# имена с меткой времени сортируются как по времени
	ls -1 "$DIR"/"$prefix"-[0-9]*-[0-9]*.dump 2>/dev/null | sort -r | tail -n +"$((10#$KEEP + 1))" | while read -r f; do
		[ "$f" != "$just" ] || continue # часы перевели назад
		rm -f "$f" "$f.counts" "$f.files"
		log "удалена по ротации: $(basename "$f")"
	done
	# из общего каталога уходит только то, чего нет ни в одном списке оставшихся копий
	[ -d "$POOL" ] || return 0
	refs=$(cat "$DIR"/*.dump.files) || { log "уборка вложений пропущена: списки копий не читаются"; return 0; }
	[ -n "$refs" ] || return 0
	LC_ALL=C comm -23 <(ls -1 "$POOL" | LC_ALL=C sort) <(LC_ALL=C sort -u <<<"$refs") | while read -r f; do
		rm -f "$POOL/$f"
	done
}

case "${1:-loop}" in
once)
	backup "${2:-taskboard}"
	;;
loop)
	trap 'exit 0' TERM INT
	log "раз в сутки, хранить $KEEP, каталог $DIR"
	while :; do
		if [ -z "$(find "$DIR" -maxdepth 1 -name 'taskboard-*.dump' -mmin -1440 2>/dev/null | head -1)" ]; then
			backup taskboard || true
		fi
		(flock 9 && note) 9>"$DIR/.lock"
		sleep 600 &
		wait $! || true
	done
	;;
*)
	echo "использование: pg-backup.sh loop | once [префикс]" >&2
	exit 2
	;;
esac
