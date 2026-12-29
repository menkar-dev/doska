// Doska — доска задач владельца и агентов.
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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/view"
	"github.com/menkar-dev/doska/internal/web"

	_ "time/tzdata"

	"github.com/menkar-dev/doska/internal/store" // в distroless нет зоны, а время в журнале владелец читает местное
)

const defaultHosts = "127.0.0.1:8095,localhost:8095"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Main() {
	health := flag.Bool("health", false, "проверить /healthz локального сервиса, напечатать ответ и выйти (для HEALTHCHECK: в distroless нет curl)")
	seed := flag.String("seed", "", "импортировать задачи из status-current.md в работающий сервис и выйти")
	seedURL := flag.String("url", "http://127.0.0.1:8095", "адрес сервиса для -seed")
	dry := flag.Bool("n", false, "с -seed: только показать, что будет создано; с -import-sqlite: перенести и сверить, но откатить")
	migrate := flag.Bool("migrate", false, "накатить миграции Postgres под владельцем схемы (MIGRATE_DATABASE_URL) и выйти")
	setPassword := flag.String("set-password", "", "задать пароль пользователя (пароль — со стандартного ввода) и выйти")
	keepTokens := flag.Bool("keep-tokens", false, "с -set-password: не отзывать личные токены пользователя")
	snapshot := flag.Bool("snapshot", false, "снять резервную копию SQLite рядом с работающим сервисом (в его контейнере) и выйти")
	tokenFor := flag.String("token-for", "", "выдать личный API-токен пользователю или агенту (нового агента завести без ролей), напечатать токен в stdout и выйти")
	importSQLite := flag.String("import-sqlite", "", "перенести данные файла SQLite в Postgres (MIGRATE_DATABASE_URL), сверить и выйти; доска должна быть остановлена")
	importReplace := flag.Bool("import-replace", false, "с -import-sqlite: заменить данные, если в Postgres уже есть задачи")
	verifySQLite := flag.String("verify-sqlite", "", "сверить Postgres (MIGRATE_DATABASE_URL) с файлом SQLite, ничего не записывая, и выйти")
	backToSQLite := flag.Bool("back-to-sqlite", false, "откат с Postgres: снять метку переноса с файла SQLite (DB_PATH), чтобы доска снова стартовала на нём, и выйти")
	markRestored := flag.Bool("restored", false, "база восстановлена копией, которую сняла не доска (снимок тома, файл): отметить её до старта и выйти")
	version := flag.Bool("version", false, "напечатать версию доски и Go, которым она собрана, и выйти")
	flag.Parse()

	if *version {
		fmt.Printf("doska %s (%s)\n", view.Version, runtime.Version())
		return
	}
	if *health {
		os.Exit(runHealth())
	}
	if *seed != "" {
		if err := runSeed(*seed, *seedURL, *dry); err != nil {
			log.Fatalf("seed: %v", err)
		}
		return
	}

	if *backToSQLite {
		os.Exit(runBackToSQLite(env("DB_PATH", "/data/taskboard.db")))
	}
	if *importSQLite != "" || *verifySQLite != "" {
		os.Exit(runImport(*importSQLite, *verifySQLite, *dry, *importReplace))
	}

	addr := env("LISTEN_ADDR", ":8080")
	// empty is decided by the database, once it is open
	if _, err := web.ParseSharedTokenMode(os.Getenv("TASKBOARD_SHARED_TOKEN_MODE")); err != nil {
		log.Fatal(err)
	}
	proxies, err := web.ParseProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		log.Fatal(err)
	}
	cfg := web.Config{
		TrustedProxies:      proxies,
		HTTPSOnly:           os.Getenv("HTTPS_ONLY") == "true",
		Token:               strings.TrimSpace(os.Getenv("TASKBOARD_TOKEN")),
		AllowedHosts:        web.ParseHosts(env("ALLOWED_HOSTS", defaultHosts)),
		Limiter:             web.NewLimiter(10, 30*time.Second),
		TrustForwardedProto: os.Getenv("TRUST_FORWARDED_PROTO") == "true",
		OwnerBearer:         os.Getenv("TASKBOARD_OWNER_BEARER") == "true",
	}
	if cfg.PublicURL, err = web.PublicURL(os.Getenv("PUBLIC_URL")); err != nil {
		log.Fatal(err)
	}
	if s := os.Getenv(healthSecretEnv); s != "" && len(s) < 16 {
		log.Fatalf("%s короче 16 символов — сгенерируйте случайный (docs/setup.ru.md, «Доступ»)", healthSecretEnv)
	}
	if cfg.Token != "" && len(cfg.Token) < 16 {
		log.Fatalf("TASKBOARD_TOKEN короче 16 символов — сгенерируйте случайный (docs/setup.ru.md)")
	}
	if cfg.IssueSecret, err = issueSecret(os.Getenv(issueSecretEnv), cfg.Token, os.Getenv(healthSecretEnv)); err != nil {
		log.Fatal(err)
	}
	if cfg.AgentTokenTTL, err = agentTokenTTL(os.Getenv(agentMinutesEnv)); err != nil {
		log.Fatal(err)
	}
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
	// задан — Postgres, пуст — файл SQLite
	dbURL := os.Getenv("DATABASE_URL")
	var st *store.Store
	dbDesc := dbPath
	if dbURL != "" {
		st, err = store.OpenPG(dbURL, time.Duration(days)*24*time.Hour)
		dbDesc = "postgres"
	} else {
		// старт на этом файле без DATABASE_URL молча расщепил бы доску надвое
		if at, moved := movedToPostgres(dbPath); moved {
			log.Fatalf("база %s перенесена в Postgres (%s), а DATABASE_URL не задан: доска на устаревшем файле не стартует. "+
				"Верните DATABASE_URL в .env; осознанный откат на SQLite — doska -back-to-sqlite (docs/setup.ru.md)", dbPath, at)
		}
		st, err = store.OpenStore(dbPath, time.Duration(days)*24*time.Hour, backupDir)
	}
	if err != nil {
		log.Fatalf("база %s: %v", dbDesc, err)
	}
	defer st.Close()
	svc := service.New(st)
	if err := st.DropChecklistTemplates(context.Background()); err != nil {
		log.Printf("шаблоны DoR/DoD прежней модели не сняты: %v", err)
	}
	if *markRestored {
		if err := svc.Runs().MarkRestored(context.Background()); err != nil {
			log.Fatalf("-restored: %v", err)
		}
		log.Print("база отмечена восстановленной: при старте доска остановит незаконченные запуски агентов и отзовёт токены программ запуска")
		return
	}
	if *setPassword != "" {
		pw, err := readPassword(os.Stdin)
		if err == nil {
			err = svc.Users().SetPasswordOnServer(context.Background(), *setPassword, pw, !*keepTokens)
		}
		if err != nil {
			log.Fatalf("-set-password: %v", err)
		}
		log.Printf("пароль пользователя %s задан, его входы отозваны (личные токены отозваны: %t)", *setPassword, !*keepTokens)
		return
	}
	if *tokenFor != "" {
		t, err := svc.Tokens().IssueFor(context.Background(), *tokenFor, "cli")
		if err != nil {
			log.Fatalf("-token-for: %v", err)
		}
		// только в stdout и один раз: в лог не пишется
		fmt.Println(t.Token)
		log.Printf("выдан токен %s… пользователю %s", t.Prefix, *tokenFor)
		if t.NewAgent {
			log.Printf("агент %s заведён без ролей: проекты станут доступны, когда ему выдадут роль (настройки проекта → участники); в новые проекты агенты добавляются разработчиками", *tokenFor)
		}
		return
	}
	if set, err := svc.Users().SeedOwnerPassword(context.Background(), os.Getenv("DOSKA_ADMIN_PASSWORD")); err != nil {
		log.Fatalf("DOSKA_ADMIN_PASSWORD: %v", err)
	} else if set {
		log.Print("пароль пользователя owner задан из DOSKA_ADMIN_PASSWORD")
	}
	if svc.Users().OwnerWithoutPassword(context.Background()) {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: у owner нет пароля — в браузер никто не войдёт; задайте DOSKA_ADMIN_PASSWORD или doska -set-password owner")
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
	// копии Postgres снимает pg_dump снаружи
	var bk *store.Backups
	if dbURL == "" {
		bk = store.NewBackups(st, backupDir, keep)
		st.Files.Oldest = bk.Oldest
	}
	if *snapshot {
		if bk == nil {
			log.Fatal("-snapshot: база в Postgres, копии снимает pgbackup")
		}
		if _, err := bk.Run(context.Background()); err != nil {
			log.Fatalf("-snapshot: %v", err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// после -snapshot и CLI-команд, когда вложения уже настроены
	if err := svc.Demo().AutoInstall(ctx, env("DOSKA_DEMO", "on") != "off"); err != nil {
		log.Printf("демо-проект не создан: %v", err)
	}
	if restored, err := svc.Runs().Settle(ctx); err != nil {
		log.Fatalf("запуск агентов: %v", err)
	} else if restored {
		log.Print("база восстановлена из копии: незаконченные запуски агентов остановлены, токены программ запуска отозваны, разрешения запускать сняты")
		if err := svc.Agents().RevokeSessions(ctx, ""); err != nil {
			log.Fatalf("токены агентов: %v", err)
		}
	}
	// a changed or removed issuing secret ends every token issued under the old one, for good
	if err := svc.Agents().RevokeSessions(ctx, service.SecretGen(cfg.IssueSecret)); err != nil {
		log.Fatalf("токены агентов: %v", err)
	}
	if cfg.SharedMode, err = sharedMode(ctx, st, os.Getenv("TASKBOARD_SHARED_TOKEN_MODE"), cfg.HTTPSOnly || web.ExternalHosts(cfg.AllowedHosts)); err != nil {
		log.Fatal(err)
	}
	var newKey bool
	if cfg.SessionKey, newKey, err = sessionKey(dbPath); err != nil {
		log.Fatalf("ключ подписи входа: %v", err)
	}
	if newKey {
		log.Print("создан новый ключ подписи входа (session.key рядом с базой): прежние входы в браузере недействительны, войдите заново")
	}
	if n, err := st.GCFiles(ctx, time.Hour); err != nil {
		log.Printf("уборка вложений: %v", err)
	} else {
		log.Printf("вложения: %s, до %d МБ на файл, всего до %d МБ; убрано осиротевших: %d", attachDir, attachMB, totalMB, n)
	}
	if !cfg.HTTPSOnly && web.ExternalHosts(cfg.AllowedHosts) {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: в ALLOWED_HOSTS есть внешнее имя, а HTTPS_ONLY не включён — cookie входа может уйти по http (docs/setup.ru.md, «За TLS-прокси»)")
	}
	if len(cfg.TrustedProxies) == 0 && (cfg.HTTPSOnly || cfg.TrustForwardedProto) {
		log.Print("ПРЕДУПРЕЖДЕНИЕ: TRUSTED_PROXIES пуст — за прокси все клиенты делят один адрес и один лимит попыток (docs/setup.ru.md, «За TLS-прокси»)")
	}
	healthFile := ""
	if cfg.HealthSecret = os.Getenv(healthSecretEnv); cfg.HealthSecret == "" {
		cfg.HealthSecret, healthFile = newHealthSecret(), healthSecretPath(dbPath)
	}
	secretKey := os.Getenv("TASKBOARD_SECRET_KEY")
	if secretKey != "" && len(secretKey) < 32 {
		log.Fatal("TASKBOARD_SECRET_KEY: не короче 32 символов")
	}
	svc.Git().UseGitHub(github.New(github.API), secretKey)
	h, err := web.NewHandler(st, svc, bk, cfg)
	if err != nil {
		log.Fatal(err)
	}
	// Запись — с запасом на POST /api/admin/backup, который отвечает после снимка.
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 64 << 10}

	legacyDone := make(chan struct{})
	go func() { svc.Tokens().LoopLegacy(ctx, time.Minute); close(legacyDone) }()
	gitDone := svc.Git().Start(ctx)
	runsDone := make(chan struct{})
	go func() { svc.Runs().Loop(ctx, 5*time.Second); close(runsDone) }()
	srv.RegisterOnShutdown(svc.Runs().Close)
	if bk != nil {
		log.Printf("резервные копии: %s, хранить %d, раз в сутки", backupDir, keep)
		go bk.Loop(ctx)
	}
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n, err := st.GCFiles(ctx, time.Hour); err != nil {
					log.Printf("уборка вложений: %v", err)
				} else if n > 0 {
					log.Printf("уборка вложений: удалено файлов %d", n)
				}
				if n, err := svc.Notifications().Prune(ctx, 90); err != nil {
					log.Printf("уборка уведомлений: %v", err)
				} else if n > 0 {
					log.Printf("уборка уведомлений: удалено прочитанных старше 90 дней: %d", n)
				}
			}
		}
	}()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	// после занятого порта: неудачный второй запуск не затрёт секрет работающего
	if healthFile != "" {
		if err := writeSecret(healthFile, cfg.HealthSecret); err != nil {
			log.Printf("ПРЕДУПРЕЖДЕНИЕ: секрет проверки состояния не записан, doska -health не пройдёт: %v", err)
		}
	}
	go func() {
		auth := "общего токена нет"
		if cfg.Token != "" {
			auth = "общий токен: " + string(cfg.SharedMode)
		}
		if cfg.IssueSecret != "" {
			auth += ", выдача токенов агентам включена"
		}
		log.Printf("doska %s: слушаю %s, база %s, архив через %d дн., %s, Host: %s",
			view.Version, addr, dbDesc, days, auth, strings.Join(cfg.AllowedHosts, ","))
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
	<-legacyDone // до закрытия базы
	<-runsDone
	<-gitDone
	log.Print("остановлен")
}

func readPassword(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, 1<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}
