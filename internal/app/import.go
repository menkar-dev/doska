package app

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// runImport — перенос SQLite → Postgres или сверка; возвращает код выхода: 0 — сошлось,
// 2 — сверка разошлась, 1 — отказ или сбой.
func runImport(importPath, verifyPath string, dry, replace bool) int {
	url := env("MIGRATE_DATABASE_URL", os.Getenv("DATABASE_URL"))
	if url == "" {
		log.Print("перенос: задайте MIGRATE_DATABASE_URL (владелец схемы) или DATABASE_URL")
		return 1
	}
	if importPath != "" && verifyPath != "" {
		log.Print("перенос: -import-sqlite и -verify-sqlite вместе не задаются")
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var rep *store.ImportReport
	var err error
	if verifyPath != "" {
		log.Printf("сверка Postgres с %s", verifyPath)
		rep, err = store.VerifySQLite(ctx, verifyPath, url)
	} else {
		log.Printf("перенос %s → Postgres (пробный прогон: %v)", importPath, dry)
		rep, err = store.ImportSQLite(ctx, importPath, url, store.ImportOptions{DryRun: dry, Replace: replace, AppRole: os.Getenv("DOSKA_APP_ROLE")})
	}
	if rep != nil {
		rep.Print(os.Stdout)
	}
	switch {
	case errors.Is(err, store.ErrImportMismatch):
		log.Print("ИТОГ: РАСХОЖДЕНИЕ — Postgres не изменён, доску на него не переключать")
		return 2
	case err != nil:
		log.Printf("ИТОГ: отказ — %v", err)
		return 1
	case rep.Committed:
		log.Print("ИТОГ: данные перенесены и сверены")
		if err := os.WriteFile(movedMarker(importPath), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
			log.Printf("ПРЕДУПРЕЖДЕНИЕ: метка переноса рядом с %s не записана (%v): без DATABASE_URL доска поднимется на этом файле", importPath, err)
		}
	case verifyPath != "":
		log.Print("ИТОГ: Postgres совпадает с SQLite")
	default:
		log.Print("ИТОГ: пробный прогон сошёлся, Postgres не изменён")
	}
	return 0
}

// movedMarker — метка рядом с файлом SQLite: его данные перенесены в Postgres. Сам файл перенос не
// меняет, поэтому метка лежит отдельно.
func movedMarker(dbPath string) string { return dbPath + ".moved-to-postgres" }

func movedToPostgres(dbPath string) (at string, moved bool) {
	b, err := os.ReadFile(movedMarker(dbPath))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func runBackToSQLite(dbPath string) int {
	if _, moved := movedToPostgres(dbPath); !moved {
		log.Printf("метки переноса у %s нет: доска и так стартует на SQLite", dbPath)
		return 0
	}
	// Файл отстал на всё время работы в Postgres: для запусков агентов он — старая копия.
	if err := store.MarkSQLiteCopy(context.Background(), dbPath); err != nil {
		log.Printf("файл %s не отмечен копией, метка переноса оставлена: %v", dbPath, err)
		return 1
	}
	if err := os.Remove(movedMarker(dbPath)); err != nil {
		log.Printf("метка переноса не снята: %v", err)
		return 1
	}
	log.Printf("метка переноса снята: без DATABASE_URL доска стартует на %s; записанное в Postgres в этот файл не попадёт", dbPath)
	return 0
}
