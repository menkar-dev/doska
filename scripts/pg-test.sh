#!/usr/bin/env bash
# Все тесты на одноразовом postgres (scripts/with-pg.sh). Аргументы идут в go test:
#   scripts/pg-test.sh -run Run -v
set -euo pipefail
cd "$(dirname "$0")/.."
exec scripts/with-pg.sh go test -count=1 "$@" ./...
