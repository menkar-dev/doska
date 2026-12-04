#!/usr/bin/env bash
# Копии Postgres (DOSKA-128): pg_dump -Fc + счётчики строк по таблицам из того же снимка.
# Работает в контейнере pgbackup (compose), соединение — из PGHOST/PGUSER/PGDATABASE/PGPASSWORD.
#
#   pg-backup.sh loop            # раз в сутки (и при старте, если последней копии больше суток)
#   pg-backup.sh once [префикс]  # одна копия сейчас; префикс по умолчанию taskboard, deploy.sh берёт predeploy
#
# Файл <префикс>-ГГГГММДД-ЧЧММСС.dump и рядом .dump.counts («таблица<TAB>строк»). Счётчики берутся в
# той же транзакции REPEATABLE READ и по тому же снимку, что отдаёт pg_dump (--snapshot), поэтому
# scripts/pg-restore-check.sh сверяет с ними точно, а не «примерно». Хранится BACKUP_KEEP (14)
# последних копий каждого префикса. Файл появляется под своим именем только целым: пишем в .part,
# проверяем pg_restore -l, переименовываем.
set -euo pipefail

DIR=${BACKUP_DIR:-/backups}
KEEP=${BACKUP_KEEP:-14}
mkdir -p "$DIR"

log() { echo "$(date '+%F %T') pg-backup: $*"; }

# SQL счётчиков: точное count(*) каждой таблицы public без перечисления таблиц руками.
COUNTS_SQL="SELECT tablename, (xpath('/row/c/text()', query_to_xml(format('select count(*) as c from %I.%I', schemaname, tablename), false, true, '')))[1]::text FROM pg_tables WHERE schemaname = 'public' ORDER BY 1"

backup() {
	local prefix=$1 ts out
	ts=$(date +%Y%m%d-%H%M%S)
	out="$DIR/$prefix-$ts.dump"
	# .part от убитых прогонов (другая метка времени) иначе не убрал бы никто.
	rm -f "$DIR/$prefix"-*.part "$DIR/$prefix"-*.part.ok
	export PGB_OUT="$out.part"
	# \! не прерывает psql при ошибке дочернего процесса и статус не отдаёт, поэтому успех pg_dump
	# записывается маркером .ok (только по коду 0); без него копия не считается целой. Одной проверки
	# pg_restore -l мало: заголовок и оглавление -Fc лежат в начале файла, и дамп, оборванный на
	# ENOSPC или разрыве соединения, её проходит.
	psql -X -q -v ON_ERROR_STOP=1 -tA -F "$(printf '\t')" <<SQL
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SELECT pg_export_snapshot() \gset snap_
\setenv PGB_SNAP :snap_pg_export_snapshot
\o $out.counts.part
$COUNTS_SQL;
\o
\! pg_dump -Fc --snapshot="\$PGB_SNAP" --file="\$PGB_OUT" && : > "\$PGB_OUT.ok"
COMMIT;
SQL
	if [ ! -f "$out.part.ok" ] || [ ! -s "$out.part" ] || ! pg_restore -l "$out.part" >/dev/null; then
		rm -f "$out.part" "$out.part.ok" "$out.counts.part"
		log "копия $prefix не получилась"
		return 1
	fi
	mv "$out.counts.part" "$out.counts"
	rm -f "$out.part.ok"
	mv "$out.part" "$out"
	log "готово: $(basename "$out") ($(du -h "$out" | cut -f1), таблиц: $(wc -l <"$out.counts"))"
	rotate "$prefix"
}

rotate() {
	local prefix=$1 f
	# Имена с меткой времени сортируются по алфавиту как по времени; старшие KEEP сверх — удаляем.
	ls -1 "$DIR"/"$prefix"-[0-9]*-[0-9]*.dump 2>/dev/null | sort -r | tail -n +"$((KEEP + 1))" | while read -r f; do
		rm -f "$f" "$f.counts"
		log "удалена по ротации: $(basename "$f")"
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
		# Свежая копия есть, если файл моложе суток.
		if [ -z "$(find "$DIR" -maxdepth 1 -name 'taskboard-*.dump' -mmin -1440 2>/dev/null | head -1)" ]; then
			backup taskboard || true
		fi
		sleep 600 &
		wait $! || true
	done
	;;
*)
	echo "использование: pg-backup.sh loop | once [префикс]" >&2
	exit 2
	;;
esac
