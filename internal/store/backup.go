package store

// Резервная копия на ходу: VACUUM INTO пишет снимок, не останавливая сервис. Снимок
// проверяется до получения имени, так что всё под taskboard-*.db проверено.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	BackupPrefix = "taskboard-"
	BackupStamp  = "20060102-150405"
	BackupSuffix = ".db"
	backupTemp   = ".tmp"
	// Раз в сутки от последнего удачного снимка, проверяется ежечасно: ноутбук
	// ночью бывает выключен, и снимок «в 03:00» пропускался бы днями.
	backupEvery = 24 * time.Hour
	backupCheck = time.Hour
)

// BackupStatus — итог последней попытки. File/At — сама попытка; LastOK —
// время последнего удачного снимка (при ошибке он показывает, насколько всё
// плохо).
type BackupStatus struct {
	File  string `json:"file"`
	At    string `json:"at"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Tasks *int   `json:"tasks,omitempty"` // нет у снимков прошлых запусков
	Size  int64  `json:"size,omitempty"`
	Kept  int    `json:"kept"`
	// AttachFiles — файлов вложений рядом со снимком (каталог taskboard-….files).
	AttachFiles *int `json:"attach_files,omitempty"`
	// AttachError — база снята, а вложения к ней не легли: снимок годен, но
	// без своих файлов (их держит живой каталог). OK при этом false.
	AttachError string `json:"attach_error,omitempty"`
	LastOK      string `json:"last_ok,omitempty"`

	err, attachErr error // Error и AttachError — их текст для читателя: причина с путями — только в логе
}

// In — статус с текстом ошибок на языке lang.
func (s *BackupStatus) In(lang string) *BackupStatus {
	if s == nil {
		return nil
	}
	out := *s
	if s.err != nil {
		out.Error = i18n.ErrText(lang, s.err)
	}
	if s.attachErr != nil {
		out.AttachError = i18n.ErrText(lang, s.attachErr)
	}
	return &out
}

// backupError — сбой шага копии: читателю — сообщение по ключу, в лог — исходная ошибка.
type backupError struct {
	msg i18n.K
	err error
}

func (e *backupError) Error() string           { return e.err.Error() }
func (e *backupError) Unwrap() error           { return e.err }
func (e *backupError) Text(lang string) string { return e.msg.Text(lang) }
func (e *backupError) Code() string            { return e.msg.Key }

// When — время попытки для подвала страницы.
func (s *BackupStatus) When() string { return shortTime(s.At) }

// LastOKWhen — время последнего удачного снимка для подвала.
func (s *BackupStatus) LastOKWhen() string { return shortTime(s.LastOK) }

func shortTime(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return t.Local().Format("2006-01-02 15:04")
}

type Backups struct {
	store *Store
	dir   string
	keep  int
	Now   func() time.Time

	run sync.Mutex // одна копия за раз: по расписанию и по кнопке не пересекаются

	mu     sync.Mutex // статус читается каждой страницей и не ждёт идущей копии
	last   *BackupStatus
	lastOK time.Time
}

// NewBackups не трогает диск, кроме чтения каталога: статус до первой копии
// берётся из самого свежего уже лежащего снимка.
func NewBackups(st *Store, dir string, keep int) *Backups {
	b := &Backups{store: st, dir: dir, keep: keep, Now: time.Now}
	if names, err := b.List(); err == nil && len(names) > 0 {
		newest := names[len(names)-1]
		at, _ := snapshotTime(newest)
		s := &BackupStatus{File: newest, At: at.Format(time.RFC3339), OK: true, Kept: len(names)}
		s.LastOK = s.At
		if fi, err := os.Stat(filepath.Join(dir, newest)); err == nil {
			s.Size = fi.Size()
		}
		b.last, b.lastOK = s, at
	}
	return b
}

// Status — копия статуса последней попытки; nil, если копий ещё не было.
func (b *Backups) Status() *BackupStatus {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.last == nil {
		return nil
	}
	s := *b.last
	return &s
}

func snapshotTime(name string) (time.Time, error) {
	if !strings.HasPrefix(name, BackupPrefix) || !strings.HasSuffix(name, BackupSuffix) {
		return time.Time{}, errors.New("not a snapshot")
	}
	stamp := strings.TrimSuffix(strings.TrimPrefix(name, BackupPrefix), BackupSuffix)
	return time.ParseInLocation(BackupStamp, stamp, time.Local)
}

// List — имена проверенных снимков, от старых к новым. Чужие файлы в каталоге
// не считаются и не удаляются.
func (b *Backups) List() ([]string, error) {
	ents, err := os.ReadDir(b.dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if e.Type().IsRegular() {
			if _, err := snapshotTime(e.Name()); err == nil {
				names = append(names, e.Name())
			}
		}
	}
	sort.Strings(names) // штамп фиксированной ширины: по имени = по времени
	return names, nil
}

// Run делает снимок, проверяет его и удаляет лишние старые. Ошибка — и в
// статус, и в лог, и вызывающему.
func (b *Backups) Run(ctx context.Context) (*BackupStatus, error) {
	b.run.Lock()
	defer b.run.Unlock()
	// Снимок не должен оборваться оттого, что клиент закрыл вкладку.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()

	start := b.Now()
	name := BackupPrefix + start.Format(BackupStamp) + BackupSuffix
	s := &BackupStatus{File: name, At: start.Format(time.RFC3339)}
	err := b.snapshot(ctx, name, s)
	written := err == nil
	if written {
		var removed int
		removed, err = b.rotate(s)
		if err == nil && s.attachErr != nil {
			// База цела — ротация и last_ok идут своим чередом; ошибка
			// вложений — в статус и /healthz (degraded), а не повод копить снимки.
			err = s.attachErr
		} else if s.attachErr != nil {
			log.Printf("резервная копия %s: ошибка: %v", name, s.attachErr)
		}
		files := ""
		if s.AttachFiles != nil {
			files = fmt.Sprintf(", файлов вложений %d", *s.AttachFiles)
		}
		log.Printf("резервная копия: %s — integrity ok, задач %d, %d КБ%s; хранится %d, удалено старых %d",
			name, *s.Tasks, (s.Size+1023)/1024, files, s.Kept, removed)
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if written {
		b.lastOK = start // снимок цел, даже если не удалось убрать старые
	}
	if err != nil {
		s.err = err
		log.Printf("резервная копия %s: ошибка: %v", name, err)
	} else {
		s.OK = true
	}
	if !b.lastOK.IsZero() {
		s.LastOK = b.lastOK.Format(time.RFC3339)
	}
	b.last = s.In(i18n.DefaultLng)
	return b.last.In(i18n.DefaultLng), err
}

// Снимки перед миграциями лежат рядом под своим префиксом: суточная ротация их не видит и не
// вытесняет ими суточные копии.
const (
	premigrationPrefix = "premigration-"
	premigrationStamp  = "20060102-150405.000"
	premigrationKeep   = 30
)

// Snapshot — проверенный снимок перед миграцией карточек. Штамп с
// миллисекундами: две миграции в одну секунду получают два снимка.
func (b *Backups) Snapshot(ctx context.Context) error {
	b.run.Lock()
	defer b.run.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer cancel()
	name := premigrationPrefix + "cards-" + b.Now().Format(premigrationStamp) + BackupSuffix
	n, _, err := vacuumSnapshot(ctx, b.store.DB, b.dir, name)
	if err != nil {
		log.Printf("снимок перед миграцией %s: ошибка: %v", name, err)
		return err
	}
	removed := prunePremigration(b.dir, premigrationKeep)
	log.Printf("снимок перед миграцией: %s — integrity ok, задач %d; старых удалено %d", name, n, removed)
	return nil
}

// prunePremigration оставляет keep последних снимков перед миграциями.
func prunePremigration(dir string, keep int) int {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var names []string
	for _, e := range ents {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), premigrationPrefix) && strings.HasSuffix(e.Name(), BackupSuffix) {
			names = append(names, e.Name())
		}
	}
	// Имя: premigration-<вид>-<штамп>.db — сортируем по штампу.
	stamp := func(n string) string { return n[strings.LastIndex(n[:len(n)-len(BackupSuffix)], "-")-8:] }
	sort.Slice(names, func(i, j int) bool { return stamp(names[i]) < stamp(names[j]) })
	removed := 0
	for len(names) > keep {
		if os.Remove(filepath.Join(dir, names[0])) == nil {
			removed++
		}
		names = names[1:]
	}
	return removed
}

func (b *Backups) snapshot(ctx context.Context, name string, s *BackupStatus) error {
	n, size, err := vacuumSnapshot(ctx, b.store.DB, b.dir, name)
	if err != nil {
		return err
	}
	s.Tasks, s.Size = &n, size
	if f := b.store.Files; f != nil {
		// Вложения — жёсткими ссылками рядом со снимком: тот же том, место не
		// растёт, а снимок восстанавливается вместе со своими файлами.
		files, missing, err := f.linkSnapshot(ctx, filepath.Join(b.dir, name), filepath.Join(b.dir, FilesDir(name)))
		if err != nil {
			s.attachErr = &backupError{i18n.Key("err.backup.attachments"), fmt.Errorf("attachments: %w", err)}
			return nil
		}
		if len(missing) > 0 {
			log.Printf("резервная копия %s: в каталоге вложений нет %d файлов, на которые ссылается база: %s", name, len(missing), strings.Join(missing, ", "))
		}
		s.AttachFiles = &files
	}
	return nil
}

// FilesDir — каталог вложений снимка: taskboard-<штамп>.files.
func FilesDir(snapshot string) string { return strings.TrimSuffix(snapshot, BackupSuffix) + ".files" }

// Oldest — время самого старого снимка: суточного или перед миграцией (нулевое — снимков нет).
// Пока снимок лежит, уборка вложений держит файлы, на которые он может сослаться; снимкам
// перед миграцией своих каталогов файлов не нужно.
func (b *Backups) Oldest() time.Time {
	var oldest time.Time
	if names, err := b.List(); err == nil && len(names) > 0 {
		oldest, _ = snapshotTime(names[0])
	}
	ents, _ := os.ReadDir(b.dir)
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), premigrationPrefix) || !strings.HasSuffix(e.Name(), BackupSuffix) {
			continue
		}
		if fi, err := e.Info(); err == nil && (oldest.IsZero() || fi.ModTime().Before(oldest)) {
			oldest = fi.ModTime()
		}
	}
	return oldest
}

// vacuumSnapshot пишет снимок базы db в dir/name: VACUUM INTO во временный
// файл, проверка, переименование. Существующий файл не перезаписывает.
func vacuumSnapshot(ctx context.Context, db *sql.DB, dir, name string) (tasks int, size int64, err error) {
	failed := i18n.Key("err.backup.write")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, 0, &backupError{failed, err}
	}
	final := filepath.Join(dir, name)
	if _, err := os.Stat(final); err == nil {
		return 0, 0, &backupError{i18n.Key("err.backup.exists"), fmt.Errorf("%s: %w", name, os.ErrExist)}
	}
	tmp := final + backupTemp
	removeTemp(tmp) // остаток прерванной попытки: VACUUM INTO в существующий файл не пишет
	// #nosec G202 -- tmp — путь из конфигурации, sqlQuote удваивает кавычки; VACUUM INTO не принимает параметр
	if _, err := db.ExecContext(ctx, `VACUUM INTO `+sqlQuote(tmp)); err != nil {
		removeTemp(tmp)
		return 0, 0, &backupError{failed, fmt.Errorf("VACUUM INTO: %w", err)}
	}
	n, err := verifySnapshot(ctx, tmp)
	if err != nil {
		removeTemp(tmp)
		return 0, 0, &backupError{i18n.Key("err.backup.check"), fmt.Errorf("snapshot check: %w", err)}
	}
	if err := os.Rename(tmp, final); err != nil {
		removeTemp(tmp)
		return 0, 0, &backupError{failed, err}
	}
	if fi, err := os.Stat(final); err == nil {
		size = fi.Size()
	}
	return n, size, nil
}

func removeTemp(tmp string) {
	for _, p := range []string{tmp, tmp + "-journal", tmp + "-wal", tmp + "-shm"} {
		os.Remove(p)
	}
}

func sqlQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// verifySnapshot открывает снимок отдельным соединением, переводит из WAL в обычный журнал
// (один самодостаточный файл), отмечает копией (run_repo.go), гоняет integrity_check и считает задачи.
func verifySnapshot(ctx context.Context, path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err // sql.Open создал бы пустую базу и integrity_check сказал бы ok
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var mode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
		return 0, fmt.Errorf("open: %w", err)
	}
	if err := markCopy(ctx, db); err != nil {
		return 0, err
	}
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return 0, err
	}
	var msgs []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return 0, err
		}
		msgs = append(msgs, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(msgs) != 1 || msgs[0] != "ok" {
		return 0, fmt.Errorf("integrity_check: %s", strings.Join(msgs, "; "))
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM tasks`).Scan(&n); err != nil {
		return 0, err
	}
	return n, db.Close()
}

// rotate оставляет keep самых свежих снимков.
func (b *Backups) rotate(s *BackupStatus) (int, error) {
	failed := i18n.Key("err.backup.rotate")
	names, err := b.List()
	if err != nil {
		return 0, &backupError{failed, err}
	}
	removed := 0
	for len(names) > b.keep {
		if err := os.Remove(filepath.Join(b.dir, names[0])); err != nil {
			s.Kept = len(names)
			return removed, &backupError{failed, fmt.Errorf("rotation: %w", err)}
		}
		os.RemoveAll(filepath.Join(b.dir, FilesDir(names[0])))
		names = names[1:]
		removed++
	}
	s.Kept = len(names)
	return removed, nil
}

// Loop делает снимок при старте, если последнему удачному больше суток, и
// дальше проверяет это раз в час — до отмены ctx.
func (b *Backups) Loop(ctx context.Context) {
	due := func() {
		b.mu.Lock()
		last := b.lastOK
		b.mu.Unlock()
		if last.IsZero() || b.Now().Sub(last) >= backupEvery {
			b.Run(ctx) // результат уже в логе и статусе
		}
	}
	due()
	t := time.NewTicker(backupCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			due()
		}
	}
}
