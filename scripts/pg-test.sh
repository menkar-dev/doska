#!/usr/bin/env bash
# Все тесты на одноразовом postgres (scripts/with-pg.sh). Аргументы идут в go test:
#   scripts/pg-test.sh -run Run -v
set -euo pipefail
cd "$(dirname "$0")/.."
scripts/version-test.sh
# web идёт дольше стандартных 10 минут на загруженной машине
exec scripts/with-pg.sh go test -count=1 -timeout 30m "$@" ./...
