#!/usr/bin/env bash
# Ворота выката: код возврата не 0 — выкат не идёт. Любой сценарий выката зовёт их первой строкой.
set -euo pipefail
cd "$(dirname "$0")/.."
echo "== ворота: go vet"
go vet ./...
go vet -tags ui ./...
go vet -tags prod ./cmd/...
echo "== ворота: govulncheck"
scripts/vulncheck.sh
echo "== ворота: gosec G201/G202 (склейка SQL)"
# Версия закреплена (на чистой машине нужна сеть). Слепые зоны gosec закрывает internal/sqlguard; каждое #nosec — с причиной.
GOSEC_VERSION=v2.30.0
go run "github.com/securego/gosec/v2/cmd/gosec@${GOSEC_VERSION}" -include=G201,G202 -quiet ./...
echo "== ворота: в прод-бинаре нет тестовой оснастки"
bin=$(mktemp); trap 'rm -f "$bin"' EXIT
go build -tags prod -o "$bin" ./cmd/doska
if go tool nm "$bin" | grep -E 'NewTestStore|\.OpenMem|\.MustExec|\.RoleWF|\.PgTestMain|\.PgTemplate|testing\.'; then
  echo "тестовая оснастка (*_kit.go) попала в прод-бинарь" >&2; exit 1
fi
echo "== ворота: тесты (одноразовый postgres)"
scripts/pg-test.sh
echo "== ворота: тесты примеров расширений"
for ext in examples/extensions/*/; do
  [ -f "$ext/manifest.json" ] || continue
  go run ./cmd/doska ext test "$ext"
done
echo "== ворота: сборка Docker-образа"
# Файл, не попавший в Dockerfile (*.sql под go:embed), проходит vet и тесты, но ломает сборку образа.
# Тег отдельный: `doska:local` остаётся прежним образом для отката.
docker build -q -t doska:predeploy .
echo "== ворота: UI-тесты"
if ! scripts/ui-test.sh; then
  echo "UI-регрессия не прошла — выкат запрещён. Разбор: лог выше, снимки упавших — в UI_ARTIFACTS (по умолчанию <tmp>/doska-ui-artifacts)." >&2
  exit 1
fi
echo "== ворота пройдены"
