// Taskboard — маленькая доска задач владельца и агентов (Menkar/Barys).
//
// Один статический бинарь: веб-интерфейс для владельца, REST под /api и MCP
// (streamable HTTP) на /mcp для агентов. Данные — один файл SQLite.
//
// Пользователей и паролей нет намеренно: сервис слушает только 127.0.0.1
// ноутбука (это обеспечивает публикация порта в compose), а автор записи —
// просто поле: «владелец» из интерфейса, имя агента из MCP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	_ "time/tzdata" // в distroless нет зоны, а время в журнале владелец читает местное
)

const version = "0.1.0"

type app struct {
	store   *Store
	pages   *pages
	backups *Backups // nil — резервных копий нет (тесты без файла базы)
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newHandler(st *Store, bk *Backups) (http.Handler, error) {
	p, err := loadPages()
	if err != nil {
		return nil, fmt.Errorf("шаблоны: %w", err)
	}
	a := &app{store: st, pages: p, backups: bk}
	mux := http.NewServeMux()
	a.routesAPI(mux)
	a.routesUI(mux)
	mux.Handle("/mcp", mcpHandler(st))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := st.db.PingContext(r.Context()); err != nil {
			http.Error(w, "db: "+err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok\n"))
		// Вторая строка — последняя резервная копия. Код ответа от неё не
		// зависит: перезапуск контейнера копию не починит.
		if s := bk.Status(); s != nil {
			res := "ok"
			if !s.OK {
				res = "error: " + s.Error
			}
			fmt.Fprintf(w, "backup: %s %s %s\n", s.At, s.File, res)
		} else if bk != nil {
			w.Write([]byte("backup: none\n"))
		}
	})
	return mux, nil
}

func main() {
	health := flag.Bool("health", false, "проверить /healthz локального сервиса и выйти (для HEALTHCHECK: в distroless нет curl)")
	seed := flag.String("seed", "", "импортировать задачи из status-current.md в работающий сервис и выйти")
	seedURL := flag.String("url", "http://127.0.0.1:8095", "адрес сервиса для -seed")
	dry := flag.Bool("n", false, "с -seed: только показать, что будет создано")
	flag.Parse()

	if *health {
		c := http.Client{Timeout: 3 * time.Second}
		r, err := c.Get("http://127.0.0.1" + env("LISTEN_ADDR", ":8080") + "/healthz")
		if err != nil || r.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	if *seed != "" {
		if err := runSeed(*seed, *seedURL, *dry); err != nil {
			log.Fatalf("seed: %v", err)
		}
		return
	}

	addr := env("LISTEN_ADDR", ":8080")
	dbPath := env("DB_PATH", "/data/taskboard.db")
	days, err := strconv.Atoi(env("ARCHIVE_DAYS", "7"))
	if err != nil || days < 0 {
		log.Fatalf("ARCHIVE_DAYS=%q: ожидается число дней", os.Getenv("ARCHIVE_DAYS"))
	}
	backupDir := env("BACKUP_DIR", filepath.Join(filepath.Dir(dbPath), "backups"))
	keep, err := strconv.Atoi(env("BACKUP_KEEP", "14"))
	if err != nil || keep < 1 {
		log.Fatalf("BACKUP_KEEP=%q: ожидается число снимков, не меньше 1", os.Getenv("BACKUP_KEEP"))
	}
	st, err := OpenStore(dbPath, time.Duration(days)*24*time.Hour)
	if err != nil {
		log.Fatalf("база %s: %v", dbPath, err)
	}
	defer st.Close()
	bk := NewBackups(st, backupDir, keep)
	h, err := newHandler(st, bk)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Printf("резервные копии: %s, хранить %d, раз в сутки", backupDir, keep)
	go bk.Loop(ctx)
	go func() {
		log.Printf("taskboard %s: слушаю %s, база %s, архив через %d дн.", version, addr, dbPath, days)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
	log.Print("остановлен")
}
