package app

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"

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
		rep, err = store.ImportSQLite(ctx, importPath, url, store.ImportOptions{DryRun: dry, Replace: replace})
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
	case verifyPath != "":
		log.Print("ИТОГ: Postgres совпадает с SQLite")
	default:
		log.Print("ИТОГ: пробный прогон сошёлся, Postgres не изменён")
	}
	return 0
}
