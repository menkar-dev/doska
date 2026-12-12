// Doska — маленькая доска задач владельца и агентов: веб-интерфейс, REST под /api и
// MCP на /mcp. Данные — Postgres (DATABASE_URL) или файл SQLite. Люди входят логином и
// паролем, агенты — общим токеном (auth.go, users.go); проверяются Host и Origin. Без токена сервис
// стартует только на loopback.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	_ "time/tzdata"

	"github.com/menkar-dev/doska/internal/store" // в distroless нет зоны, а время в журнале владелец читает местное
)

const version = "0.1.0"

type app struct {
	store   *store.Store
	pages   map[string]*pages
	backups *store.Backups // nil — резервных копий нет (тесты без файла базы)
	limiter *Limiter
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func newHandler(st *store.Store, bk *store.Backups, cfg Config) (http.Handler, error) {
	p, err := loadPages(st)
	if err != nil {
		return nil, fmt.Errorf("шаблоны: %w", err)
	}
	a := &app{store: st, pages: p, backups: bk, limiter: cfg.Limiter}
	if bk != nil && st.Snapshot == nil {
		// Переезд карточек при смене процесса и удаление проекта с задачами —
		// только после свежей резервной копии.
		st.Snapshot = bk.Snapshot
	}
	if cfg.Sessions == nil {
		cfg.Sessions = st
	}
	cfg.accounts = st
	mux := http.NewServeMux()
	a.routesAPI(mux)
	a.routesUsers(mux)
	a.routesUI(mux)
	cfg.routesLogin(mux)
	routesLang(mux, cfg.secure)
	// Тело /mcp — с потолком: attach_file несёт файл в base64 (×4/3) плюс конверт.
	mcpMax := int64(10<<20)*4/3 + 1<<20
	if st.Files != nil {
		mcpMax = st.Files.Max*4/3 + 1<<20
	}
	mcpH := http.MaxBytesHandler(cfg.mcpGuard(mcpHandler(st)), mcpMax)
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		// attach_file несёт файл в теле: срок чтения — как у загрузки по REST,
		// а не общие 30 с сервера, рассчитанные на JSON.
		if r.Method == http.MethodPost {
			rc := http.NewResponseController(w)
			rc.SetReadDeadline(time.Now().Add(uploadTimeout))
			rc.SetWriteDeadline(time.Now().Add(uploadTimeout + time.Minute))
		}
		mcpH.ServeHTTP(w, r)
	})
	// /healthz открыт всем, поэтому говорит только «ok» или «degraded» (последняя
	// резервная копия не удалась; код ответа от этого не зависит — перезапуск
	// контейнера копию не починит). Подробности — в /api/summary, за токеном.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := st.DB.PingContext(r.Context()); err != nil {
			log.Printf("healthz: база: %v", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		if s := bk.Status(); s != nil && !s.OK {
			w.Write([]byte("degraded\n"))
			return
		}
		w.Write([]byte("ok\n"))
	})
	var h http.Handler = mux
	h = cfg.ownerGuard(h)
	h = oneAuthor(h)
	h = userAuthor(h)
	h = reqLang(h)
	h = cfg.requireAuth(h)
	h = requireJSON(h)
	h = crossOrigin(h)
	h = hostGuard(cfg.AllowedHosts, h)
	h = securityHeaders(h)
	return h, nil
}

// healthURL — куда стучится -health: LISTEN_ADDR без хоста или с 0.0.0.0/::
// слушает и loopback, с конкретным хостом — только его.
func healthURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("LISTEN_ADDR=%q: %w", listen, err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func Main() {
	health := flag.Bool("health", false, "проверить /healthz локального сервиса и выйти (для HEALTHCHECK: в distroless нет curl)")
	seed := flag.String("seed", "", "импортировать задачи из status-current.md в работающий сервис и выйти")
	seedURL := flag.String("url", "http://127.0.0.1:8095", "адрес сервиса для -seed")
	dry := flag.Bool("n", false, "с -seed: только показать, что будет создано")
	migrate := flag.Bool("migrate", false, "накатить миграции Postgres под владельцем схемы (MIGRATE_DATABASE_URL) и выйти")
	setPassword := flag.String("set-password", "", "задать пароль пользователя (пароль — со стандартного ввода) и выйти")
	flag.Parse()

	if *health {
		u, err := healthURL(env("LISTEN_ADDR", ":8080"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		c := http.Client{Timeout: 3 * time.Second}
		r, err := c.Get(u)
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
	cfg := Config{
		Token:               strings.TrimSpace(os.Getenv("TASKBOARD_TOKEN")),
		AllowedHosts:        parseHosts(env("ALLOWED_HOSTS", "127.0.0.1:8095,localhost:8095")),
		Limiter:             NewLimiter(10, 30*time.Second),
		TrustForwardedProto: os.Getenv("TRUST_FORWARDED_PROTO") == "true",
		OwnerBearer:         os.Getenv("TASKBOARD_OWNER_BEARER") == "true",
	}
	if cfg.Token == "" && !loopbackOnly(addr) {
		log.Fatalf("TASKBOARD_TOKEN не задан, а LISTEN_ADDR=%q принимает соединения не только с этой машины. "+
			"Задайте токен (README, «Доступ») или слушайте 127.0.0.1", addr)
	}
	if cfg.Token != "" && len(cfg.Token) < 16 {
		log.Fatalf("TASKBOARD_TOKEN короче 16 символов — сгенерируйте случайный (README, «Доступ»)")
	}
	// doska -migrate: накатить миграции Postgres владельцем схемы и выйти.
	if *migrate {
		url := env("MIGRATE_DATABASE_URL", os.Getenv("DATABASE_URL"))
		if url == "" {
			log.Fatal("-migrate: задайте MIGRATE_DATABASE_URL (владелец схемы) или DATABASE_URL")
		}
		if err := store.MigratePG(context.Background(), url); err != nil {
			log.Fatalf("миграция: %v", err)
		}
		log.Printf("схема Postgres на версии %d", len(store.PgMigrations))
		return
	}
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
	// Бэкенд — по DATABASE_URL, как у menkar-web: задан — Postgres, пуст — файл SQLite.
	dbURL := os.Getenv("DATABASE_URL")
	var st *store.Store
	dbDesc := dbPath
	if dbURL != "" {
		st, err = store.OpenPG(dbURL, time.Duration(days)*24*time.Hour)
		dbDesc = "postgres"
	} else {
		st, err = store.OpenStore(dbPath, time.Duration(days)*24*time.Hour, backupDir)
	}
	if err != nil {
		log.Fatalf("база %s: %v", dbDesc, err)
	}
	defer st.Close()
	if err := st.DropChecklistTemplates(context.Background()); err != nil {
		log.Printf("шаблоны DoR/DoD прежней модели не сняты: %v", err)
	}
	if *setPassword != "" {
		pw, err := readPassword(os.Stdin)
		if err == nil {
			err = st.SetPassword(context.Background(), *setPassword, pw)
		}
		if err != nil {
			log.Fatalf("-set-password: %v", err)
		}
		log.Printf("пароль пользователя %s задан, его входы отозваны", *setPassword)
		return
	}
	if set, err := st.SeedOwnerPassword(context.Background(), os.Getenv("DOSKA_ADMIN_PASSWORD")); err != nil {
		log.Fatalf("DOSKA_ADMIN_PASSWORD: %v", err)
	} else if set {
		log.Print("пароль пользователя owner задан из DOSKA_ADMIN_PASSWORD")
	}
	if o, err := st.UserByName(context.Background(), store.OwnerUser); err == nil && !o.HasPassword && cfg.Token != "" {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: у owner нет пароля — в браузер пускает токен сервиса при пустом логине; задайте DOSKA_ADMIN_PASSWORD или doska -set-password owner")
	}
	attachDir := env("ATTACH_DIR", filepath.Join(filepath.Dir(dbPath), "attachments"))
	attachMB, err := strconv.Atoi(env("ATTACH_MAX_MB", "10"))
	if err != nil || attachMB < 1 || attachMB > 1024 {
		log.Fatalf("ATTACH_MAX_MB=%q: ожидается число мегабайт, 1–1024", os.Getenv("ATTACH_MAX_MB"))
	}
	totalMB, err := strconv.Atoi(env("ATTACH_TOTAL_MB", "2048"))
	if err != nil || totalMB < 0 {
		log.Fatalf("ATTACH_TOTAL_MB=%q: ожидается число мегабайт (0 — без предела)", os.Getenv("ATTACH_TOTAL_MB"))
	}
	if err := store.CheckAttachDir(attachDir, filepath.Dir(dbPath), backupDir); err != nil {
		log.Fatal(err)
	}
	if st.Files, err = store.NewFiles(attachDir, int64(attachMB)<<20, time.Duration(keep+1)*24*time.Hour); err != nil {
		log.Fatalf("каталог вложений %s: %v", attachDir, err)
	}
	st.Files.Total = int64(totalMB) << 20
	// Снимки (VACUUM INTO) — только у SQLite; копии Postgres снимает pg_dump снаружи.
	var bk *store.Backups
	if dbURL == "" {
		bk = store.NewBackups(st, backupDir, keep)
		st.Files.Oldest = bk.Oldest
	}
	if n, err := st.GCFiles(time.Hour); err != nil {
		log.Printf("уборка вложений: %v", err)
	} else {
		log.Printf("вложения: %s, до %d МБ на файл, всего до %d МБ; убрано осиротевших: %d", attachDir, attachMB, totalMB, n)
	}
	h, err := newHandler(st, bk, cfg)
	if err != nil {
		log.Fatal(err)
	}
	// Таймауты — чтобы медленный клиент не держал соединения вечно. Запись —
	// с запасом на POST /api/admin/backup, который отвечает после снимка.
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 64 << 10}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if bk != nil {
		log.Printf("резервные копии: %s, хранить %d, раз в сутки", backupDir, keep)
		go bk.Loop(ctx)
	}
	go func() { // уборка файлов удалённых вложений — раз в сутки
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n, err := st.GCFiles(time.Hour); err != nil {
					log.Printf("уборка вложений: %v", err)
				} else if n > 0 {
					log.Printf("уборка вложений: удалено файлов %d", n)
				}
				if n, err := st.PruneNotifications(90); err != nil {
					log.Printf("уборка уведомлений: %v", err)
				} else if n > 0 {
					log.Printf("уборка уведомлений: удалено прочитанных старше 90 дней: %d", n)
				}
			}
		}
	}()
	go func() {
		auth := "токен обязателен"
		if cfg.Token == "" {
			auth = "БЕЗ токена (только loopback)"
		}
		log.Printf("doska %s: слушаю %s, база %s, архив через %d дн., %s, Host: %s",
			version, addr, dbDesc, days, auth, strings.Join(cfg.AllowedHosts, ","))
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

// readPassword читает пароль со стандартного ввода: одна строка, без перевода строки.
func readPassword(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, 1<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}
