package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сверка рендера журнала на копии живой базы: DOSKA_LIVE_DB — каталог с taskboard.db (+ -wal/-shm), DOSKA_LIVE_OUT —
// куда писать выгрузку. Без переменных пропускается. Выгрузка — тексты всех записей журнала и настроек на двух языках.
func liveCopy(t *testing.T) string {
	t.Helper()
	src := os.Getenv("DOSKA_LIVE_DB")
	if src == "" {
		t.Skip("DOSKA_LIVE_DB не задан")
	}
	dir := t.TempDir()
	for _, f := range []string{"taskboard.db", "taskboard.db-wal", "taskboard.db-shm"} {
		in, err := os.Open(filepath.Join(src, f))
		if err != nil {
			continue
		}
		out, err := os.Create(filepath.Join(dir, f))
		Must(t, err)
		_, err = io.Copy(out, in)
		Must(t, err)
		in.Close()
		out.Close()
	}
	return filepath.Join(dir, "taskboard.db")
}

func dumpJournal(t *testing.T, s *Store) (text string, n int) {
	t.Helper()
	var b strings.Builder
	for _, table := range []string{"entries", "audit"} {
		for _, lang := range []string{"ru", "en"} {
			ctx := i18n.WithLang(context.Background(), lang)
			r := newRenderer(ctx, s.DB)
			rows, err := s.DB.QueryContext(ctx, `SELECT id, COALESCE(key, ''), COALESCE(args, ''), text FROM `+table+` ORDER BY id`)
			Must(t, err)
			for rows.Next() {
				var id int64
				var key, args, stored string
				Must(t, rows.Scan(&id, &key, &args, &stored))
				fmt.Fprintf(&b, "%s/%s/%d\t%s\n", table, lang, id, r.text(key, args, stored))
				n++
			}
			Must(t, rows.Err())
			rows.Close()
		}
	}
	return b.String(), n
}

func TestLiveJournalRenderBeforeAfterMigration33(t *testing.T) {
	path := liveCopy(t)
	backups := filepath.Join(filepath.Dir(path), "backups")

	full := migrations
	t.Cleanup(func() { migrations = full })
	migrations = full[:32]
	s, err := OpenFile(t, path, 0, backups)
	migrations = full
	Must(t, err)
	before, n := dumpJournal(t, s)
	var total, withSt, notKeyed int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries`).Scan(&total))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE kind = 'event' AND args LIKE '%"$":"s"%'`).Scan(&withSt))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE kind = 'event' AND key IS NULL`).Scan(&notKeyed))
	var auditTotal, auditSt int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM audit`).Scan(&auditTotal))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM audit WHERE args LIKE '%au.wf_status_%'`).Scan(&auditSt))
	s.Close()

	s, err = OpenFile(t, path, 0, backups)
	Must(t, err)
	defer s.Close()
	after, _ := dumpJournal(t, s)

	var idN, leftN, unmarkedN int
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE args LIKE '%"$":"s"%' AND args LIKE '%"id":%'`).Scan(&idN))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE args LIKE '%"$":"s"%' AND args LIKE '%"u":1%'`).Scan(&leftN))
	Must(t, s.DB.QueryRow(`SELECT COUNT(*) FROM entries WHERE args LIKE '%"$":"s"%' AND args NOT LIKE '%"id":%' AND args NOT LIKE '%"u":1%'`).Scan(&unmarkedN))
	var ver int
	Must(t, s.DB.QueryRow(`PRAGMA user_version`).Scan(&ver))

	diff := 0
	bl, al := strings.Split(before, "\n"), strings.Split(after, "\n")
	for i := range bl {
		if i >= len(al) || bl[i] != al[i] {
			diff++
		}
	}
	sum := func(x string) string { h := sha256.Sum256([]byte(x)); return hex.EncodeToString(h[:8]) }
	report := fmt.Sprintf("версия схемы %d\nзаписей журнала %d (событий без ключа %d), со статусом %d; аудит %d, со статусами %d\nrendered lines %d\n"+
		"записей со статусом: с номером %d, оставлено с пометкой %d, без обоих %d\nрасхождений рендера %d (до %s, после %s)\n",
		ver, total, notKeyed, withSt, auditTotal, auditSt, n, idN, leftN, unmarkedN, diff, sum(before), sum(after))
	if out := os.Getenv("DOSKA_LIVE_OUT"); out != "" {
		Must(t, os.WriteFile(out, []byte(report), 0o600))
		Must(t, os.WriteFile(out+".before", []byte(before), 0o600))
	}
	t.Log("\n" + report)
	if before != after || diff != 0 {
		t.Fatalf("рендер изменился: расхождений %d", diff)
	}
}
