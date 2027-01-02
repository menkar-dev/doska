#!/usr/bin/env bash
# Deploy gate: a non-zero exit stops the deploy. Every deploy path calls it first.
set -euo pipefail
cd "$(dirname "$0")/.."
echo "== ворота: go vet"
go vet ./...
go vet -tags ui ./...
go vet -tags prod ./cmd/...
echo "== ворота: govulncheck"
scripts/vulncheck.sh
echo "== ворота: gosec G201/G202 (склейка SQL)"
# The version is pinned (a clean machine needs the network). internal/sqlguard covers gosec's blind spots.
# Every #nosec states a reason.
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
# A file missing from the Dockerfile (*.sql under go:embed) passes vet and tests but breaks the image build.
# A separate tag: doska:local stays the old image for a rollback.
docker build -q -t doska:predeploy .
echo "== ворота: UI-тесты"
if ! scripts/ui-test.sh; then
  echo "UI-регрессия не прошла — выкат запрещён. Разбор: лог выше, снимки упавших — в UI_ARTIFACTS (по умолчанию <tmp>/doska-ui-artifacts)." >&2
  exit 1
fi
echo "== ворота пройдены"
