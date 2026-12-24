#!/usr/bin/env bash
# Ворота выката: go vet, unit-тесты, тесты на Postgres, сборка образа и UI-регрессия в headless Chrome.
# Упало хоть что-то — код возврата не 0, и выкат не идёт: так зовут
# scripts/deploy.sh и любой другой сценарий выката (первой строкой).
set -euo pipefail
cd "$(dirname "$0")/.."
echo "== ворота: go vet"
go vet ./...
go vet -tags ui ./...
go vet -tags prod ./cmd/...
echo "== ворота: govulncheck"
scripts/vulncheck.sh
echo "== ворота: gosec G201/G202 (склейка SQL)"
# Версия закреплена: go run ставит её в кэш модулей при первом прогоне (нужна сеть: без неё на чистой машине ворота падают), дальше офлайн.
# Второй прогон с -tags pg — файлы Postgres. Слепые зоны gosec закрывает тест internal/sqlguard (go test ./... ниже).
# Каждое #nosec в коде — с причиной; новая склейка значения в SQL роняет ворота.
GOSEC_VERSION=v2.30.0
go run "github.com/securego/gosec/v2/cmd/gosec@${GOSEC_VERSION}" -include=G201,G202 -quiet ./...
go run "github.com/securego/gosec/v2/cmd/gosec@${GOSEC_VERSION}" -include=G201,G202 -quiet -tags pg ./...
echo "== ворота: unit-тесты"
go test ./... -count=1
echo "== ворота: в прод-бинаре нет тестовой оснастки"
bin=$(mktemp); trap 'rm -f "$bin"' EXIT
go build -tags prod -o "$bin" ./cmd/doska
if go tool nm "$bin" | grep -E 'NewTestStore|\.OpenMem|\.MustExec|\.RoleWF|\.SkipPG|testing\.'; then
  echo "тестовая оснастка (*_kit.go) попала в прод-бинарь" >&2; exit 1
fi
echo "== ворота: тесты на Postgres (одноразовый контейнер)"
scripts/pg-test.sh
echo "== ворота: сборка Docker-образа"
# Урок 04.12: файл, не попавший в Dockerfile (*.sql под go:embed), проходит vet и тесты, но ломает сборку
# образа — и узнаёшь об этом посреди выката. Образ собирается здесь, до того как что-либо остановлено.
# Тег отдельный: `doska:local` остаётся прежним образом (откат), его перетегирует deploy.sh.
docker build -q -t doska:predeploy .
echo "== ворота: UI-тесты"
if ! scripts/ui-test.sh; then
  echo "UI-регрессия не прошла — выкат запрещён. Разбор: лог выше, снимки упавших — в UI_ARTIFACTS (по умолчанию <tmp>/doska-ui-artifacts)." >&2
  exit 1
fi
echo "== ворота пройдены"
