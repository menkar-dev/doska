// Doska is a task board for people and agents.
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

	"github.com/menkar-dev/doska/internal/store" // distroless has no zones and TZ must work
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
	migrate := flag.Bool("migrate", false, "накатить миграции Postgres под владельцем схемы (MIGRATE_DATABASE_URL) и выйти")
	prepareFirst := flag.Bool("prepare", false, "compose: make the database passwords and copy the backup script into the shared volumes, then exit")
	resetSecond := flag.String("reset-second-step", "", "turn off the second step of a person who lost the phone and the recovery codes, end their sessions, and exit")
	setPassword := flag.String("set-password", "", "задать пароль пользователя (пароль — со стандартного ввода) и выйти")
	keepTokens := flag.Bool("keep-tokens", false, "с -set-password: не отзывать личные токены пользователя")
	tokenFor := flag.String("token-for", "", "выдать личный API-токен пользователю или агенту (нового агента завести без ролей), напечатать токен в stdout и выйти")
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
	if *prepareFirst {
		if err := prepare("/", os.Getenv); err != nil {
			log.Fatalf("-prepare: %v", err)
		}
		return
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
		BackupStateFile:     os.Getenv("BACKUP_STATE_FILE"),
	}
	if os.Getenv("BACKUP_SECOND") != "" {
		cfg.SecondStateFile = os.Getenv("BACKUP_SECOND_STATE_FILE")
	}
	if cfg.PublicURL, err = web.PublicURL(os.Getenv("PUBLIC_URL")); err != nil {
		log.Fatal(err)
	}
	if issuer := os.Getenv("OIDC_ISSUER"); issuer != "" {
		p, err := web.NewOIDC(web.OIDCConfig{Issuer: issuer, ClientID: os.Getenv("OIDC_CLIENT_ID"),
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"), Label: os.Getenv("OIDC_NAME"), PublicURL: cfg.PublicURL})
		if err != nil {
			log.Fatal(err)
		}
		cfg.Providers = append(cfg.Providers, p)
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
		url, err := withPassword(env("MIGRATE_DATABASE_URL", os.Getenv("DATABASE_URL")), os.Getenv("MIGRATE_DATABASE_PASSWORD_FILE"))
		if err != nil {
			log.Fatalf("-migrate: %v", err)
		}
		if url == "" {
			log.Fatal("-migrate: задайте MIGRATE_DATABASE_URL (владелец схемы) или DATABASE_URL")
		}
		if err := store.MigratePG(context.Background(), url); err != nil {
			log.Fatalf("миграция: %v", err)
		}
		log.Printf("схема Postgres на версии %d", len(store.PgMigrations))
		return
	}
	// Its folder holds the attachments and session.key; the file itself is what a SQLite board left.
	dbPath := env("DB_PATH", "/data/taskboard.db")
	days, err := strconv.Atoi(env("ARCHIVE_DAYS", "7"))
	if err != nil || days < 0 {
		log.Fatalf("ARCHIVE_DAYS=%q: ожидается число дней", os.Getenv("ARCHIVE_DAYS"))
	}
	keep, err := strconv.Atoi(env("BACKUP_KEEP", "14"))
	if err != nil || keep < 1 {
		log.Fatalf("BACKUP_KEEP=%q: ожидается целое число не меньше 1", os.Getenv("BACKUP_KEEP"))
	}
	dbURL, err := withPassword(os.Getenv("DATABASE_URL"), os.Getenv("DATABASE_PASSWORD_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	if err := checkBoard(context.Background(), dbURL, dbPath); err != nil {
		log.Fatal(err)
	}
	st, err := store.OpenPG(dbURL, time.Duration(days)*24*time.Hour)
	if err != nil {
		log.Fatalf("база postgres: %v", err)
	}
	defer st.Close()
	st.BoardURL = cfg.PublicURL
	var opts []service.Option
	if env("DOSKA_EXTENSIONS", "on") == "off" {
		opts = append(opts, service.WithoutExtensions())
		log.Print("extensions are turned off by DOSKA_EXTENSIONS=off")
	}
	svc := service.New(st, opts...)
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
	if *resetSecond != "" {
		if err := svc.SecondStep().ResetOnServer(context.Background(), *resetSecond); err != nil {
			log.Fatalf("-reset-second-step: %v", err)
		}
		log.Printf("the second step of %s is off, their sessions are ended", *resetSecond)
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
		// printed to stdout once, never logged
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
	if svc.Projects().MaxColumns, err = maxColumns(os.Getenv(maxColumnsEnv)); err != nil {
		log.Fatal(err)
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
	if err := store.CheckAttachDir(attachDir, filepath.Dir(dbPath)); err != nil {
		log.Fatal(err)
	}
	if st.Files, err = store.NewFiles(attachDir, int64(attachMB)<<20, time.Duration(keep+1)*24*time.Hour); err != nil {
		log.Fatalf("каталог вложений %s: %v", attachDir, err)
	}
	st.Files.Total = int64(totalMB) << 20
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// after the CLI commands, once attachments are set up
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
	svc.Git().UseServers(secretKey, github.New(github.API))
	svc.SecondStep().UseSecretKey(secretKey)
	svc.SecondStep().Allow(os.Getenv("SECOND_STEP") == "true")
	h, err := web.NewHandler(st, svc, cfg)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 30 * time.Second, WriteTimeout: 2 * time.Minute, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 64 << 10}

	legacyDone := make(chan struct{})
	go func() { svc.Tokens().LoopLegacy(ctx, time.Minute); close(legacyDone) }()
	gitDone := svc.Git().Start(ctx)
	usageDone := make(chan struct{})
	go func() { svc.Usage().Loop(ctx, time.Minute); close(usageDone) }()
	runsDone := make(chan struct{})
	go func() { svc.Runs().Loop(ctx, 5*time.Second); close(runsDone) }()
	srv.RegisterOnShutdown(svc.Runs().Close)
	extensionsDone := make(chan struct{})
	go func() { svc.Extensions().Watch(ctx, 10*time.Second); close(extensionsDone) }()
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
	// after the port is taken, so a failed second start does not overwrite the running one's secret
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
			view.Version, addr, "postgres", days, auth, strings.Join(cfg.AllowedHosts, ","))
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
	<-legacyDone // before the database closes
	<-runsDone
	<-extensionsDone
	<-gitDone
	<-usageDone
	// after Shutdown, so the last requests are in it
	if err := svc.Usage().Flush(context.Background()); err != nil {
		log.Printf("usage statistics: %v", err)
	}
	svc.Extensions().FlushAnswers(context.Background())
	log.Print("остановлен")
}

func readPassword(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, 1<<10))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// checkBoard refuses to start where it would silently open an empty board next to a SQLite one. It writes nothing.
func checkBoard(ctx context.Context, dbURL, dbPath string) error {
	_, statErr := os.Stat(dbPath)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	lite := statErr == nil
	const howTo = `move the board with the last version that has the transfer (git tag sqlite-last, docs/setup.md, "Coming from SQLite"), then start this version again`
	if dbURL == "" {
		msg := "DATABASE_URL is not set: doska runs on Postgres only (docs/setup.md)"
		if lite {
			msg += fmt.Sprintf("; %s holds a SQLite board: %s; the file is left as it is", dbPath, howTo)
		}
		return errors.New(msg)
	}
	if !lite {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	held, err := store.HoldsBoard(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("the database does not respond: %w", err)
	}
	if !held {
		return fmt.Errorf("%s holds a SQLite board and the Postgres database is empty: %s. "+
			"To start an empty board instead, move that file out of the data folder yourself", dbPath, howTo)
	}
	return nil
}
