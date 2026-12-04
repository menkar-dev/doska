#!/usr/bin/env bash
# Ворота выката: go vet, unit-тесты и UI-регрессия в headless Chrome.
# Упало хоть что-то — код возврата не 0, и выкат не идёт: так зовут
# scripts/deploy.sh и любой другой сценарий выката (первой строкой).
set -euo pipefail
cd "$(dirname "$0")/.."
echo "== ворота: go vet"
go vet ./...
go vet -tags ui ./...
echo "== ворота: unit-тесты"
go test ./... -count=1
echo "== ворота: UI-тесты"
if ! scripts/ui-test.sh; then
  echo "UI-регрессия не прошла — выкат запрещён. Разбор: лог выше, снимки упавших — в UI_ARTIFACTS (по умолчанию <tmp>/taskboard-ui-artifacts)." >&2
  exit 1
fi
echo "== ворота пройдены"
